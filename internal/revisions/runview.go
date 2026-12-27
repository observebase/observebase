package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/runresults"
)

type RunDesk struct {
	service *Service
	opts    ObservebaseOptions
}

func NewRunDesk(service *Service, opts ObservebaseOptions) *RunDesk {
	return &RunDesk{service: service, opts: opts}
}

func (r *RunDesk) Run(ctx context.Context, id pgtype.UUID, caller auth.Principal, maxSteps int) (json.RawMessage, error) {
	row, readOnly, err := r.service.ReadObservebase(ctx, id, caller)
	if err != nil {
		return nil, err
	}
	out, err := r.render(ctx, row, caller, readOnly)
	if err != nil {
		return nil, err
	}
	if maxSteps > 0 && len(out.Steps) > maxSteps {
		out.Steps = out.Steps[len(out.Steps)-maxSteps:]
		out.StepsTruncated = true
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode agent request: %w", err)
	}
	return raw, nil
}

func (r *RunDesk) List(ctx context.Context, caller auth.Principal, filter ListFilter, limit int, cursor string) (json.RawMessage, error) {
	body, err := r.listBody(ctx, caller, filter, limit, cursor)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode agent request list: %w", err)
	}
	return raw, nil
}

func (r *RunDesk) Update(ctx context.Context, id pgtype.UUID, caller auth.Principal, title *string, clearTitle bool, pinned *bool) (json.RawMessage, error) {
	out, err := r.update(ctx, id, caller, title, clearTitle, pinned)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode agent request: %w", err)
	}
	return raw, nil
}

func (r *RunDesk) update(ctx context.Context, id pgtype.UUID, caller auth.Principal, title *string, clearTitle bool, pinned *bool) (agentRequestJSON, error) {
	row, err := r.service.UpdateListFields(ctx, id, caller, title, clearTitle, pinned)
	if err != nil {
		return agentRequestJSON{}, err
	}
	var shared SharedTitle
	if (title != nil || clearTitle) && r.opts.ShareTitle != nil {
		if shared, err = r.opts.ShareTitle(ctx, caller, row.ID, requestTitle(row.Title, row.Input.Prompt)); err != nil {
			return agentRequestJSON{}, fmt.Errorf("share the chat title with its observation: %w", err)
		}
	}
	out, err := r.render(ctx, row, caller, false)
	out.ObservationRename = shared
	return out, err
}

func (r *RunDesk) Archive(ctx context.Context, id pgtype.UUID, caller auth.Principal) error {
	return r.service.Archive(ctx, id, caller)
}

func (r *RunDesk) Unarchive(ctx context.Context, id pgtype.UUID, caller auth.Principal) error {
	return r.service.Unarchive(ctx, id, caller)
}

func (r *RunDesk) listBody(ctx context.Context, caller auth.Principal, filter ListFilter, limit int, cursor string) (requestListJSON, error) {
	rows, next, err := r.service.ListRequests(ctx, caller, filter, limit, cursor)
	if err != nil {
		return requestListJSON{}, err
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	states, err := r.service.buildStates(ctx, ids)
	if err != nil {
		return requestListJSON{}, fmt.Errorf("list agent request build state: %w", err)
	}
	starts := r.service.newStartChecks(caller)
	body := requestListJSON{Requests: make([]requestSummaryJSON, len(rows))}
	for i, row := range rows {
		requester := auth.Principal{Kind: auth.PrincipalKind(row.RequestedByKind), ID: row.RequestedByID.String()}
		var allowed []Action
		if who := listedStanding(row, requester, caller); who.requester || who.superuser || row.DashboardTitle.Valid {
			mayStart, err := starts.may(ctx, State(row.State), listedSource(row), listedShape(row).target())
			if err != nil {
				return requestListJSON{}, fmt.Errorf("check who may start a listed agent request again: %w", err)
			}
			mayEdit, err := starts.mayEdit(ctx, State(row.State), row.DashboardID)
			if err != nil {
				return requestListJSON{}, fmt.Errorf("check who may keep a listed agent request's build: %w", err)
			}
			facts := newFacts(State(row.State), listedSource(row), row.DashboardID, row.BuildSavedAt.Valid, states[row.ID], who, mayStart, mayEdit, asOfBars(row.Input.AsOf, caller))
			facts.concluding = row.ConcludeRequestedAt.Valid
			facts.failure = FailureCode(row.FailureCode.String)
			facts.inChat = row.ChatID.Valid
			facts.outsideWait = waitsOutside(row.State, row.AssignedKind)
			allowed = allowedActions(facts)
		}
		state := states[row.ID]
		state.build = state.progressFor(requester, caller)
		body.Requests[i] = r.summary(ctx, row, caller, state, allowed)
	}
	if next != "" {
		body.NextCursor = &next
	}
	if cursor == "" {
		count, err := r.service.CountRequests(ctx, caller, filter)
		if err != nil {
			return requestListJSON{}, fmt.Errorf("count agent requests: %w", err)
		}
		body.Summary = &requestCountJSON{Total: count.Total, Users: count.Users}
	}
	return body, nil
}

func (r *RunDesk) Start(ctx context.Context, caller auth.Principal, req StartRequest) (json.RawMessage, error) {
	started, err := r.service.Start(ctx, caller, req)
	if err != nil {
		return nil, err
	}
	out, err := r.renderStarted(ctx, started, caller)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode agent request: %w", err)
	}
	return raw, nil
}

