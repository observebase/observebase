package revisions

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/llm/catalogue"
)

const (
	continuesKeyIndex = "runs_continues_key"
	successorKeyIndex = "runs_successor_key"
)

var (
	ErrNotRequester = errors.New("only the user or key that asked, or a Superuser, can do this")
	ErrPrivateRun   = errors.New("this run is private to the one who asked: re-run it to get your own copy")
)

type buildState struct {
	state       BuildState
	build       *buildProgressJSON
	continuedBy *string
	retriedBy   *string
	proposalID  *string
	proposal    proposalOutcome
	madeCalls   bool
	draft       *draftJSON
}

type proposalOutcome struct {
	state         *string
	mergedVersion *int
	withdrawn     bool
}

func newBuildState(row dbsqlc.ListAgentRequestBuildStateRow) buildState {
	state := buildState{state: buildStateOf(buildFactsOf(row)), madeCalls: row.MadeCalls, draft: newDraftJSON(row)}
	if row.Held {
		state.build = &buildProgressJSON{
			Saves:         int(row.Saves),
			Panels:        int(row.Panels),
			PlannedPanels: int(row.PlannedPanels),
			Title:         &row.Title,
			UpdatedAt:     httpapi.FormatTime(row.UpdatedAt.Time),
			State:         state.state,
			ExpiresAt:     buildExpiry(row),
		}
	}
	if row.ContinuedBy.Valid {
		id := row.ContinuedBy.String()
		state.continuedBy = &id
	}
	if row.RetriedBy.Valid {
		id := row.RetriedBy.String()
		state.retriedBy = &id
	}
	if row.ProposalID.Valid {
		id := row.ProposalID.String()
		state.proposalID = &id
		state.proposal = proposalOutcomeOf(row)
	}
	return state
}

func proposalOutcomeOf(row dbsqlc.ListAgentRequestBuildStateRow) proposalOutcome {
	out := proposalOutcome{withdrawn: row.ProposalWithdrawn}
	if row.ProposalState != "" {
		out.state = &row.ProposalState
	}
	if row.ProposalMergedVersion > 0 {
		v := int(row.ProposalMergedVersion)
		out.mergedVersion = &v
	}
	return out
}

func (s buildState) progressFor(requester, caller auth.Principal) *buildProgressJSON {
	if s.build == nil || sameActor(requester, caller) {
		return s.build
	}
	hidden := *s.build
	hidden.Title = nil
	return &hidden
}

func (s *Service) buildStates(ctx context.Context, ids []pgtype.UUID) (map[pgtype.UUID]buildState, error) {
	states := make(map[pgtype.UUID]buildState, len(ids))
	if len(ids) == 0 {
		return states, nil
	}
	rows, err := s.db.Queries().ListAgentRequestBuildState(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list agent request build state: %w", err)
	}
	for _, row := range rows {
		states[row.ID] = newBuildState(row)
	}
	return states, nil
}

type standing struct {
	requester, superuser, shared bool
}

func standingOf(requester, by auth.Principal, shared bool) standing {
	return standing{requester: sameActor(requester, by), superuser: by.Superuser(), shared: shared}
}

func standingOn(row Run, by auth.Principal) standing {
	return standingOf(requesterOf(row), by, staysShared(row.DashboardID, row.ObservationID, SharedPrivately(row)))
}

func staysShared(dashboard, observation pgtype.UUID, private bool) bool {
	return !private && (dashboard.Valid || observation.Valid)
}

func newFacts(state State, source Source, dashboardID pgtype.UUID, buildSaved bool, build buildState, who standing, mayStart, mayEdit, asOfBarred bool) runFacts {
	f := runFacts{
		state:       state,
		source:      source,
		onDashboard: dashboardID.Valid,
		requester:   who.requester,
		superuser:   who.superuser,
		shared:      who.shared,
		mayStart:    mayStart,
		mayEdit:     mayEdit,
		asOfBarred:  asOfBarred,
		buildSaved:  buildSaved,
		stale:       build.state == BuildStale,
		continued:   build.continuedBy != nil,
		retried:     build.retriedBy != nil,
		madeCalls:   build.madeCalls,
		draftHeld:   build.draft != nil && build.draft.State == DraftOpen,
	}
	if build.build != nil {
		f.buildPanels = build.build.Panels
	}
	return f
}

