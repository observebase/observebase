package tools

import (
	"context"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/studio"
)

func (r *Registry) StartAgentChange(ctx context.Context, agentID string) (AgentDraftResult, error) {
	if r.deps.CustomAgents == nil {
		return AgentDraftResult{}, errCustomAgentsNotConfigured
	}
	principal, _ := auth.FromContext(ctx)
	if !principal.Role.AtLeast(auth.RoleEditor) {
		return AgentDraftResult{}, r.deps.CustomAgents.Check(ctx, principal, studio.Input{})
	}
	id, err := db.ParseUUID(agentID)
	if err != nil {
		return AgentDraftResult{}, studio.ErrNotFound
	}
	base, err := r.deps.CustomAgents.ChangeBase(ctx, principal, id)
	if err != nil {
		return AgentDraftResult{}, err
	}
	draft := draftOf(base)
	draft.Number = 1
	draft.Change = &AgentChange{
		AgentID: base.Agent.ID, BaseVersion: base.Agent.Version,
		FromVersion: base.Agent.Version, ToVersion: base.Agent.Version + 1,
		Fields: []string{}, Rows: []studio.ChangeRow{}, AddTriggers: []studio.TriggerRequest{}, RemoveTriggers: []string{},
	}
	body, err := EncodeAgentDraft(draft)
	if err != nil {
		return AgentDraftResult{}, err
	}
	if draft.RunID, err = r.deps.CustomAgents.RecordDraft(ctx, principal, studio.NewDraft{AgentID: id, BaseVersion: base.Agent.Version, Body: body}); err != nil {
		return AgentDraftResult{}, err
	}
	return AgentDraftResult{
		Draft: &draft, Existing: []ExistingAgent{},
		WindowSeconds: int(studio.DefaultBacktestWindow / time.Second), Backtests: []DraftBacktest{},
	}, nil
}
