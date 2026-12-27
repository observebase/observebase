package tools

import (
	"context"
	"fmt"
	"slices"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/studio"
)

func (r *Registry) changeBase(ctx context.Context, principal auth.Principal, in AgentDraftInput, previous *AgentDraft) (*studio.Base, *AgentDraft, error) {
	agentID, version, err := changeTarget(in, previous)
	if err != nil {
		return nil, nil, err
	}
	if agentID == "" {
		if version != nil {
			return nil, nil, invalidDraftf("base_version needs agent_id")
		}
		return nil, previous, nil
	}
	if in.BuildNew {
		return nil, nil, invalidDraftf("build_new is for a new agent, not a change to agent_id")
	}
	id, err := db.ParseUUID(agentID)
	if err != nil {
		return nil, nil, invalidDraftf("agent_id must be the id of a custom agent")
	}
	base, err := r.deps.CustomAgents.ChangeBase(ctx, principal, id)
	if err != nil {
		return nil, nil, err
	}
	if version != nil && *version != base.Agent.Version {
		return nil, nil, &studio.InvalidInputError{Code: studio.CodeVersionConflict, Message: fmt.Sprintf("%s moved from version %d to %d; draft the change again from version %d", base.Agent.Name, *version, base.Agent.Version, base.Agent.Version)}
	}
	if previous == nil {
		start := draftOf(base)
		previous = &start
	}
	return &base, previous, nil
}

func changeTarget(in AgentDraftInput, previous *AgentDraft) (string, *int, error) {
	agentID, version := in.AgentID, in.BaseVersion
	switch {
	case previous == nil:
		return agentID, version, nil
	case previous.Change == nil && agentID != "":
		return "", nil, invalidDraftf("previous is a draft of a new agent; leave it out to draft a change to agent_id")
	case previous.Change == nil:
		return agentID, version, nil
	case agentID != "" && agentID != previous.Change.AgentID:
		return "", nil, invalidDraftf("previous is a change to another custom agent than agent_id")
	case version != nil && *version != previous.Change.BaseVersion:
		return "", nil, &studio.InvalidInputError{Code: studio.CodeVersionConflict, Message: fmt.Sprintf("previous was drafted from version %d, not %d; draft the change again from the agent", previous.Change.BaseVersion, *version)}
	}
	return previous.Change.AgentID, &previous.Change.BaseVersion, nil
}

func draftOf(base studio.Base) AgentDraft {
	a := base.Agent
	triggers := make([]studio.TriggerRequest, len(base.Triggers))
	for i, t := range base.Triggers {
		triggers[i] = studio.TriggerRequestOf(t)
	}
	return AgentDraft{
		Name: a.Name, Instructions: a.Instructions,
		DatasourceUIDs: nonNilStrings(a.DatasourceUIDs), FolderIDs: nonNilStrings(a.FolderIDs), Tools: nonNilStrings(a.Tools),
		TellUserIDs: userIDs(a.Tell.Users), TellTeamIDs: userIDs(a.Tell.Teams), Model: a.Model, Effort: a.Effort,
		Triggers: triggers, CostCapUSD: studio.LimitOf(a.CostCapUSD), MonthlyCapUSD: studio.LimitOf(a.MonthlyCapUSD),
		ActsAs:   AgentActsAs{Kind: string(a.Owner.Kind), ID: a.Owner.ID, Name: a.Owner.Name},
		WritesTo: AgentWritesTo{ObservationTitle: a.Name},
		Changed:  []string{}, LeftOut: []string{},
	}
}

func changeDraft(draft AgentDraft, previous *AgentDraft, base studio.Base) (AgentDraftResult, error) {
	proposal := base.Propose(draft.input())
	if proposal.Change.Empty() {
		return AgentDraftResult{}, &CannotDraft{Reason: "This request changes nothing on " + base.Agent.Name + "."}
	}
	draft.Number = previous.Number + 1
	draft.Changed = changedFields(*previous, draft)
	if previous.Number == 0 {
		draft.Changed = slices.Clone(proposal.Fields)
	}
	draft.ActsAs = AgentActsAs{Kind: string(base.Agent.Owner.Kind), ID: base.Agent.Owner.ID, Name: base.Agent.Owner.Name}
	change := AgentChange{
		AgentID: base.Agent.ID, BaseVersion: proposal.Change.BaseVersion,
		FromVersion: proposal.Change.BaseVersion, ToVersion: proposal.Change.BaseVersion + 1, Rows: proposal.Rows,
		Fields: nonNilStrings(proposal.Fields), AddTriggers: []studio.TriggerRequest{}, RemoveTriggers: []string{},
	}
	for _, i := range proposal.Added {
		change.AddTriggers = append(change.AddTriggers, draft.Triggers[i])
	}
	for _, id := range proposal.Change.RemoveTriggers {
		change.RemoveTriggers = append(change.RemoveTriggers, id.String())
	}
	draft.Change = &change
	return AgentDraftResult{Draft: &draft, Existing: []ExistingAgent{}}, nil
}

func (r *Registry) checkDraft(ctx context.Context, principal auth.Principal, base *studio.Base, in studio.Input) error {
	if base == nil {
		return r.deps.CustomAgents.Check(ctx, principal, in)
	}
	self, err := db.ParseUUID(base.Agent.ID)
	if err != nil {
		return err
	}
	patch := base.Propose(in).Change
	in.Triggers = patch.AddTriggers
	if patch.Patch.TellUserIDs == nil {
		in.TellUserIDs = nil
	}
	if patch.Patch.TellTeamIDs == nil {
		in.TellTeamIDs = nil
	}
	if patch.Patch.Model == nil && patch.Patch.Effort == nil {
		in.Model, in.Effort = nil, nil
	}
	return r.deps.CustomAgents.CheckFor(ctx, principal, self, in)
}

func userIDs(users []studio.User) []string {
	ids := make([]string, len(users))
	for i, p := range users {
		ids[i] = p.ID
	}
	return ids
}
