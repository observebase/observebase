package revisions

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

func (s *Service) sweep(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint) error {
	exhausted, err := endExhaustedRuns(ctx, q)
	if err != nil {
		return err
	}
	ids, err := q.LockCanceledRuns(ctx, RunMachine.From(ActionSettle))
	if err != nil {
		return fmt.Errorf("lock canceled agent requests: %w", err)
	}
	settled, err := endRuns(ctx, q, ids, StateCanceled, CanceledMessage, FailureCanceled, nil)
	if err != nil {
		return fmt.Errorf("settle canceled agent requests: %w", err)
	}
	if err := requeueLostOutsideRuns(ctx, q); err != nil {
		return err
	}
	if ids, err = q.LockUnclaimedRuns(ctx, RunMachine.From(ActionExpire)); err != nil {
		return fmt.Errorf("lock unclaimed agent requests: %w", err)
	}
	expired, err := endRuns(ctx, q, ids, StateFailed, UnclaimedMessage, FailureAgentUnavailable, nil)
	if err != nil {
		return fmt.Errorf("expire unclaimed agent requests: %w", err)
	}
	if ids, err = q.LockRunsOfDeletedDashboards(ctx, RunMachine.From(ActionExpire)); err != nil {
		return fmt.Errorf("lock the runs of deleted dashboards: %w", err)
	}
	orphaned, err := endRuns(ctx, q, ids, StateFailed, DashboardDeletedMessage, FailureDashboardDeleted, nil)
	if err != nil {
		return fmt.Errorf("fail the runs of deleted dashboards: %w", err)
	}
	unanswered, err := endUnanswered(ctx, q)
	if err != nil {
		return err
	}
	for _, group := range []struct {
		rows   []Run
		action Action
	}{{exhausted, ActionExhaust}, {settled, ActionSettle}, {expired, ActionExpire}, {orphaned, ActionExpire}, {unanswered, ActionExpire}} {
		for _, row := range group.rows {
			if err := s.recordEnded(ctx, q, savepoint, row, group.action); err != nil {
				return err
			}
		}
	}
	if err := s.retryThreadReplies(ctx, q, savepoint); err != nil {
		return err
	}
	s.deleteExpiredBuilds(ctx, savepoint)
	return nil
}

func endExhaustedRuns(ctx context.Context, q *dbsqlc.Queries) ([]Run, error) {
	lost, err := q.LockExhaustedRuns(ctx, dbsqlc.LockExhaustedRunsParams{FromStates: RunMachine.From(ActionExhaust), MaxAttempts: MaxAttempts, LostSeconds: AgentLostAfter.Seconds()})
	if err != nil {
		return nil, fmt.Errorf("lock exhausted agent requests: %w", err)
	}
	ids := make([]pgtype.UUID, len(lost))
	for i, row := range lost {
		ids[i] = row.ID
		if !row.SavedVersion {
			continue
		}
		step := Step{Attempt: int(row.Attempt), Phase: "save", Tool: "agent", Status: "error", Message: LostAfterSavingMessage}
		if err := appendStep(ctx, q, row.ID, row.ClaimEpoch, step); err != nil {
			return nil, err
		}
	}
	ended, err := endRuns(ctx, q, ids, StateFailed, ExhaustedMessage, FailureLeaseExpired, nil)
	if err != nil {
		return nil, fmt.Errorf("fail exhausted agent requests: %w", err)
	}
	return ended, nil
}

func requeueLostOutsideRuns(ctx context.Context, q *dbsqlc.Queries) error {
	ids, err := q.RequeueLostOutsideRuns(ctx, dbsqlc.RequeueLostOutsideRunsParams{FromStates: RunMachine.From(ActionRelease), LostSeconds: AgentLostAfter.Seconds()})
	requeued, err := LoadRunsOf(ctx, q, ids, err)
	if err != nil {
		return fmt.Errorf("requeue the runs their outside agent lost: %w", err)
	}
	for _, row := range requeued {
		if err := recordRun(ctx, q, row, ActionRelease); err != nil {
			return err
		}
	}
	return nil
}

const DashboardDeletedMessage = "the dashboard was deleted before the run finished"

const AgentOffMessage = "the built-in agent was turned off before the run finished"