func (r *RunDesk) renderStarted(ctx context.Context, started Started, caller auth.Principal) (agentRequestJSON, error) {
	out, err := r.render(ctx, started.Run, caller, false)
	out.Replayed = started.Replayed
	out.ContextDropped = started.ContextDropped
	return out, err
}

func (r *RunDesk) Cancel(ctx context.Context, id pgtype.UUID, caller auth.Principal) (json.RawMessage, error) {
	row, err := r.service.Cancel(ctx, id, caller)
	return r.answer(ctx, row, caller, err)
}

func (r *RunDesk) Retry(ctx context.Context, id pgtype.UUID, caller auth.Principal) (json.RawMessage, error) {
	row, err := r.service.Retry(ctx, id, caller)
	return r.answer(ctx, row, caller, err)
}

func (r *RunDesk) Build(ctx context.Context, id pgtype.UUID, caller auth.Principal) (json.RawMessage, error) {
	row, _, err := r.service.ReadObservebase(ctx, id, caller)
	if err != nil {
		return nil, err
	}
	view, err := r.service.builds.ViewBuild(ctx, caller, row.ID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(newBuildJSON(view))
	if err != nil {
		return nil, fmt.Errorf("encode build: %w", err)
	}
	return raw, nil
}

func (r *RunDesk) answer(ctx context.Context, row Run, caller auth.Principal, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	out, err := r.render(ctx, row, caller, false)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode agent request: %w", err)
	}
	return raw, nil
}

func (r *RunDesk) render(ctx context.Context, row Run, caller auth.Principal, readOnly bool) (agentRequestJSON, error) {
	return r.renderWith(ctx, row, caller, readOnly, false)
}

func (r *RunDesk) renderRead(ctx context.Context, row Run, caller auth.Principal, readOnly bool) (agentRequestJSON, error) {
	return r.renderWith(ctx, row, caller, readOnly, true)
}

func (r *RunDesk) renderWith(ctx context.Context, row Run, caller auth.Principal, readOnly, stepCalls bool) (agentRequestJSON, error) {
	out, err := r.renderStored(ctx, row, caller, readOnly, stepCalls)
	if err != nil {
		return agentRequestJSON{}, err
	}
	out.Settled, err = r.service.settled(ctx, row)
	if pending, ok := PendingResultOf(MarkerOf(row)); ok {
		pending.applyTo(pendingView{intent: &out.Intent, resultKind: &out.ResultKind, resultVersion: &out.ResultVersion, dashboardID: &out.DashboardID}, row.ObservationID)
		out.Settled = &pending.Settled
	}
	return out, err
}

func (s *Service) actionsShownTo(ctx context.Context, row Run, build buildState, caller auth.Principal, view runView, readOnly bool) ([]Action, error) {
	if readOnly && (view != viewFull || !caller.Superuser()) {
		return nil, nil
	}
	facts, err := s.factsFor(ctx, row, build, caller)
	if err != nil {
		return nil, err
	}
	return allowedActions(facts), nil
}

