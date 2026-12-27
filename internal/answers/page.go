package answers

import (
	"context"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/once"
	"github.com/observebase/observebase/internal/revisions"
)

type placed struct {
	folder    folders.Folder
	abilities folders.Abilities
}

type page struct {
	service     *Service
	by          auth.Principal
	dashboard   func(id string) (struct{}, error)
	purged      func(id string) (bool, error)
	observation func(id string) (placed, error)
	threads     func() map[pgtype.UUID]bool
	proposals   func() (map[pgtype.UUID]bool, error)
}

func (s *Service) pageOf(ctx context.Context, by auth.Principal, found ...Answer) page {
	return page{
		service: s,
		by:      by,
		dashboard: once.PerKey(func(id string) (struct{}, error) {
			dashboardID, err := db.ParseUUID(id)
			if err != nil {
				return struct{}{}, err
			}
			return struct{}{}, s.viewable(ctx, by, dashboardID)
		}),
		purged: once.PerKey(func(id string) (bool, error) { return s.dashboardPurged(ctx, by, id) }),
		observation: once.PerKey(func(id string) (placed, error) {
			observationID, err := db.ParseUUID(id)
			if err != nil {
				return placed{}, err
			}
			folder, abilities, err := s.observations.Placement(ctx, by, observationID)
			return placed{folder, abilities}, err
		}),
		threads:   sync.OnceValue(func() map[pgtype.UUID]bool { return s.readableThreads(ctx, by, found) }),
		proposals: sync.OnceValues(func() (map[pgtype.UUID]bool, error) { return s.proposedTo(ctx, by, found) }),
	}
}

func (s *Service) readableThreads(ctx context.Context, by auth.Principal, found []Answer) map[pgtype.UUID]bool {
	var shared []pgtype.UUID
	for _, f := range found {
		if f.SharedIn.Valid {
			shared = append(shared, f.SharedIn)
		}
	}
	if len(shared) == 0 || s.threads == nil {
		return nil
	}
	readable, err := s.threads(ctx, by, shared)
	if err != nil {
		return nil
	}
	return readable
}