func factsOf(row Run, build buildState, by auth.Principal, mayStart, mayEdit bool) runFacts {
	f := newFacts(State(row.State), SourceOf(row), row.DashboardID, row.BuildSavedAt.Valid, build, standingOn(row, by), mayStart, mayEdit, asOfBars(row.Input.AsOf, by))
	f.archived = row.ArchivedAt.Valid
	f.concluding = row.ConcludeRequestedAt.Valid
	f.failure = FailureCode(row.FailureCode.String)
	f.inChat = row.ChatID.Valid
	f.system = row.RunOrigin == runOriginSystem
	f.outsideWait = waitsOutside(row.State, row.AssignedKind)
	return f
}

type startChecks struct {
	service *Service
	by      auth.Principal
	seen    map[RunTarget]bool
	edits   map[pgtype.UUID]bool
}

func (s *Service) newStartChecks(by auth.Principal) *startChecks {
	return &startChecks{service: s, by: by, seen: map[RunTarget]bool{}, edits: map[pgtype.UUID]bool{}}
}

func (c *startChecks) mayEdit(ctx context.Context, state State, dashboardID pgtype.UUID) (bool, error) {
	if !dashboardID.Valid || !slices.Contains(RunMachine.From(ActionKeepBuild), string(state)) {
		return true, nil
	}
	if may, ok := c.edits[dashboardID]; ok {
		return may, nil
	}
	access, err := c.service.access.Dashboard(ctx, c.by, dashboardID)
	switch {
	case err == nil:
		may := access.Shown().Edit
		c.edits[dashboardID] = may
		return may, nil
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess), errors.Is(err, folders.ErrForbidden):
		c.edits[dashboardID] = false
		return false, nil
	}
	return false, err
}

func (c *startChecks) may(ctx context.Context, state State, source Source, ran RunTarget) (bool, error) {
	if !state.Terminal() || !(runFacts{source: source, onDashboard: ran.DashboardID.Valid}).retryable() {
		return false, nil
	}
	key := retryTarget(source, ran)
	if may, ok := c.seen[key]; ok {
		return may, nil
	}
	err := c.service.checkRun(ctx, key, c.by)
	may := err == nil
	switch {
	case err == nil,
		errors.Is(err, ErrForbidden), errors.Is(err, ErrDashboardNotFound), errors.Is(err, ErrObservationNotFound), errors.Is(err, folders.ErrProvisioned),
		errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess), errors.Is(err, folders.ErrForbidden):
		c.seen[key] = may
		return may, nil
	}
	return false, err
}

func (s *Service) factsFor(ctx context.Context, row Run, build buildState, by auth.Principal) (runFacts, error) {
	checks := s.newStartChecks(by)
	mayStart, err := checks.may(ctx, State(row.State), SourceOf(row), targetOf(row))
	if err != nil {
		return runFacts{}, err
	}
	mayEdit, err := checks.mayEdit(ctx, State(row.State), row.DashboardID)
	if err != nil {
		return runFacts{}, err
	}
	return factsOf(row, build, by, mayStart && s.viewOf(ctx, row, by) == viewFull, mayEdit), nil
}

func (s *Service) continueBlocker(ctx context.Context, row Run, by auth.Principal) error {
	states, err := s.buildStates(ctx, []pgtype.UUID{row.ID})
	if err != nil {
		return err
	}
	if !slices.Contains(allowedActions(factsOf(row, states[row.ID], by, false, true)), ActionContinue) {
		return s.refusal(ctx, row, states[row.ID], by, ActionContinue, "")
	}
	return nil
}

func (s *Service) refusal(ctx context.Context, row Run, build buildState, by auth.Principal, a Action, reason string) error {
	facts, err := s.factsFor(ctx, row, build, by)
	if err != nil {
		return err
	}
	return refusalOf(facts, a, reason)
}