func (r *RunDesk) renderStored(ctx context.Context, row Run, caller auth.Principal, readOnly, stepCalls bool) (agentRequestJSON, error) {
	view := r.service.viewOf(ctx, row, caller)
	if view == viewNone {
		return agentRequestJSON{}, ErrRequestNotFound
	}
	readOnly = readOnly || view == viewRedacted
	states, err := r.service.buildStates(ctx, []pgtype.UUID{row.ID})
	if err != nil {
		return agentRequestJSON{}, err
	}
	position, err := r.service.queuePosition(ctx, row)
	if err != nil {
		return agentRequestJSON{}, err
	}
	allowed, err := r.service.actionsShownTo(ctx, row, states[row.ID], caller, view, readOnly)
	if err != nil {
		return agentRequestJSON{}, err
	}
	out := r.view(ctx, row, caller, states[row.ID], allowed, position, stepCalls)
	out.Usage = r.service.orLiveUsage(ctx, row, caller, out.Usage)
	if view == viewRedacted {
		out.redact()
	}
	out.ReadOnly = readOnly
	if err := r.showObservations(ctx, caller, row, &out); err != nil {
		return agentRequestJSON{}, err
	}
	if out.AssignedTo, err = r.service.assignee(ctx, row); err != nil {
		return agentRequestJSON{}, err
	}
	if err := r.service.showPlace(ctx, row, caller, &out); err != nil {
		return agentRequestJSON{}, err
	}
	if findingShown(view, row) && r.opts.Finding != nil {
		if err := r.attachFinding(ctx, caller, row, &out); err != nil {
			return agentRequestJSON{}, err
		}
	}
	if out.Results, err = r.service.resultCards(ctx, row, view); err != nil {
		return agentRequestJSON{}, err
	}
	if view != viewRedacted {
		out.Question, err = r.service.latestQuestion(ctx, row, caller)
	}
	return out, err
}

func (s *Service) showPlace(ctx context.Context, row Run, caller auth.Principal, out *agentRequestJSON) error {
	var err error
	if out.SharedChat, err = s.sharedChatShownTo(ctx, row, caller); err != nil {
		return err
	}
	if out.DeletedAgent, err = s.deletedAgent(ctx, row); err != nil {
		return err
	}
	if out.DeletedAgent != nil {
		out.AllowedActions = withoutActionsThatNeedTheAgent(out.AllowedActions)
	}
	return nil
}

func (r *RunDesk) showObservations(ctx context.Context, caller auth.Principal, row Run, out *agentRequestJSON) error {
	var err error
	if out.ObservationID, err = r.shownObservation(ctx, caller, out.ObservationID, row.ObservationID); err != nil {
		return err
	}
	out.SubjectID, err = r.shownObservation(ctx, caller, out.SubjectID, row.Input.SubjectObservationID)
	return err
}

func (s *Service) resultCards(ctx context.Context, row Run, view runView) ([]json.RawMessage, error) {
	if view == viewRedacted || State(row.State) != StateSucceeded {
		return nil, nil
	}
	bodies, err := s.db.Queries().ListRunResults(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("list the result cards of a run: %w", err)
	}
	if row.RunKind != KindSearch {
		bodies = bodies[:min(len(bodies), runresults.MaxCitedPerRun)]
	}
	cards := make([]json.RawMessage, len(bodies))
	for i, body := range bodies {
		cards[i] = body
	}
	return cards, nil
}

func holdsSession(state State) bool {
	return state == StateRunning || state == StateCanceling
}

func (s *Service) settled(ctx context.Context, row Run) (*string, error) {
	if !holdsSession(State(row.State)) {
		return nil, nil
	}
	kind, err := s.db.Queries().GetRunSessionSettled(ctx, dbsqlc.GetRunSessionSettledParams{ID: row.ID, Attempt: row.Attempts, ClaimEpoch: row.ClaimEpoch})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("read what a running agent request already settled: %w", err)
	}
	return httpapi.OptionalString(kind), nil
}

