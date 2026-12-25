package actionrequests

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
)

func (s *Service) ProposeAction(ctx context.Context, by auth.Principal, p tools.ActionProposal) (tools.ActionRequest, error) {
	request, err := s.Propose(ctx, by, Proposal(p))
	if err != nil {
		return tools.ActionRequest{}, err
	}
	return forAgent(request), nil
}

func (s *Service) ActionRequest(ctx context.Context, by auth.Principal, id pgtype.UUID) (tools.ActionRequest, error) {
	request, err := s.Get(ctx, by, id)
	if err != nil {
		return tools.ActionRequest{}, err
	}
	datasource.NoteRead(ctx, request.Action.Audience)
	return forAgent(request), nil
}

func forAgent(r Request) tools.ActionRequest {
	out := tools.ActionRequest{
		ID: r.ID, State: string(r.State), Meaning: Machine.Meaning[r.State], Source: r.Action.SourceUID, Tool: r.Action.Tool,
		Arguments: r.Action.Arguments, Logged: r.Action.LoggedArguments(), Reason: r.Reason, ExpiresAt: r.ExpiresAt, Failure: r.Failure, Result: r.Result, ResultCut: r.ResultCut,
	}
	if r.DecidedBy != nil {
		out.DecidedBy = r.DecidedBy.Name
	}
	return out
}
