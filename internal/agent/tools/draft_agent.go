package tools

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/alertrules"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
)

//go:embed draft_agent_prompt.md
var draftAgentSystem string

const (
	nameDraftAgent       = "draft_agent"
	nameSubmitAgent      = "submit_agent"
	nameCannotDraftAgent = "cannot_draft_agent"

	CodeCannotDraft = "cannot_draft"

	maxAgentRequestRunes = 2000
	MaxPreviousBytes     = 128 << 10
	maxFactsLines        = 80
	maxFactBytes         = 160
	maxDraftJobBytes     = MaxPreviousBytes + 128<<10
	lastDraftTurnNote    = "\nThis is your last turn: call submit_agent with a fixed draft, or cannot_draft_agent."
	draftStillFails      = "The drafted agent still fails after one correction: "

	reasonNoAgent       = "The model did not return an agent."
	reasonAgentDeclined = "The model declined this request."
	reasonAgentCutOff   = "The model's answer was cut off."

	descSubmitAgent      = "Answer with the whole agent draft: name, instructions, datasources, folders, tools, triggers as real rules and both budgets."
	descCannotDraftAgent = "Answer that this request cannot become an agent, with one sentence saying why."

	descDraftAgent = "Draft a custom agent from a plain-language request and save nothing. " +
		"The server lists the datasources, folders and tools the caller can use, asks its model for an agent with a name, instructions, those datasources, triggers as real rules (a rule on a signal, an event or a schedule) and both budgets, " +
		"drops anything the caller cannot use and reports it in left_out, and checks the rest the way create_custom_agent will. " +
		"Send previous (the draft returned before) with the request as a change to get the next numbered draft. " +
		"When a custom agent the caller can view already watches the same rule on the same datasources, it returns existing and no draft; send build_new true to draft a new one anyway; the draft then carries build_new, so its revisions skip the check too, and create_custom_agent records the choice when you pass build_new on to it. " +
		"Send agent_id to draft a change to a custom agent you may edit: the request is the change, the draft starts from the agent, and its change names the fields that move, the triggers to add and the trigger ids to remove, against base_version. " +
		"The result backtests every trigger of a new draft, and the triggers a change adds, over the last window_seconds (default 7 days, 1 hour to 30 days, and no further back than a rule's datasource keeps data): backtests holds one entry per trigger_index of the draft's triggers with how often it would have woken the agent and its spend, or a problem when that trigger could not be replayed. A change's rows list each field it adds, removes or changes with its before and after values, from from_version to to_version. " +
		"Each attempt spends at most two of this server's model calls, one more than the check before it, and stops after 60 seconds; ending the call cancels it; a key may have 3 in flight and 60 questions an hour, counted with draft_query. " +
		"Save a draft with create_custom_agent, passing its fields (build_new included) as they are, and check its rules with backtest_agent_trigger first. Needs an Editor."

	propDraftAgentTrigger = `"triggers":{"type":"array","maxItems":20,"items":` + schemaTriggerItem + `}`

	schemaDraftAgent = `{"type":"object","properties":{` +
		`"request":{"type":"string","minLength":1,"maxLength":2000,"description":"What to watch and what is worth reporting, in plain language. With previous, the change to make."},` +
		`"previous":{"type":"object","description":"The draft returned before, to change; its number goes up by one."},` +
		`"build_new":{"type":"boolean","description":"Draft a new agent even when an existing one watches the same rule. The draft carries it into its revisions."},` +
		`"agent_id":{"type":"string","format":"uuid","description":"A custom agent to change instead of a new one; the draft starts from it."},` +
		`"base_version":{"type":"integer","minimum":1,"description":"With agent_id, the version the change starts from; a later version answers version_conflict."},` +
		`"time_zone":{"type":"string","maxLength":64,"description":"The user's IANA time zone, such as Asia/Kolkata, for a schedule whose request names no other. UTC when left out."},` +
		`"window_seconds":{"type":"integer","minimum":3600,"maximum":2592000,"description":"How far back to backtest the draft's new triggers, in seconds. Default 604800 (7 days)."}},` +
		`"required":["request"],"additionalProperties":false}`

	schemaSubmitAgent = `{"type":"object","properties":{` +
		`"name":{"type":"string","minLength":1,"maxLength":120},` +
		`"instructions":{"type":"string","minLength":1},` +
		`"datasource_uids":{"type":"array","maxItems":20,"items":{"type":"string"}},` +
		`"folder_ids":{"type":"array","maxItems":20,"items":{"type":"string"}},` +
		`"tools":{"type":"array","maxItems":60,"items":{"type":"string"}},` +
		propDraftAgentTrigger + `,` +
		`"cost_cap_usd":{"type":["number","null"],"exclusiveMinimum":0},` +
		`"monthly_cap_usd":{"type":["number","null"],"exclusiveMinimum":0},` +
		`"tell_requester":{"type":"boolean","description":"True when the request asks to be told, notified or alerted."}},` +
		`"required":["name","instructions"],"additionalProperties":false}`

	schemaCannotDraftAgent = `{"type":"object","properties":{"reason":{"type":"string","minLength":1,"maxLength":300}},"required":["reason"],"additionalProperties":false}`
)