func (s *Service) assignee(ctx context.Context, row Run) (*assigneeJSON, error) {
	kind := AssigneeKind(row.AssignedKind)
	if kind == AssignBuiltin {
		return nil, nil
	}
	name, err := s.db.Queries().GetAssigneeName(ctx, dbsqlc.GetAssigneeNameParams{Kind: row.AssignedKind, ID: row.AssignedID})
	if err != nil {
		return nil, fmt.Errorf("get assignee name: %w", err)
	}
	return &assigneeJSON{Kind: kind, ID: row.AssignedID.String(), Name: httpapi.OptionalString(name)}, nil
}

func mayHaveFinding(row Run) bool {
	return SourceOf(row) != SourceSuggest && !row.ResultVersion.Valid
}

func findingShown(view runView, row Run) bool {
	return view != viewNone && mayHaveFinding(row)
}

func (r *RunDesk) attachFinding(ctx context.Context, caller auth.Principal, row Run, out *agentRequestJSON) error {
	raw, found, err := r.opts.Finding(ctx, caller, row.ID)
	if err != nil || !found {
		return err
	}
	out.Finding = raw
	if out.State != StateSucceeded || !row.ObservationID.Valid || r.opts.ObservationURL == nil {
		return nil
	}
	url := r.opts.ObservationURL(ctx, row.ObservationID.String())
	out.URL = &url
	return nil
}

func (r *RunDesk) shownObservation(ctx context.Context, caller auth.Principal, shown *string, id pgtype.UUID) (*string, error) {
	if shown == nil || r.opts.ObservationVisible == nil {
		return shown, nil
	}
	visible, err := r.opts.ObservationVisible(ctx, caller, id)
	switch {
	case err != nil:
		return nil, fmt.Errorf("check the observation a run names: %w", err)
	case !visible:
		return nil, nil
	}
	return shown, nil
}

