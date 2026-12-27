package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameGetRun = "get_run"

	descGetRun = "Read one run of the built-in agent by id: its state, result_kind, proposal_id (the proposal a revision ended in), investigation (true for an investigation, which writes into an observation or, started from a chat with none, keeps its finding private on the run, false for an ask, fixed for the run's life), allowed_actions, attempt, the last 20 steps, its usage and, while it is running, live_text, what the agent is writing now (deleted when the run ends), and for your own question anchor and block_id, the spot it points at (null for anyone else), the same object the REST API returns for one observebase request. Run ids come from list_activity events of type run.*."

	schemaGetRun = `{"type":"object","properties":{"id":{"type":"string","format":"uuid","description":"The run id, the target id of a run.* event from list_activity."}},"required":["id"],"additionalProperties":false}`

	nameStartRun    = "start_run"
	nameCancelRun   = "cancel_run"
	nameRetryRun    = "retry_run"
	nameGetRunBuild = "get_run_build"

	descStartRun    = "Ask the built-in agent a question or for a new dashboard, or with kind revise to change dashboard_id, and get the run at once; follow it with get_run. It acts as you with your role and folder access; a revision you ask for as a user ends in your unsaved draft, which you save or discard on the dashboard in the web app; one asked for by a service account or through a connection in propose mode ends in a proposal to merge. Limits: 3 new-dashboard runs per user and 5 revisions per dashboard (too_many_requests, too_many_revisions, agent_busy); agent_unavailable means no model. Each run is a turn of a chat of yours: chat_id continues one from list_chats and thread_id answers in a thread of it; without either a new chat starts, or a revise joins your latest chat on that dashboard unless new_chat is true. A resend with the same client_id returns its run with replayed true. An ask about dashboard_id or observation_id only answers, changes nothing and stays private to you and Superusers. Only an ask about neither takes from and to. A part of the scope you leave out comes from the chat's (set_chat_scope). Investigations cannot be started here; if you can do the work yourself, use the other tools."
	descCancelRun   = "Stop one run of the built-in agent that you started. A queued run is canceled at once, a running one is asked to stop and ends canceled within a few seconds with the panels it already saved kept. Safe to repeat: a run that is already canceled, succeeded or failed answers with its current state, not an error. Only the user or key that started a run or a Superuser can cancel it: anyone else gets forbidden on a run they can see on a dashboard and not_found on any other."
	descGetRunBuild = "Read the dashboard a run of the built-in agent has saved so far: its Spec, how many panels and saves it holds and how many it planned, updated_at, and dashboard_id and base_version when it revises one. Only the user or key that started the run and a Superuser can read it; a run with no saved work answers not_found. Read it to see what a run made before you keep, redo or replace it; nothing here changes it."
	descRetryRun    = "Start a succeeded, failed or canceled run of the built-in agent again with the same prompt; the new run is yours and queues at once, with a new id to follow with get_run. A queued or running run answers invalid_transition with allowed_actions. It is not safe to repeat: each call queues another run. An investigation cannot be retried here; a private ask can."

	schemaStartRun = `{"type":"object","properties":{"prompt":{"type":"string","minLength":1,"maxLength":4000,"description":"What to create or change, 1 to 4000 characters."},"dashboard_id":{"type":"string","format":"uuid","description":"The dashboard to ask about or revise; omit for a new one."},"base_version":{"type":"integer","minimum":1,"description":"The version to revise; the latest by default."},"chat_id":{"type":"string","format":"uuid","description":"Your chat, from list_chats, to continue."},"client_id":{"type":"string","format":"uuid","description":"A new UUID per question; a resend starts nothing."},"new_chat":{"type":"boolean","description":"Start a new chat."},"thread_id":{"type":"string","format":"uuid","description":"A top-level message of your chat to answer in its thread; chat_id defaults to its chat."},"kind":{"type":"string","enum":["ask","revise"],"description":"ask (default) or revise."},"observation_id":{"type":"string","format":"uuid","description":"The observation an ask is about."},"anchor":{"type":"object","description":"A spot, as in list_threads."},"block_id":{"type":"string","format":"uuid","description":"A block of observation_id; alone, the whole block."},"applies_finding_id":{"type":"string","format":"uuid","description":"With kind revise, instead of prompt: a finding id from get_run; its suggested_change is the prompt."},"as_of":{"type":"string","description":"Admin only: past time, RFC 3339 or epoch ms; not for revise."},` +
		`"from":{"type":"string","description":"Window start, like now-6h; with to."},"to":{"type":"string","description":"Window end, like now."},` +
		`"time_zone":{"type":"string","description":"IANA zone for times, like Asia/Kolkata."},` +
		`"datasource_uids":{"type":"array","maxItems":20,"items":{"type":"string"},"description":"The only datasources it may read."},` +
		`"services":{"type":"array","maxItems":20,"items":{"type":"string"},"description":"Services to focus on."},` +
		`"context":{"type":"array","maxItems":20,"description":"Typed references the question is about, one you cannot read or that no longer exists is left out and counted in context_dropped, a malformed one is invalid_request.","items":{"type":"object","properties":{"kind":{"type":"string","enum":["dashboard","panel","observation","saved_search","datasource","service","time_range","user","agent","query","run"]},"id":{"type":"string","description":"The id, panel id, datasource uid, service name, user id of a user, or agent handle observebase or connection or service account id."},"parent_id":{"type":"string","description":"A panel's dashboard id, or a service's or query's datasource uid."},"from":{"type":"string","description":"time_range start, or the start of the window a query ran over."},"to":{"type":"string","description":"time_range end, or the end of the window a query ran over."},"language":{"type":"string","enum":["logql","lucene","kql","sql","traceql","tags","promql"],"description":"A query's language."},"query":{"type":"string","maxLength":1000,"description":"A query's text, at most one; needs parent_id."}},"required":["kind"],"additionalProperties":false}},` +
		`"model":{"type":"string","description":"A model id{from_list_models}, like anthropic/claude-sonnet-5-5, else model_not_allowed names them; the default without it."},` +
		`"effort":{"type":"string","description":"An effort that model takes{comma_from_list_models}, else effort_not_allowed; the default without it."}},"additionalProperties":false}`
	schemaRunTarget = `{"type":"object","properties":{"id":{"type":"string","format":"uuid","description":"The run id, from {run_starter}get_run or list_activity."}},"required":["id"],"additionalProperties":false}`

	runStepLimit = 20
)

