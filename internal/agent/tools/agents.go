package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/paging"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameListAgents      = "list_agents"
	nameSetAgentRunWait = "set_agent_run_wait"

	defaultListAgents = 20
	maxListAgents     = 50

	descListAgents = "List every agent this key can see: Observer, custom agents, the user's connected agents, service accounts that take runs and A2A agents. Each has its kind, owner, state, last run and this month's spend in US dollars (null when its finished runs have no recorded cost; month_unpriced_runs counts them). A custom agent whose observation this key cannot view comes without its last run, spend, budget and what its triggers watch. Filter by kind, owner (a user's id), state and q, text in the name. Page with next_cursor; total_count is how many match, whatever the page."

	descSetAgentRunWait = "Set how many hours a run waits for an outside agent to take it, 1 to 168; it applies at once to the runs that already wait. The user who connected an agent sets it for that agent, and an Admin for a service account. Observer, a custom agent, an A2A agent and an agent the caller may not change answer not_found; an Admin sets an A2A agent's wait on its page in the web app. list_agents gives each agent's id and its run_wait_hours."

	schemaSetAgentRunWait = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"The agent's id, from list_agents."},` +
		`"run_wait_hours":{"type":"integer","minimum":1,"maximum":168,"description":"Hours a run waits for the agent, up to a week."}},"required":["id","run_wait_hours"],"additionalProperties":false}`

	schemaListAgents = `{"type":"object","properties":{` +
		`"kind":{"type":"string","enum":["builtin","custom","mcp","service_account","a2a"],"description":"Only agents of this kind."},` +
		`"owner":{"type":"string","format":"uuid","description":"Only agents this user or service account owns."},` +
		`"state":{"type":"string","enum":["active","paused","paused_budget","paused_admin","stopped_lost_access","unreachable"],"description":"Only agents in this state."},` +
		`"q":{"type":"string","minLength":1,"maxLength":200,"description":"Only agents whose name contains this text, ignoring case."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":50,"description":"Agents per page. Default 20."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"additionalProperties":false}`
)

var errAgentListNotConfigured = errors.New("the agent list is not configured")

type AgentLister interface {
	List(ctx context.Context, caller auth.Principal, f agentsview.Filter, window httpapi.OffsetPage) (agentsview.Listing, error)
	SetRunWait(ctx context.Context, caller auth.Principal, wait agentsview.RunWait) error
}

func init() { registerEntries((*Registry).agentListEntries) }

func (r *Registry) agentListEntries() []entry {
	return []entry{
		{Tool{Name: nameListAgents, Description: descListAgents, InputSchema: json.RawMessage(schemaListAgents), ReadOnly: true, MinRole: auth.RoleViewer}, r.listAgents},
		{Tool{Name: nameSetAgentRunWait, Description: descSetAgentRunWait, InputSchema: json.RawMessage(schemaSetAgentRunWait), MinRole: auth.RoleViewer, UserOnly: true}, r.setAgentRunWait},
	}
}

type listAgentsInput struct {
	Kind   string  `json:"kind"`
	Owner  string  `json:"owner"`
	State  string  `json:"state"`
	Q      *string `json:"q"`
	Limit  *int    `json:"limit"`
	Cursor string  `json:"cursor"`
}

type agentListOut struct {
	Agents     []agentsview.AgentJSON `json:"agents"`
	NextCursor *string                `json:"next_cursor"`
	TotalCount int                    `json:"total_count"`
}

func (r *Registry) listAgents(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.AgentList == nil {
		return Result{}, errAgentListNotConfigured
	}
	var in listAgentsInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	limit, res, ok := boundedInt(in.Limit, defaultListAgents, 1, maxListAgents, "limit")
	if !ok {
		return res, nil
	}
	if res, ok = checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return res, nil
	}
	filter := agentsview.Filter{Kind: in.Kind, State: in.State}
	if in.Q != nil {
		q, err := revisions.CheckQuery(*in.Q)
		if err != nil {
			return invalid("%s", err.Error()), nil
		}
		filter.Query = q
	}
	if in.Owner != "" {
		owner, err := db.ParseUUID(in.Owner)
		if err != nil {
			return invalid("owner must be a UUID"), nil
		}
		filter.Owner = owner
	}
	principal, _ := auth.FromContext(ctx)
	for {
		window, err := paging.WindowOf(paging.Request{Limit: limit, Cursor: in.Cursor})
		if err != nil {
			return invalid("cursor is not valid"), nil
		}
		listing, err := r.deps.AgentList.List(ctx, principal, filter, window)
		if errors.Is(err, agentsview.ErrInvalidFilter) {
			return invalid("kind or state is not valid"), nil
		}
		if err != nil {
			return Result{}, err
		}
		out := agentListOut{Agents: listing.Agents, NextCursor: listing.NextCursor, TotalCount: listing.TotalCount}
		kept, cut := fit(out.Agents, listBudget-jsonSize(agentListOut{Agents: []agentsview.AgentJSON{}, NextCursor: out.NextCursor, TotalCount: out.TotalCount}))
		if !cut || len(listing.Agents) == 1 {
			return success("Listed "+plural(len(listing.Agents), "agent", "agents"), out), nil
		}
		limit = max(len(kept), 1)
	}
}

type agentRunWait struct {
	ID           string `json:"id"`
	RunWaitHours int    `json:"run_wait_hours"`
}

func (r *Registry) setAgentRunWait(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.AgentList == nil {
		return Result{}, errAgentListNotConfigured
	}
	var in agentRunWait
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return invalid("id must be a UUID"), nil
	}
	principal, _ := auth.FromContext(ctx)
	if principal.Kind != auth.KindUser {
		return toolError(codeUserSessionRequired, "only a signed-in user sets how long runs wait for an agent; service-account keys cannot"), nil
	}
	switch err := r.deps.AgentList.SetRunWait(ctx, principal, agentsview.RunWait{AgentID: id, Hours: in.RunWaitHours, OverMCP: true}); {
	case errors.Is(err, agentsview.ErrRunWaitRange):
		return invalid("%s", err.Error()), nil
	case errors.Is(err, agentsview.ErrAgentNotChangeable):
		return toolError(codeNotFound, err.Error()+" over MCP; an A2A agent's wait is changed only by an Admin, on its page in the web app"), nil
	case err != nil:
		return Result{}, err
	}
	return success("Runs wait "+plural(in.RunWaitHours, "hour", "hours")+" for agent "+id.String(), agentRunWait{ID: id.String(), RunWaitHours: in.RunWaitHours}), nil
}