func (r *RunDesk) view(ctx context.Context, row Run, caller auth.Principal, state buildState, allowed []Action, position *int, stepCalls bool) agentRequestJSON {
	out := agentRequestJSON{
		ID:            row.ID.String(),
		Kind:          Kind(SourceOf(row)),
		Intent:        Intent(row.Intent),
		Investigation: row.Investigation,
		Trigger:       row.Trigger,
		Title:         titleShownTo(row, caller),
		Prompt:        row.Input.Prompt,
		Status:        State(row.State).Status(),
		State:         State(row.State),
		ResultKind:    ReportedResultKind(row.ResultKind, row.ObservationID),
		Attempt:       int(row.Attempts),
		Attempts:      int(row.Attempts),
		Error:         httpapi.OptionalString(row.Error.String),
		FailureCode:   httpapi.OptionalString(row.FailureCode.String),
		Model:         httpapi.OptionalString(row.Model.String),
		Steps:         []Step{},
		RequestedBy: authorJSON{
			Kind: row.RequestedByKind, ID: row.RequestedByID.String(), Name: row.RequestedByName, Email: row.RequestedByEmail.String,
		},
		Origin:       httpapi.OptionalString(row.Input.Origin.String),
		OriginClient: httpapi.OptionalString(row.Input.OriginClient.String),
		CreatedAt:    httpapi.FormatTime(row.CreatedAt.Time),
		StartedAt:    httpapi.FormatOptionalTime(optionalTime(row.StartedAt)),
		FinishedAt:   httpapi.FormatOptionalTime(optionalTime(row.FinishedAt)),
		Build:        state.progressFor(requesterOf(row), caller),
		BuildSavedAt: httpapi.FormatOptionalTime(optionalTime(row.BuildSavedAt)),
		BuildState:   state.derived(),
		Reply:        replyJSON{State: replyStateOf(row, time.Now())},

		QueuePosition:       position,
		WaitsUntil:          httpapi.FormatOptionalTime(optionalTime(row.WaitsUntil)),
		CheckFailures:       int(row.CheckFailures),
		CheckFailuresMax:    maxCheckFailures,
		CancelRequestedAt:   httpapi.FormatOptionalTime(optionalTime(row.CancelRequestedAt)),
		ConcludeRequestedAt: httpapi.FormatOptionalTime(optionalTime(row.ConcludeRequestedAt)),
		CanCancel:           slices.Contains(allowed, ActionCancel),
		AllowedActions:      actionStrings(allowed),
		ContinuesID:         optionalUUID(row.ContinuesID),
		ContinueNote:        httpapi.OptionalString(row.Input.ContinueNote.String),
		ExtraCalls:          int(row.Input.ExtraCalls),
		ContinuedBy:         state.continuedBy,
		RetriedBy:           state.retriedBy,
		ProposalID:          state.proposalID,
		Draft:               state.draft,

		PinnedAt:   httpapi.FormatOptionalTime(optionalTime(row.PinnedAt)),
		ArchivedAt: httpapi.FormatOptionalTime(optionalTime(row.ArchivedAt)),
		From:       httpapi.FormatOptionalTime(optionalTime(row.Input.ContextFrom)),
		To:         httpapi.FormatOptionalTime(optionalTime(row.Input.ContextTo)),
		AsOf:       httpapi.FormatOptionalTime(optionalTime(row.Input.AsOf)),
		Scope:      newScopeJSON(RunScopeOf(row)),
		Context:    newContextJSON(decodeContext(row.Input.Context)),
		RerunOf:    optionalUUID(row.RerunOf),

		ObservationID: optionalUUID(row.ObservationID),
		SubjectID:     optionalUUID(row.Input.SubjectObservationID),
	}
	out.ChatID, out.MessageID, out.ThreadID = placeShownTo(row, caller)
	out.Anchor, out.BlockID = pointShownTo(row.RequestedByKind, row.RequestedByID, row.Input.Anchor, row.Input.BlockID, caller)
	if row.CanceledByKind.Valid {
		out.CanceledBy = &authorJSON{Kind: row.CanceledByKind.String, ID: row.CanceledByID.String(), Name: row.CanceledByName.String}
	}
	if row.DashboardID.Valid {
		id := row.DashboardID.String()
		out.DashboardID = &id
		if out.State == StateSucceeded && out.Kind == KindBuild && r.opts.DashboardURL != nil {
			url := r.opts.DashboardURL(ctx, id, "")
			out.URL = &url
		}
	}
	if row.Input.BaseVersion.Valid {
		n := int(row.Input.BaseVersion.Int32)
		out.BaseVersion = &n
	}
	if row.Input.PanelID.Valid {
		out.PanelID = &row.Input.PanelID.String
	}
	if row.CommentID.Valid {
		id := row.CommentID.String()
		out.CommentID = &id
	}
	if row.ResultVersion.Valid {
		n := int(row.ResultVersion.Int32)
		out.ResultVersion = &n
	}
	read := row.Steps
	if stepCalls && State(row.State).Terminal() && readsTheChat(row, caller) {
		read = row.StepsWithCalls
	}
	steps, err := read(ctx, r.service.db.Queries())
	if err != nil {
		r.service.logger.ErrorContext(ctx, "decode agent request steps", logattrs.Failure("agent_request_steps_decode_failed", err, slog.String("agent_request_id", out.ID))...)
		steps = []Step{}
	}
	out.Steps = steps
	if !readsTheChat(row, caller) {
		hideStepHypotheses(out.Steps)
	}
	out.Usage = usageShownTo(r.service.decodeUsage(ctx, out.ID, row.RunUsage), row, caller)
	out.Effort = httpapi.OptionalString(r.service.effortOf(ctx, row, out.Usage))
	out.LiveText = r.liveText(ctx, row)
	out.DailySpendLimitUSD = r.service.spendLimitShownTo(ctx, row, caller)
	return out
}

func pointShownTo(requesterKind string, requesterID pgtype.UUID, raw []byte, block pgtype.UUID, caller auth.Principal) (*anchor.Anchor, *string) {
	if !sameActor(auth.Principal{Kind: auth.PrincipalKind(requesterKind), ID: requesterID.String()}, caller) {
		return nil, nil
	}
	return anchorOf(raw), optionalUUID(block)
}

func (out *agentRequestJSON) redact() {
	out.Redacted = true
	out.Title, out.Prompt, out.LiveText, out.ContinueNote, out.SubjectID, out.Error, out.Scope, out.Context = "", "", nil, nil, nil, nil, nil, []contextJSON{}
	for i := range out.Steps {
		out.Steps[i].Message, out.Steps[i].Code, out.Steps[i].Query, out.Steps[i].Budget, out.Steps[i].Source = "", "", nil, nil, ""
		out.Steps[i].StepCall = StepCall{}
	}
}

type runView int

