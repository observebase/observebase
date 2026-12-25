package tools

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/observebase/observebase/internal/dashboards"
)

type wording struct{ replacer *strings.Replacer }

type variant struct {
	name  string
	tools []string
	mcp   map[string]string
	agent map[string]string
}

var variants = []variant{
	{name: "guide", tools: []string{nameCreateDashboard, nameUpdateDashboard, nameGetSpecGuide},
		mcp:   map[string]string{"{guide_first}": mcpGuideFirst, "{spec_guide_desc}": mcpSpecGuideDesc},
		agent: map[string]string{"{spec_guide_desc}": agentSpecGuideDesc}},
	{name: "folder", tools: []string{nameListObservations},
		mcp: map[string]string{"{observations_folder_prop}": propObservationsFolderID + ","}},
	{name: "run target", tools: []string{nameUpdateDashboard, nameUpdatePanels, nameGetPanels, namePinObservation},
		mcp: map[string]string{
			"{pin_dashboard_desc}": " dashboard_id defaults to the one the observation's run was about.",
			"{pin_dashboard_text}": "The dashboard to pin to. Default: the dashboard the observation's run was about.",
			"{pin_required}":       "",
			"{target_props}":       propDashID + "," + propParentVersion + ",",
			"{target_required}":    `"dashboard_id","parent_version",`,
			"{panels_required}":    `"dashboard_id",`,
			"{panels_dashboard}":   mcpPanelsDashboard,
		},
		agent: map[string]string{
			"{panels_dashboard}":   agentPanelsDashboard,
			"{pin_dashboard_desc}": " Send dashboard_id: inside a run a write names the dashboard it changes.",
			"{pin_dashboard_text}": "The dashboard to pin to. Required in a run.",
			"{pin_required}":       `,"dashboard_id"`,
		}},
	{name: "restricted titles", tools: []string{nameListDashboards, nameListFolders, nameListObservations},
		mcp: map[string]string{"{dashboards_restricted_prop}": "", "{folders_restricted_prop}": "", "{observations_restricted_prop}": ""},
		agent: map[string]string{
			"{dashboards_restricted_prop}":   agentDashboardsRestrictedProp + ",",
			"{folders_restricted_prop}":      agentFoldersRestrictedProp,
			"{observations_restricted_prop}": agentObservationsRestrictedProp + ",",
		}},
	{name: "left out", tools: []string{nameListChats, nameSaveSearch, nameUpdateSavedSearch, nameListThreads, nameListMentionable, nameGetRunBuild, nameCancelRun, nameRetryRun, namePinRun, nameUnpinRun, nameArchiveRun, nameUnarchiveRun, nameListDashboardHealth, namePublishRCA},
		mcp: map[string]string{
			"{chat_next_turn}":     ", and send its id as chat_id to start_run to ask the next turn",
			"{draft_query_writes}": "; draft_query writes one",
			"{or_draft_query}":     " or draft_query",
			"{new_comment}":        "open_thread",
			"{comment_writers}":    "open_thread or post_message",
			"{run_starter}":        "start_run, ",
			"{or_run_health}":      " or run_dashboard_health",
			"{public_link_maker}":  "; create_public_link makes one when your user asks for it",
		},
		agent: map[string]string{"{new_comment}": "a new comment", "{comment_writers}": "a comment", "{public_link_maker}": "; a user creates links"}},
	{name: "model list", tools: []string{nameStartRun, nameRerunRun, nameCreateCustomAgent, nameUpdateCustomAgent},
		mcp:   map[string]string{"{from_list_models}": " from list_models", "{comma_from_list_models}": ", from list_models"},
		agent: map[string]string{"{from_list_models}": " from list_models", "{comma_from_list_models}": ", from list_models"}},
	{name: "agent finding", tools: []string{nameSaveAnswer},
		mcp:   map[string]string{"{finding_agent_props}": "", "{cause_agent_props}": "", "{claim_figures_prop}": mcpClaimFiguresProp, "{checked_prop}": mcpCheckedProp},
		agent: map[string]string{"{finding_agent_props}": agentFindingProps, "{cause_agent_props}": agentCauseProps, "{claim_figures_prop}": agentClaimFiguresProp, "{checked_prop}": agentCheckedProp}},
	{name: "build", tools: []string{nameCreateDashboard, nameUpdateDashboard, nameUpdatePanels},
		mcp: map[string]string{"{upsert_max}": strconv.Itoa(dashboards.MaxUpsertPanels), "{layout_gridpos}": mcpLayoutGridPos},
		agent: map[string]string{
			"{build_note}":     agentBuildNote,
			"{build_props}":    agentBuildProps,
			"{row_prop}":       agentRowProp,
			"{upsert_max}":     "1",
			"{layout_gridpos}": agentLayoutGridPos,
		}},
}