type CannotDraft struct{ Reason string }

func (e *CannotDraft) Error() string { return e.Reason }

type AgentDraftInput struct {
	Request       string      `json:"request"`
	Previous      *AgentDraft `json:"previous"`
	BuildNew      bool        `json:"build_new"`
	AgentID       string      `json:"agent_id"`
	BaseVersion   *int        `json:"base_version"`
	TimeZone      string      `json:"time_zone"`
	WindowSeconds *int64      `json:"window_seconds"`
}

type AgentChange struct {
	AgentID        string                  `json:"agent_id"`
	BaseVersion    int                     `json:"base_version"`
	FromVersion    int                     `json:"from_version"`
	ToVersion      int                     `json:"to_version"`
	Fields         []string                `json:"fields"`
	Rows           []studio.ChangeRow      `json:"rows"`
	AddTriggers    []studio.TriggerRequest `json:"add_triggers"`
	RemoveTriggers []string                `json:"remove_triggers"`
}

type AgentActsAs struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AgentWritesTo struct {
	ObservationTitle string `json:"observation_title"`
}

type AgentDraft struct {
	RunID          string                  `json:"run_id"`
	Number         int                     `json:"number"`
	Name           string                  `json:"name"`
	Instructions   string                  `json:"instructions"`
	DatasourceUIDs []string                `json:"datasource_uids"`
	FolderIDs      []string                `json:"folder_ids"`
	Tools          []string                `json:"tools"`
	TellUserIDs    []string                `json:"tell_user_ids"`
	TellTeamIDs    []string                `json:"tell_team_ids"`
	Model          *string                 `json:"model"`
	Effort         *string                 `json:"effort"`
	Triggers       []studio.TriggerRequest `json:"triggers"`
	CostCapUSD     studio.Limit            `json:"cost_cap_usd"`
	MonthlyCapUSD  studio.Limit            `json:"monthly_cap_usd"`
	ActsAs         AgentActsAs             `json:"acts_as"`
	WritesTo       AgentWritesTo           `json:"writes_to"`
	Changed        []string                `json:"changed"`
	LeftOut        []string                `json:"left_out"`
	BuildNew       bool                    `json:"build_new"`
	EditedBy       *AgentActsAs            `json:"edited_by,omitempty"`
	Change         *AgentChange            `json:"change,omitempty"`
	WindowSeconds  int                     `json:"window_seconds,omitempty"`
	Backtests      []DraftBacktest         `json:"backtests,omitempty"`
}

type ExistingAgent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	State       string `json:"state"`
	TriggerKind string `json:"trigger_kind"`
}

type DraftBacktest struct {
	TriggerIndex int                  `json:"trigger_index"`
	Backtest     *studio.BacktestJSON `json:"backtest"`
	Problem      *string              `json:"problem"`
}

