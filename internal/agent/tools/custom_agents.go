package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
)

const (
	nameListCustomAgents  = "list_custom_agents"
	nameGetCustomAgent    = "get_custom_agent"
	nameCreateCustomAgent = "create_custom_agent"
	nameUpdateCustomAgent = "update_custom_agent"
	namePauseCustomAgent  = "pause_custom_agent"
	nameResumeCustomAgent = "resume_custom_agent"
	nameRunCustomAgent    = "run_custom_agent"
	nameListAgentVersions = "list_agent_versions"

	codeA2AAgentAdminOnly = "a2a_agent_admin_only"

	defaultListCustomAgents = 20
	maxListCustomAgents     = 50

	descListCustomAgents  = "List every custom agent and the A2A agents this key can see, most recently changed first, optionally in one state. Each has its owner and state; its instructions, scope, tool list, model and observation_id are left out when this key neither owns the agent nor can view its observation. Page with next_cursor; total_count is how many match, whatever the page."
	descGetCustomAgent    = "Read one custom agent with its last runs (for its owner and Admins). A key that cannot view its observation reads its name, owner, state and what may be done with it. Get the id from list_custom_agents."
	descCreateCustomAgent = "Save an agent that watches part of your data. It runs when someone calls run_custom_agent or presses Run now, and when one of its triggers fires. This key owns it. Saving makes its one observation, where its findings land. tools lists what its runs may call besides save_answer, note_hypotheses, list_more_tools, react, unreact and whats_changed: read tools such as query_range or log_patterns, each of which you may call yourself. An empty datasource_uids and folder_ids leave a run free to read all you can read. Pass triggers to save its event, rule and schedule triggers in the same step, all or nothing. Returns the agent with its observation_id."
	descUpdateCustomAgent = "Change a custom agent: every field you send replaces the saved value whole (tools and the scope lists replace all their entries, so send every one to keep), and an empty model or effort clears it. Needs the agent's owner as an Editor, or an Admin. Returns the agent."
	descPauseCustomAgent  = "Pause an active custom agent so Run now is refused and a run already waiting for it ends as failed. Needs the agent's owner or an Admin."
	descResumeCustomAgent = "Resume a paused custom agent, or one stopped because its owner lost access once the owner can read its scope again. A paused_budget agent runs again when the month turns or its monthly_cap_usd is raised or turned off, and a paused_admin agent when an Admin resumes them all, so this is refused for both. Needs the agent's owner as an Editor, or an Admin."
	descRunCustomAgent    = "Run a custom agent now: starts an investigation as its owner with its instructions, scope, tool list, model and effort, and its finding lands in the agent's observation. Needs the agent's owner as an Editor, or an Admin, and the agent active and under its monthly budget; otherwise it says why and starts nothing. Returns the run's id, the chat_id of the agent's shared chat, which is read only, and the thread_id the run answers in; read it with get_run. To ask the agent a question instead, use open_chat and post_message. Needs a model set up on the server."

	descListAgentVersions = "List the changes made to a custom agent's definition (instructions, scope, tools, who is told, model, budget, triggers added or removed), newest first. Each has its version number, who made it and when, the fields that changed and the full definition before and after; version 1 is the agent as created, with no before. Pausing, resuming and switching a trigger are not versions. Page with next_cursor; total_count is how many there are. A version too long for one answer keeps only the changed fields in before and after, and then a clipped instructions with truncated true; the custom-agents versions route of the API has the full text. Needs the agent's owner, an Admin or a key that can view the agent's observation."

	propAgentID = `"id":{"type":"string","format":"uuid","description":"The custom agent, from list_custom_agents."}`

	propAgentFields = `"name":{"type":"string","minLength":1,"maxLength":120,"description":"Short name, unique ignoring case. Its observation is titled the same."},` +
		`"instructions":{"type":"string","minLength":1,"description":"What to watch and what is worth reporting. It is the prompt of every run."},` +
		`"datasource_uids":{"type":"array","maxItems":20,"items":{"type":"string","minLength":1},"description":"Datasources a run may read, from list_datasources. Empty for all the owner can read."},` +
		`"folder_ids":{"type":"array","maxItems":20,"items":{"type":"string","format":"uuid"},"description":"Folders whose dashboards and observations a run may read, from list_folders. Empty for all the owner can read."},` +
		`"tools":{"type":"array","maxItems":60,"items":{"type":"string","minLength":1},"description":"Tools a run may call besides save_answer, note_hypotheses, list_more_tools, react, unreact and whats_changed."},` +
		`"tell_user_ids":{"type":"array","maxItems":20,"items":{"type":"string","format":"uuid"},"description":"Users told in their inbox when a run that a trigger started reports a finding. A run started by hand tells no one."},` +
		`"tell_team_ids":{"type":"array","maxItems":20,"items":{"type":"string","format":"uuid"},"description":"User groups whose members are told in the same way."},` +
		`"model":{"type":"string","description":"A model{from_list_models}. Empty on an update clears it."},` +
		`"effort":{"type":"string","description":"An effort that model takes. Empty on an update clears it."},` +
		`"cost_cap_usd":{"type":["number","null"],"exclusiveMinimum":0,"maximum":10000,"description":"The most one run may cost in US dollars. Null, the default, for no limit. It may not exceed monthly_cap_usd."},` +
		`"monthly_cap_usd":{"type":["number","null"],"exclusiveMinimum":0,"maximum":100000,"description":"What its runs may cost in a calendar month (UTC) in US dollars. Default 50, null for no budget. Once it is spent the agent is paused_budget and starts no run until the month turns or you raise this; a run that has started finishes."}`

	schemaCreateCustomAgent = `{"type":"object","properties":{` + propAgentFields + `,` +
		`"triggers":{"type":"array","maxItems":20,"items":` + schemaTriggerItem + `,"description":"Triggers saved with the agent in one step: all or nothing. Each is checked like create_agent_trigger, and on a server with a real model provider each starts paused."},` +
		`"build_new":{"type":"boolean","description":"Pass the draft's build_new as it is: true when the draft was made although a custom agent already watches the same rule. Recorded on the create event."}},` +
		`"required":["name","instructions"],"additionalProperties":false}`
	schemaUpdateCustomAgent = `{"type":"object","properties":{` + propAgentID + `,` + propAgentFields + `},"required":["id"],"additionalProperties":false}`
	schemaCustomAgentID     = `{"type":"object","properties":{` + propAgentID + `},"required":["id"],"additionalProperties":false}`
	schemaListAgentVersions = `{"type":"object","properties":{` + propAgentID + `,` +
		`"limit":{"type":"integer","minimum":1,"maximum":50,"description":"Versions per page. Default 20."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"required":["id"],"additionalProperties":false}`
	schemaListCustomAgents = `{"type":"object","properties":{` +
		`"state":{"type":"string","enum":["active","paused","paused_budget","paused_admin","stopped_lost_access","unreachable"],"description":"Only agents in this state."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":50,"description":"Agents per page. Default 20."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"additionalProperties":false}`
)

