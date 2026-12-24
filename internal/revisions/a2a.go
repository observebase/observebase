package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

const runOriginA2A = "a2a"

var ErrNotA2ATask = errors.New("no such A2A task of the caller")

type a2aTaskKey struct{}

func WithA2ATask(ctx context.Context) context.Context {
	return context.WithValue(ctx, a2aTaskKey{}, true)
}

func a2aTask(ctx context.Context) bool {
	on, _ := ctx.Value(a2aTaskKey{}).(bool)
	return on
}

type A2AQuery struct {
	ThreadID pgtype.UUID
	States   []string
	After    time.Time
	Limit    int
	Cursor   string
}

type A2APage struct {
	Runs  []Run
	Total int
	Next  string
}

func (s *Service) GetA2ATask(ctx context.Context, by auth.Principal, id pgtype.UUID) (Run, error) {
	row, err := s.GetByID(ctx, id)
	if errors.Is(err, ErrRequestNotFound) || err == nil && (row.RunOrigin != runOriginA2A || !isRequester(row, by)) {
		return Run{}, ErrNotA2ATask
	}
	return row, err
}

func (s *Service) ListA2ATasks(ctx context.Context, by auth.Principal, in A2AQuery) (A2APage, error) {
	requester, err := db.ParseUUID(by.ID)
	if err != nil {
		return A2APage{}, ErrNotA2ATask
	}
	cursor, ok := httpapi.DecodeTimeCursor(in.Cursor)
	if !ok {
		return A2APage{}, refused("the page token is not one this server gave")
	}
	var after pgtype.Timestamptz
	if !in.After.IsZero() {
		after = pgtype.Timestamptz{Time: in.After, Valid: true}
	}
	var states []string
	if len(in.States) > 0 {
		states = in.States
	}
	list := dbsqlc.ListA2ARunsParams{
		RequestedByKind: string(by.Kind), RequestedByID: requester, ThreadID: in.ThreadID, States: states, After: after,
		RowLimit: int32(min(max(in.Limit, 1), 100)) + 1,
	}
	if cursor != nil {
		list.CursorCreatedAt, list.CursorID = pgtype.Timestamptz{Time: cursor.Time, Valid: true}, cursor.ID
	}
	var page A2APage
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		ids, err := q.ListA2ARuns(ctx, list)
		if err != nil {
			return fmt.Errorf("list A2A tasks: %w", err)
		}
		total, err := q.CountA2ARuns(ctx, dbsqlc.CountA2ARunsParams{
			RequestedByKind: list.RequestedByKind, RequestedByID: requester, ThreadID: in.ThreadID, States: states, After: after,
		})
		if err != nil {
			return fmt.Errorf("count A2A tasks: %w", err)
		}
		more := len(ids) == int(list.RowLimit)
		if more {
			ids = ids[:len(ids)-1]
		}
		runs, err := LoadRuns(ctx, q, ids)
		if err != nil {
			return err
		}
		page = A2APage{Runs: newestFirst(runs), Total: int(total)}
		if more && len(page.Runs) > 0 {
			last := page.Runs[len(page.Runs)-1]
			page.Next = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
		}
		return nil
	})
	return page, err
}

func newestFirst(runs []Run) []Run {
	out := make([]Run, len(runs))
	for i, run := range runs {
		out[len(runs)-1-i] = run
	}
	return out
}

func (s *Service) SetA2APush(ctx context.Context, by auth.Principal, id pgtype.UUID, sealed []byte) error {
	if _, err := s.GetA2ATask(ctx, by, id); err != nil {
		return err
	}
	if _, err := s.db.Queries().SetA2ARunPush(ctx, dbsqlc.SetA2ARunPushParams{ID: id, PushConfig: sealed}); err != nil {
		return fmt.Errorf("set the push config of an A2A task: %w", err)
	}
	return nil
}

func (s *Service) A2APush(ctx context.Context, by auth.Principal, id pgtype.UUID) ([]byte, error) {
	if _, err := s.GetA2ATask(ctx, by, id); err != nil {
		return nil, err
	}
	sealed, err := s.db.Queries().GetA2ARunPush(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("read the push config of an A2A task: %w", err)
	}
	return sealed, nil
}

type DuePush struct {
	RunID      pgtype.UUID
	Sealed     []byte
	FinishedAt time.Time
	requester  Run
}

func (s *Service) DueA2APushes(ctx context.Context, since time.Time, limit int32) ([]DuePush, error) {
	rows, err := s.db.Queries().ListDueA2APushes(ctx, dbsqlc.ListDueA2APushesParams{Since: pgtype.Timestamptz{Time: since, Valid: true}, RowLimit: limit})
	if err != nil {
		return nil, fmt.Errorf("list due A2A pushes: %w", err)
	}
	out := make([]DuePush, len(rows))
	for i, r := range rows {
		out[i] = DuePush{RunID: r.ID, Sealed: r.PushConfig, FinishedAt: r.FinishedAt.Time, requester: Run{RequestedByKind: r.RequestedByKind, RequestedByID: r.RequestedByID}}
	}
	return out, nil
}

func (s *Service) ExpireA2APushes(ctx context.Context, since time.Time) (int64, error) {
	n, err := s.db.Queries().ClearExpiredA2APushes(ctx, pgtype.Timestamptz{Time: since, Valid: true})
	if err != nil {
		return 0, fmt.Errorf("clear expired A2A pushes: %w", err)
	}
	return n, nil
}

func (s *Service) A2APushDone(ctx context.Context, p DuePush) error {
	if _, err := s.db.Queries().ClearA2ARunPush(ctx, dbsqlc.ClearA2ARunPushParams{ID: p.RunID, PushConfig: p.Sealed}); err != nil {
		return fmt.Errorf("clear a delivered A2A push: %w", err)
	}
	return nil
}

func (s *Service) DuePushTask(ctx context.Context, p DuePush) (auth.Principal, Run, error) {
	by, err := s.Requester(ctx, p.requester)
	if err != nil {
		return by, Run{}, err
	}
	row, err := s.GetA2ATask(ctx, by, p.RunID)
	return by, row, err
}