type AgentDraftResult struct {
	Draft         *AgentDraft     `json:"draft"`
	Existing      []ExistingAgent `json:"existing"`
	WindowSeconds int             `json:"window_seconds"`
	Backtests     []DraftBacktest `json:"backtests"`
}

func init() { registerEntries((*Registry).draftAgentEntries) }

func (r *Registry) draftAgentEntries() []entry {
	return []entry{
		{Tool{Name: nameDraftAgent, Description: descDraftAgent, InputSchema: json.RawMessage(schemaDraftAgent), ReadOnly: true, MinRole: auth.RoleViewer}, r.draftAgentTool},
	}
}

func (r *Registry) draftAgentTool(ctx context.Context, input json.RawMessage) (Result, error) {
	var in AgentDraftInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if r.deps.DraftAsker == nil {
		return toolError("agent_unavailable", draftUnavailableMessage), nil
	}
	result, err := r.deps.DraftAsker.AskAgent(ctx, in)
	if err != nil {
		if res, ok := agentDraftFailure(ctx, err); ok {
			return res, nil
		}
		return Result{}, err
	}
	if result.Draft == nil {
		return success("Found "+plural(len(result.Existing), "custom agent", "custom agents")+" already watching this", result), nil
	}
	if result.Draft.Change != nil {
		return success(fmt.Sprintf("Wrote draft %d of a change to %s", result.Draft.Number, result.Draft.Name), result), nil
	}
	return success(fmt.Sprintf("Wrote draft %d of an agent", result.Draft.Number), result), nil
}

func agentDraftFailure(ctx context.Context, err error) (Result, bool) {
	var cannot *CannotDraft
	if errors.As(err, &cannot) {
		return toolError(CodeCannotDraft, cannot.Reason), true
	}
	if code, message, ok := DraftFailure(err); ok {
		return toolError(code, message), true
	}
	res, unhandled := customAgentFailure(ctx, err)
	return res, unhandled == nil
}

type agentAsk struct {
	request  string
	previous *AgentDraft
	base     *studio.Base
	buildNew bool
	timeZone string
	window   time.Duration
	charge   DraftCharge
}

func (r *Registry) agentAsk(ctx context.Context, principal auth.Principal, in AgentDraftInput) (agentAsk, error) {
	if r.deps.CustomAgents == nil {
		return agentAsk{}, errCustomAgentsNotConfigured
	}
	request, previous, err := r.agentDraftRequest(ctx, principal, in)
	if err != nil {
		return agentAsk{}, err
	}
	window, err := draftWindow(in.WindowSeconds)
	if err != nil {
		return agentAsk{}, err
	}
	zone, err := revisions.CheckTimeZone(in.TimeZone)
	if err != nil {
		return agentAsk{}, invalidDraftf("%s", err)
	}
	base, previous, err := r.changeBase(ctx, principal, in, previous)
	return agentAsk{request: request, previous: previous, base: base, buildNew: in.BuildNew, timeZone: cmp.Or(zone, "UTC"), window: window}, err
}

func (r *Registry) CheckAgentDraft(ctx context.Context, in AgentDraftInput) error {
	if r.deps.Drafts == nil || !r.deps.Drafts.Available() {
		return ErrDraftUnavailable
	}
	principal, _ := auth.FromContext(ctx)
	_, err := r.agentAsk(ctx, principal, in)
	return err
}

func (r *Registry) WriteAgentDraft(ctx context.Context, in AgentDraftInput, charge DraftCharge) (AgentDraftResult, error) {
	principal, _ := auth.FromContext(ctx)
	ask, err := r.agentAsk(ctx, principal, in)
	if err != nil {
		return AgentDraftResult{}, err
	}
	ask.charge = charge
	draftCtx, cancel := context.WithTimeout(ctx, DraftDeadline)
	defer cancel()
	started := time.Now()
	result, stats, err := r.draftAgent(draftCtx, principal, ask)
	err = timedOut(ctx, draftCtx, err)
	r.logAgentDraft(ctx, stats, time.Since(started), err)
	if err != nil {
		return result, err
	}
	result.WindowSeconds = int(ask.window / time.Second)
	result.Backtests = []DraftBacktest{}
	if result.Draft != nil {
		result.Backtests = r.backtestDraft(ctx, principal, *result.Draft, ask.window)
	}
	return result, nil
}

