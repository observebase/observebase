package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

func ownMessage(row threadMessage, by auth.Principal) bool {
	return writtenAs(row.RunID, row.AuthorKind, row.AuthorID, by)
}

func startedByRow(row dbsqlc.ListThreadStartersRow, by auth.Principal) bool {
	return writtenAs(row.RunID, row.AuthorKind, row.AuthorID, by)
}

func writtenAs(run pgtype.UUID, kind string, author pgtype.UUID, by auth.Principal) bool {
	return !run.Valid && kind == string(by.Kind) && author.String() == by.ID
}

func mayDelete(row threadMessage, by auth.Principal, sc scope, othersWrote bool) bool {
	switch {
	case !sc.abilities.Comment:
		return false
	case sc.abilities.Manage:
		return true
	}
	return ownMessage(row, by) && !othersWrote
}

func (s *Service) threadsWithOtherAuthors(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, threadIDs []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	if len(threadIDs) == 0 {
		return nil, nil
	}
	authorID, err := db.ParseUUID(by.ID)
	if err != nil {
		return nil, fmt.Errorf("author id: %w", err)
	}
	found, err := q.ThreadsWithOtherAuthors(ctx, dbsqlc.ThreadsWithOtherAuthorsParams{ThreadIds: threadIDs, AuthorKind: string(by.Kind), AuthorID: authorID})
	if err != nil {
		return nil, fmt.Errorf("list threads with other authors: %w", err)
	}
	others := make(map[pgtype.UUID]bool, len(found))
	for _, id := range found {
		others[id] = true
	}
	return others, nil
}

func (s *Service) canDeleteOne(ctx context.Context, q *dbsqlc.Queries, row threadMessage, by auth.Principal, sc scope) (bool, error) {
	if !sc.abilities.Comment {
		return false, nil
	}
	if sc.abilities.Manage || !ownMessage(row, by) || !row.IsRoot {
		return mayDelete(row, by, sc, false), nil
	}
	others, err := s.threadsWithOtherAuthors(ctx, q, by, []pgtype.UUID{row.ThreadID})
	if err != nil {
		return false, err
	}
	return mayDelete(row, by, sc, others[row.ThreadID]), nil
}

func (s *Service) Delete(ctx context.Context, by auth.Principal, messageID pgtype.UUID) error {
	messageRow, err := readMessage(ctx, s.db.Queries(), messageID)
	if err != nil {
		return threadLookup(err)
	}
	row, sc, err := s.threadAndScope(ctx, by, messageRow.ThreadID)
	if err != nil {
		return err
	}
	if !sc.abilities.Comment {
		return folders.ErrForbidden
	}
	root := messageRow.IsRoot
	err = s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		if _, err := lockTargetAndThread(ctx, q, sc, row.ID, false); err != nil {
			return err
		}
		current, err := readMessage(ctx, q, messageID)
		if err != nil {
			return threadLookup(err)
		}
		allowed, err := s.canDeleteOne(ctx, q, current, by, sc)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrCannotDelete
		}
		asking, err := s.lockRunsAskingIn(ctx, q, messageID)
		if err != nil {
			return err
		}
		if root {
			err = deleteThread(ctx, q, row.ID)
		} else {
			err = q.DeleteMessagesByID(ctx, []pgtype.UUID{messageID})
		}
		if err != nil {
			return fmt.Errorf("delete message: %w", err)
		}
		if len(asking) > 0 {
			if err := s.chats.CancelLocked(ctx, q, savepoint, by, asking); err != nil {
				return fmt.Errorf("stop the runs whose question is deleted: %w", err)
			}
		}
		return emitter{scope: sc, thread: row, actor: actorOf(ctx, by)}.deleted(ctx, q, messageID, root)
	})
	return threadGone(err)
}

func (s *Service) lockRunsAskingIn(ctx context.Context, q *dbsqlc.Queries, message pgtype.UUID) ([]pgtype.UUID, error) {
	if s.chats == nil {
		return nil, nil
	}
	asking, err := s.chats.LockAskingInMessages(ctx, q, message)
	if errors.Is(err, revisions.ErrAskedBusy) {
		return nil, errAskingRunIsStopping
	}
	return asking, err
}

func (s *Service) otherAuthorsOnPage(ctx context.Context, by auth.Principal, sc scope, rows []listedMessage) (map[pgtype.UUID]bool, error) {
	if sc.abilities.Manage || !sc.abilities.Comment {
		return nil, nil
	}
	var roots []pgtype.UUID
	for _, r := range rows {
		if r.ThreadMessage.IsRoot && ownMessage(r.ThreadMessage, by) {
			roots = append(roots, r.Thread.ID)
		}
	}
	return s.threadsWithOtherAuthors(ctx, s.db.Queries(), by, roots)
}