func (s *Service) RefuseUnheldBuiltIn(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint) error {
	if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:claim")); err != nil {
		return fmt.Errorf("lock agent request claims: %w", err)
	}
	rows, err := q.LockUnheldBuiltInRuns(ctx)
	if err != nil {
		return fmt.Errorf("lock built-in runs no worker holds: %w", err)
	}
	var canceling, refusing []pgtype.UUID
	for _, row := range rows {
		if row.CancelRequested {
			canceling = append(canceling, row.ID)
		} else {
			refusing = append(refusing, row.ID)
		}
	}
	settled, err := endRuns(ctx, q, canceling, StateCanceled, CanceledMessage, FailureCanceled, nil)
	if err != nil {
		return fmt.Errorf("settle canceled built-in runs no worker holds: %w", err)
	}
	for _, row := range settled {
		if err := s.recordEnded(ctx, q, savepoint, row, ActionSettle); err != nil {
			return err
		}
	}
	return s.endWhileOff(ctx, q, savepoint, refusing...)
}

func (s *Service) endWhileOff(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, ids ...pgtype.UUID) error {
	ended, err := endRuns(ctx, q, ids, StateFailed, AgentOffMessage, FailureAgentOff, nil)
	if err != nil {
		return fmt.Errorf("refuse built-in runs no worker holds: %w", err)
	}
	for _, row := range ended {
		if err := s.recordEnded(ctx, q, savepoint, row, ActionExpire); err != nil {
			return err
		}
	}
	return nil
}

const AgentDeletedMessage = "the agent this run was assigned to was deleted before the run finished"

func (s *Service) EndRunsOfDeletedAgent(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, agentID pgtype.UUID) ([]Run, error) {
	if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:claim")); err != nil {
		return nil, fmt.Errorf("lock agent request claims: %w", err)
	}
	rows, err := q.LockUnfinishedRunsOfAgent(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("lock the unfinished runs of the agent: %w", err)
	}
	var canceling, failing []pgtype.UUID
	for _, row := range rows {
		state := State(row.State)
		switch {
		case (state == StateCanceling || row.CancelRequested) && slices.Contains(RunMachine.From(ActionSettle), row.State):
			canceling = append(canceling, row.ID)
		case slices.Contains(RunMachine.From(ActionExpire), row.State):
			failing = append(failing, row.ID)
		}
	}
	settled, err := endRuns(ctx, q, canceling, StateCanceled, CanceledMessage, FailureCanceled, nil)
	if err != nil {
		return nil, fmt.Errorf("settle the canceled runs of the agent: %w", err)
	}
	failed, err := endRuns(ctx, q, failing, StateFailed, AgentDeletedMessage, FailureAgentDeleted, nil)
	if err != nil {
		return nil, fmt.Errorf("fail the runs of the agent: %w", err)
	}
	for _, group := range []struct {
		rows   []Run
		action Action
	}{{settled, ActionSettle}, {failed, ActionExpire}} {
		for _, row := range group.rows {
			if err := s.recordEnded(ctx, q, savepoint, row, group.action); err != nil {
				return nil, err
			}
		}
	}
	return append(settled, failed...), nil
}

func (s *Service) retryThreadReplies(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint) error {
	if s.conversations == nil {
		return nil
	}
	due, err := s.conversations.RetryReplies(ctx, q)
	if err != nil {
		return err
	}
	for _, row := range due {
		s.replyInThread(ctx, savepoint, row)
	}
	return nil
}

func (s *Service) abandonThreadReplies(ctx context.Context, q *dbsqlc.Queries) (int64, error) {
	if s.conversations == nil {
		return 0, nil
	}
	return s.conversations.AbandonReplies(ctx, q)
}

func (s *Service) Sweep(ctx context.Context) error {
	started := time.Now()
	var abandoned int64
	err := s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:claim")); err != nil {
			return fmt.Errorf("lock agent request claims: %w", err)
		}
		if err := s.sweep(ctx, q, savepoint); err != nil {
			return err
		}
		var err error
		abandoned, err = s.abandonThreadReplies(ctx, q)
		return err
	})
	if err != nil {
		return err
	}
	s.claimSweep.For(ctx).swept(started)
	if abandoned > 0 {
		s.metrics.ThreadRepliesAbandoned(int(abandoned))
		s.logger.WarnContext(ctx, "gave up posting thread replies of finished agent requests", slog.Int64("replies", abandoned), slog.String("reply_state", string(ReplyAbandoned)))
	}
	return nil
}

func (s *Service) deleteExpiredBuilds(ctx context.Context, savepoint db.Savepoint) {
	err := savepoint(func(q *dbsqlc.Queries) error {
		_, err := q.DeleteExpiredAgentRequestBuilds(ctx, BuildRetentionDays)
		return err
	})
	if err != nil {
		s.logger.WarnContext(ctx, "delete expired agent request builds", logattrs.Failure("agent_request_build_cleanup_failed", err)...)
	}
}