var errRunsNotConfigured = errors.New("runs are not configured")

type RunDesk interface {
	Run(ctx context.Context, id pgtype.UUID, by auth.Principal, maxSteps int) (json.RawMessage, error)
	Start(ctx context.Context, by auth.Principal, req revisions.StartRequest) (json.RawMessage, error)
	Cancel(ctx context.Context, id pgtype.UUID, by auth.Principal) (json.RawMessage, error)
	Retry(ctx context.Context, id pgtype.UUID, by auth.Principal) (json.RawMessage, error)
	Build(ctx context.Context, id pgtype.UUID, by auth.Principal) (json.RawMessage, error)
	List(ctx context.Context, by auth.Principal, filter revisions.ListFilter, limit int, cursor string) (json.RawMessage, error)
	Update(ctx context.Context, id pgtype.UUID, by auth.Principal, title *string, clearTitle bool, pinned *bool) (json.RawMessage, error)
	Archive(ctx context.Context, id pgtype.UUID, by auth.Principal) error
	Unarchive(ctx context.Context, id pgtype.UUID, by auth.Principal) error
	Chats(ctx context.Context, by auth.Principal, filter revisions.ChatFilter, page httpapi.PageRequest) (json.RawMessage, error)
	Chat(ctx context.Context, by auth.Principal, id pgtype.UUID) (json.RawMessage, error)
	OpenChat(ctx context.Context, by auth.Principal, in revisions.OpenChatInput) (chat json.RawMessage, created bool, err error)
	SetChatState(ctx context.Context, by auth.Principal, id pgtype.UUID, in revisions.ChatStateInput) (json.RawMessage, error)
	SetChatScope(ctx context.Context, by auth.Principal, id pgtype.UUID, in revisions.ScopeInput) (json.RawMessage, error)
}

