package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/studio"
)

const (
	nameListAgentTriggers    = "list_agent_triggers"
	nameCreateAgentTrigger   = "create_agent_trigger"
	nameUpdateAgentTrigger   = "update_agent_trigger"
	nameBacktestAgentTrigger = "backtest_agent_trigger"
	nameListAgentWakes       = "list_agent_wakes"

	descListAgentTriggers    = "List the triggers of a custom agent: events, rules and schedules that wake it. Each has its filter, state (active or paused), cooldown, last firing and, for a rule, its rule_status (ok, pending, firing, no_data or error; no_data and error never wake the agent). A key that cannot view the agent's observation reads each trigger's kind and a schedule's times only."
	descCreateAgentTrigger   = "Add a trigger that wakes a custom agent as its owner, through the same run as run_custom_agent. kind event: activity of the given event types, optionally on one dashboard, folder or observation the owner can see, or of one alert rule. kind rule: one signal of one service on a Prometheus datasource, held for hold_seconds past the threshold. kind schedule: at the times of cron in time_zone. The agent's own writes never wake it, a cooldown follows every wake, and a wake the agent cannot take (paused, over budget, owner lost access or is below Editor) is recorded and shown instead of run. On a server with a real model provider a new trigger starts paused until update_agent_trigger sets it active. Needs the agent's owner as an Editor, or an Admin. Use backtest_agent_trigger first to see how often it would have woken."
	descUpdateAgentTrigger   = "Change a trigger: send event, rule or schedule to replace that filter whole, cooldown_seconds, or state active or paused. A changed filter or a resume restarts it: an event trigger reads from now on and a rule goes back to ok. Needs the agent's owner as an Editor, or an Admin."
	descBacktestAgentTrigger = "Replay a draft trigger over the last window_seconds (default 7 days, 1 hour to 30 days) and save nothing; a rule's from is where its series starts when that is later. A rule reads one bounded series as the owner and replays its hold time and cooldown; an event trigger counts matching events the owner can see. Returns how many times it would have woken the agent and an estimate of the model spend, and its upper bound when the agent has a budget per run. Send id to test a trigger on a custom agent (needs its owner as an Editor, or an Admin), or send datasource_uids and cost_cap_usd instead of id to test a trigger for an agent that is not saved yet, as the caller (needs an Editor); that form has no estimate."
	descListAgentWakes       = "List when triggers woke a custom agent and when a wake was refused and why (paused, over budget, owner lost access or is below Editor, cooldown, duplicate or the hop limit of 3), newest first. Page with next_cursor."

	propTriggerFilters = `"event":{"type":"object","properties":{` +
		`"types":{"type":"array","minItems":1,"maxItems":20,"items":{"type":"string"},"description":"Activity event types such as dashboard.version_created or observation.block_added."},` +
		`"dashboard_id":{"type":"string","format":"uuid"},"folder_id":{"type":"string","format":"uuid"},"observation_id":{"type":"string","format":"uuid"},` +
		`"alert_rule_id":{"type":"string","format":"uuid","description":"Only alerts of this alert rule; the types can then only be alert.opened and alert.resolved."}},"required":["types"],"additionalProperties":false},` +
		`"rule":{"type":"object","properties":{` +
		`"datasource_uid":{"type":"string","description":"A Prometheus datasource from list_datasources that holds span metrics, and one of the agent's datasources."},` +
		`"signal":{"type":"string","enum":["error_rate","p95_latency_ms","request_rate"]},` +
		`"service":{"type":"string","description":"One service name."},` +
		`"comparison":{"type":"string","enum":["above","below"]},"threshold":{"type":"number","description":"In the signal's unit: error_rate a percent (2 means 2%), p95_latency_ms milliseconds, request_rate requests per second."},` +
		`"hold_seconds":{"type":"integer","minimum":0,"maximum":21600,"description":"How long the signal must stay past the threshold. Default 0."},` +
		`"interval_seconds":{"type":"integer","minimum":60,"description":"How often it is read. Default 60."}},"required":["datasource_uid","signal","service","comparison","threshold"],"additionalProperties":false},` +
		`"schedule":{"type":"object","description":"cron with time_zone, such as {\"cron\":\"0 2 * * *\",\"time_zone\":\"Asia/Kolkata\"} for every night at 02:00.","properties":{` +
		`"cron":{"type":"string","minLength":1,"maxLength":200,"description":"Five fields: minute, hour, day of month, month, day of week. Names, ranges, lists and steps work, and so do @hourly, @daily, @weekly and @monthly. No seconds and no time zone inside."},` +
		`"time_zone":{"type":"string","minLength":1,"maxLength":64,"description":"The IANA time zone of cron. Use the user's own when they name none."},` +
		`"interval_seconds":{"type":"integer","minimum":60,"description":"Only to keep a schedule that already has it; it excludes cron and time_zone."}},"additionalProperties":false},` +
		`"cooldown_seconds":{"type":"integer","minimum":0,"maximum":604800,"description":"Quiet time after a wake. Default 1800 (0 for a schedule). For alert events it counts for each alert, and alerts wake the agent at most 10 times within one cooldown, or within 10 minutes when it is shorter."},` +
		`"state":{"type":"string","enum":["active","paused"]}`

	schemaTriggerItem          = `{"type":"object","properties":{"kind":{"type":"string","enum":["event","rule","schedule"]},` + propTriggerFilters + `},"required":["kind"],"additionalProperties":false}`
	schemaCreateAgentTrigger   = `{"type":"object","properties":{` + propAgentID + `,"kind":{"type":"string","enum":["event","rule","schedule"]},` + propTriggerFilters + `},"required":["id","kind"],"additionalProperties":false}`
	schemaBacktestAgentTrigger = `{"type":"object","properties":{"id":{"type":"string","format":"uuid","description":"A custom agent from list_custom_agents. Leave out to test a trigger for an agent that is not saved yet."},` +
		`"datasource_uids":{"type":"array","maxItems":20,"items":{"type":"string"},"description":"Without id: the datasources the unsaved agent would read. A rule must name one of them."},` +
		`"cost_cap_usd":{"type":"number","exclusiveMinimum":0,"description":"Without id: the unsaved agent's budget per run, for the upper bound. Leave out when it has none; the answer then has no upper bound."},` +
		`"window_seconds":{"type":"integer","minimum":3600,"maximum":2592000,"description":"How far back to replay, in seconds. Default 604800 (7 days)."},` +
		`"kind":{"type":"string","enum":["event","rule","schedule"]},` + propTriggerFilters + `},"required":["kind"],"additionalProperties":false}`
	schemaUpdateAgentTrigger = `{"type":"object","properties":{` + propAgentID + `,"trigger_id":{"type":"string","format":"uuid","description":"From list_agent_triggers."},` + propTriggerFilters + `},"required":["id","trigger_id"],"additionalProperties":false}`
	schemaListAgentWakes     = `{"type":"object","properties":{` + propAgentID + `,` +
		`"trigger_id":{"type":"string","format":"uuid","description":"Only this trigger's wakes."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":50,"description":"Wakes per page. Default 20."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"required":["id"],"additionalProperties":false}`
)

