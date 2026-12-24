package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

type outcome struct {
	version    *int
	suggestion json.RawMessage
	finding    bool
	results    bool
	proposal   bool
	draft      bool
	message    string
	code       string
	failure    FailureCode
	cause      error
	usage      *Usage
}

func endHeld(ctx context.Context, q *dbsqlc.Queries, claimed Run, o outcome, usage []byte) (pgtype.UUID, Action, error) {
	switch {
	case o.suggestion != nil:
		ended, err := q.SucceedSuggestRun(ctx, dbsqlc.SucceedSuggestRunParams{
			ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionSucceed), Suggestion: o.suggestion, Usage: usage,
		})
		return ended, ActionSucceed, err
	case o.finding:
		ended, err := q.SucceedFindingRun(ctx, dbsqlc.SucceedFindingRunParams{
			ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionSucceed), Usage: usage,
		})
		return ended, ActionSucceed, err
	case o.results:
		ended, err := q.SucceedSearchRun(ctx, dbsqlc.SucceedSearchRunParams{
			ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionSucceed), Usage: usage,
		})
		return ended, ActionSucceed, err
	case o.proposal:
		ended, err := q.SucceedProposalRun(ctx, dbsqlc.SucceedProposalRunParams{
			ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionSucceed), Usage: usage,
		})
		return ended, ActionSucceed, err
	case o.draft:
		ended, err := q.SucceedDraftRun(ctx, dbsqlc.SucceedDraftRunParams{
			ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionSucceed), Usage: usage,
		})
		return ended, ActionSucceed, err
	case o.version != nil:
		ended, err := q.SucceedRun(ctx, dbsqlc.SucceedRunParams{
			ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionSucceed), Usage: usage,
		})
		return ended, ActionSucceed, err
	case o.failure == FailureCanceled:
		return pgtype.UUID{}, ActionSucceed, nil
	}
	ended, err := q.FailRun(ctx, dbsqlc.FailRunParams{
		ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionFail), Error: truncateError(o.message), FailureCode: failureText(o.failure), Usage: usage,
	})
	return ended, ActionFail, err
}

func (s *Service) finish(ctx context.Context, claimed Run, o outcome) (bool, error) {
	var usage []byte
	if o.usage != nil {
		var err error
		if usage, err = json.Marshal(o.usage); err != nil {
			s.logger.WarnContext(ctx, "marshal agent run usage", logattrs.Failure("agent_usage_encode_failed", err, slog.String("agent_request_id", claimed.ID.String()))...)
			usage = nil
		}
	}
	finished := false
	err := s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		var row Run
		ended, action, err := endHeld(ctx, q, claimed, o, usage)
		switch {
		case err == nil && ended.Valid:
			row, err = LoadRun(ctx, q, ended)
		case err == nil, action == ActionFail && errors.Is(err, pgx.ErrNoRows):
			action = ActionSettle
			row, err = settleHeld(ctx, q, claimed, usage)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("finish agent request: %w", err)
		}
		finished = true
		return s.recordEnded(ctx, q, savepoint, row, action)
	})
	if finished && err == nil {
		s.metrics.AgentRun(runKind(claimed), runOutcome(o))
	}
	return finished, err
}

func runKind(row Run) string {
	switch {
	case SourceOf(row) == SourceInvestigate:
		return "investigate"
	case row.RunKind == KindSearch:
		return "search"
	case SourceOf(row) == SourceSuggest:
		return "suggest"
	case !row.DashboardID.Valid:
		return "create"
	}
	return "revise"
}

func runOutcome(o outcome) string {
	switch {
	case o.suggestion != nil, o.finding, o.results, o.proposal, o.draft, o.version != nil:
		return "succeeded"
	case o.failure != "":
		return string(o.failure)
	}
	return string(FailureInternal)
}

func failureText(code FailureCode) pgtype.Text {
	return pgtype.Text{String: string(code), Valid: code != ""}
}