var errCustomAgentsNotConfigured = errors.New("custom agents are not configured")

func init() { registerEntries((*Registry).customAgentEntries) }

func (r *Registry) customAgentEntries() []entry {
	return []entry{
		{Tool{Name: nameListCustomAgents, Description: descListCustomAgents, InputSchema: json.RawMessage(schemaListCustomAgents), ReadOnly: true, MinRole: auth.RoleViewer}, r.listCustomAgents},
		{Tool{Name: nameGetCustomAgent, Description: descGetCustomAgent, InputSchema: json.RawMessage(schemaCustomAgentID), ReadOnly: true, MinRole: auth.RoleViewer}, r.getCustomAgent},
		{Tool{Name: nameCreateCustomAgent, Description: descCreateCustomAgent, InputSchema: json.RawMessage(schemaCreateCustomAgent), MinRole: auth.RoleViewer}, r.createCustomAgent},
		{Tool{Name: nameUpdateCustomAgent, Description: descUpdateCustomAgent, InputSchema: json.RawMessage(schemaUpdateCustomAgent), Destructive: true, MinRole: auth.RoleViewer}, r.updateCustomAgent},
		{Tool{Name: namePauseCustomAgent, Description: descPauseCustomAgent, InputSchema: json.RawMessage(schemaCustomAgentID), MinRole: auth.RoleViewer}, r.pauseCustomAgent},
		{Tool{Name: nameResumeCustomAgent, Description: descResumeCustomAgent, InputSchema: json.RawMessage(schemaCustomAgentID), MinRole: auth.RoleViewer}, r.resumeCustomAgent},
		{Tool{Name: nameListAgentVersions, Description: descListAgentVersions, InputSchema: json.RawMessage(schemaListAgentVersions), ReadOnly: true, MinRole: auth.RoleViewer}, r.listAgentVersions},
		{Tool{Name: nameRunCustomAgent, Description: descRunCustomAgent, InputSchema: json.RawMessage(schemaCustomAgentID), MinRole: auth.RoleViewer}, r.runCustomAgent},
	}
}

