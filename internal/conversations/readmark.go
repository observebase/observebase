package conversations

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func (s *Service) unreadAmong(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, threadIDs []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	if by.Kind != auth.KindUser || len(threadIDs) == 0 {
		return nil, nil
	}
	readerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return nil, fmt.Errorf("reader id: %w", err)
	}
	found, err := q.UnreadThreads(ctx, dbsqlc.UnreadThreadsParams{ThreadIds: threadIDs, ReaderKind: string(by.Kind), ReaderID: readerID})
	if err != nil {
		return nil, fmt.Errorf("list unread threads: %w", err)
	}
	unread := make(map[pgtype.UUID]bool, len(found))
	for _, id := range found {
		unread[id] = true
	}
	return unread, nil
}

func markRead(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, threadID pgtype.UUID) error {
	if by.Kind != auth.KindUser {
		return nil
	}
	readerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return fmt.Errorf("reader id: %w", err)
	}
	marked, err := q.MarkThreadRead(ctx, dbsqlc.MarkThreadReadParams{UserID: readerID, ThreadID: threadID})
	if err != nil {
		return fmt.Errorf("mark thread read: %w", err)
	}
	if marked == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) MarkRead(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	row, err := getThreadOfMessage(ctx, s.db.Queries(), id)
	if err != nil {
		return threadLookup(err)
	}
	if _, err := s.scopeOfThread(ctx, by, row); err != nil {
		return err
	}
	return threadGone(markRead(ctx, s.db.Queries(), by, row.ID))
}
