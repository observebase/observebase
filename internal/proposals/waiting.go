package proposals

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

type PrincipalLoader func(ctx context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error)

type WaitingFor struct {
	Kind dashboards.Awaits
	User *Author
}

func (s *Service) LoadPrincipalsWith(load PrincipalLoader) {
	s.principals = load
}

func (s *Service) waitingFor(ctx context.Context, item Item, row dbsqlc.Proposal) (*WaitingFor, error) {
	if item.State != StateOpen {
		return nil, nil
	}
	if item.Awaits == dashboards.AwaitsRequester {
		author := item.Author
		return &WaitingFor{Kind: dashboards.AwaitsRequester, User: &author}, nil
	}
	w := &WaitingFor{Kind: dashboards.AwaitsEditors}
	if s.principals == nil {
		return w, nil
	}
	ids, err := s.db.Queries().ProposalEditorCandidates(ctx, dbsqlc.ProposalEditorCandidatesParams{AuthorID: row.AuthorID, DashboardID: row.DashboardID})
	if err != nil {
		return nil, fmt.Errorf("list the editors a proposal may wait for: %w", err)
	}
	w.User, err = firstEditor(ids, func(id pgtype.UUID) (Author, bool, error) {
		return s.canEdit(ctx, id, row.DashboardID)
	})
	return w, err
}

func (s *Service) canEdit(ctx context.Context, id, dashboardID pgtype.UUID) (Author, bool, error) {
	p, err := s.principals(ctx, auth.KindUser, id.String())
	if errors.Is(err, auth.ErrPrincipalGone) {
		return Author{}, false, nil
	}
	if err != nil {
		return Author{}, false, fmt.Errorf("load an editor of the dashboard: %w", err)
	}
	access, err := s.access.Dashboard(ctx, p, dashboardID)
	if errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrNoAccess) {
		return Author{}, false, nil
	}
	if err != nil {
		return Author{}, false, err
	}
	return Author{Kind: string(p.Kind), ID: p.ID, Name: p.Name}, access.Abilities.Edit, nil
}

func firstEditor(ids []pgtype.UUID, canEdit func(pgtype.UUID) (Author, bool, error)) (*Author, error) {
	for _, id := range ids {
		a, ok, err := canEdit(id)
		if err != nil {
			return nil, err
		}
		if ok {
			return &a, nil
		}
	}
	return nil, nil
}