type customAgentFields struct {
	Name           *string      `json:"name"`
	Instructions   *string      `json:"instructions"`
	DatasourceUIDs *[]string    `json:"datasource_uids"`
	FolderIDs      *[]string    `json:"folder_ids"`
	Tools          *[]string    `json:"tools"`
	TellUserIDs    *[]string    `json:"tell_user_ids"`
	TellTeamIDs    *[]string    `json:"tell_team_ids"`
	Model          *string      `json:"model"`
	Effort         *string      `json:"effort"`
	CostCapUSD     studio.Limit `json:"cost_cap_usd"`
	MonthlyCapUSD  studio.Limit `json:"monthly_cap_usd"`
}

type createCustomAgentInput struct {
	customAgentFields
	Triggers []studio.TriggerRequest `json:"triggers"`
	BuildNew bool                    `json:"build_new"`
}

type updateCustomAgentInput struct {
	ID string `json:"id"`
	customAgentFields
}

type customAgentIDInput struct {
	ID string `json:"id"`
}

type listCustomAgentsInput struct {
	State  string `json:"state"`
	Limit  *int   `json:"limit"`
	Cursor string `json:"cursor"`
}

type listAgentVersionsInput struct {
	ID     string `json:"id"`
	Limit  *int   `json:"limit"`
	Cursor string `json:"cursor"`
}

type agentVersionOut struct {
	studio.VersionJSON
	Before    map[string]any `json:"before"`
	After     map[string]any `json:"after"`
	Truncated bool           `json:"truncated,omitempty"`
}

type agentVersionsOut struct {
	Versions []agentVersionOut `json:"versions"`
	httpapi.Page
}

type customAgentListOut struct {
	CustomAgents []studio.AgentJSON `json:"custom_agents"`
	NextCursor   *string            `json:"next_cursor"`
	TotalCount   int                `json:"total_count"`
}

type customAgentStartedOut struct {
	RunID    string          `json:"run_id"`
	State    revisions.State `json:"state"`
	ChatID   string          `json:"chat_id"`
	ThreadID string          `json:"thread_id"`
}

func uuidList(field string, raw *[]string) (*[]pgtype.UUID, Result, bool) {
	if raw == nil {
		return nil, Result{}, true
	}
	out := make([]pgtype.UUID, len(*raw))
	for i, s := range *raw {
		id, err := db.ParseUUID(s)
		if err != nil {
			return nil, invalid("%s must hold UUIDs", field), false
		}
		out[i] = id
	}
	return &out, Result{}, true
}

func (f customAgentFields) patch() (studio.Patch, Result, bool) {
	p := studio.Patch{
		Name: f.Name, Instructions: f.Instructions, DatasourceUIDs: f.DatasourceUIDs, Tools: f.Tools,
		Model: f.Model, Effort: f.Effort, CostCapUSD: f.CostCapUSD, MonthlyCapUSD: f.MonthlyCapUSD,
	}
	var res Result
	var ok bool
	if p.FolderIDs, res, ok = uuidList("folder_ids", f.FolderIDs); !ok {
		return p, res, false
	}
	if p.TellUserIDs, res, ok = uuidList("tell_user_ids", f.TellUserIDs); !ok {
		return p, res, false
	}
	p.TellTeamIDs, res, ok = uuidList("tell_team_ids", f.TellTeamIDs)
	return p, res, ok
}

func (r *Registry) createCustomAgent(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in createCustomAgentInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if in.Name == nil || in.Instructions == nil {
		return invalid("name and instructions are required"), nil
	}
	p, res, ok := in.patch()
	if !ok {
		return res, nil
	}
	create := studio.Input{Name: *p.Name, Instructions: *p.Instructions, Model: p.Model, Effort: p.Effort, CostCapUSD: p.CostCapUSD, MonthlyCapUSD: p.MonthlyCapUSD, BuildNew: in.BuildNew}
	for _, t := range in.Triggers {
		create.Triggers = append(create.Triggers, t.Input())
	}
	if p.DatasourceUIDs != nil {
		create.DatasourceUIDs = *p.DatasourceUIDs
	}
	if p.Tools != nil {
		create.Tools = *p.Tools
	}
	if p.FolderIDs != nil {
		create.FolderIDs = *p.FolderIDs
	}
	if p.TellUserIDs != nil {
		create.TellUserIDs = *p.TellUserIDs
	}
	if p.TellTeamIDs != nil {
		create.TellTeamIDs = *p.TellTeamIDs
	}
	principal, _ := auth.FromContext(ctx)
	saved, err := r.deps.CustomAgents.Create(ctx, principal, create)
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	res = success("Custom agent "+saved.ID, studio.JSONOf(saved))
	res.Created = []string{saved.ID}
	return res, nil
}

