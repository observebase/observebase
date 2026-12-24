package activity

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

var ErrInvalidLastEventID = errors.New("last event id is not a sequence number")

type Store struct {
	db     *db.DB
	access *folders.Access
}

func NewStore(database *db.DB, access *folders.Access) *Store {
	return &Store{db: database, access: access}
}

func (s *Store) Audience(ctx context.Context, p auth.Principal) (folders.Audience, error) {
	levels, err := s.access.Levels(ctx, p)
	if err != nil {
		return folders.Audience{}, err
	}
	return folders.AudienceOf(p, levels)
}

func (s *Store) List(ctx context.Context, a folders.Audience, f Filter, cursor string, limit int) (page []Event, next string, err error) {
	params := dbsqlc.ListActivityParams{
		Folders:       visibleFolders(a),
		Admin:         a.Admin,
		ReaderKind:    a.ReaderKind,
		ReaderID:      a.ReaderID,
		DashboardID:   f.DashboardID,
		FolderID:      f.FolderID,
		ObservationID: f.ObservationID,
		AdminTypes:    adminTypes,
		ActorID:       f.ActorID,
		Types:         typesOf(f),
		Since:         sinceOf(f),
		Until:         untilOf(f),
		RowLimit:      httpapi.Int32(limit + 1),
	}
	if cursor != "" {
		from, err := decodeCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		params.HasCursor = true
		params.CursorXid = pgtype.Uint64{Uint64: from.xid, Valid: true}
		params.CursorSeq = from.seq
	}
	rows, err := s.db.Queries().ListActivity(ctx, params)
	if err != nil {
		return nil, "", fmt.Errorf("list activity: %w", err)
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = encodeCursor(positionOf(rows[limit-1]))
	}
	events, err := s.eventsOf(ctx, a, rows)
	return events, next, err
}

func (s *Store) Start(ctx context.Context, lastEventID string) (from Position, reset bool, err error) {
	if lastEventID == "" {
		from, err = s.head(ctx)
		return from, false, err
	}
	seq, err := strconv.ParseInt(lastEventID, 10, 64)
	if err != nil || seq < 0 {
		return Position{}, false, ErrInvalidLastEventID
	}
	if seq == 0 {
		return Position{}, false, nil
	}
	xid, err := s.db.Queries().ActivityXid(ctx, seq)
	if errors.Is(err, pgx.ErrNoRows) {
		from, err = s.head(ctx)
		return from, true, err
	}
	if err != nil {
		return Position{}, false, fmt.Errorf("get activity position: %w", err)
	}
	return Position{xid: xid.Uint64, seq: seq}, false, nil
}

func (s *Store) CreatedAt(ctx context.Context, p Position) (at time.Time, found bool, err error) {
	created, err := s.db.Queries().ActivityCreatedAt(ctx, p.seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("get activity time: %w", err)
	}
	return created.Time, true, nil
}

func (s *Store) head(ctx context.Context) (Position, error) {
	row, err := s.db.Queries().ActivityHead(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return Position{}, nil
	}
	if err != nil {
		return Position{}, fmt.Errorf("get activity head: %w", err)
	}
	return Position{xid: row.Xid.Uint64, seq: row.Seq}, nil
}

type Horizon struct {
	Head Position
	Held bool
}

type Page struct {
	Events []Event
	To     Position
	Held   bool
}

func (s *Store) Next(ctx context.Context, a folders.Audience, f Filter, from Position, limit int) (page []Event, to Position, held bool, err error) {
	horizon, err := s.Horizon(ctx)
	if err != nil {
		return nil, from, false, err
	}
	next, err := s.After(ctx, a, f, from, horizon, limit)
	return next.Events, next.To, next.Held, err
}

func (s *Store) Horizon(ctx context.Context) (Horizon, error) {
	held, err := s.db.Queries().ActivityHeld(ctx)
	if err != nil {
		return Horizon{}, fmt.Errorf("check held activity: %w", err)
	}
	head, err := s.head(ctx)
	return Horizon{Head: head, Held: held}, err
}