func (s *Service) refusalNow(ctx context.Context, id pgtype.UUID, by auth.Principal, a Action, reason string) error {
	row, err := s.GetByID(ctx, id)
	if err != nil {
		return err
	}
	states, err := s.buildStates(ctx, []pgtype.UUID{id})
	if err != nil {
		return err
	}
	return s.refusal(ctx, row, states[id], by, a, reason)
}

func (s *Service) requesterRow(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, error) {
	row, err := s.GetObservebase(ctx, id, by)
	if err == nil {
		err = s.checkVisible(ctx, row.DashboardID, by)
	}
	if err != nil {
		return Run{}, err
	}
	if !isRequester(row, by) {
		return Run{}, ErrNotRequester
	}
	return row, nil
}

func (s *Service) controlledRow(ctx context.Context, id pgtype.UUID, by auth.Principal, a Action) (Run, error) {
	if !by.Superuser() {
		return s.requesterRow(ctx, id, by)
	}
	row, err := s.GetByID(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if isRequester(row, by) {
		return s.requesterRow(ctx, id, by)
	}
	if SourceOf(row) == SourceSuggest {
		return Run{}, ErrRequestNotFound
	}
	if who := standingOn(row, by); !who.shared && (runFacts{state: State(row.State)}).keepsPlace(a) {
		return Run{}, ErrPrivateRun
	}
	return row, nil
}

func canceledOrFinished(row Run) (Run, error) {
	if State(row.State) == StateCanceled || State(row.State) == StateCanceling {
		return row, nil
	}
	return Run{}, ErrRequestFinished
}

func (s *Service) Cancel(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, error) {
	row, err := s.controlledRow(ctx, id, by, ActionCancel)
	if err != nil {
		return Run{}, err
	}
	if !slices.Contains(allowedActions(factsOf(row, buildState{}, by, false, true)), ActionCancel) {
		return s.canceledOrRefused(ctx, row, by)
	}
	requesterID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Run{}, fmt.Errorf("requester id: %w", err)
	}
	var out Run
	var endedWithNoWorker bool
	err = s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		var err error
		if out, endedWithNoWorker, err = s.cancelIn(ctx, q, savepoint, row.ID, by, requesterID); err != nil {
			return err
		}
		return s.cancelStartedThreads(ctx, q, savepoint, row.ID, by, requesterID)
	})
	if errors.Is(err, ErrRequestFinished) {
		return Run{}, s.refusalNow(ctx, row.ID, by, ActionCancel, "")
	}
	if err != nil {
		return Run{}, err
	}
	if endedWithNoWorker && s.heldTasks != nil {
		s.heldTasks.CancelHeldTask(ctx, out)
	}
	return out, nil
}

func (s *Service) cancelIn(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, id pgtype.UUID, by auth.Principal, requesterID pgtype.UUID) (stopped Run, endedWithNoWorker bool, err error) {
	locked, err := q.LockRunToCancel(ctx, dbsqlc.LockRunToCancelParams{ID: id, FromStates: RunMachine.From(ActionCancel)})
	if errors.Is(err, pgx.ErrNoRows) {
		current, err := LoadRun(ctx, q, id)
		if err != nil {
			return Run{}, false, fmt.Errorf("get agent request: %w", err)
		}
		stopped, err = canceledOrFinished(current)
		return stopped, false, err
	}
	if err != nil {
		return Run{}, false, fmt.Errorf("cancel agent request: %w", err)
	}
	if err := q.RequestRunCancel(ctx, dbsqlc.RequestRunCancelParams{
		ID: id, ByKind: string(by.Kind), ByID: requesterID, ByName: by.Name, FirstRequest: locked.FirstRequest, Finishes: locked.Finishes,
	}); err != nil {
		return Run{}, false, fmt.Errorf("cancel agent request: %w", err)
	}
	if !locked.Finishes {
		stopped, err = askedToStop(ctx, q, id)
		return stopped, false, err
	}
	ended, err := endRuns(ctx, q, []pgtype.UUID{id}, StateCanceled, CanceledMessage, FailureCanceled, nil)
	if err != nil {
		return Run{}, false, err
	}
	if ended[0].State == locked.PriorState {
		return ended[0], false, nil
	}
	return ended[0], endedHeldByNoWorker(locked.PriorState, ended[0]), s.recordEnded(ctx, q, savepoint, ended[0], ActionCancel)
}