func (r *Registry) agentDraftRequest(ctx context.Context, principal auth.Principal, in AgentDraftInput) (string, *AgentDraft, error) {
	if !principal.Role.AtLeast(auth.RoleEditor) {
		return "", nil, r.deps.CustomAgents.Check(ctx, principal, studio.Input{})
	}
	request, err := revisions.CheckPrompt("request", in.Request)
	if err != nil {
		return "", nil, invalidDraftf("%s", err)
	}
	if utf8.RuneCountInString(request) > maxAgentRequestRunes {
		return "", nil, invalidDraftf("request must be at most %d characters; shorten it", maxAgentRequestRunes)
	}
	if in.Previous != nil {
		previous := *in.Previous
		previous.WindowSeconds, previous.Backtests = 0, nil
		in.Previous = &previous
		raw, err := json.Marshal(in.Previous)
		if err != nil || len(raw) > MaxPreviousBytes {
			return "", nil, invalidDraftf("previous must be a draft returned by draft_agent, at most %d bytes", MaxPreviousBytes)
		}
		if err := in.Previous.checkTellIDs(); err != nil {
			return "", nil, err
		}
	}
	return request, in.Previous, nil
}

func (r *Registry) draftAgent(ctx context.Context, principal auth.Principal, ask agentAsk) (AgentDraftResult, draftStats, error) {
	var stats draftStats
	offer, err := r.agentOffer(ctx, principal)
	if err != nil {
		return AgentDraftResult{}, stats, err
	}
	offer.base = ask.base
	offer.previous = ask.previous
	offer.timeZone = ask.timeZone
	session, err := r.deps.Drafts.Start(ctx, DraftRequest{System: draftAgentSystem, Tools: agentDraftTools(), Prompt: ask.request, Context: offer.text(ask.previous), Charge: ask.charge})
	if err != nil {
		return AgentDraftResult{}, stats, modelFailure(err)
	}
	defer session.Close()
	next := func(results []DraftResult) (DraftTurn, error) {
		stats.calls++
		turn, err := session.Next(ctx, results)
		stats.usage = stats.usage.Add(turn.Usage)
		return turn, modelFailure(err)
	}
	turn, err := next(nil)
	if err != nil {
		return AgentDraftResult{}, stats, err
	}
	draft, callID, err := r.readAgentTurn(ctx, principal, offer, turn)
	var fix *checkFailure
	if errors.As(err, &fix) {
		turn, err = next([]DraftResult{{CallID: callID, IsError: true, Content: fix.text + lastDraftTurnNote}})
		if err != nil {
			return AgentDraftResult{}, stats, err
		}
		draft, _, err = r.readAgentTurn(ctx, principal, offer, turn)
		if errors.As(err, &fix) {
			return AgentDraftResult{}, stats, &CannotDraft{Reason: draftStillFails + fix.text + "."}
		}
	}
	if err != nil {
		return AgentDraftResult{}, stats, err
	}
	if ask.base != nil {
		result, err := changeDraft(draft, ask.previous, *ask.base)
		return result, stats, err
	}
	result, err := r.gateAgentDraft(ctx, principal, draft, ask.previous, ask.buildNew)
	return result, stats, err
}