func (s *Service) release(ctx context.Context, claimed Run, checkFailed bool) (bool, error) {
	released := false
	err := s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		row, err := releaseHeld(ctx, q, claimed, checkFailed)
		if err == nil {
			released = true
			return recordRun(ctx, q, row, ActionRelease)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("release agent request: %w", err)
		}
		row, err = settleHeld(ctx, q, claimed, nil)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("settle released agent request: %w", err)
		}
		released = true
		return s.recordEnded(ctx, q, savepoint, row, ActionSettle)
	})
	return released, err
}

func (s *Service) existingVersion(ctx context.Context, claimed Run) (int, bool, error) {
	saved, err := s.db.Queries().GetRunSavedVersion(ctx, dbsqlc.GetRunSavedVersionParams{RunID: claimed.ID, DashboardID: claimed.DashboardID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("get saved version of agent request: %w", err)
	}
	return int(saved.Version), true, nil
}

func (s *Service) hasFinding(ctx context.Context, claimed Run) (bool, error) {
	_, err := s.db.Queries().GetFindingByAgentRequest(ctx, claimed.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get finding of agent request: %w", err)
	}
	return true, nil
}

func (s *Service) hasResult(ctx context.Context, claimed Run) (bool, error) {
	found, err := s.db.Queries().RunHasResult(ctx, claimed.ID)
	if err != nil {
		return false, fmt.Errorf("check result cards of agent request: %w", err)
	}
	return found, nil
}

func (s *Service) hasDraft(ctx context.Context, claimed Run) (bool, error) {
	found, err := s.db.Queries().RunHasDraft(ctx, claimed.ID)
	if err != nil {
		return false, fmt.Errorf("check draft of agent request: %w", err)
	}
	return found, nil
}

func (s *Service) hasProposal(ctx context.Context, claimed Run) (bool, error) {
	found, err := s.db.Queries().RunHasProposal(ctx, claimed.ID)
	if err != nil {
		return false, fmt.Errorf("check proposal of agent request: %w", err)
	}
	return found, nil
}

func (s *Service) recordEnded(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, row Run, action Action) error {
	if err := recordRun(ctx, q, row, action); err != nil {
		return err
	}
	s.runEnded(ctx, savepoint, row)
	if err := savepoint(func(q *dbsqlc.Queries) error { return s.queuedTurnDue(ctx, q, row) }); err != nil {
		s.logger.WarnContext(ctx, "mark the queued turn of an ended agent request's chat", logattrs.Failure("queued_turn_due_failed", err, slog.String("agent_request_id", row.ID.String()))...)
	}
	return nil
}

func (s *Service) runEnded(ctx context.Context, savepoint db.Savepoint, row Run) {
	if !State(row.State).Terminal() {
		return
	}
	if s.customAgents != nil {
		err := savepoint(func(q *dbsqlc.Queries) error { return s.customAgents.RunEnded(ctx, q, row) })
		if err != nil {
			s.logger.WarnContext(ctx, "tell a custom agent's list about its finding", logattrs.Failure("custom_agent_finding_not_told", err, slog.String("agent_request_id", row.ID.String()))...)
		}
	}
	s.replyInThread(ctx, savepoint, row)
}

func (s *Service) replyInThread(ctx context.Context, savepoint db.Savepoint, row Run) {
	if s.conversations == nil || !State(row.State).Terminal() {
		return
	}
	err := savepoint(func(q *dbsqlc.Queries) error { return s.conversations.RunEnded(ctx, q, row) })
	if err != nil {
		s.logger.WarnContext(ctx, "answer in the thread of an ended agent request", logattrs.Failure("agent_request_thread_end_failed", err, slog.String("agent_request_id", row.ID.String()))...)
	}
}

func KeepBuild(ctx context.Context, q *dbsqlc.Queries, id, dashboardID pgtype.UUID, version int) (bool, error) {
	marked, err := q.MarkRunBuildSaved(ctx, dbsqlc.MarkRunBuildSavedParams{
		FromStates:    RunMachine.From(ActionKeepBuild),
		ResultVersion: httpapi.Int32(version),
		DashboardID:   dashboardID,
		ID:            id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("mark agent request build saved: %w", err)
	}
	row, err := LoadRun(ctx, q, marked)
	if err != nil {
		return false, err
	}
	if err := recordRun(ctx, q, row, ActionKeepBuild); err != nil {
		return false, err
	}
	return true, nil
}