func askedToStop(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (Run, error) {
	run, err := LoadRun(ctx, q, id)
	if err != nil {
		return Run{}, err
	}
	return run, events.NotifyRunChanged(ctx, q, run.ID.String())
}

func (s *Service) Conclude(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, error) {
	row, err := s.controlledRow(ctx, id, by, ActionConclude)
	if err != nil {
		return Run{}, err
	}
	if State(row.State) == StateFailed && SourceOf(row) == SourceInvestigate {
		return s.continueInvestigation(ctx, row, by, ActionConclude, continuation{conclude: true, extraCalls: ConcludeExtraCalls})
	}
	if State(row.State) == StateRunning && row.ConcludeRequestedAt.Valid {
		return row, nil
	}
	if !slices.Contains(allowedActions(factsOf(row, buildState{}, by, false, true)), ActionConclude) {
		return Run{}, s.refusalNow(ctx, row.ID, by, ActionConclude, "")
	}
	var concluding Run
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		asked, err := q.RequestRunConclude(ctx, dbsqlc.RequestRunConcludeParams{ID: row.ID, FromStates: RunMachine.From(ActionConclude)})
		if err != nil {
			return err
		}
		if concluding, err = LoadRun(ctx, q, asked); err != nil {
			return err
		}
		if concluding, err = withdrawToConclude(ctx, q, concluding); err != nil {
			return err
		}
		return recordRunChange(ctx, q, asked, "run.conclude")
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, s.refusalNow(ctx, row.ID, by, ActionConclude, "")
	}
	if err != nil {
		return Run{}, fmt.Errorf("ask agent request to conclude: %w", err)
	}
	return concluding, nil
}

func (s *Service) canceledOrRefused(ctx context.Context, row Run, by auth.Principal) (Run, error) {
	out, err := canceledOrFinished(row)
	if err != nil {
		return Run{}, s.refusalNow(ctx, row.ID, by, ActionCancel, "")
	}
	return out, nil
}

func (s *Service) Continue(ctx context.Context, id pgtype.UUID, by auth.Principal, note string) (Run, error) {
	return s.ContinueWith(ctx, id, by, note, 0)
}

func (s *Service) ContinueWith(ctx context.Context, id pgtype.UUID, by auth.Principal, note string, extraCalls int) (Run, error) {
	row, err := s.controlledRow(ctx, id, by, ActionContinue)
	if err != nil {
		return Run{}, err
	}
	if SourceOf(row) == SourceInvestigate {
		if extraCalls <= 0 {
			extraCalls = MaxExtraCalls
		}
		return s.continueInvestigation(ctx, row, by, ActionContinue, continuation{note: note, extraCalls: min(extraCalls, MaxExtraCalls)})
	}
	if extraCalls > 0 {
		return Run{}, ErrExtraCallsNotInvestigation
	}
	return s.continueBuild(ctx, row, by, note)
}