func (r *Registry) gateAgentDraft(ctx context.Context, principal auth.Principal, draft AgentDraft, previous *AgentDraft, buildNew bool) (AgentDraftResult, error) {
	result := AgentDraftResult{Existing: []ExistingAgent{}}
	if buildNew || (previous != nil && previous.BuildNew) {
		draft.BuildNew = true
	} else {
		matches, err := r.deps.CustomAgents.Matching(ctx, principal, draft.input())
		if err != nil {
			return result, err
		}
		if len(matches) > 0 {
			for _, m := range matches {
				result.Existing = append(result.Existing, ExistingAgent{ID: m.AgentID, Name: m.Name, State: string(m.State), TriggerKind: m.TriggerKind})
			}
			return result, nil
		}
	}
	draft.Number = 1
	if previous != nil {
		draft.Number = previous.Number + 1
		draft.Changed = changedFields(*previous, draft)
	}
	result.Draft = &draft
	return result, nil
}

func agentDraftTools() []DraftToolSpec {
	return []DraftToolSpec{
		{Name: nameSubmitAgent, Description: descSubmitAgent, InputSchema: json.RawMessage(schemaSubmitAgent)},
		{Name: nameCannotDraftAgent, Description: descCannotDraftAgent, InputSchema: json.RawMessage(schemaCannotDraftAgent)},
	}
}

func (r *Registry) readAgentTurn(ctx context.Context, principal auth.Principal, offer agentOffer, turn DraftTurn) (AgentDraft, string, error) {
	switch {
	case turn.Stop == DraftStopRefusal:
		return AgentDraft{}, "", &CannotDraft{Reason: reasonAgentDeclined}
	case turn.Stop == DraftStopMaxTokens:
		return AgentDraft{}, "", &CannotDraft{Reason: reasonAgentCutOff}
	case len(turn.ToolCalls) != 1:
		return AgentDraft{}, "", &CannotDraft{Reason: reasonNoAgent}
	}
	call := turn.ToolCalls[0]
	switch call.Name {
	case nameSubmitAgent:
		draft, err := r.checkAgent(ctx, principal, offer, call.Input)
		return draft, call.ID, err
	case nameCannotDraftAgent:
		return AgentDraft{}, "", cannotDraftFrom(call.Input)
	}
	return AgentDraft{}, "", &CannotDraft{Reason: reasonNoAgent}
}

func cannotDraftFrom(input json.RawMessage) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if _, ok := decodeInput(input, &in); !ok {
		return &CannotDraft{Reason: reasonNoAgent}
	}
	reason, ok := revisions.CleanPrompt(in.Reason)
	if !ok || utf8.RuneCountInString(reason) > maxReasonRunes {
		return &CannotDraft{Reason: reasonNoAgent}
	}
	return &CannotDraft{Reason: reason}
}

func tellingRequester(told []string, asked bool, principal auth.Principal) []string {
	if !asked || principal.Kind != auth.KindUser || slices.Contains(told, principal.ID) {
		return told
	}
	return append(told, principal.ID)
}

type submitAgentInput struct {
	Name           string                  `json:"name"`
	Instructions   string                  `json:"instructions"`
	DatasourceUIDs []string                `json:"datasource_uids"`
	FolderIDs      []string                `json:"folder_ids"`
	Tools          []string                `json:"tools"`
	Triggers       []studio.TriggerRequest `json:"triggers"`
	CostCapUSD     studio.Limit            `json:"cost_cap_usd"`
	MonthlyCapUSD  studio.Limit            `json:"monthly_cap_usd"`
	TellRequester  bool                    `json:"tell_requester"`
}

