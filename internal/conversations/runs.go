package conversations

import (
	"context"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const replyRetryBatch = 50

type Runs struct {
	rounds replyRounds
}

func NewRuns() *Runs {
	return &Runs{}
}

func (r *Runs) RunEnded(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) error {
	if run.ThreadMessageID.Valid {
		return replyForRun(ctx, q, run, run.ThreadMessageID)
	}
	return endPlacedRun(ctx, q, run)
}

func (r *Runs) RetryReplies(ctx context.Context, q *dbsqlc.Queries) ([]revisions.Run, error) {
	after := r.rounds.start()
	ids, err := q.ListRunsAwaitingReply(ctx, dbsqlc.ListRunsAwaitingReplyParams{
		Terminal: terminalStates(), WithinSeconds: revisions.ReplyRetryFor.Seconds(), MaxRows: replyRetryBatch,
		AfterFinishedAt: after.finishedAt, AfterID: after.id,
	})
	due, err := revisions.LoadRunsOf(ctx, q, ids, err)
	if err != nil {
		return nil, fmt.Errorf("list runs awaiting a thread reply: %w", err)
	}
	r.rounds.visited(due, replyRetryBatch)
	return due, nil
}

func (r *Runs) AbandonReplies(ctx context.Context, q *dbsqlc.Queries) (int64, error) {
	abandoned, err := q.AbandonThreadReplies(ctx, dbsqlc.AbandonThreadRepliesParams{
		Terminal: terminalStates(), WithinSeconds: revisions.ReplyRetryFor.Seconds(),
	})
	if err != nil {
		return 0, fmt.Errorf("abandon thread replies past their window: %w", err)
	}
	return abandoned, nil
}

func terminalStates() []string {
	names := make([]string, len(revisions.RunMachine.Terminal))
	for i, state := range revisions.RunMachine.Terminal {
		names[i] = string(state)
	}
	return names
}

type replyCursor struct {
	finishedAt pgtype.Timestamptz
	id         pgtype.UUID
}

type replyRounds struct {
	mu    sync.Mutex
	after replyCursor
}

func (r *replyRounds) start() replyCursor {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.after
}

func (r *replyRounds) visited(page []revisions.Run, batch int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(page) < batch {
		r.after = replyCursor{}
		return
	}
	last := page[len(page)-1]
	r.after = replyCursor{finishedAt: last.FinishedAt, id: last.ID}
}