func (s *Service) continueBuild(ctx context.Context, row Run, by auth.Principal, note string) (Run, error) {
	if err := keepAsOf(row, by); err != nil {
		return Run{}, err
	}
	assignee := assigneeOf(row)
	if assignee.builtin() && !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	if err := s.continueBlocker(ctx, row, by); err != nil {
		return Run{}, err
	}
	if err := s.checkRun(ctx, targetOf(row), by); err != nil {
		return Run{}, err
	}
	ctx = WithTimeZone(ctx, row.Input.TimeZone.String)
	ctx = WithAsOf(ctx, row.Input.AsOf.Time)
	again, err := s.againScope(ctx, by, row)
	if err != nil {
		return Run{}, err
	}
	var next Run
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := checkContinuable(ctx, q, row); err != nil {
			return err
		}
		if err := s.checkAssignee(ctx, q, assignee, by); err != nil {
			return err
		}
		var err error
		next, err = s.enqueueContinuation(again, q, row, by, assignee, note)
		if err != nil {
			return err
		}
		moved, err := q.MoveAgentRequestBuild(ctx, dbsqlc.MoveAgentRequestBuildParams{FromStates: RunMachine.From(ActionContinue), FromID: row.ID, ToID: next.ID})
		if err != nil {
			return fmt.Errorf("move agent request build: %w", err)
		}
		if moved != 1 {
			return ErrNotContinuable
		}
		return notifyRevision(ctx, q, row)
	})
	if err = continueFailure(err); errors.Is(err, ErrNotContinuable) {
		return Run{}, s.refusalNow(ctx, row.ID, by, ActionContinue, ReasonLostRace)
	}
	if err != nil {
		return Run{}, err
	}
	return next, nil
}

func (s *Service) enqueueContinuation(ctx context.Context, q *dbsqlc.Queries, row Run, by auth.Principal, assignee Assignee, note string) (Run, error) {
	threadMessage := threadOf(row)
	thread, err := s.againThreadOf(ctx, q, row, by)
	if err != nil {
		return Run{}, err
	}
	if row.DashboardID.Valid {
		return s.Enqueue(ctx, q, EnqueueParams{
			DashboardID:  row.DashboardID,
			CommentID:    row.CommentID,
			Prompt:       row.Input.Prompt,
			PanelID:      row.Input.PanelID.String,
			BaseVersion:  int(row.Input.BaseVersion.Int32),
			By:           by,
			ContinuesID:  row.ID,
			ContinueNote: note,

			Assignee:        assignee,
			ThreadMessageID: threadMessage,

			AppliesFindingID: row.AppliesFindingID,

			chat:   againChat(row, by),
			thread: thread,
		})
	}
	return s.enqueueObservebase(ctx, q, by, row.Input.Prompt, observebaseTurn{chat: againChat(row, by), thread: thread, continues: row.ID, note: note, from: optionalTime(row.Input.ContextFrom), to: optionalTime(row.Input.ContextTo)})
}

func (s *Service) Resume(ctx context.Context, id pgtype.UUID, by auth.Principal, note string) (Run, error) {
	row, err := s.controlledRow(ctx, id, by, ActionResume)
	if err != nil {
		return Run{}, err
	}
	return s.continueInvestigation(ctx, row, by, ActionResume, continuation{note: note})
}

type continuation struct {
	from       pgtype.UUID
	note       string
	extraCalls int
	conclude   bool
}

func (s *Service) continueInvestigation(ctx context.Context, row Run, by auth.Principal, a Action, cont continuation) (Run, error) {
	if err := keepAsOf(row, by); err != nil {
		return Run{}, err
	}
	assignee := assigneeOf(row)
	if assignee.builtin() && !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	states, err := s.buildStates(ctx, []pgtype.UUID{row.ID})
	if err != nil {
		return Run{}, err
	}
	if !slices.Contains(allowedActions(factsOf(row, states[row.ID], by, false, true)), a) {
		return Run{}, s.refusal(ctx, row, states[row.ID], by, a, "")
	}
	if err := s.checkAssignee(ctx, s.db.Queries(), assignee, by); err != nil {
		return Run{}, err
	}
	cont.from = row.ID
	next, err := s.resubmit(ctx, row, by, assignee, pgtype.UUID{}, cont)
	if err = continueFailure(err); errors.Is(err, ErrNotContinuable) {
		return Run{}, s.refusalNow(ctx, row.ID, by, a, ReasonLostRace)
	}
	return next, err
}

func continueFailure(err error) error {
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &pgErr) && pgErr.Code == uniqueViolationCode && (pgErr.ConstraintName == continuesKeyIndex || pgErr.ConstraintName == successorKeyIndex):
		return ErrNotContinuable
	case db.IsForeignKeyViolation(err):
		return ErrDashboardNotFound
	}
	return err
}