func (r *Registry) checkAgent(ctx context.Context, principal auth.Principal, offer agentOffer, input json.RawMessage) (AgentDraft, error) {
	var in submitAgentInput
	if res, ok := decodeInput(input, &in); !ok {
		return AgentDraft{}, &checkFailure{text: resultMessage(res)}
	}
	draft := AgentDraft{
		Name:           strings.TrimSpace(in.Name),
		Instructions:   strings.TrimSpace(in.Instructions),
		DatasourceUIDs: []string{},
		FolderIDs:      []string{},
		Tools:          []string{},
		TellUserIDs:    []string{},
		TellTeamIDs:    []string{},
		Triggers:       []studio.TriggerRequest{},
		ActsAs:         AgentActsAs{Kind: string(principal.Kind), ID: principal.ID, Name: principal.Name},
		Changed:        []string{},
		LeftOut:        []string{},
	}
	draft.WritesTo = AgentWritesTo{ObservationTitle: draft.Name}
	if p := offer.previous; p != nil {
		draft.TellUserIDs, draft.TellTeamIDs = nonNilStrings(p.TellUserIDs), nonNilStrings(p.TellTeamIDs)
		draft.Model, draft.Effort = p.Model, p.Effort
	}
	draft.TellUserIDs = tellingRequester(draft.TellUserIDs, in.TellRequester, principal)
	draft.DatasourceUIDs, draft.LeftOut = keepOffered(in.DatasourceUIDs, offer.datasources, "datasource", draft.LeftOut)
	draft.FolderIDs, draft.LeftOut = keepOffered(in.FolderIDs, offer.folderIDs(), "folder", draft.LeftOut)
	draft.Tools, draft.LeftOut = keepOffered(in.Tools, offer.toolNames(), "tool", draft.LeftOut)
	for _, t := range in.Triggers {
		if t.HasInterval() && !offer.alreadyHas(t) {
			return AgentDraft{}, &checkFailure{text: "a new schedule takes cron and time_zone, not interval_seconds"}
		}
		t.State = nil
		draft.Triggers = append(draft.Triggers, t)
	}
	perRun, perMonth := offer.budget()
	draft.CostCapUSD, draft.MonthlyCapUSD = clampBudgets(in.CostCapUSD.Or(perRun), in.MonthlyCapUSD.Or(perMonth))
	if err := r.checkDraft(ctx, principal, offer.base, draft.input()); err != nil {
		var invalidInput *studio.InvalidInputError
		if errors.As(err, &invalidInput) {
			return AgentDraft{}, &checkFailure{text: invalidInput.Message}
		}
		return AgentDraft{}, err
	}
	return draft, nil
}

func keepOffered(picked, offered []string, noun string, leftOut []string) ([]string, []string) {
	kept := []string{}
	for _, p := range picked {
		switch {
		case slices.Contains(kept, p):
		case slices.Contains(offered, p):
			kept = append(kept, p)
		default:
			leftOut = append(leftOut, noun+" "+clip(p, maxFactBytes))
		}
	}
	return kept, leftOut
}

func (o agentOffer) budget() (perRun, perMonth *float64) {
	usual := studio.DefaultMonthlyCapUSD
	perMonth = &usual
	if o.base != nil {
		perRun, perMonth = o.base.Agent.CostCapUSD, o.base.Agent.MonthlyCapUSD
	}
	if o.previous != nil {
		perRun, perMonth = o.previous.CostCapUSD.Or(perRun), o.previous.MonthlyCapUSD.Or(perMonth)
	}
	return perRun, perMonth
}

func clampBudgets(perRun, perMonth *float64) (studio.Limit, studio.Limit) {
	perRun, perMonth = atMost(perRun, studio.MaxCostCapUSD), atMost(perMonth, studio.MaxMonthlyCapUSD)
	if perRun != nil && perMonth != nil {
		perRun = atMost(perRun, *perMonth)
	}
	return studio.LimitOf(perRun), studio.LimitOf(perMonth)
}

func atMost(usd *float64, most float64) *float64 {
	if usd == nil {
		return nil
	}
	kept := min(*usd, most)
	return &kept
}

func (d AgentDraft) input() studio.Input {
	folders := make([]pgtype.UUID, 0, len(d.FolderIDs))
	for _, id := range d.FolderIDs {
		if parsed, err := db.ParseUUID(id); err == nil {
			folders = append(folders, parsed)
		}
	}
	triggers := make([]studio.TriggerInput, len(d.Triggers))
	for i, t := range d.Triggers {
		triggers[i] = t.Input()
	}
	return studio.Input{
		Name: d.Name, Instructions: d.Instructions, DatasourceUIDs: d.DatasourceUIDs, FolderIDs: folders, Tools: d.Tools,
		TellUserIDs: parsedIDs(d.TellUserIDs), TellTeamIDs: parsedIDs(d.TellTeamIDs), Model: d.Model, Effort: d.Effort,
		CostCapUSD: d.CostCapUSD, MonthlyCapUSD: d.MonthlyCapUSD, Triggers: triggers,
	}
}