func init() { registerEntries((*Registry).runEntries) }

func (r *Registry) runEntries() []entry {
	return []entry{
		{Tool{Name: nameGetRun, Description: descGetRun, InputSchema: json.RawMessage(schemaGetRun), ReadOnly: true, MinRole: auth.RoleViewer}, r.getRun},
		{Tool{Name: nameStartRun, Description: descStartRun, InputSchema: json.RawMessage(schemaStartRun), MinRole: auth.RoleViewer}, r.startRun},
		{Tool{Name: nameGetRunBuild, Description: descGetRunBuild, InputSchema: json.RawMessage(schemaRunTarget), ReadOnly: true, MinRole: auth.RoleViewer}, r.getRunBuild},
		{Tool{Name: nameCancelRun, Description: descCancelRun, InputSchema: json.RawMessage(schemaRunTarget), MinRole: auth.RoleViewer}, r.cancelRun},
		{Tool{Name: nameRetryRun, Description: descRetryRun, InputSchema: json.RawMessage(schemaRunTarget), MinRole: auth.RoleViewer}, r.retryRun},
	}
}

type getRunInput struct {
	ID string `json:"id"`
}

func (r *Registry) getRun(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	var in getRunInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return invalid("id must be a UUID"), nil
	}
	if res, refused, err := r.guardRunRead(ctx, id); err != nil || refused {
		return res, err
	}
	principal, _ := auth.FromContext(ctx)
	raw, err := r.deps.Runs.Run(ctx, id, principal, runStepLimit)
	if err != nil {
		r.recordRefusedRead(ctx, actionRunView, "run", id.String(), err)
		switch {
		case errors.Is(err, revisions.ErrRequestNotFound), errors.Is(err, revisions.ErrNotFound),
			errors.Is(err, revisions.ErrDashboardNotFound), errors.Is(err, folders.ErrNotFound):
			return toolError(codeNotFound, "run not found"), nil
		case errors.Is(err, folders.ErrForbidden), errors.Is(err, folders.ErrNoAccess), errors.Is(err, revisions.ErrForbidden):
			return toolError(codeForbiddenRole, roleDeniedMessage), nil
		}
		return Result{}, err
	}
	return success("Read run "+in.ID, raw), nil
}

func (r *Registry) guardRunRead(ctx context.Context, id pgtype.UUID) (Result, bool, error) {
	run, inRun := RunFrom(ctx)
	if inRun && run.ChatID != "" && r.deps.RunThreads != nil {
		chat, err := db.ParseUUID(run.ChatID)
		if err != nil {
			return Result{}, false, err
		}
		read, err := r.deps.RunThreads.ChatRun(ctx, chat, id)
		switch {
		case err != nil:
			return Result{}, false, err
		case read.InChat:
			if read.KeptWithAdmins {
				datasource.NoteRead(ctx, datasource.AudienceAdmins)
			}
			return Result{}, false, nil
		case run.forCustomAgent() && !slices.Contains(run.Tools, nameGetRun):
			return toolError(codeNotFound, "run not found in this chat"), true, nil
		}
	}
	res, refused := guardPrivateRead(ctx, id.String())
	return res, refused, nil
}