func (s *Service) startableRow(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, error) {
	if by.Superuser() {
		return s.controlledRow(ctx, id, by, ActionRetry)
	}
	row, err := s.GetObservebase(ctx, id, by)
	if err == nil {
		err = s.checkVisible(ctx, row.DashboardID, by)
	}
	return row, err
}

func (s *Service) Retry(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, error) {
	row, err := s.startableRow(ctx, id, by)
	if err != nil {
		return Run{}, err
	}
	if err := keepAsOf(row, by); err != nil {
		return Run{}, err
	}
	assignee := assigneeOf(row)
	if assignee.builtin() && !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	states, err := s.buildStates(ctx, []pgtype.UUID{row.ID})
	if err != nil {
		return Run{}, err
	}
	build := states[row.ID]
	if !slices.Contains(allowedActions(factsOf(row, build, by, s.viewOf(ctx, row, by) == viewFull, true)), ActionRetry) {
		return Run{}, s.refusal(ctx, row, build, by, ActionRetry, "")
	}
	if err := s.checkAssignee(ctx, s.db.Queries(), assignee, by); err != nil {
		return Run{}, err
	}
	retries := pgtype.UUID{}
	if state := State(row.State); (state == StateFailed || state == StateCanceled) && sameActor(requesterOf(row), by) {
		retries = row.ID
	}
	next, err := s.resubmit(ctx, row, by, assignee, retries, continuation{})
	if isRetriesConflict(err) {
		build.retriedBy = new(string)
		return Run{}, s.refusal(ctx, row, build, by, ActionRetry, "")
	}
	return next, err
}

func isRetriesConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == successorKeyIndex
}

func (s *Service) resubmit(ctx context.Context, row Run, by auth.Principal, assignee Assignee, retries pgtype.UUID, cont continuation) (Run, error) {
	threadMessage := threadOf(row)
	ctx, err := s.againScope(ctx, by, row)
	if err != nil {
		return Run{}, err
	}
	thread, err := s.againThreadOf(ctx, s.db.Queries(), row, by)
	if err != nil {
		return Run{}, err
	}
	switch SourceOf(row) {
	case SourceObservebase:
		return s.submitObservebase(ctx, by, row.Input.Prompt, observebaseTurn{chat: againChat(row, by), thread: thread, retries: retries, continues: cont.from, note: cont.note, from: optionalTime(row.Input.ContextFrom), to: optionalTime(row.Input.ContextTo)})
	case SourceInvestigate:
		p := InvestigateParams{
			Prompt:      row.Input.Prompt,
			By:          by,
			DashboardID: row.DashboardID,
			PanelID:     row.Input.PanelID.String,
			From:        optionalTime(row.Input.ContextFrom),
			To:          optionalTime(row.Input.ContextTo),

			ObservationID:    investigatedObservation(row),
			ReuseObservation: true,
			RetriesID:        retries,
			ContinuesID:      cont.from,
			ContinueNote:     cont.note,
			ExtraCalls:       cont.extraCalls,
			Conclude:         cont.conclude,

			Assignee:        assignee,
			ThreadMessageID: threadMessage,
			Point:           pointAgain(row, by),
			Ask:             threadMessage.Valid,
			Private:         AskedPrivately(row) || PrivateAsk(row),
			Investigate:     row.Investigation,
			Search:          row.RunKind == KindSearch,

			chat:   againChat(row, by),
			thread: thread,
		}
		if threadMessage.Valid && row.Input.SubjectObservationID.Valid {
			inThread, err := s.mayComment(ctx, row.Input.SubjectObservationID, by)
			if err != nil {
				return Run{}, err
			}
			p = p.again(row, inThread)
		}
		return s.SubmitInvestigate(ctx, p)
	default:
		return s.submitFollowUp(ctx, EnqueueParams{
			DashboardID:     row.DashboardID,
			Prompt:          row.Input.Prompt,
			By:              by,
			Assignee:        assignee,
			ThreadMessageID: threadMessage,
			RetriesID:       retries,
			Point:           pointAgain(row, by),

			AppliesFindingID: row.AppliesFindingID,

			chat:   againChat(row, by),
			thread: thread,
		}, nil)
	}
}

