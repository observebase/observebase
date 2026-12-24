package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameConcludeRun  = "conclude_run"
	nameContinueRun  = "continue_run"
	nameRerunRun     = "rerun_run"
	nameSetChatScope = "set_chat_scope"

	maxScopeTimeBytes = 64
	maxScopeNameBytes = 800

	descConcludeRun = "Ask a running investigation of the built-in agent that you started to stop exploring and save its finding now, with the evidence it already read. The run keeps running and ends as any run does, usually within seconds; nothing is canceled and nothing it read is lost. Safe to repeat while it runs. A run that is not a running investigation answers not_concludable with its state, allowed_actions and a reason. Concluding an investigation that already stopped starts a new run, and an investigation is a user's decision, so that answers investigation_user_only. Only the user or key that started the run or a Superuser may: anyone else gets forbidden on a run they can see on a dashboard and not_found on any other."

	descContinueRun = "Continue a stopped dashboard run of the built-in agent that you started: a new run takes over the panels it saved, with its own model-call budget, queues at once and is returned; follow it with get_run. A run can be continued when it failed with its panels unsaved and nothing continues or retries it yet; otherwise not_continuable with its state, allowed_actions and a reason. note is an instruction for the new run. A second call answers not_continuable, so it is safe to repeat. An investigation is a user's decision, so continuing one answers investigation_user_only."

	descRerunRun = "Ask a finished question of yours again over another window (from and to), at another as_of, in another time_zone, or on another model or effort{from_list_models}, as a new run in the same chat, so the user can compare the answers; follow it with get_run. Send at least one of them; a part you leave out keeps the original's, and the datasources and services always stay. as_of null runs on the live clock, and only an Admin may set or keep one. It works on an ask from Home or a chat that succeeded, failed or was canceled; anything else answers invalid_transition with allowed_actions. It is not safe to repeat: each call queues another run. An investigation is a user's decision, so re-running one answers investigation_user_only."

	descSetChatScope = "Replace the scope of one of your chats with the built-in agent: the window (from and to), time_zone, as_of (Admin only), datasource_uids and services. Each later run in the chat takes every part it does not send itself from the scope; a revise takes only time_zone, datasource_uids and services. Runs already queued or finished keep theirs. A field left out is unset and {} clears the scope. A datasource you cannot read, or a name that breaks a text rule, answers invalid_request. Only the chat's owner may: a Superuser gets chat_read_only, anyone else not_found. Returns the chat with its scope."

	schemaRunControlTarget = `{"type":"object","properties":{"id":{"type":"string","format":"uuid","description":"The run id, from start_run, get_run or list_runs."}},"required":["id"],"additionalProperties":false}`

	schemaContinueRun = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"The stopped run, from get_run or list_runs."},` +
		`"note":{"type":"string","minLength":1,"maxLength":4000,"description":"An instruction for the new run, 1 to 4000 characters."}},"required":["id"],"additionalProperties":false}`

	schemaRerunRun = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"The finished run, from get_run or get_chat."},` +
		`"from":{"type":"string","maxLength":64,"description":"Start of the new window, relative like now-6h or epoch ms; send it with to."},` +
		`"to":{"type":"string","maxLength":64,"description":"End of the new window, relative like now or epoch ms; send it with from."},` +
		`"as_of":{"type":["string","null"],"maxLength":64,"description":"Admin only: the replay time, RFC 3339 or epoch ms in the past; null runs on the live clock."},` +
		`"time_zone":{"type":"string","maxLength":64,"description":"The IANA time zone the answer writes times in, such as Asia/Kolkata."},` +
		`"model":{"type":"string","description":"A model id{from_list_models}, else model_not_allowed names them; the original's without it."},` +
		`"effort":{"type":"string","description":"An effort that model takes{comma_from_list_models}, else effort_not_allowed; the original's without it."}},"required":["id"],"additionalProperties":false}`

	schemaSetChatScope = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"Your chat, from list_chats."},` +
		`"from":{"type":"string","maxLength":64,"description":"Start of the window, relative like now-6h or epoch ms; send it with to."},` +
		`"to":{"type":"string","maxLength":64,"description":"End of the window, relative like now or epoch ms; send it with from."},` +
		`"time_zone":{"type":"string","maxLength":64,"description":"The IANA time zone answers write times in; UTC is the same as leaving it out."},` +
		`"as_of":{"type":"string","maxLength":64,"description":"Admin only: the time the chat's runs replay as of, RFC 3339 or epoch ms in the past."},` +
		`"datasource_uids":{"type":"array","maxItems":20,"items":{"type":"string","minLength":1,"maxLength":200},"description":"The only datasources the chat's runs may read, from list_datasources."},` +
		`"services":{"type":"array","maxItems":20,"items":{"type":"string","minLength":1,"maxLength":200},"description":"The services the chat's runs focus on."}},"required":["id"],"additionalProperties":false}`
)

var (
	errRunControlsNotConfigured = errors.New("run controls are not configured")
)

type RunControls interface {
	Conclude(ctx context.Context, id pgtype.UUID, by auth.Principal) (revisions.Run, error)
	ContinueWith(ctx context.Context, id pgtype.UUID, by auth.Principal, note string, extraCalls int) (revisions.Run, error)
	Rerun(ctx context.Context, id pgtype.UUID, by auth.Principal, p revisions.RerunParams) (revisions.Run, error)
}

func init() { registerEntries((*Registry).runControlEntries) }

func (r *Registry) runControlEntries() []entry {
	return []entry{
		{Tool{Name: nameConcludeRun, Description: descConcludeRun, InputSchema: json.RawMessage(schemaRunControlTarget), MinRole: auth.RoleViewer}, r.concludeRun},
		{Tool{Name: nameContinueRun, Description: descContinueRun, InputSchema: json.RawMessage(schemaContinueRun), MinRole: auth.RoleViewer}, r.continueRun},
		{Tool{Name: nameRerunRun, Description: descRerunRun, InputSchema: json.RawMessage(schemaRerunRun), MinRole: auth.RoleViewer}, r.rerunRun},
		{Tool{Name: nameSetChatScope, Description: descSetChatScope, InputSchema: json.RawMessage(schemaSetChatScope), MinRole: auth.RoleViewer}, r.setChatScope},
	}
}

func (r *Registry) runControls() bool {
	return r.deps.Runs != nil && r.deps.RunControls != nil
}

func (r *Registry) concludeRun(ctx context.Context, input json.RawMessage) (Result, error) {
	if !r.runControls() {
		return Result{}, errRunControlsNotConfigured
	}
	id, res, ok := r.runTarget(input)
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	if res, refused, err := r.refuseAStoppedInvestigation(ctx, id, principal); refused || err != nil {
		return res, err
	}
	row, err := r.deps.RunControls.Conclude(ctx, id, principal)
	if err != nil {
		return runFailure(ctx, err)
	}
	return r.startedRun(ctx, row.ID, principal, "Asked run "+id.String()+" to conclude")
}

type continueRunInput struct {
	ID   string  `json:"id"`
	Note *string `json:"note"`
}

func (in continueRunInput) parse() (pgtype.UUID, string, Result, bool) {
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return pgtype.UUID{}, "", invalid("id must be a UUID"), false
	}
	note, err := revisions.CheckContinueNote(in.Note)
	if err != nil {
		return pgtype.UUID{}, "", invalid("%s", err.Error()), false
	}
	return id, note, Result{}, true
}

func (r *Registry) continueRun(ctx context.Context, input json.RawMessage) (Result, error) {
	if !r.runControls() {
		return Result{}, errRunControlsNotConfigured
	}
	var in continueRunInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, note, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	if res, refused, err := r.refuseAnInvestigation(ctx, id, principal, "continue"); refused || err != nil {
		return res, err
	}
	row, err := r.deps.RunControls.ContinueWith(ctx, id, principal, note, 0)
	if err != nil {
		return runFailure(ctx, err)
	}
	return r.startedRun(ctx, row.ID, principal, "Continued run "+id.String())
}

type rerunRunInput struct {
	ID       string          `json:"id"`
	From     *string         `json:"from"`
	To       *string         `json:"to"`
	AsOf     json.RawMessage `json:"as_of"`
	TimeZone *string         `json:"time_zone"`
	Model    *string         `json:"model"`
	Effort   *string         `json:"effort"`
}

func (in rerunRunInput) parse() (pgtype.UUID, revisions.RerunParams, Result, bool) {
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return pgtype.UUID{}, revisions.RerunParams{}, invalid("id must be a UUID"), false
	}
	p := revisions.RerunParams{From: in.From, To: in.To, TimeZone: in.TimeZone, ClearAsOf: bytes.Equal(bytes.TrimSpace(in.AsOf), []byte("null")), Model: in.Model, Effort: in.Effort}
	if len(in.AsOf) > 0 && !p.ClearAsOf {
		var at string
		if json.Unmarshal(in.AsOf, &at) != nil {
			return pgtype.UUID{}, p, invalid("as_of must be a string or null"), false
		}
		p.AsOf = &at
	}
	if res, ok := checkWindow(p.From, p.To); !ok {
		return pgtype.UUID{}, p, res, false
	}
	for field, value := range map[string]*string{"as_of": p.AsOf, "time_zone": p.TimeZone} {
		if value == nil {
			continue
		}
		if res, ok := checkLength(field, *value, maxScopeTimeBytes); !ok {
			return pgtype.UUID{}, p, res, false
		}
	}
	if p.From == nil && p.AsOf == nil && p.TimeZone == nil && !p.ClearAsOf && p.Model == nil && p.Effort == nil {
		return pgtype.UUID{}, p, invalid("send at least one of from and to, as_of, time_zone, model or effort: a re-run changes the window, the replay time, the time zone, the model or the effort"), false
	}
	return id, p, Result{}, true
}

func checkWindow(from, to *string) (Result, bool) {
	if (from == nil) != (to == nil) {
		return invalid("from and to go together"), false
	}
	for field, value := range map[string]*string{"from": from, "to": to} {
		if value == nil {
			continue
		}
		if res, ok := checkLength(field, *value, maxScopeTimeBytes); !ok {
			return res, false
		}
	}
	return Result{}, true
}

func (r *Registry) rerunRun(ctx context.Context, input json.RawMessage) (Result, error) {
	if !r.runControls() {
		return Result{}, errRunControlsNotConfigured
	}
	var in rerunRunInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, params, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	if res, refused, err := r.refuseAnInvestigation(ctx, id, principal, "re-run"); refused || err != nil {
		return res, err
	}
	row, err := r.deps.RunControls.Rerun(ctx, id, principal, params)
	if err != nil {
		return runFailure(ctx, err)
	}
	return r.startedRun(ctx, row.ID, principal, "Re-ran run "+id.String())
}

func (r *Registry) refuseAnInvestigation(ctx context.Context, id pgtype.UUID, by auth.Principal, verb string) (Result, bool, error) {
	current, err := r.deps.Runs.Run(ctx, id, by, 0)
	if err != nil {
		res, err := runFailure(ctx, err)
		return res, true, err
	}
	var shape struct {
		Investigation bool `json:"investigation"`
	}
	if json.Unmarshal(current, &shape) == nil && shape.Investigation {
		return toolError(conversations.RefusalUserStarts, "an investigation is a user's decision; ask the user to "+verb+" it in the web app or the CLI"), true, nil
	}
	return Result{}, false, nil
}

func (r *Registry) refuseAStoppedInvestigation(ctx context.Context, id pgtype.UUID, by auth.Principal) (Result, bool, error) {
	current, err := r.deps.Runs.Run(ctx, id, by, 0)
	if err != nil {
		res, err := runFailure(ctx, err)
		return res, true, err
	}
	var shape struct {
		Investigation bool   `json:"investigation"`
		State         string `json:"state"`
	}
	if json.Unmarshal(current, &shape) == nil && shape.Investigation && shape.State == string(revisions.StateFailed) {
		return toolError(conversations.RefusalUserStarts, "concluding an investigation that stopped starts a new run, and an investigation is a user's decision; ask the user to conclude it in the web app or the CLI"), true, nil
	}
	return Result{}, false, nil
}

func (r *Registry) startedRun(ctx context.Context, id pgtype.UUID, by auth.Principal, step string) (Result, error) {
	raw, err := r.deps.Runs.Run(ctx, id, by, runStepLimit)
	if err != nil {
		return runFailure(ctx, err)
	}
	return success(step, raw), nil
}

type setChatScopeInput struct {
	ID             string    `json:"id"`
	From           *string   `json:"from"`
	To             *string   `json:"to"`
	TimeZone       *string   `json:"time_zone"`
	AsOf           *string   `json:"as_of"`
	DatasourceUIDs *[]string `json:"datasource_uids"`
	Services       *[]string `json:"services"`
}

func (in setChatScopeInput) parse() (pgtype.UUID, revisions.ScopeInput, Result, bool) {
	scope := revisions.ScopeInput{From: in.From, To: in.To, TimeZone: in.TimeZone, AsOf: in.AsOf, DatasourceUIDs: in.DatasourceUIDs, Services: in.Services}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return pgtype.UUID{}, scope, invalid("id must be a UUID"), false
	}
	if res, ok := checkWindow(in.From, in.To); !ok {
		return pgtype.UUID{}, scope, res, false
	}
	for field, value := range map[string]*string{"as_of": in.AsOf, "time_zone": in.TimeZone} {
		if value == nil {
			continue
		}
		if res, ok := checkLength(field, *value, maxScopeTimeBytes); !ok {
			return pgtype.UUID{}, scope, res, false
		}
	}
	if res, ok := checkScopeNames("datasource_uids", in.DatasourceUIDs, revisions.MaxScopeDatasources); !ok {
		return pgtype.UUID{}, scope, res, false
	}
	if res, ok := checkScopeNames("services", in.Services, revisions.MaxScopeServices); !ok {
		return pgtype.UUID{}, scope, res, false
	}
	return id, scope, Result{}, true
}

func checkScopeNames(field string, names *[]string, most int) (Result, bool) {
	if names == nil {
		return Result{}, true
	}
	if len(*names) > most {
		return invalid("%s takes at most %d names", field, most), false
	}
	for _, name := range *names {
		if name == "" {
			return invalid("%s must not hold an empty name", field), false
		}
		if res, ok := checkLength(field, name, maxScopeNameBytes); !ok {
			return res, false
		}
	}
	return Result{}, true
}

func (r *Registry) setChatScope(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	var in setChatScopeInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, scope, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	raw, err := r.deps.Runs.SetChatScope(ctx, principal, id, scope)
	if err != nil {
		return runFailure(ctx, err)
	}
	return success("Set the scope of chat "+in.ID, raw), nil
}