func (v variant) placeholders() []string {
	keys := slices.Collect(maps.Keys(v.mcp))
	for key := range v.agent {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func surfaceWording(fills func(variant) map[string]string) wording {
	var pairs []string
	for _, v := range variants {
		for _, placeholder := range v.placeholders() {
			pairs = append(pairs, placeholder, fills(v)[placeholder])
		}
	}
	return wording{strings.NewReplacer(pairs...)}
}

var builtinAgentPlaceholders = []string{"{draft_query_writes}", "{or_draft_query}", "{from_list_models}", "{comma_from_list_models}"}

func withoutBuiltinAgent(fills func(variant) map[string]string) func(variant) map[string]string {
	return func(v variant) map[string]string {
		out := maps.Clone(fills(v))
		for _, placeholder := range builtinAgentPlaceholders {
			delete(out, placeholder)
		}
		return out
	}
}

var (
	mcpFills   = func(v variant) map[string]string { return v.mcp }
	agentFills = func(v variant) map[string]string { return v.agent }

	mcpWording      = surfaceWording(mcpFills)
	agentWording    = surfaceWording(agentFills)
	mcpWordingOff   = surfaceWording(withoutBuiltinAgent(mcpFills))
	agentWordingOff = surfaceWording(withoutBuiltinAgent(agentFills))
)

const (
	agentDashboardsRestrictedProp   = `"include_restricted":{"type":"boolean","description":"In an Admin's run, dashboards in folders only Admins can read are left out, except the built-in Audit dashboards, what this run is about and what is in the folders it writes to, and left_out says how many. True lists them too, and your answer then stays where only Admins read it. Refused when users who are not Admins read what this run writes."}`
	agentFoldersRestrictedProp      = `"include_restricted":{"type":"boolean","description":"In an Admin's run, folders only Admins can read are left out, except the built-in Audit folder and the folders this run writes to, and left_out says how many. True lists them too, and your answer then stays where only Admins read it. Refused when users who are not Admins read what this run writes."}`
	agentObservationsRestrictedProp = `"include_restricted":{"type":"boolean","description":"In an Admin's run, observations in folders only Admins can read are left out, except what this run is about and what is in the folders it writes to, and left_out says how many. True lists them too, and your answer then stays where only Admins read it. Refused when users who are not Admins read what this run writes."}`

	mcpGuideFirst = " Read get_spec_guide before your first save."

	mcpSpecGuideDesc = "Get the ObserveSpec authoring guide, JSON Schema and an example, in one result of up to 64 KiB. Read it once before your first create_dashboard or update_dashboard; every save is checked against them."

	agentSpecGuideDesc = "Get the ObserveSpec JSON Schema. The authoring guide and an example are already in your instructions; call this when a save is rejected with a schema issue you cannot fix from the guide, or before you set an option the guide does not show."

	mcpPanelsDashboard   = "Dashboard id from list_dashboards or a save result."
	agentPanelsDashboard = "Dashboard id; omit it to read the dashboard you are working on, your build included."

	agentBuildNote = " Each build save adds or changes exactly one panel; the server places it and keeps a sent w or h."

	agentBuildProps = `,"finish":{"type":"boolean","description":"Set on your last save. The build then becomes the dashboard's version."},"planned_panels":{"type":"integer","minimum":1,"maximum":200,"description":"How many panels you expect the finished dashboard to have, rows not counted. Send it with the first save of a new dashboard; resend it to change it."}`

	agentRowProp = `,"row":{"type":"object","additionalProperties":false,"required":["id","title"],"properties":{"id":{"type":"string","description":"Id of the row; a new id creates the row at the end of the dashboard."},"title":{"type":"string","minLength":1,"maxLength":200,"description":"Title for a new row; an existing row keeps its title."}},"description":"The row of the panel in upsert, or of the only panel in spec when you create the dashboard: a new panel is placed at the first free spot of that row, and an existing panel in another row moves there. Omit it for a panel above the first row."}`

	mcpLayoutGridPos   = "New position, with x, y, w and h."
	agentLayoutGridPos = "Size w and h, and the x and y you would like inside the panel's row; the server uses that spot only when it is free."
)

const serverInstructions = "Observebase stores each dashboard as an ObserveSpec JSON document and checks every save by running its queries. " +
	"Call get_spec_guide once before your first create_dashboard or update_dashboard; it returns the authoring guide, the JSON Schema and an example. " +
	"Work one panel at a time: take a datasource uid from list_datasources, find real names with list_metrics, list_labels, list_label_values, get_schema and sample_rows, " +
	"check the query with lint_query, and run it with query_range, or with query_instant for an instant query or a table. " +
	"Save a new dashboard with create_dashboard; list_folders gives a folder_id. " +
	"To change a dashboard, read it with get_dashboard, or only the panels you need with get_panels, and send just the change with update_panels; update_dashboard rewrites a whole dashboard. " +
	"Saves take the version you read as parent_version; a save on an older version merges when it changed other panels, and answers version_conflict naming the conflicts when it changed the same ones: read the latest version and apply your change again. " +
	"A save you may not make directly becomes a proposal for an Editor; list_proposals and get_proposal show it. " +
	"A save rejects panels whose queries fail or return no data and names them; fix only those and save again. " +
	"List tools page with next_offset or next_cursor. " +
	"For feedback, read list_threads, fix the dashboard, then post_message in the thread and resolve_thread with the version you saved. " +
	"list_dashboard_health names the panels that fail; fix them with update_panels."

const draftQueryInstruction = " To search logs, traces or metrics from a question, draft_query writes a checked query or trace filters for one datasource with at most two model calls; run a query with query_instant."

const ServerInstructions = serverInstructions + draftQueryInstruction

func (r *Registry) ServerInstructions() string {
	if r.deps.BuiltinAgentOff {
		return serverInstructions
	}
	return ServerInstructions
}

const missingSpec = "spec is required: the complete ObserveSpec document, written by the authoring guide"

func (t Tool) ForAgent() Tool {
	if t.AgentDescription != "" {
		t.Description = t.AgentDescription
	}
	if len(t.AgentInputSchema) > 0 {
		t.InputSchema = t.AgentInputSchema
	}
	return t
}

func (t Tool) ForRun(mode Mode, investigation, onAlert bool) Tool {
	t = t.ForAgent()
	if t.Name == nameSaveAnswer {
		return findingForRun(t, mode, investigation, onAlert)
	}
	return t
}

func (w wording) render(t Tool) (description string, schema json.RawMessage) {
	return w.replacer.Replace(t.Description), json.RawMessage(w.replacer.Replace(string(t.InputSchema)))
}