func (s *Service) againScope(ctx context.Context, by auth.Principal, row Run) (context.Context, error) {
	ctx = WithTimeZone(ctx, row.Input.TimeZone.String)
	ctx = WithAsOf(ctx, row.Input.AsOf.Time)
	ctx = WithBuildNew(ctx, row.Input.BuildNew)
	ctx = withKindOpen(ctx, row.Input.KindOpen)
	ctx = withRerunOf(ctx, row.RerunOf)
	if picked := row.Input.AgentID; picked.Valid {
		var err error
		if ctx, err = s.pickAgain(ctx, by, picked); err != nil {
			return ctx, err
		}
	}
	asked := askedAgentOf(ctx)
	model, effort := asked.choice(&row.Model.String, &row.Effort.String)
	ctx = withChoice(ctx, catalogue.Choice{Model: nameOf(model), Effort: nameOf(effort)}, nil)
	refs, _, err := s.checkContext(withRowSubject(ctx, row), by, decodeContext(row.Input.Context), true)
	if err != nil {
		return ctx, err
	}
	if len(refs) > 0 {
		ctx = WithContext(ctx, refs)
	}
	scope := RunScopeOf(row)
	if asked != nil {
		if scope, err = scope.forAgent(ctx, *asked); err != nil {
			return ctx, err
		}
	}
	return WithScope(ctx, scope), nil
}

func nameOf(chosen *string) string {
	if chosen == nil {
		return ""
	}
	return *chosen
}

func withRowSubject(ctx context.Context, row Run) context.Context {
	switch {
	case row.Input.SubjectObservationID.Valid:
		return WithContextSubject(ctx, "observation", row.Input.SubjectObservationID)
	case row.ObservationID.Valid:
		return WithContextSubject(ctx, "observation", row.ObservationID)
	case row.DashboardID.Valid:
		return WithContextSubject(ctx, "dashboard", row.DashboardID)
	}
	return ctx
}

func (p InvestigateParams) again(row Run, inThread bool) InvestigateParams {
	if inThread {
		p.ObservationID = row.Input.SubjectObservationID
		return p
	}
	p.ThreadMessageID, p.Ask, p.Point = pgtype.UUID{}, false, Point{}
	p.Private, p.chat = true, chatChoice{mode: newChat}
	return p
}

func pointAgain(row Run, by auth.Principal) Point {
	if AskedPrivately(row) && !sameActor(requesterOf(row), by) {
		return Point{}
	}
	return Point{Anchor: row.Input.Anchor, BlockID: row.Input.BlockID}
}

func investigatedObservation(row Run) pgtype.UUID {
	if AskedPrivately(row) || !row.ObservationID.Valid {
		return row.Input.SubjectObservationID
	}
	return row.ObservationID
}

func threadOf(row Run) pgtype.UUID {
	if !row.ThreadMessageID.Valid || row.ChatID.Valid {
		return pgtype.UUID{}
	}
	return row.ThreadMessageID
}

func checkContinuable(ctx context.Context, q *dbsqlc.Queries, row Run) error {
	_, err := q.GetAgentRequestBuild(ctx, row.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotContinuable
	}
	if err != nil {
		return fmt.Errorf("get agent request build: %w", err)
	}
	if !row.DashboardID.Valid {
		return nil
	}
	_, err = q.GetDashboardLatestVersion(ctx, row.DashboardID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrDashboardNotFound
	case err != nil:
		return fmt.Errorf("read latest dashboard version: %w", err)
	}
	return nil
}

func (s *Service) queuePosition(ctx context.Context, row Run) (*int, error) {
	if State(row.State) != StateQueued || row.WaitsUntil.Valid {
		return nil, nil
	}
	before, err := s.db.Queries().CountQueuedRunsBefore(ctx, dbsqlc.CountQueuedRunsBeforeParams{CreatedAt: row.CreatedAt, ID: row.ID})
	if err != nil {
		return nil, fmt.Errorf("count queued agent requests before: %w", err)
	}
	position := int(before) + 1
	return &position, nil
}