type startRunInput struct {
	Prompt      *string        `json:"prompt"`
	DashboardID *string        `json:"dashboard_id"`
	BaseVersion *int           `json:"base_version"`
	ChatID      *string        `json:"chat_id"`
	ClientID    *string        `json:"client_id"`
	NewChat     *bool          `json:"new_chat"`
	ThreadID    *string        `json:"thread_id"`
	Anchor      *anchor.Anchor `json:"anchor"`
	BlockID     *string        `json:"block_id"`

	Kind             *string `json:"kind"`
	ObservationID    *string `json:"observation_id"`
	AppliesFindingID *string `json:"applies_finding_id"`
	AsOf             *string `json:"as_of"`

	From           *string                `json:"from"`
	To             *string                `json:"to"`
	TimeZone       *string                `json:"time_zone"`
	DatasourceUIDs *[]string              `json:"datasource_uids"`
	Services       *[]string              `json:"services"`
	Context        []revisions.ContextRef `json:"context"`
	Model          *string                `json:"model"`
	Effort         *string                `json:"effort"`
}

func (in startRunInput) check() (Result, bool) {
	if in.Kind != nil && (*in.Kind == revisions.KindInvestigate || *in.Kind == revisions.KindAuto) {
		return invalid("kind must be ask or revise; investigations are started by a user in the web app or the CLI"), false
	}
	if res, ok := checkWindow(in.From, in.To); !ok {
		return res, false
	}
	if in.From != nil && (in.DashboardID != nil || in.ObservationID != nil || in.Kind != nil && *in.Kind == revisions.KindRevise) {
		return invalid("from and to are only for an ask about no dashboard or observation"), false
	}
	if in.TimeZone != nil {
		if res, ok := checkLength("time_zone", *in.TimeZone, maxScopeTimeBytes); !ok {
			return res, false
		}
	}
	if res, ok := checkScopeNames("datasource_uids", in.DatasourceUIDs, revisions.MaxScopeDatasources); !ok {
		return res, false
	}
	return checkScopeNames("services", in.Services, revisions.MaxScopeServices)
}

func (r *Registry) startRun(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	var in startRunInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if res, ok := in.check(); !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	raw, err := r.deps.Runs.Start(ctx, principal, revisions.StartRequest{
		Prompt: in.Prompt, DashboardID: in.DashboardID, BaseVersion: in.BaseVersion, ChatID: in.ChatID, NewChat: in.NewChat, ThreadID: in.ThreadID, ClientID: in.ClientID,
		Anchor: in.Anchor, BlockID: in.BlockID, Kind: in.Kind, ObservationID: in.ObservationID, AppliesFindingID: in.AppliesFindingID, AsOf: in.AsOf,
		From: in.From, To: in.To, TimeZone: in.TimeZone, DatasourceUIDs: in.DatasourceUIDs, Services: in.Services, Context: in.Context, Model: in.Model, Effort: in.Effort,
	})
	if err != nil {
		r.recordRefusedStart(ctx, err)
		return runFailure(ctx, err)
	}
	var started struct {
		Replayed bool `json:"replayed"`
	}
	if json.Unmarshal(raw, &started) == nil && started.Replayed {
		return success("Returned the run this client_id already started", raw), nil
	}
	return success("Started a run", raw), nil
}

func (r *Registry) cancelRun(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	id, res, ok := r.runTarget(input)
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	raw, err := r.deps.Runs.Cancel(ctx, id, principal)
	if errors.Is(err, revisions.ErrRequestFinished) {
		current, readErr := r.deps.Runs.Run(ctx, id, principal, 0)
		if readErr != nil {
			return runFailure(ctx, readErr)
		}
		return success("Run "+id.String()+" had already finished", current), nil
	}
	if err != nil {
		return runFailure(ctx, err)
	}
	return success("Canceled run "+id.String(), raw), nil
}

func (r *Registry) retryRun(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	id, res, ok := r.runTarget(input)
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	current, err := r.deps.Runs.Run(ctx, id, principal, 0)
	if err != nil {
		return runFailure(ctx, err)
	}
	var shape struct {
		Investigation bool `json:"investigation"`
	}
	if json.Unmarshal(current, &shape) == nil && shape.Investigation {
		return toolError(conversations.RefusalUserStarts, "an investigation is a user's decision; ask the user to retry it in the web app"), nil
	}
	raw, err := r.deps.Runs.Retry(ctx, id, principal)
	if err != nil {
		return runFailure(ctx, err)
	}
	return success("Retried run "+id.String(), raw), nil
}

