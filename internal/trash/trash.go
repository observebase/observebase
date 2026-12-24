package trash

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

type Kind string

const (
	KindDashboard   Kind = "dashboard"
	KindObservation Kind = "observation"
	KindRCA         Kind = "rca"
)

var ErrInvalidCursor = errors.New("cursor is invalid")

func ParseKind(raw string) (Kind, bool) {
	switch k := Kind(raw); k {
	case KindDashboard, KindObservation, KindRCA:
		return k, true
	}
	return "", false
}

type Dashboards interface {
	Purge(ctx context.Context, by auth.Principal, id pgtype.UUID) error
	PurgeTrash(ctx context.Context, cutoff time.Time) error
}

type Observations interface {
	Purge(ctx context.Context, by auth.Principal, id pgtype.UUID) error
	PurgeRCA(ctx context.Context, by auth.Principal, id pgtype.UUID) error
	PurgeTrash(ctx context.Context, cutoff time.Time) error
}

type Settings interface {
	For(ctx context.Context) (config.WorkspaceSettings, error)
}

type Item struct {
	Kind          Kind
	ID            pgtype.UUID
	Title         string
	Folder        folders.Folder
	ObservationID pgtype.UUID
	Revision      int
	DeletedAt     time.Time
	DeletedBy     actor.Actor
	PurgeAt       time.Time
}

type Page struct {
	Items      []Item
	NextCursor string
	Total      int
}

type Service struct {
	db           *db.DB
	access       *folders.Access
	dashboards   Dashboards
	observations Observations
	settings     Settings
}

func New(database *db.DB, access *folders.Access, dashboards Dashboards, observations Observations, settings Settings) *Service {
	return &Service{db: database, access: access, dashboards: dashboards, observations: observations, settings: settings}
}

func (s *Service) List(ctx context.Context, by auth.Principal, kind Kind, page httpapi.PageRequest) (Page, error) {
	cursor, ok := httpapi.DecodeTimeCursor(page.Cursor)
	if !ok {
		return Page{}, ErrInvalidCursor
	}
	levels, err := s.access.Levels(ctx, by)
	if err != nil {
		return Page{}, err
	}
	callerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Page{}, folders.ErrForbidden
	}
	settings, err := s.settings.For(ctx)
	if err != nil {
		return Page{}, err
	}
	editable, manageable := levels.Allowing(folders.NeedEdit), levels.Allowing(folders.NeedManage)
	kindArg := pgtype.Text{String: string(kind), Valid: kind != ""}
	params := dbsqlc.ListTrashParams{
		Editable: editable, Manageable: manageable, CallerKind: string(by.Kind), CallerID: callerID,
		Kind: kindArg, RowLimit: httpapi.Int32(page.Limit + 1), RowOffset: httpapi.Int32(page.Offset),
	}
	if cursor != nil {
		params.CursorDeletedAt = pgtype.Timestamptz{Time: cursor.Time, Valid: true}
		params.CursorID = cursor.ID
	}
	q := s.db.Queries()
	rows, err := q.ListTrash(ctx, params)
	if err != nil {
		return Page{}, fmt.Errorf("list the trash: %w", err)
	}
	total, err := q.CountTrash(ctx, dbsqlc.CountTrashParams{Editable: editable, Manageable: manageable, CallerKind: string(by.Kind), CallerID: callerID, Kind: kindArg})
	if err != nil {
		return Page{}, fmt.Errorf("count the trash: %w", err)
	}
	out := Page{Total: int(total)}
	if len(rows) > page.Limit {
		rows = rows[:page.Limit]
		last := rows[len(rows)-1]
		out.NextCursor = httpapi.EncodeTimeCursor(last.DeletedAt.Time, last.ID.String())
	}
	byID := map[pgtype.UUID]folders.Folder{}
	for _, f := range levels.Folders() {
		byID[f.ID] = f
	}
	out.Items = make([]Item, len(rows))
	deleters := make([]*actor.Actor, len(rows))
	for i, r := range rows {
		folder := byID[r.FolderID]
		folder.Title = r.FolderTitle
		out.Items[i] = Item{
			Kind: Kind(r.Kind), ID: r.ID, Title: r.Title, Folder: folder, ObservationID: r.ObservationID, Revision: int(r.Revision),
			DeletedAt: r.DeletedAt.Time, PurgeAt: r.DeletedAt.Time.Add(settings.TrashRetention),
			DeletedBy: actor.FromColumns(actor.Columns{Kind: r.DeletedByKind, ID: r.DeletedByID, Name: r.DeletedByName}),
		}
		deleters[i] = &out.Items[i].DeletedBy
	}
	return out, actor.Resolve(ctx, q, s.access.Sight(by), deleters...)
}

func (s *Service) Purge(ctx context.Context, by auth.Principal, kind Kind, id pgtype.UUID) error {
	switch kind {
	case KindDashboard:
		return s.dashboards.Purge(ctx, by, id)
	case KindObservation:
		return s.observations.Purge(ctx, by, id)
	case KindRCA:
		return s.observations.PurgeRCA(ctx, by, id)
	}
	return fmt.Errorf("unknown trash kind %q", kind)
}

func (s *Service) PurgeJob(ctx context.Context) error {
	settings, err := s.settings.For(ctx)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-settings.TrashRetention)
	return errors.Join(s.observations.PurgeTrash(ctx, cutoff), s.dashboards.PurgeTrash(ctx, cutoff))
}
