package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
)

var ErrForbidden = errors.New(forbidden.RoleMessage)

type RunTarget struct {
	Intent        Intent
	DashboardID   pgtype.UUID
	ObservationID pgtype.UUID
	Files         bool
	Private       bool
}

func (t RunTarget) needsCreate() bool {
	return !t.DashboardID.Valid && !t.ObservationID.Valid && !t.Files && !t.Private
}

func targetOf(row Run) RunTarget {
	return shapeOfRow(row).target()
}

func (r RunShape) target() RunTarget {
	switch {
	case r.Investigation && (r.ObservationID.Valid || !r.InChat):
		return RunTarget{Intent: r.Intent, DashboardID: r.DashboardID, ObservationID: r.ObservationID, Files: true}
	case r.Investigation:
		return RunTarget{Intent: r.Intent, DashboardID: r.DashboardID, ObservationID: r.SubjectID, Private: true}
	}
	return RunTarget{Intent: r.Intent, DashboardID: r.DashboardID, ObservationID: r.SubjectID}
}

func retryTarget(source Source, ran RunTarget) RunTarget {
	if source == SourceObservebase {
		return RunTarget{Intent: IntentAsk}
	}
	return ran
}

type runRule struct {
	target      RunTarget
	role        auth.Role
	canCreate   bool
	dashboard   folders.Abilities
	observation folders.Abilities
}

func runAllowed(r runRule) bool {
	t := r.target
	switch t.Intent {
	case IntentSuggest:
		return t.DashboardID.Valid && r.dashboard.Edit
	case IntentApply:
		return t.DashboardID.Valid && r.dashboard.Comment
	case IntentAsk:
	default:
		return false
	}
	if t.DashboardID.Valid && !r.dashboard.View {
		return false
	}
	switch {
	case t.Files:
		return r.role.AtLeast(auth.RoleEditor)
	case t.ObservationID.Valid:
		return r.observation.Comment
	case t.DashboardID.Valid:
		return r.dashboard.Comment
	case t.Private:
		return r.role.AtLeast(auth.RoleViewer)
	}
	return r.canCreate
}

func refusal(r runRule, folderTitle string) error {
	t := r.target
	switch {
	case t.Intent == IntentAsk && t.Files && !r.role.AtLeast(auth.RoleEditor):
		return forbidden.Need(ErrForbidden, forbidden.NeedsRole(string(auth.RoleEditor)))
	case t.Intent == IntentAsk && (t.Files || t.ObservationID.Valid && !t.DashboardID.Valid):
		return forbidden.Need(ErrForbidden, forbidden.NeedsAccess("comment", folderTitle))
	case t.DashboardID.Valid && t.Intent == IntentSuggest:
		return forbidden.Need(ErrForbidden, forbidden.NeedsAccess("edit", folderTitle))
	case t.DashboardID.Valid:
		return forbidden.Need(ErrForbidden, forbidden.NeedsAccess("comment", folderTitle))
	}
	return forbidden.Need(ErrForbidden, forbidden.NeedsAccess("edit", ""))
}

const requesterForbiddenMessage = "the user or key that asked no longer has access to change this dashboard"

func (s *Service) CheckRun(ctx context.Context, target RunTarget, by auth.Principal) error {
	return s.checkRun(ctx, target, by)
}

func (s *Service) checkRun(ctx context.Context, target RunTarget, caller auth.Principal) error {
	by := caller.Delegated()
	rule := runRule{target: target, role: by.Role}
	title, starter := "", false
	if target.DashboardID.Valid {
		access, err := s.dashboardAccess(ctx, target.DashboardID, by)
		if err != nil {
			return err
		}
		rule.dashboard, title = access.Abilities, access.Folder.Title
		starter = access.Provisioned && target.Intent != IntentAsk
	}
	if target.Intent == IntentAsk && target.ObservationID.Valid && !target.Files {
		folder, abilities, err := s.observationAccess(ctx, target.ObservationID, by)
		if err != nil {
			return err
		}
		rule.observation, title = abilities, folder.Title
	}
	if target.needsCreate() {
		levels, err := s.access.Levels(ctx, by)
		switch {
		case errors.Is(err, folders.ErrForbidden):
			return ErrForbidden
		case err != nil:
			return err
		}
		rule.canCreate = levels.CanCreate()
	}
	switch {
	case !runAllowed(rule):
		return refusal(rule, title)
	case starter:
		return folders.ErrProvisioned
	}
	return nil
}