func (s *Service) proposedTo(ctx context.Context, by auth.Principal, found []Answer) (map[pgtype.UUID]bool, error) {
	var runs []pgtype.UUID
	for _, f := range found {
		if f.AgentRequestID == "" {
			continue
		}
		run, err := db.ParseUUID(f.AgentRequestID)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return revisions.ProposedTo(ctx, s.store.db.Queries(), s.access, by, runs)
}

func (s *Service) dashboardPurged(ctx context.Context, by auth.Principal, dashboardID string) (bool, error) {
	id, err := db.ParseUUID(dashboardID)
	if err != nil {
		return false, err
	}
	for _, read := range []func(context.Context, auth.Principal, pgtype.UUID) (folders.DashboardAccess, error){s.access.Dashboard, s.access.TrashedDashboard} {
		switch _, err := read(ctx, by, id); {
		case errors.Is(err, folders.ErrNotFound):
		case err == nil, errors.Is(err, folders.ErrNoAccess), errors.Is(err, folders.ErrForbidden):
			return false, nil
		default:
			return false, err
		}
	}
	return true, nil
}

func (s *Service) ForRequests(ctx context.Context, by auth.Principal, requestIDs []pgtype.UUID) ([]Answer, error) {
	found, err := s.store.forRequests(ctx, requestIDs)
	if err != nil {
		return nil, err
	}
	return s.readableOf(ctx, by, found...)
}

func (s *Service) ForRequest(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (Answer, bool, error) {
	return only(s.ForRequests(ctx, by, []pgtype.UUID{requestID}))
}

func (s *Service) OfRun(ctx context.Context, by auth.Principal, runID pgtype.UUID) (Answer, bool, error) {
	f, err := s.store.get(ctx, runID)
	switch {
	case errors.Is(err, ErrNotFound):
		return Answer{}, false, nil
	case err != nil:
		return Answer{}, false, err
	}
	return only(s.readableOf(ctx, by, f))
}

func only(found []Answer, err error) (Answer, bool, error) {
	if err != nil || len(found) == 0 {
		return Answer{}, false, err
	}
	return found[0], true, nil
}

func (s *Service) readableOf(ctx context.Context, by auth.Principal, found ...Answer) ([]Answer, error) {
	page := s.pageOf(ctx, by, found...)
	readable := make([]Answer, 0, len(found))
	for _, f := range found {
		f, _, _, err := page.readPlace(f)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		readable = append(readable, f)
	}
	return page.resolved(ctx, readable...)
}

func (p page) resolved(ctx context.Context, found ...Answer) ([]Answer, error) {
	names := p.service.readableNames(ctx, p.by, found...)
	actors := make([]*actor.Actor, len(found))
	for i := range found {
		f := &found[i]
		f.Coverage = f.Coverage.WithNames(names)
		if err := p.askOnIfViewable(f); err != nil {
			return nil, err
		}
		actors[i] = &f.Actor
	}
	p.service.existingViewable(ctx, p.by, found)
	return found, actor.Resolve(ctx, p.service.store.db.Queries(), p.service.access.Sight(p.by), actors...)
}

func (p page) askOnIfViewable(f *Answer) error {
	if f.AskOnID == "" {
		return nil
	}
	_, err := p.dashboard(f.AskOnID)
	if errors.Is(err, ErrNotFound) {
		f.AskOnID, f.AskOnTitle = "", ""
		return nil
	}
	return err
}

func (p page) place(f Answer) (folders.Folder, folders.Abilities, error) {
	if !f.Saved() {
		if err := p.readableUnsaved(f); err != nil {
			return folders.Folder{}, folders.Abilities{}, err
		}
		return folders.Folder{}, folders.Abilities{View: true}, nil
	}
	at, err := p.observation(f.ObservationID)
	return at.folder, at.abilities, err
}

func (p page) readPlace(f Answer) (Answer, folders.Folder, folders.Abilities, error) {
	folder, abilities, err := p.place(f)
	if errors.Is(err, ErrNotFound) && f.Saved() && p.readableInThread(f) == nil {
		f.ObservationID, f.FolderID, f.observationHidden = "", "", true
		return f, folders.Folder{}, folders.Abilities{View: true}, nil
	}
	if errors.Is(err, ErrNotFound) {
		if proposed, proposedErr := p.proposed(f); proposedErr != nil || proposed {
			f.observationHidden = f.Saved()
			f.ObservationID, f.FolderID = "", ""
			return f, folders.Folder{}, folders.Abilities{View: true}, proposedErr
		}
	}
	if errors.Is(err, ErrNotFound) && !f.Saved() && p.by.Superuser() {
		purged, purgedErr := p.purged(f.DashboardID)
		if purgedErr != nil {
			return f, folder, abilities, purgedErr
		}
		if purged {
			f.dashboardPurged = true
			return f, folders.Folder{}, folders.Abilities{View: true}, nil
		}
	}
	return f, folder, abilities, err
}

func (p page) proposed(f Answer) (bool, error) {
	if f.AgentRequestID == "" || f.Restricted && !p.by.Role.AtLeast(auth.RoleAdmin) {
		return false, nil
	}
	run, err := db.ParseUUID(f.AgentRequestID)
	if err != nil {
		return false, err
	}
	open, err := p.proposals()
	return open[run], err
}

func (p page) readableUnsaved(f Answer) error {
	if !isRequester(p.by, f) && !p.by.Superuser() {
		return p.readableInThread(f)
	}
	if f.DashboardID == "" {
		return nil
	}
	_, err := p.dashboard(f.DashboardID)
	return err
}

func (p page) readableInThread(f Answer) error {
	if !p.threads()[f.SharedIn] {
		return ErrNotFound
	}
	return nil
}
