package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	uniqueViolationCode   = "23505"
	runningDashboardIndex = "runs_running_dashboard_key"
	placesKeptForChats    = 2
)

type claimResult struct {
	request    Run
	firstClaim bool
}

func (s *Service) claim(ctx context.Context, c Claimant) (claimResult, bool, error) {
	assignedID, err := c.assignedID()
	if err != nil {
		return claimResult{}, false, err
	}
	var claimed claimResult
	found := false
	undoSweep, sweep := s.claimSweep.For(ctx).take(time.Now())
	err = s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:claim")); err != nil {
			return fmt.Errorf("lock agent request claims: %w", err)
		}
		if sweep {
			if err := s.sweep(ctx, q, savepoint); err != nil {
				return err
			}
		}
		row, err := q.ClaimRun(ctx, dbsqlc.ClaimRunParams{FromStates: RunMachine.From(ActionClaim), LeaseSeconds: s.leaseTTL.Seconds(), MaxAttempts: MaxAttempts,
			AssignedKind: string(c.Kind), AssignedID: assignedID, A2aInFlight: MaxA2AInFlight, ClaimedBy: c.Key(), ThreadPlaces: httpapi.Int32(s.threadPlaces),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim agent request: %w", err)
		}
		request, err := loadClaimed(ctx, q, row.ID, row.FirstClaim)
		if err != nil {
			return err
		}
		claimed, found = claimResult{request: request, firstClaim: row.FirstClaim}, true
		return recordRun(ctx, q, request, ActionClaim)
	})
	if err != nil && sweep {
		undoSweep()
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == runningDashboardIndex {
		s.logger.WarnContext(ctx, "agent request claim hit the one-running-request-per-dashboard index; nothing claimed", logattrs.Failure("agent_request_claim_conflict", err)...)
		return claimResult{}, false, nil
	}
	return claimed, found, err
}

func loadClaimed(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, firstClaim bool) (Run, error) {
	request, err := LoadRun(ctx, q, id)
	if err != nil {
		return Run{}, err
	}
	if KeepsDraft(ctx, request.RequestedByKind, request.Input.Prompt) {
		if err := takeDraft(ctx, q, id); err != nil {
			return Run{}, err
		}
	}
	if !firstClaim {
		return request, nil
	}
	return markChatTurnsKeptWithAdmins(ctx, q, request)
}

func takeDraft(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) error {
	if _, err := q.TakeDraftBuild(ctx, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("take draft build: %w", err)
	}
	return nil
}