func init() { registerEntries((*Registry).agentTriggerEntries) }

func (r *Registry) agentTriggerEntries() []entry {
	return []entry{
		{Tool{Name: nameListAgentTriggers, Description: descListAgentTriggers, InputSchema: json.RawMessage(schemaCustomAgentID), ReadOnly: true, MinRole: auth.RoleViewer}, r.listAgentTriggers},
		{Tool{Name: nameCreateAgentTrigger, Description: descCreateAgentTrigger, InputSchema: json.RawMessage(schemaCreateAgentTrigger), MinRole: auth.RoleViewer}, r.createAgentTrigger},
		{Tool{Name: nameUpdateAgentTrigger, Description: descUpdateAgentTrigger, InputSchema: json.RawMessage(schemaUpdateAgentTrigger), Destructive: true, MinRole: auth.RoleViewer}, r.updateAgentTrigger},
		{Tool{Name: nameBacktestAgentTrigger, Description: descBacktestAgentTrigger, InputSchema: json.RawMessage(schemaBacktestAgentTrigger), ReadOnly: true, MinRole: auth.RoleViewer}, r.backtestAgentTrigger},
		{Tool{Name: nameListAgentWakes, Description: descListAgentWakes, InputSchema: json.RawMessage(schemaListAgentWakes), ReadOnly: true, MinRole: auth.RoleViewer}, r.listAgentWakes},
	}
}

type createAgentTriggerInput struct {
	ID string `json:"id"`
	studio.TriggerRequest
}

type updateAgentTriggerInput struct {
	ID        string `json:"id"`
	TriggerID string `json:"trigger_id"`
	studio.TriggerPatchRequest
}

type listAgentWakesInput struct {
	ID        string `json:"id"`
	TriggerID string `json:"trigger_id"`
	Limit     *int   `json:"limit"`
	Cursor    string `json:"cursor"`
}