func parsedIDs(raw []string) []pgtype.UUID {
	if raw == nil {
		return nil
	}
	ids := make([]pgtype.UUID, 0, len(raw))
	for _, id := range raw {
		if parsed, err := db.ParseUUID(id); err == nil {
			ids = append(ids, parsed)
		}
	}
	return ids
}

func (d AgentDraft) checkTellIDs() error {
	for _, field := range []struct {
		name string
		ids  []string
	}{{"tell_user_ids", d.TellUserIDs}, {"tell_team_ids", d.TellTeamIDs}} {
		for _, id := range field.ids {
			if _, err := db.ParseUUID(id); err != nil {
				return invalidDraftf("%s must hold ids, and %q is not one", field.name, clip(id, maxFactBytes))
			}
		}
	}
	return nil
}

func changedFields(before, after AgentDraft) []string {
	changed := []string{}
	for _, f := range []struct {
		name string
		same bool
	}{
		{"name", before.Name == after.Name},
		{"instructions", before.Instructions == after.Instructions},
		{"datasources", slices.Equal(before.DatasourceUIDs, after.DatasourceUIDs)},
		{"folders", slices.Equal(before.FolderIDs, after.FolderIDs)},
		{"tools", slices.Equal(before.Tools, after.Tools)},
		{"tell", sameSet(before.TellUserIDs, after.TellUserIDs) && sameSet(before.TellTeamIDs, after.TellTeamIDs)},
		{"model", sameChoice(before.Model, after.Model) && sameChoice(before.Effort, after.Effort)},
		{"triggers", sameJSON(before.Triggers, after.Triggers)},
		{"budget", studio.SameLimit(before.CostCapUSD.USD, after.CostCapUSD.USD) && studio.SameLimit(before.MonthlyCapUSD.USD, after.MonthlyCapUSD.USD)},
	} {
		if !f.same {
			changed = append(changed, f.name)
		}
	}
	return changed
}

type offeredDatasource struct{ uid, kind, name string }

type offeredFolder struct{ id, title string }

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(a))), slices.Compact(slices.Sorted(slices.Values(b))))
}

