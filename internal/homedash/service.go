package homedash

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

var ErrNotFound = errors.New("dashboard not found")

type Status string

const (
	StatusNone       Status = "none"
	StatusOK         Status = "ok"
	StatusUnreadable Status = "unreadable"
)

type Home struct {
	Status      Status
	DashboardID string
	Title       string
	FolderID    string
	FolderTitle string
	SetAt       time.Time
}

type Service struct {
	db     *db.DB
	access *folders.Access
}

func New(database *db.DB, access *folders.Access) *Service {
	return &Service{db: database, access: access}
}

func (s *Service) Get(ctx context.Context, by auth.Principal) (Home, error) {
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Home{}, err
	}
	row, err := s.db.Queries().GetHomeDashboard(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Home{Status: StatusNone}, nil
	}
	if err != nil {
		return Home{}, err
	}
	home := Home{Status: StatusUnreadable, DashboardID: row.DashboardID.String(), SetAt: row.SetAt.Time}
	access, err := s.access.Dashboard(ctx, by, row.DashboardID)
	switch {
	case errors.Is(err, folders.ErrNotFound):
		return Home{Status: StatusNone}, nil
	case errors.Is(err, folders.ErrNoAccess):
		return home, nil
	case err != nil:
		return Home{}, err
	}
	home.Status = StatusOK
	home.Title = row.DashboardTitle
	home.FolderID = access.Folder.ID.String()
	home.FolderTitle = access.Folder.Title
	return home, nil
}

func (s *Service) Set(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID) error {
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return err
	}
	if _, err := s.access.Dashboard(ctx, by, dashboardID); errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrNoAccess) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.SetHomeDashboard(ctx, dbsqlc.SetHomeDashboardParams{UserID: userID, DashboardID: dashboardID}); err != nil {
			return err
		}
		return recordAgentChange(ctx, q, by, activity.TypeHomeDashboardSet, dashboardID)
	})
}

func (s *Service) Clear(ctx context.Context, by auth.Principal) error {
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		dashboardID, err := q.ClearHomeDashboard(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return recordAgentChange(ctx, q, by, activity.TypeHomeDashboardCleared, dashboardID)
	})
}

type changeData struct {
	DashboardID string `json:"dashboard_id"`
}

func recordAgentChange(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, typ string, dashboardID pgtype.UUID) error {
	if !audit.InCall(ctx) {
		return nil
	}
	_, err := activity.Append(ctx, q, activity.Entry{Type: typ, TargetID: dashboardID, Actor: activity.By(ctx, by), Data: changeData{DashboardID: dashboardID.String()}}, nil)
	return err
}
