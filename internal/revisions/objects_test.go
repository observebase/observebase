package revisions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

type contextObject struct {
	name string
	card func(ctx context.Context, by auth.Principal, ref objects.Ref) (objects.Card, error)
}

func (k contextObject) Name() string { return k.name }

func (k contextObject) Card(ctx context.Context, by auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	return k.card(ctx, by, ref)
}

func (k contextObject) State(ctx context.Context, by auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	_, err := k.card(ctx, by, ref)
	return lifecycle.View{State: "saved"}, err
}

func contextObjects(s *Service) *objects.Registry {
	return objects.New(
		contextObject{ContextDashboard, s.dashboardCard},
		contextObject{ContextPanel, s.panelCard},
		contextObject{ContextObservation, s.observationCard},
		contextObject{ContextSavedSearch, s.savedSearchCard},
		contextObject{ContextDatasource, s.datasourceCard},
	)
}

func (s *Service) dashboardCard(ctx context.Context, by auth.Principal, ref objects.Ref) (objects.Card, error) {
	id, err := db.ParseUUID(ref.ID)
	if err != nil {
		return objects.Card{}, objects.ErrNotFound
	}
	if _, err := s.dashboardAccess(ctx, id, by); errors.Is(err, ErrDashboardNotFound) || errors.Is(err, ErrForbidden) {
		return objects.Card{}, objects.ErrNotFound
	} else if err != nil {
		return objects.Card{}, err
	}
	row, err := s.db.Queries().GetDashboard(ctx, id)
	if err != nil {
		return objects.Card{}, err
	}
	return objects.Card{Ref: objects.Ref{Kind: ContextDashboard, ID: id.String()}, Title: row.Dashboard.Title}, nil
}

func (s *Service) panelCard(ctx context.Context, by auth.Principal, ref objects.Ref) (objects.Card, error) {
	if _, err := s.dashboardCard(ctx, by, objects.Ref{Kind: ContextDashboard, ID: ref.Parent}); err != nil {
		return objects.Card{}, err
	}
	dashboard, _ := db.ParseUUID(ref.Parent)
	latest, _, err := s.baseVersionFor(ctx, dashboard, nil)
	if err != nil {
		return objects.Card{}, err
	}
	dash, err := s.specs.VersionSpec(ctx, dashboard, latest)
	if err != nil {
		return objects.Card{}, err
	}
	entry, ok := dash.FindPanel(ref.ID)
	if !ok {
		return objects.Card{}, objects.ErrNotFound
	}
	title := entry.Panel.Title
	if title == "" {
		title = ref.ID
	}
	return objects.Card{Ref: ref, Title: title}, nil
}

func (s *Service) observationCard(ctx context.Context, by auth.Principal, ref objects.Ref) (objects.Card, error) {
	id, err := db.ParseUUID(ref.ID)
	if err != nil {
		return objects.Card{}, objects.ErrNotFound
	}
	if _, _, err := s.observationAccess(ctx, id, by); errors.Is(err, ErrObservationNotFound) || errors.Is(err, ErrForbidden) {
		return objects.Card{}, objects.ErrNotFound
	} else if err != nil {
		return objects.Card{}, err
	}
	row, err := s.db.Queries().ObservationByID(ctx, id)
	if err != nil {
		return objects.Card{}, err
	}
	return objects.Card{Ref: ref, Title: row.Title}, nil
}

func (s *Service) savedSearchCard(ctx context.Context, by auth.Principal, ref objects.Ref) (objects.Card, error) {
	id, err := db.ParseUUID(ref.ID)
	if err != nil {
		return objects.Card{}, objects.ErrNotFound
	}
	row, err := s.db.Queries().GetSavedSearch(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return objects.Card{}, objects.ErrNotFound
	}
	if err != nil {
		return objects.Card{}, err
	}
	if _, abilities, err := s.access.Folder(ctx, by, row.FolderID); err != nil || !abilities.View {
		if err == nil || errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrNoAccess) || errors.Is(err, folders.ErrForbidden) {
			return objects.Card{}, objects.ErrNotFound
		}
		return objects.Card{}, err
	}
	return objects.Card{Ref: ref, Title: row.Title}, nil
}

func (s *Service) readableDatasource(ctx context.Context, by auth.Principal, uid string) bool {
	return s.datasourceReadable == nil || s.datasourceReadable(ctx, by, uid)
}

func (s *Service) datasourceCard(ctx context.Context, by auth.Principal, ref objects.Ref) (objects.Card, error) {
	if !s.readableDatasource(ctx, by, ref.ID) {
		return objects.Card{}, objects.ErrNotFound
	}
	return objects.Card{Ref: ref, Title: "Datasource " + ref.ID}, nil
}