func (r *Registry) updateCustomAgent(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in updateCustomAgentInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := customAgentID(in.ID)
	if !ok {
		return res, nil
	}
	p, res, ok := in.patch()
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	if res, refused, err := r.refuseA2A(ctx, principal, id); refused {
		return res, err
	}
	saved, err := r.deps.CustomAgents.Update(ctx, principal, id, p)
	if errors.Is(err, studio.ErrNothingChanged) {
		return invalid("give at least one field to change"), nil
	}
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	return success("Updated custom agent "+saved.ID, studio.JSONOf(saved)), nil
}

func customAgentID(raw string) (pgtype.UUID, Result, bool) {
	id, err := db.ParseUUID(raw)
	if err != nil {
		return id, invalid("id must be a custom agent id from list_custom_agents"), false
	}
	return id, Result{}, true
}

func (r *Registry) getCustomAgent(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in customAgentIDInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := customAgentID(in.ID)
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	saved, err := r.deps.CustomAgents.Get(ctx, principal, id)
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	return success("Read custom agent "+saved.ID, studio.JSONOf(saved)), nil
}

func (r *Registry) pauseCustomAgent(ctx context.Context, input json.RawMessage) (Result, error) {
	return r.moveCustomAgent(ctx, input, "Paused", func(s *studio.Service) customAgentMove { return s.Pause })
}

func (r *Registry) resumeCustomAgent(ctx context.Context, input json.RawMessage) (Result, error) {
	return r.moveCustomAgent(ctx, input, "Resumed", func(s *studio.Service) customAgentMove { return s.Resume })
}

type customAgentMove func(context.Context, auth.Principal, pgtype.UUID) (studio.Agent, error)

func (r *Registry) moveCustomAgent(ctx context.Context, input json.RawMessage, done string, pick func(*studio.Service) customAgentMove) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in customAgentIDInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := customAgentID(in.ID)
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	if res, refused, err := r.refuseA2A(ctx, principal, id); refused {
		return res, err
	}
	saved, err := pick(r.deps.CustomAgents)(ctx, principal, id)
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	return success(done+" custom agent "+saved.ID, studio.JSONOf(saved)), nil
}

func (r *Registry) refuseA2A(ctx context.Context, principal auth.Principal, id pgtype.UUID) (Result, bool, error) {
	saved, err := r.deps.CustomAgents.Get(ctx, principal, id)
	if err == nil && saved.DeletedAt != nil {
		err = studio.ErrNotFound
	}
	if err != nil {
		res, err := customAgentFailure(ctx, err)
		return res, true, err
	}
	if saved.Protocol != studio.ProtocolA2A {
		return Result{}, false, nil
	}
	return toolError(codeA2AAgentAdminOnly, saved.Name+" is an A2A agent; only an Admin changes, pauses or resumes one or its triggers, signed in or with an Admin service-account key"), true, nil
}

func (r *Registry) runCustomAgent(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in customAgentIDInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := customAgentID(in.ID)
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	started, err := r.deps.CustomAgents.RunNow(ctx, principal, id)
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	return success("Started run "+started.RunID+" of custom agent "+in.ID, customAgentStartedOut{RunID: started.RunID, State: started.State, ChatID: started.ChatID, ThreadID: started.ThreadID}), nil
}

func (r *Registry) listCustomAgents(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in listCustomAgentsInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	limit, res, ok := boundedInt(in.Limit, defaultListCustomAgents, 1, maxListCustomAgents, "limit")
	if !ok {
		return res, nil
	}
	if res, ok = checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	for {
		listing, err := r.deps.CustomAgents.List(ctx, principal, studio.ListFilter{State: studio.State(in.State)}, httpapi.PageRequest{Limit: limit, Cursor: in.Cursor})
		if err != nil {
			return customAgentFailure(ctx, err)
		}
		list := listing.Agents
		out := customAgentListOut{CustomAgents: make([]studio.AgentJSON, len(list)), TotalCount: listing.Total}
		for i, a := range list {
			out.CustomAgents[i] = studio.JSONOf(a)
		}
		if listing.NextCursor != "" {
			out.NextCursor = &listing.NextCursor
		}
		kept, cut := fit(out.CustomAgents, listBudget-jsonSize(customAgentListOut{CustomAgents: []studio.AgentJSON{}, NextCursor: out.NextCursor, TotalCount: out.TotalCount}))
		if !cut || len(list) == 1 {
			return success("Listed "+plural(len(list), "custom agent", "custom agents"), out), nil
		}
		limit = max(len(kept), 1)
	}
}