type agentTriggersOut struct {
	Triggers []studio.TriggerJSON `json:"triggers"`
}

type agentWakesOut struct {
	Wakes      []studio.FiringJSON `json:"wakes"`
	NextCursor *string             `json:"next_cursor"`
}

func (r *Registry) listAgentTriggers(ctx context.Context, input json.RawMessage) (Result, error) {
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
	found, err := r.deps.CustomAgents.ListTriggers(ctx, principal, id)
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	out := agentTriggersOut{Triggers: make([]studio.TriggerJSON, len(found))}
	for i, t := range found {
		out.Triggers[i] = studio.TriggerJSONOf(t)
	}
	return success("Listed "+plural(len(found), "trigger", "triggers"), out), nil
}

func (r *Registry) createAgentTrigger(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in createAgentTriggerInput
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
	created, err := r.deps.CustomAgents.CreateTrigger(ctx, principal, id, in.Input())
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	res = success("Added trigger "+created.ID+" to custom agent "+in.ID, studio.TriggerJSONOf(created))
	res.Created = []string{created.ID}
	return res, nil
}

func (r *Registry) updateAgentTrigger(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in updateAgentTriggerInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := customAgentID(in.ID)
	if !ok {
		return res, nil
	}
	trigger, err := db.ParseUUID(in.TriggerID)
	if err != nil {
		return invalid("trigger_id must be a trigger id from list_agent_triggers"), nil
	}
	principal, _ := auth.FromContext(ctx)
	if res, refused, err := r.refuseA2A(ctx, principal, id); refused {
		return res, err
	}
	updated, err := r.deps.CustomAgents.UpdateTrigger(ctx, principal, id, trigger, in.Patch())
	if errors.Is(err, studio.ErrNothingChanged) {
		return invalid("give at least one field to change"), nil
	}
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	return success("Updated trigger "+updated.ID, studio.TriggerJSONOf(updated)), nil
}

type backtestAgentTriggerInput struct {
	createAgentTriggerInput
	DatasourceUIDs []string `json:"datasource_uids"`
	CostCapUSD     *float64 `json:"cost_cap_usd"`
	WindowSeconds  *int64   `json:"window_seconds"`
}

func (r *Registry) backtestAgentTrigger(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in backtestAgentTriggerInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	var window time.Duration
	if in.WindowSeconds != nil {
		parsed, ok := studio.BacktestWindowOf(strconv.FormatInt(*in.WindowSeconds, 10))
		if !ok {
			return invalid(studio.WindowProblem), nil
		}
		window = parsed
	}
	var result studio.Backtest
	var err error
	switch {
	case in.ID == "":
		result, err = r.deps.CustomAgents.BacktestDraft(ctx, principal, studio.DraftBacktestInput{Trigger: in.Input(), DatasourceUIDs: in.DatasourceUIDs, CostCapUSD: in.CostCapUSD, Window: window})
	case in.DatasourceUIDs != nil || in.CostCapUSD != nil:
		return invalid("send id for a custom agent, or datasource_uids and cost_cap_usd for one that is not saved yet, not both"), nil
	default:
		id, res, ok := customAgentID(in.ID)
		if !ok {
			return res, nil
		}
		result, err = r.deps.CustomAgents.Backtest(ctx, principal, id, in.Input(), window)
	}
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	return success("Replayed the draft trigger from "+httpapi.FormatTime(result.From), studio.BacktestJSONOf(result)), nil
}

func (r *Registry) listAgentWakes(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.CustomAgents == nil {
		return Result{}, errCustomAgentsNotConfigured
	}
	var in listAgentWakesInput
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
	var trigger *pgtype.UUID
	if in.TriggerID != "" {
		parsed, err := db.ParseUUID(in.TriggerID)
		if err != nil {
			return invalid("trigger_id must be a trigger id from list_agent_triggers"), nil
		}
		trigger = &parsed
	}
	principal, _ := auth.FromContext(ctx)
	found, next, err := r.deps.CustomAgents.Wakes(ctx, principal, id, trigger, in.Cursor, limit)
	if err != nil {
		return customAgentFailure(ctx, err)
	}
	out := agentWakesOut{Wakes: make([]studio.FiringJSON, len(found))}
	for i, f := range found {
		out.Wakes[i] = studio.FiringJSONOf(f)
	}
	if next != "" {
		out.NextCursor = &next
	}
	return success("Listed "+plural(len(found), "wake", "wakes"), out), nil
}