func sameChoice(a, b *string) bool {
	return strings.TrimSpace(derefString(a)) == strings.TrimSpace(derefString(b))
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type agentOffer struct {
	datasourceItems []offeredDatasource
	datasources     []string
	folders         []offeredFolder
	alertRules      []alertrules.Rule
	tools           []AllowableTool
	base            *studio.Base
	previous        *AgentDraft
	timeZone        string
}

func (o agentOffer) folderIDs() []string {
	out := make([]string, len(o.folders))
	for i, f := range o.folders {
		out[i] = f.id
	}
	return out
}

func (o agentOffer) toolNames() []string {
	out := make([]string, len(o.tools))
	for i, t := range o.tools {
		out[i] = t.Name
	}
	return out
}

func (o agentOffer) alreadyHas(t studio.TriggerRequest) bool {
	return o.previous != nil && slices.ContainsFunc(o.previous.Triggers, t.SameSchedule)
}

func (r *Registry) agentOffer(ctx context.Context, principal auth.Principal) (agentOffer, error) {
	var offer agentOffer
	for _, s := range r.deps.Datasources.Health(ctx) {
		offer.datasourceItems = append(offer.datasourceItems, offeredDatasource{uid: s.UID, kind: s.Type, name: s.Name})
		offer.datasources = append(offer.datasources, s.UID)
	}
	if err := ctx.Err(); err != nil {
		return offer, err
	}
	if r.deps.Folders != nil {
		levels, err := r.deps.Folders.Levels(ctx, principal)
		if err != nil {
			return offer, err
		}
		for _, f := range levels.Folders() {
			if !f.Restricted && !f.AdminsOnly {
				offer.folders = append(offer.folders, offeredFolder{id: f.ID.String(), title: f.Title})
			}
		}
	}
	if r.deps.AlertRules != nil {
		rules, err := r.deps.AlertRules.List(ctx)
		if err != nil {
			return offer, err
		}
		offer.alertRules = rules
	}
	offer.tools = r.AllowableTools(ctx, principal)
	return offer, nil
}

func (o agentOffer) text(previous *AgentDraft) string {
	var b strings.Builder
	b.WriteString("datasources you may pick (uid, type, name):\n")
	writeLines(&b, len(o.datasourceItems), func(i int) string {
		d := o.datasourceItems[i]
		return fmt.Sprintf("- %s (%s) %s", clip(d.uid, maxFactBytes), clip(d.kind, maxFactBytes), clip(d.name, maxFactBytes))
	})
	b.WriteString("folders you may pick (id, title):\n")
	writeLines(&b, len(o.folders), func(i int) string {
		return fmt.Sprintf("- %s %s", o.folders[i].id, clip(o.folders[i].title, maxFactBytes))
	})
	b.WriteString("alert rules a trigger may name (id, name, what it watches):\n")
	writeLines(&b, len(o.alertRules), func(i int) string {
		rule := o.alertRules[i]
		return fmt.Sprintf("- %s %s %s", rule.ID, clip(rule.Name, maxFactBytes), clip(string(rule.Source), maxFactBytes))
	})
	b.WriteString("tools you may pick (name: what it does):\n")
	writeLines(&b, len(o.tools), func(i int) string {
		return fmt.Sprintf("- %s: %s", o.tools[i].Name, clip(o.tools[i].Description, maxFactBytes))
	})
	fmt.Fprintf(&b, "limits: cost_cap_usd above 0 and at most %g or null, monthly_cap_usd above 0 and at most %g or null, at most %d triggers, a rule is checked at most once a minute\n",
		studio.MaxCostCapUSD, studio.MaxMonthlyCapUSD, studio.MaxTriggersPerAgent)
	b.WriteString("the user's time zone: " + o.timeZone + "\n")
	b.WriteString("event types a trigger can read: " + strings.Join(watchableEventTypes(), ", ") + "\n")
	if previous != nil {
		raw, _ := json.Marshal(previous)
		b.WriteString("the user's current draft, which the request changes:\n" + string(raw) + "\n")
	}
	return b.String()
}

func writeLines(b *strings.Builder, n int, line func(int) string) {
	for i := range min(n, maxFactsLines) {
		b.WriteString(line(i) + "\n")
	}
	if n > maxFactsLines {
		b.WriteString("(more not shown)\n")
	}
	if n == 0 {
		b.WriteString("(none)\n")
	}
}

func watchableEventTypes() []string {
	return slices.DeleteFunc(activity.Types(), func(t string) bool { return !activity.WakesAgents(t) })
}

func (r *Registry) logAgentDraft(ctx context.Context, stats draftStats, elapsed time.Duration, err error) {
	outcome := "drafted"
	if err != nil {
		outcome = agentDraftOutcome(err)
	}
	r.deps.Logger.InfoContext(ctx, "draft_agent finished",
		slog.Int("model_calls", stats.calls),
		slog.Int64("input_tokens", stats.usage.InputTokens),
		slog.Int64("output_tokens", stats.usage.OutputTokens),
		slog.Int64("duration_ms", elapsed.Milliseconds()),
		slog.String("outcome", outcome))
}

func agentDraftOutcome(err error) string {
	var cannot *CannotDraft
	var invalidInput *studio.InvalidInputError
	code, _, failed := DraftFailure(err)
	switch {
	case failed:
		return code
	case errors.As(err, &cannot):
		return CodeCannotDraft
	case errors.As(err, &invalidInput):
		return invalidInput.Code
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return "failed"
}
