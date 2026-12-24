package claims

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

type RunAccess struct {
	Request   revisions.Request
	Mode      grantmode.Mode
	Agent     audit.Agent
	Workspace workspace.Workspace
}

func (s *Service) Authenticate(ctx context.Context, header string) (RunAccess, bool, error) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || !opaquetoken.Shaped(token, opaquetoken.RunTokenPrefix) {
		return RunAccess{}, false, nil
	}
	hash := opaquetoken.Hash(token)
	for _, w := range s.served.ToSearch(ctx) {
		inWorkspace := workspace.With(ctx, w)
		held, err := s.db.Queries().GetRunTokenRun(inWorkspace, hash)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return RunAccess{}, false, err
		}
		return s.accessOf(inWorkspace, w, held)
	}
	return RunAccess{}, false, nil
}

func (s *Service) accessOf(ctx context.Context, w workspace.Workspace, held dbsqlc.GetRunTokenRunRow) (RunAccess, bool, error) {
	run, err := revisions.LoadRun(ctx, s.db.Queries(), held.ID)
	if err != nil {
		return RunAccess{}, false, err
	}
	requester, err := s.runs.Requester(ctx, run)
	if errors.Is(err, auth.ErrPrincipalGone) {
		return RunAccess{}, false, nil
	}
	if err != nil {
		return RunAccess{}, false, err
	}
	req := revisions.RequestOf(run)
	req.RequestedBy = requester
	if revisions.AssigneeKind(run.AssignedKind) == revisions.AssignA2A {
		req.RequestedBy = actingAs(requester, held.AgentRole)
	}
	return RunAccess{Request: req, Mode: grantmode.Parse(held.GrantMode), Agent: revisions.AssignedAgent(run, held.AssigneeName), Workspace: w}, true, nil
}

func (s *Service) RecordStep(ctx context.Context, req revisions.Request, st revisions.Step) {
	s.steps.RecordStep(ctx, req, st)
}

func (s *Service) LinkEvidence(ctx context.Context, req revisions.Request, evidence []revisions.EvidenceQuery) {
	s.steps.LinkEvidence(ctx, req, evidence)
}

func actingAs(p auth.Principal, agentRole string) auth.Principal {
	role, ok := auth.ParseRole(agentRole)
	if !ok {
		role = auth.RoleViewer
	}
	if p.Role.AtLeast(role) {
		p.Role = role
	}
	return p
}