func (s *Store) After(ctx context.Context, a folders.Audience, f Filter, from Position, horizon Horizon, limit int) (Page, error) {
	if later(from, horizon.Head) == from {
		return Page{To: from, Held: horizon.Held}, nil
	}
	rows, err := s.db.Queries().ListActivityAfter(ctx, dbsqlc.ListActivityAfterParams{
		Folders:       visibleFolders(a),
		Admin:         a.Admin,
		ReaderKind:    a.ReaderKind,
		ReaderID:      a.ReaderID,
		DashboardID:   f.DashboardID,
		FolderID:      f.FolderID,
		ObservationID: f.ObservationID,
		AdminTypes:    adminTypes,
		ActorID:       f.ActorID,
		Types:         typesOf(f),
		Since:         sinceOf(f),
		Until:         untilOf(f),
		AfterXid:      pgtype.Uint64{Uint64: from.xid, Valid: true},
		AfterSeq:      from.seq,
		RowLimit:      httpapi.Int32(limit),
	})
	if err != nil {
		return Page{To: from}, fmt.Errorf("read activity after a position: %w", err)
	}
	to := from
	if len(rows) > 0 {
		to = positionOf(rows[len(rows)-1])
	}
	if len(rows) < limit {
		to = later(to, horizon.Head)
	}
	events, err := s.eventsOf(ctx, a, rows)
	return Page{Events: events, To: to, Held: horizon.Held && len(rows) < limit}, err
}

func (s *Store) FoldersBetween(ctx context.Context, after, to Position) ([]pgtype.UUID, error) {
	ids, err := s.db.Queries().ActivityFoldersBetween(ctx, dbsqlc.ActivityFoldersBetweenParams{
		AfterXid: pgtype.Uint64{Uint64: after.xid, Valid: true},
		AfterSeq: after.seq,
		ToXid:    pgtype.Uint64{Uint64: to.xid, Valid: true},
		ToSeq:    to.seq,
	})
	if err != nil {
		return nil, fmt.Errorf("read the folders of activity: %w", err)
	}
	return ids, nil
}

func visibleFolders(a folders.Audience) []pgtype.UUID {
	return nonNil(a.Folders)
}

func nonNil(ids []pgtype.UUID) []pgtype.UUID {
	if ids == nil {
		return []pgtype.UUID{}
	}
	return ids
}

func typesOf(f Filter) []string {
	if f.Types == nil {
		return []string{}
	}
	return f.Types
}

func sinceOf(f Filter) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: f.Since, Valid: !f.Since.IsZero()}
}

func untilOf(f Filter) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: f.Until, Valid: !f.Until.IsZero()}
}

func positionOf(r dbsqlc.Activity) Position {
	return Position{xid: r.Xid.Uint64, seq: r.Seq}
}

func (s *Store) eventsOf(ctx context.Context, a folders.Audience, rows []dbsqlc.Activity) ([]Event, error) {
	out := make([]Event, 0, len(rows))
	for _, r := range rows {
		out = append(out, Event{
			Seq:         r.Seq,
			Type:        r.Type,
			TargetKind:  r.TargetKind,
			TargetID:    r.TargetID.String(),
			DashboardID: r.DashboardID.String(),
			FolderID:    r.FolderID.String(),
			Actor: actor.FromColumns(actor.Columns{
				Kind:   r.ActorKind,
				ID:     r.ActorID,
				Name:   r.ActorName,
				Origin: r.Origin,
				Client: r.OriginClient,
				RunID:  r.RunID,
			}),
			Data:      r.Data,
			CreatedAt: r.CreatedAt.Time,
			Position:  positionOf(r),
		})
	}
	authors := make([]*actor.Actor, len(out))
	for i := range out {
		authors[i] = &out[i].Actor
	}
	return out, actor.Resolve(ctx, s.db.Queries(), a.Sight(), authors...)
}
