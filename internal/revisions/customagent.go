package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

type CustomAgentRefusal struct{ Message string }

func (e *CustomAgentRefusal) Error() string { return e.Message }

type CustomAgents interface {
	Admit(ctx context.Context, agent AgentScope, by auth.Principal) error
	RunEnded(ctx context.Context, q *dbsqlc.Queries, run Run) error
}

func (s *Service) CustomAgentsWith(g CustomAgents) {
	s.customAgents = g
}

const customAgentRefusedCode = "custom_agent_refused"

func (s *Service) admitCustomAgent(ctx context.Context, row Run, requester auth.Principal) (refused *outcome, retry error) {
	agent := decodeScope(row.Input.Scope).Agent
	if agent == nil || s.customAgents == nil {
		return nil, nil
	}
	started, err := s.db.Queries().RunKeptASession(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("read whether the run has started: %w", err)
	}
	agent.Started = started
	err = s.customAgents.Admit(ctx, *agent, requester)
	var refusal *CustomAgentRefusal
	switch {
	case errors.As(err, &refusal):
		return &outcome{message: refusal.Message, code: customAgentRefusedCode, failure: FailureRequesterForbidden}, nil
	case err != nil:
		return nil, err
	}
	return nil, nil
}

type CustomAgentRun struct {
	ID          string
	State       State
	CreatedAt   time.Time
	FinishedAt  *time.Time
	FailureCode string
}

func (s *Service) CustomAgentRuns(ctx context.Context, agentID string, limit int) ([]CustomAgentRun, error) {
	agent, err := db.ParseUUID(agentID)
	if err != nil {
		return nil, fmt.Errorf("custom agent id: %w", err)
	}
	rows, err := s.db.Queries().ListCustomAgentRuns(ctx, dbsqlc.ListCustomAgentRunsParams{AgentID: agent, RowLimit: httpapi.Int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list the runs of a custom agent: %w", err)
	}
	out := make([]CustomAgentRun, len(rows))
	for i, row := range rows {
		out[i] = CustomAgentRun{ID: row.ID.String(), State: State(row.State), CreatedAt: row.CreatedAt.Time, FinishedAt: optionalTime(row.FinishedAt), FailureCode: row.FailureCode.String}
	}
	return out, nil
}