func (r *Registry) listAgentVersions(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in listAgentVersionsInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := customAgentID(in.ID)
	if !ok {
		return res, nil
	}
	limit, res, ok := boundedInt(in.Limit, defaultListCustomAgents, 1, maxListCustomAgents, "limit")
	if !ok {
		return res, nil
	}
	if res, ok = checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	for {
		listing, err := r.deps.CustomAgents.Versions(ctx, principal, id, httpapi.PageRequest{Limit: limit, Cursor: in.Cursor})
		if err != nil {
			return customAgentFailure(ctx, err)
		}
		body := studio.VersionsJSONOf(listing)
		out := agentVersionsOut{Versions: make([]agentVersionOut, len(body.Versions)), Page: body.Page}
		for i, v := range body.Versions {
			out.Versions[i] = shrinkAgentVersion(v, listBudget-versionEnvelopeBytes)
		}
		kept, cut := fit(out.Versions, listBudget-jsonSize(agentVersionsOut{Versions: []agentVersionOut{}, Page: out.Page}))
		if !cut || len(out.Versions) == 1 {
			return success("Listed "+plural(len(out.Versions), "version", "versions"), out), nil
		}
		limit = max(len(kept), 1)
	}
}

const versionEnvelopeBytes = 512

func definitionFields(d *studio.Definition) map[string]any {
	if d == nil {
		return nil
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func shrinkAgentVersion(v studio.VersionJSON, budget int) agentVersionOut {
	out := agentVersionOut{VersionJSON: v, Before: definitionFields(v.Before), After: definitionFields(v.After)}
	if jsonSize(out) <= budget {
		return out
	}
	for _, side := range []map[string]any{out.Before, out.After} {
		for field := range side {
			if !slices.Contains(v.Changed, field) {
				delete(side, field)
			}
		}
	}
	if jsonSize(out) <= budget {
		return out
	}
	out.Truncated = true
	for keep := longestInstructions(out); keep > 0 && jsonSize(out) > budget; {
		keep /= 2
		clipInstructions(out.Before, keep)
		clipInstructions(out.After, keep)
	}
	return out
}

func longestInstructions(v agentVersionOut) int {
	longest := 0
	for _, side := range []map[string]any{v.Before, v.After} {
		if text, ok := side["instructions"].(string); ok {
			longest = max(longest, utf8.RuneCountInString(text))
		}
	}
	return longest
}

func clipInstructions(side map[string]any, runes int) {
	if text, ok := side["instructions"].(string); ok {
		if r := []rune(text); len(r) > runes {
			side["instructions"] = string(r[:runes])
		}
	}
}

func customAgentFailure(ctx context.Context, err error) (Result, error) {
	var invalidInput *studio.InvalidInputError
	var refusal *lifecycle.Refusal
	switch {
	case errors.Is(err, studio.ErrNotFound):
		return toolError(codeNotFound, "custom agent not found"), nil
	case errors.Is(err, studio.ErrTriggerNotFound):
		return toolError(codeNotFound, "trigger not found"), nil
	case errors.Is(err, studio.ErrDraftNotFound):
		return toolError(codeNotFound, "draft not found"), nil
	case errors.Is(err, studio.ErrInvalidCursor):
		return invalid("cursor or state is not valid"), nil
	case errors.As(err, &refusal):
		return toolError(codeInvalidTransition, fmt.Sprintf("%s is not allowed while the %s is %s%s", refusal.Action, refusal.Machine, refusal.State, allowedNow(refusal.Allowed))), nil
	case errors.Is(err, folders.ErrForbidden), errors.Is(err, revisions.ErrForbidden):
		return forbiddenBy(err, forbidden.BodyOf(err).Message()), nil
	case errors.As(err, &invalidInput):
		return toolError(invalidInput.Code, invalidInput.Message), nil
	}
	if reply := revisions.StartReplyFor(err); reply.Status < 500 {
		return toolError(reply.Code, reply.Message), nil
	}
	return Result{}, err
}