func (s *Service) dashboardAccess(ctx context.Context, dashboardID pgtype.UUID, by auth.Principal) (folders.DashboardAccess, error) {
	access, err := s.access.Dashboard(ctx, by, dashboardID)
	switch {
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess):
		return folders.DashboardAccess{}, ErrDashboardNotFound
	case errors.Is(err, folders.ErrForbidden):
		return folders.DashboardAccess{}, ErrForbidden
	case err != nil:
		return folders.DashboardAccess{}, err
	case !access.Abilities.View:
		return folders.DashboardAccess{}, ErrForbidden
	}
	return access, nil
}

func (s *Service) observationAccess(ctx context.Context, observationID pgtype.UUID, by auth.Principal) (folders.Folder, folders.Abilities, error) {
	observation, err := s.db.Queries().ObservationByID(ctx, observationID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return folders.Folder{}, folders.Abilities{}, ErrObservationNotFound
	case err != nil:
		return folders.Folder{}, folders.Abilities{}, fmt.Errorf("read the run's observation: %w", err)
	}
	folder, abilities, err := s.access.Folder(ctx, by, observation.FolderID)
	switch {
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess):
		return folders.Folder{}, folders.Abilities{}, ErrObservationNotFound
	case errors.Is(err, folders.ErrForbidden):
		return folders.Folder{}, folders.Abilities{}, ErrForbidden
	case err != nil:
		return folders.Folder{}, folders.Abilities{}, err
	case !abilities.View:
		return folders.Folder{}, folders.Abilities{}, ErrObservationNotFound
	}
	return folder, abilities, nil
}

func (s *Service) mayComment(ctx context.Context, observationID pgtype.UUID, by auth.Principal) (bool, error) {
	_, abilities, err := s.observationAccess(ctx, observationID, by)
	switch {
	case errors.Is(err, ErrObservationNotFound), errors.Is(err, ErrForbidden):
		return false, nil
	case err != nil:
		return false, err
	}
	return abilities.Comment, nil
}

func (s *Service) checkVisible(ctx context.Context, dashboardID pgtype.UUID, by auth.Principal) error {
	if !dashboardID.Valid {
		return nil
	}
	_, err := s.access.Dashboard(ctx, by, dashboardID)
	if errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrNoAccess) || errors.Is(err, folders.ErrForbidden) {
		return ErrRequestNotFound
	}
	return err
}

func (s *Service) visibleObservations(ctx context.Context, by auth.Principal, runs map[pgtype.UUID]Run) (map[pgtype.UUID]bool, error) {
	var ids []pgtype.UUID
	for _, run := range runs {
		for _, id := range []pgtype.UUID{run.ObservationID, run.Input.SubjectObservationID} {
			if id.Valid {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	levels, err := s.access.Levels(ctx, by)
	if errors.Is(err, folders.ErrForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	observations, err := s.db.Queries().FoldersOfObservations(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the folders of the runs' observations: %w", err)
	}
	visible := make(map[pgtype.UUID]bool, len(observations))
	for _, observation := range observations {
		visible[observation.ID] = levels.Of(observation.FolderID).View
	}
	return visible, nil
}

func (s *Service) CheckChatAsk(ctx context.Context, by auth.Principal, dashboardID, observationID pgtype.UUID) error {
	return s.checkRun(ctx, RunTarget{Intent: IntentAsk, DashboardID: dashboardID, ObservationID: observationID, Private: true}, by)
}
