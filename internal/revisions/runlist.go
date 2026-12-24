package revisions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	pinnedCursorPrefix   = "p."
	unpinnedCursorPrefix = "u."
)

type ListScope string

const (
	ScopeMine ListScope = "mine"
	ScopeAll  ListScope = "all"
)

type ListFilter struct {
	Scope         ListScope
	DashboardID   pgtype.UUID
	ObservationID pgtype.UUID
	ChatID        pgtype.UUID
	Pinned        *bool
	Query         string
	States        []State
	Anchored      bool
	Archived      bool
}

func (f ListFilter) check() error {
	if f.Anchored && f.Scope != ScopeMine {
		return ErrAnchoredNeedsMine
	}
	return nil
}

func (f ListFilter) stateNames() []string {
	if len(f.States) == 0 {
		return nil
	}
	names := make([]string, len(f.States))
	for i, state := range f.States {
		names[i] = string(state)
	}
	return names
}

type listMatch struct {
	pattern pgtype.Text
	pinned  pgtype.Bool
	states  []string
}

func (f ListFilter) match() listMatch {
	m := listMatch{
		pattern: pgtype.Text{String: "%" + escapeLike(f.Query) + "%", Valid: f.Query != ""},
		states:  f.stateNames(),
	}
	if f.Pinned != nil {
		m.pinned = pgtype.Bool{Bool: *f.Pinned, Valid: true}
	}
	return m
}

type RequestCount struct {
	Total int64
	Users *int64
}

func (s *Service) CountRequests(ctx context.Context, by auth.Principal, filter ListFilter) (RequestCount, error) {
	if err := filter.check(); err != nil {
		return RequestCount{}, err
	}
	if filter.Scope == ScopeAll && !by.Superuser() {
		return RequestCount{}, ErrForbidden
	}
	requesterID, err := db.ParseUUID(by.ID)
	if err != nil {
		return RequestCount{}, fmt.Errorf("requester id: %w", err)
	}
	levels, err := s.access.Levels(ctx, by)
	switch {
	case errors.Is(err, folders.ErrForbidden):
		return RequestCount{}, ErrForbidden
	case err != nil:
		return RequestCount{}, fmt.Errorf("count agent requests: %w", err)
	}
	match := filter.match()
	if filter.Scope == ScopeAll {
		row, err := s.db.Queries().CountRunsAll(ctx, dbsqlc.CountRunsAllParams{
			Folders:       levels.Visible(),
			DashboardID:   filter.DashboardID,
			ObservationID: filter.ObservationID,
			ChatID:        filter.ChatID,
			Pinned:        match.pinned,
			Pattern:       match.pattern,
			States:        match.states,
			Archived:      filter.Archived,
		})
		if err != nil {
			return RequestCount{}, fmt.Errorf("count agent requests: %w", err)
		}
		return RequestCount{Total: row.Total, Users: &row.Users}, nil
	}
	total, err := s.db.Queries().CountRunsBy(ctx, dbsqlc.CountRunsByParams{
		RequestedByKind: string(by.Kind),
		RequestedByID:   requesterID,
		Folders:         levels.Visible(),
		DashboardID:     filter.DashboardID,
		ObservationID:   filter.ObservationID,
		ChatID:          filter.ChatID,
		Pinned:          match.pinned,
		Pattern:         match.pattern,
		States:          match.states,
		Anchored:        filter.Anchored,
		Archived:        filter.Archived,
	})
	if err != nil {
		return RequestCount{}, fmt.Errorf("count agent requests: %w", err)
	}
	return RequestCount{Total: total}, nil
}