const (
	viewNone runView = iota
	viewRedacted
	viewFull
)

type runAudience struct {
	requester     auth.Principal
	chat          bool
	privateAsk    bool
	thread        pgtype.UUID
	investigation bool
	proposed      bool
}

func audienceOf(row Run) runAudience {
	return runAudience{
		requester:     requesterOf(row),
		chat:          row.ChatID.Valid,
		privateAsk:    PrivateAsk(row),
		thread:        row.ThreadMessageID,
		investigation: row.Investigation,
		proposed:      row.proposed,
	}
}

func (s *Service) viewOf(ctx context.Context, row Run, caller auth.Principal) runView {
	return s.viewFor(ctx, audienceOf(row), caller)
}

func (s *Service) viewFor(ctx context.Context, a runAudience, caller auth.Principal) runView {
	return a.viewFor(caller, func() bool {
		return s.readableThreads(ctx, caller, a.thread)[a.thread]
	})
}

func (a runAudience) readsTheChat(caller auth.Principal) bool {
	return sameActor(a.requester, caller) || caller.Superuser()
}

func (a runAudience) viewFor(caller auth.Principal, readsThread func() bool) runView {
	switch {
	case a.proposed && !a.readsTheChat(caller):
		return viewRedacted
	case a.readsTheChat(caller), !a.chat, a.investigation:
		return viewFull
	case a.thread.Valid && readsThread():
		return viewFull
	case a.privateAsk:
		return viewNone
	}
	return viewRedacted
}

func readsTheChat(row Run, caller auth.Principal) bool {
	return audienceOf(row).readsTheChat(caller)
}

func placeShownTo(row Run, caller auth.Principal) (chat, message, thread *string) {
	if !row.ChatID.Valid || !readsTheChat(row, caller) {
		return nil, nil, nil
	}
	id := row.ChatID.String()
	return &id, optionalUUID(row.MessageID), optionalUUID(row.ThreadID)
}

func (s *Service) orLiveUsage(ctx context.Context, row Run, caller auth.Principal, stored *Usage) *Usage {
	if stored != nil {
		return stored
	}
	return usageShownTo(s.liveUsage(ctx, row), row, caller)
}

func (s *Service) liveUsage(ctx context.Context, row Run) *Usage {
	if len(row.RunUsage) > 0 || !holdsSession(State(row.State)) {
		return nil
	}
	live, err := s.db.Queries().GetRunSessionLive(ctx, dbsqlc.GetRunSessionLiveParams{ID: row.ID, Attempt: row.Attempts, ClaimEpoch: row.ClaimEpoch})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.logger.WarnContext(ctx, "read a running agent request's usage", logattrs.Failure("agent_request_live_usage_failed", err, slog.String("agent_request_id", row.ID.String()))...)
		}
		return nil
	}
	if string(live) == "null" {
		return nil
	}
	return s.decodeUsage(ctx, row.ID.String(), live)
}

func hideStepHypotheses(steps []Step) {
	for i, step := range steps {
		if step.Budget != nil && len(step.Budget.Hypotheses) > 0 {
			hidden := *step.Budget
			hidden.Hypotheses = nil
			steps[i].Budget = &hidden
		}
	}
}

func usageShownTo(usage *Usage, row Run, caller auth.Principal) *Usage {
	if usage == nil || (len(usage.Hypotheses) == 0 && usage.Focus == "") || readsTheChat(row, caller) {
		return usage
	}
	shown := *usage
	shown.Hypotheses, shown.Focus = nil, ""
	return &shown
}

func titleShownTo(row Run, caller auth.Principal) string {
	if row.ChatID == row.ID && !readsTheChat(row, caller) {
		return requestTitle(pgtype.Text{}, row.Input.Prompt)
	}
	return requestTitle(row.Title, row.Input.Prompt)
}

func (r *RunDesk) liveText(ctx context.Context, row Run) *string {
	if !holdsSession(State(row.State)) || r.opts.LiveText == nil {
		return nil
	}
	text, ok, err := r.opts.LiveText(ctx, row.ID)
	if err != nil {
		r.service.logger.WarnContext(ctx, "read a running agent request's live text", logattrs.Failure("agent_request_live_text_failed", err, slog.String("agent_request_id", row.ID.String()))...)
	}
	if !ok {
		return nil
	}
	return &text
}