func (r *Registry) runTarget(input json.RawMessage) (pgtype.UUID, Result, bool) {
	var in getRunInput
	if res, ok := decodeInput(input, &in); !ok {
		return pgtype.UUID{}, res, false
	}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return pgtype.UUID{}, invalid("id must be a UUID"), false
	}
	return id, Result{}, true
}

func refusedTransition(refusal *lifecycle.Refusal) Result {
	allowed := refusal.Allowed
	if allowed == nil {
		allowed = []string{}
	}
	code, because := codeInvalidTransition, ""
	if refusal.Code != "" {
		code = refusal.Code
	}
	if refusal.Reason != "" {
		because = " (" + refusal.Reason + ")"
	}
	return failure("", invalidTransitionOut{
		Code:           code,
		Message:        fmt.Sprintf("%s is not allowed while the run is %s%s%s", refusal.Action, refusal.State, because, allowedNow(refusal.Allowed)),
		State:          refusal.State,
		AllowedActions: allowed,
		Reason:         refusal.Reason,
	})
}

func runFailure(ctx context.Context, err error) (Result, error) {
	var invalidStart *revisions.StartError
	var refusal *lifecycle.Refusal
	switch {
	case errors.As(err, &invalidStart):
		return invalid("%s", invalidStart.Message), nil
	case errors.As(err, &refusal):
		return refusedTransition(refusal), nil
	case errors.Is(err, revisions.ErrAnchoredNeedsMine):
		return invalid("%s", err.Error()), nil
	case errors.Is(err, revisions.ErrModelNotAllowed), errors.Is(err, revisions.ErrEffortNotAllowed), errors.Is(err, revisions.ErrModelUnpriced):
		code, _ := revisions.ChoiceCode(err)
		return toolError(code, err.Error()), nil
	case errors.Is(err, revisions.ErrUnavailable):
		return toolError("agent_unavailable", "no model is connected, so the built-in agent cannot run; an Admin adds a provider in Settings, under Agents and models"), nil
	case errors.Is(err, revisions.ErrTooManyRevisions):
		return toolError("too_many_revisions", err.Error()), nil
	case errors.Is(err, revisions.ErrTooManyRequests):
		return toolError("too_many_requests", err.Error()), nil
	case errors.Is(err, revisions.ErrAgentBusy):
		return toolError("agent_busy", err.Error()), nil
	case errors.Is(err, revisions.ErrUnknownPanel):
		return toolError("unknown_panel", err.Error()), nil
	case errors.Is(err, revisions.ErrDashboardVersionNotFound):
		return toolError(codeVersionNotFound, err.Error()), nil
	case errors.Is(err, folders.ErrProvisioned):
		return toolError(codeProvisioned, err.Error()+provisionedHint), nil
	}
	if res, ok := restrictedRefusal(ctx, err); ok {
		return res, nil
	}
	if reply, ok := revisions.ReplyFor(err); ok {
		if reply.Code == forbidden.Code {
			return forbiddenBy(err, reply.Message), nil
		}
		return toolError(reply.Code, reply.Message), nil
	}
	return Result{}, err
}

func (r *Registry) getRunBuild(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	id, res, ok := r.runTarget(input)
	if !ok {
		return res, nil
	}
	if res, refused := guardPrivateRead(ctx, id.String()); refused {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	raw, err := r.deps.Runs.Build(ctx, id, principal)
	if err != nil {
		if !errors.Is(err, revisions.ErrNoBuild) {
			r.recordRefusedRead(ctx, actionRunView, "run", id.String(), err)
		}
		return runFailure(ctx, err)
	}
	return success("Read the build of run "+id.String(), raw), nil
}