func (s *Service) ListRequests(ctx context.Context, by auth.Principal, filter ListFilter, limit int, cursor string) ([]ListedRun, string, error) {
	if err := filter.check(); err != nil {
		return nil, "", err
	}
	afterPinned, after, ok := decodeListCursor(cursor)
	if !ok {
		return nil, "", ErrInvalidCursor
	}
	if filter.Scope == ScopeAll && !by.Superuser() {
		return nil, "", ErrForbidden
	}
	requesterID, err := db.ParseUUID(by.ID)
	if err != nil {
		return nil, "", fmt.Errorf("requester id: %w", err)
	}
	levels, err := s.access.Levels(ctx, by)
	switch {
	case errors.Is(err, folders.ErrForbidden):
		return nil, "", ErrForbidden
	case err != nil:
		return nil, "", fmt.Errorf("list agent requests: %w", err)
	}
	match := filter.match()
	var cursorAt pgtype.Timestamptz
	var cursorID pgtype.UUID
	if after != nil {
		cursorAt, cursorID = pgtype.Timestamptz{Time: after.Time, Valid: true}, after.ID
	}
	var listed []dbsqlc.ListRunsByRow
	if filter.Scope == ScopeAll {
		all, err := s.db.Queries().ListRunsAll(ctx, dbsqlc.ListRunsAllParams{
			Folders:         levels.Visible(),
			DashboardID:     filter.DashboardID,
			ObservationID:   filter.ObservationID,
			ChatID:          filter.ChatID,
			Pinned:          match.pinned,
			Pattern:         match.pattern,
			States:          match.states,
			Archived:        filter.Archived,
			CursorCreatedAt: cursorAt,
			CursorID:        cursorID,
			RowLimit:        httpapi.Int32(limit + 1),
		})
		if err != nil {
			return nil, "", fmt.Errorf("list agent requests: %w", err)
		}
		listed = asListedBy(all)
		s.recordList(ctx, actionRunList, ScopeAll)
	} else {
		listed, err = s.db.Queries().ListRunsBy(ctx, dbsqlc.ListRunsByParams{
			RequestedByKind: string(by.Kind),
			RequestedByID:   requesterID,
			Folders:         levels.Visible(),
			DashboardID:     filter.DashboardID,
			ObservationID:   filter.ObservationID,
			ChatID:          filter.ChatID,
			Pinned:          match.pinned,
			Pattern:         match.pattern,
			States:          match.states,
			Anchored:        filter.Anchored,
			Archived:        filter.Archived,
			CursorCreatedAt: cursorAt,
			CursorID:        cursorID,
			CursorPinned:    afterPinned,
			RowLimit:        httpapi.Int32(limit + 1),
		})
		if err != nil {
			return nil, "", fmt.Errorf("list agent requests: %w", err)
		}
		s.recordList(ctx, actionRunList, ScopeMine)
	}
	rows, err := listedRuns(listed)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		next = encodeListCursor(filter.Scope != ScopeAll && last.PinnedAt.Valid, last.CreatedAt.Time, last.ID.String())
	}
	return rows, next, nil
}

func asListedBy(all []dbsqlc.ListRunsAllRow) []dbsqlc.ListRunsByRow {
	listed := make([]dbsqlc.ListRunsByRow, len(all))
	for i, row := range all {
		listed[i] = dbsqlc.ListRunsByRow(row)
	}
	return listed
}

func encodeListCursor(pinned bool, createdAt time.Time, id string) string {
	prefix := unpinnedCursorPrefix
	if pinned {
		prefix = pinnedCursorPrefix
	}
	return prefix + httpapi.EncodeTimeCursor(createdAt, id)
}

func decodeListCursor(raw string) (bool, *httpapi.TimeCursor, bool) {
	pinned := false
	if rest, found := strings.CutPrefix(raw, pinnedCursorPrefix); found {
		pinned, raw = true, rest
	} else {
		raw = strings.TrimPrefix(raw, unpinnedCursorPrefix)
	}
	after, ok := httpapi.DecodeTimeCursor(raw)
	return pinned, after, ok
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s *Service) UpdateListFields(ctx context.Context, id pgtype.UUID, by auth.Principal, title *string, clearTitle bool, pinned *bool) (Run, error) {
	if _, err := s.requesterRow(ctx, id, by); err != nil {
		return Run{}, err
	}
	params := dbsqlc.UpdateRunListFieldsParams{ID: id, SetTitle: title != nil || clearTitle}
	if title != nil {
		params.Title = pgtype.Text{String: *title, Valid: true}
	}
	if pinned != nil {
		params.Pinned = pgtype.Bool{Bool: *pinned, Valid: true}
	}
	var row Run
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.UpdateRunListFields(ctx, params); err != nil {
			return err
		}
		var err error
		if row, err = LoadRun(ctx, q, id); err != nil {
			return err
		}
		return recordRunChange(ctx, q, id, "run.update")
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, ErrRequestNotFound
	}
	if err != nil {
		return Run{}, fmt.Errorf("update agent request list fields: %w", err)
	}
	return row, nil
}

func (s *Service) Archive(ctx context.Context, id pgtype.UUID, by auth.Principal) error {
	if _, err := s.requesterRow(ctx, id, by); err != nil {
		return err
	}
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.ArchiveRun(ctx, id); err != nil {
			return err
		}
		return recordRunChange(ctx, q, id, "run.archive")
	})
	if err != nil {
		return fmt.Errorf("archive agent request: %w", err)
	}
	return nil
}

func (s *Service) Unarchive(ctx context.Context, id pgtype.UUID, by auth.Principal) error {
	if _, err := s.requesterRow(ctx, id, by); err != nil {
		return err
	}
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.UnarchiveRun(ctx, id); err != nil {
			return err
		}
		return recordRunChange(ctx, q, id, "run.unarchive")
	})
	if err != nil {
		return fmt.Errorf("unarchive agent request: %w", err)
	}
	return nil
}
