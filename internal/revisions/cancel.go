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
)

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
	requesterID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Run{}, fmt.Errorf("requester id: %w", err)
	}
	if !slices.Contains(allowedActions(factsOf(row, buildState{}, by, false, true)), ActionCancel) {
		return s.cancelThreadsLeftBy(ctx, row.ID, by, requesterID)
	}
	var out Run
	var endedWithNoWorker bool
	err = s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		if err := q.LockRunAndItsThreads(ctx, row.ID); err != nil {
			return fmt.Errorf("lock a run to stop with its threads: %w", err)
		}
		var err error
		if out, endedWithNoWorker, err = s.cancelIn(ctx, q, savepoint, row.ID, by, requesterID); err != nil {
			return err
		}
		_, err = s.cancelStartedThreads(ctx, q, savepoint, row.ID, by, requesterID)
		return err
	})
	if errors.Is(err, ErrRequestFinished) {
		return s.cancelThreadsLeftBy(ctx, row.ID, by, requesterID)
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

func (s *Service) LockAskingInMessages(ctx context.Context, q *dbsqlc.Queries, message pgtype.UUID) ([]pgtype.UUID, error) {
	runs, err := q.LockRunsAskingInMessages(ctx, dbsqlc.LockRunsAskingInMessagesParams{MessageID: message, FromStates: RunMachine.From(ActionCancel)})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == lockNotAvailable {
		return nil, ErrAskedBusy
	}
	if err != nil {
		return nil, fmt.Errorf("lock the runs that ask in deleted messages: %w", err)
	}
	return runs, nil
}

func (s *Service) CancelLocked(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, by auth.Principal, runs []pgtype.UUID) error {
	requesterID, err := db.ParseUUID(by.ID)
	if err != nil {
		return fmt.Errorf("requester id: %w", err)
	}
	for _, run := range runs {
		if _, _, err := s.cancelIn(ctx, q, savepoint, run, by, requesterID); err != nil {
			return err
		}
		if _, err := s.cancelStartedThreads(ctx, q, savepoint, run, by, requesterID); err != nil {
			return err
		}
	}
	return nil
}

func askedToStop(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (Run, error) {
	run, err := LoadRun(ctx, q, id)
	if err != nil {
		return Run{}, err
	}
	return run, events.NotifyRunChanged(ctx, q, run.ID.String())
}

func (s *Service) cancelThreadsLeftBy(ctx context.Context, id pgtype.UUID, by auth.Principal, requesterID pgtype.UUID) (Run, error) {
	stopped := 0
	err := s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		var err error
		stopped, err = s.cancelStartedThreads(ctx, q, savepoint, id, by, requesterID)
		return err
	})
	if err != nil {
		return Run{}, err
	}
	row, err := s.GetByID(ctx, id)
	if err != nil || stopped > 0 {
		return row, err
	}
	return s.canceledOrRefused(ctx, row, by)
}

func (s *Service) canceledOrRefused(ctx context.Context, row Run, by auth.Principal) (Run, error) {
	out, err := canceledOrFinished(row)
	if err != nil {
		return Run{}, s.refusalNow(ctx, row.ID, by, ActionCancel, "")
	}
	return out, nil
}
