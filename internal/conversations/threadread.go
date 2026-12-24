package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

func (s *Service) ThreadMessages(ctx context.Context, by auth.Principal, id pgtype.UUID, limit int, cursor string) (Page, error) {
	after, ok := httpapi.DecodeTimeCursor(cursor)
	if !ok {
		return Page{}, dashboards.ErrInvalidCursor
	}
	q := s.db.Queries()
	row, sc, err := s.readableThread(ctx, by, id)
	if err != nil {
		return Page{}, err
	}
	params := dbsqlc.ListOneThreadMessageIDsParams{ThreadID: row.ID, RowLimit: httpapi.Int32(limit + 1)}
	if after != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	found, err := q.ListOneThreadMessageIDs(ctx, params)
	if err != nil {
		return Page{}, fmt.Errorf("list the thread's messages: %w", err)
	}
	page := Page{CanComment: sc.abilities.Comment, Threads: []Thread{}, Messages: []Message{}}
	if len(found) > limit {
		found = found[:limit]
		last := found[limit-1]
		page.Next = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
	}
	ids := make([]pgtype.UUID, len(found))
	for i, f := range found {
		ids[i] = f.ID
	}
	messages, err := readMessages(ctx, q, ids)
	if err != nil {
		return Page{}, err
	}
	byID := make(map[pgtype.UUID]threadMessage, len(messages))
	for _, m := range messages {
		byID[m.ID] = m
	}
	rows := make([]listedMessage, 0, len(found))
	for _, f := range found {
		if m, ok := byID[f.ID]; ok {
			rows = append(rows, listedMessage{ThreadMessage: m, Thread: row})
		}
	}
	if len(rows) == 0 {
		present, err := s.present(ctx, row, by, sc)
		if err != nil {
			return Page{}, err
		}
		page.Threads = append(page.Threads, present)
		return page, nil
	}
	return s.presentPage(ctx, by, sc, rows, true, page)
}

func (s *Service) readableThread(ctx context.Context, by auth.Principal, id pgtype.UUID) (threadRoot, scope, error) {
	q := s.db.Queries()
	row, err := getThreadOfMessage(ctx, q, id)
	if errors.Is(err, pgx.ErrNoRows) {
		row, err = getThread(ctx, q, id)
	}
	if err != nil {
		return threadRoot{}, scope{}, threadLookup(err)
	}
	sc, err := s.scopeOfThread(ctx, by, row)
	return row, sc, err
}

func (th *Threads) threadMessages(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	limit, ok := httpapi.LimitParam(c, defaultCommentLimit, maxCommentLimit)
	if !ok {
		return
	}
	page, err := th.service.ThreadMessages(c.Request.Context(), httpapi.Caller(c), id, limit, c.Query("cursor"))
	if err != nil {
		th.fail(c, "read thread", err)
		return
	}
	th.writePage(c, "read thread", page)
}