func (r *RunDesk) summary(ctx context.Context, row ListedRun, caller auth.Principal, state buildState, allowed []Action) requestSummaryJSON {
	out := requestSummaryJSON{
		ID:            row.ID.String(),
		Kind:          Kind(listedSource(row)),
		Intent:        Intent(row.Intent),
		Investigation: row.Investigation,
		Trigger:       row.Trigger,
		Title:         requestTitle(row.Title, row.Prompt),
		PinnedAt:      httpapi.FormatOptionalTime(optionalTime(row.PinnedAt)),
		Prompt:        row.Prompt,
		Status:        State(row.State).Status(),
		State:         State(row.State),
		ResultKind:    ReportedResultKind(row.ResultKind, row.ObservationID),
		PanelID:       optionalText(row.Input.PanelID),
		BaseVersion:   optionalInt(row.Input.BaseVersion),
		CommentID:     optionalUUID(row.CommentID),
		Error:         httpapi.OptionalString(row.Error.String),
		Origin:        httpapi.OptionalString(row.Input.Origin.String),
		OriginClient:  httpapi.OptionalString(row.Input.OriginClient.String),
		CreatedAt:     httpapi.FormatTime(row.CreatedAt.Time),
		StartedAt:     httpapi.FormatOptionalTime(optionalTime(row.StartedAt)),
		FinishedAt:    httpapi.FormatOptionalTime(optionalTime(row.FinishedAt)),
		WaitsUntil:    httpapi.FormatOptionalTime(optionalTime(row.WaitsUntil)),
		RequestedBy:   authorJSON{Kind: row.RequestedByKind, ID: row.RequestedByID.String(), Name: row.RequestedByName},

		FailureCode:  httpapi.OptionalString(row.FailureCode.String),
		Build:        state.build,
		BuildSavedAt: httpapi.FormatOptionalTime(optionalTime(row.BuildSavedAt)),
		BuildState:   state.derived(),
		ContinuesID:  optionalUUID(row.ContinuesID),
		ContinuedBy:  state.continuedBy,
		RetriedBy:    state.retriedBy,
		ProposalID:   state.proposalID,
		Draft:        state.draft,
		ContinueNote: httpapi.OptionalString(row.Input.ContinueNote.String),

		ProposalState:         state.proposal.state,
		ProposalMergedVersion: state.proposal.mergedVersion,
		ProposalWithdrawn:     state.proposal.withdrawn,

		ObservationID:    visibleObservationID(row),
		ObservationTitle: optionalText(row.ObservationTitle),
		ChatID:           optionalUUID(row.ChatID),
		AllowedActions:   actionStrings(allowed),
	}
	out.Anchor, out.BlockID = pointShownTo(row.RequestedByKind, row.RequestedByID, row.Input.Anchor, row.Input.BlockID, caller)
	if row.DashboardID.Valid {
		id := row.DashboardID.String()
		out.DashboardID = &id
		out.DashboardTitle = optionalText(row.DashboardTitle)
		if out.State == StateSucceeded && out.Kind == KindBuild && r.opts.DashboardURL != nil {
			url := r.opts.DashboardURL(ctx, id, row.DashboardTitle.String)
			out.URL = &url
		}
	}
	if out.State == StateSucceeded && row.FindingID.Valid && row.ObservationID.Valid && r.opts.ObservationURL != nil {
		url := r.opts.ObservationURL(ctx, row.ObservationID.String())
		out.URL = &url
	}
	if row.ResultVersion.Valid {
		n := int(row.ResultVersion.Int32)
		out.ResultVersion = &n
	}
	if pending, ok := PendingResultOf(CommitMarker{State: State(row.State), Kind: row.CommittedKind, Version: row.CommittedVersion, DashboardID: row.CommittedDashboardID}); ok {
		pending.applyTo(pendingView{intent: &out.Intent, resultKind: &out.ResultKind, resultVersion: &out.ResultVersion, dashboardID: &out.DashboardID}, row.ObservationID)
	}
	return out
}

func visibleObservationID(row ListedRun) *string {
	if !row.ObservationTitle.Valid {
		return nil
	}
	return optionalUUID(row.ObservationID)
}
