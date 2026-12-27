package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/studio"
)

var onNewObservations = map[string]any{"kind": "event", "event": map[string]any{"types": []string{"observation.created"}}}

func agentSubmission(extra map[string]any) map[string]any {
	input := map[string]any{
		"name": "Checkout watcher", "instructions": "Watch checkout for errors.",
		"datasource_uids": []string{"prom"}, "tools": []string{"list_dashboards", "query_range"},
		"cost_cap_usd": 0.5, "monthly_cap_usd": 20,
	}
	for k, v := range extra {
		input[k] = v
	}
	return input
}

func (w *world) agentDraft(model *scriptedModel, input map[string]any, turns ...scriptedTurn) out {
	w.t.Helper()
	model.script(turns...)
	return w.call(w.editor, "draft_agent", input)
}

func draftOf(t *testing.T, o out) map[string]any {
	t.Helper()
	draft, _ := o.body["draft"].(map[string]any)
	if o.IsError || draft == nil {
		t.Fatalf("no draft in %s", o.raw)
	}
	return draft
}

func TestDraftAgentReturnsANumberedDraftAndSavesNothing(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	o := w.agentDraft(model, map[string]any{"request": "watch checkout for errors"}, called("submit_agent", agentSubmission(map[string]any{"triggers": []any{onNewObservations}})))
	draft := draftOf(t, o)
	if draft["number"] != float64(1) || draft["name"] != "Checkout watcher" || draft["cost_cap_usd"] != 0.5 || draft["monthly_cap_usd"] != float64(20) {
		t.Errorf("draft = %s", o.raw)
	}
	wantIn(t, o, `"acts_as":{"kind":"user","id":"`+w.editor.ID+`"`, `"writes_to":{"observation_title":"Checkout watcher"}`, `"existing":[]`, `"changed":[]`, `"left_out":[]`)
	wantContext(t, model, "datasources you may pick", "- prom (", "list_dashboards", "limits: cost_cap_usd", "observation.created")
	if n := w.count(`SELECT count(*) FROM agents WHERE owner_id IS NOT NULL`); n != 0 {
		t.Errorf("%d agents saved by a draft, want none", n)
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE kind <> 'draft'`); n != 0 {
		t.Errorf("%d runs started by a draft, want none", n)
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE kind = 'draft' AND origin = 'system'`); n != 1 {
		t.Errorf("%d hidden draft runs, want 1", n)
	}
}

func TestDraftAgentSaveGoesThroughCreate(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "watch checkout"}, called("submit_agent", agentSubmission(map[string]any{"triggers": []any{onNewObservations}}))))
	created := w.ok(w.editor, "create_custom_agent", map[string]any{
		"name": draft["name"], "instructions": draft["instructions"], "datasource_uids": draft["datasource_uids"], "tools": draft["tools"],
		"cost_cap_usd": draft["cost_cap_usd"], "monthly_cap_usd": draft["monthly_cap_usd"], "triggers": draft["triggers"],
	})
	listed := w.ok(w.editor, "list_agent_triggers", map[string]any{"id": created.str("id")})
	if len(listed.list("triggers")) != 1 {
		t.Errorf("list_agent_triggers = %s", listed.raw)
	}
}

func TestDraftAgentNumbersARevisionAndNamesWhatChanged(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	first := draftOf(t, w.agentDraft(model, map[string]any{"request": "watch checkout"}, called("submit_agent", agentSubmission(nil))))
	o := w.agentDraft(model, map[string]any{"request": "spend less", "previous": first}, called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.25, "monthly_cap_usd": 5})))
	second := draftOf(t, o)
	if second["number"] != float64(2) {
		t.Fatalf("draft = %s", o.raw)
	}
	wantIn(t, o, `"changed":["budget"]`)
	wantContext(t, model, "the user's current draft", `"name":"Checkout watcher"`)
}

func TestDraftAgentRevisesTheLargestDraftItCanReturn(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	repeated := func(n int, s string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = s + strings.Repeat("x", 100) + string(rune('a'+i%26))
		}
		return out
	}
	triggers := make([]any, 20)
	for i := range triggers {
		triggers[i] = onNewObservations
	}
	largest := map[string]any{
		"number": 7, "name": strings.Repeat("<", 120), "instructions": strings.Repeat("<", 4000),
		"datasource_uids": repeated(20, "ds-"), "folder_ids": repeated(20, "f-"), "tools": repeated(60, "t-"),
		"triggers": triggers, "cost_cap_usd": 1, "monthly_cap_usd": 50,
		"acts_as":   map[string]any{"kind": "user", "id": w.editor.ID, "name": strings.Repeat("<", 120)},
		"writes_to": map[string]any{"observation_title": strings.Repeat("<", 120)},
		"changed":   []string{"name", "instructions", "datasources", "folders", "tools", "triggers", "budget"},
		"left_out":  repeated(100, "datasource "),
	}
	o := w.agentDraft(model, map[string]any{"request": "spend less", "previous": largest}, called("submit_agent", agentSubmission(nil)))
	if draft := draftOf(t, o); draft["number"] != float64(8) {
		t.Errorf("draft = %s", o.raw)
	}
}

func TestDraftAgentLeavesOutWhatTheOwnerCannotUseAndSetsOnlyAMonthlyBudget(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	pick := agentSubmission(map[string]any{
		"datasource_uids": []string{"prom", "secret", "prom"},
		"folder_ids":      []string{"00000000-0000-0000-0000-000000000001"},
		"tools":           []string{"list_dashboards", "create_dashboard", "run_dashboard_health"},
	})
	delete(pick, "cost_cap_usd")
	delete(pick, "monthly_cap_usd")
	o := w.agentDraft(model, map[string]any{"request": "watch checkout"}, called("submit_agent", pick))
	draft := draftOf(t, o)
	if got := draft["datasource_uids"].([]any); len(got) != 1 || got[0] != "prom" {
		t.Errorf("datasources = %v, want only prom", got)
	}
	if got := draft["tools"].([]any); len(got) != 1 || got[0] != "list_dashboards" {
		t.Errorf("tools = %v, want only list_dashboards", got)
	}
	if got := draft["folder_ids"].([]any); len(got) != 0 {
		t.Errorf("folders = %v, want none", got)
	}
	wantIn(t, o, "datasource secret", "folder 00000000", "tool create_dashboard", "tool run_dashboard_health")
	if draft["cost_cap_usd"] != nil || draft["monthly_cap_usd"] != studio.DefaultMonthlyCapUSD {
		t.Errorf("budget = %v per run, %v per month, want no limit a run and the default month", draft["cost_cap_usd"], draft["monthly_cap_usd"])
	}
	huge := draftOf(t, w.agentDraft(model, map[string]any{"request": "r"}, called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 1e9, "monthly_cap_usd": 1e12}))))
	if huge["monthly_cap_usd"].(float64) >= 1e12 || huge["cost_cap_usd"].(float64) >= 1e9 {
		t.Errorf("a huge budget was kept: %v", huge)
	}
}

func TestDraftAgentOffersTheOwnerOnlyWhatTheyCanUse(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	w.agentDraft(model, map[string]any{"request": "watch"}, called("submit_agent", agentSubmission(nil)))
	facts := model.lastContext()
	if strings.Contains(facts, "- secret (") || strings.Contains(facts, "- run_dashboard_health:") || strings.Contains(facts, "- create_dashboard:") {
		t.Errorf("the model was offered what an editor cannot use:\n%s", facts)
	}
}

func TestDraftAgentAnswersEveryWayTheModelCanEnd(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	ask := map[string]any{"request": "watch checkout"}

	o := w.agentDraft(model, ask, called("submit_agent", agentSubmission(map[string]any{"name": " "})), called("submit_agent", agentSubmission(nil)))
	draftOf(t, o)
	if len(model.replies) != 2 || len(model.replies[1]) != 1 || !model.replies[1][0].IsError || !strings.Contains(model.replies[1][0].Content, "This is your last turn") {
		t.Errorf("the correction sent = %+v", model.replies)
	}

	for _, tc := range []struct {
		name  string
		turns []scriptedTurn
		code  string
		text  string
	}{
		{"a draft that fails twice", []scriptedTurn{called("submit_agent", agentSubmission(map[string]any{"name": " "})), called("submit_agent", agentSubmission(map[string]any{"name": " "}))}, "cannot_draft", "still fails after one correction"},
		{"a trigger that fails", []scriptedTurn{called("submit_agent", agentSubmission(map[string]any{"triggers": []any{map[string]any{"kind": "schedule", "schedule": map[string]any{"interval_seconds": 5}}}})), called("cannot_draft_agent", map[string]any{"reason": "Too fast."})}, "cannot_draft", "Too fast."},
		{"a reason from the model", []scriptedTurn{called("cannot_draft_agent", map[string]any{"reason": "Nothing here says what to watch."})}, "cannot_draft", "Nothing here says what to watch."},
		{"a refusal", []scriptedTurn{{turn: tools.DraftTurn{Stop: tools.DraftStopRefusal}}}, "cannot_draft", "The model declined this request."},
		{"a cut-off answer", []scriptedTurn{{turn: tools.DraftTurn{Stop: tools.DraftStopMaxTokens}}}, "cannot_draft", "The model's answer was cut off."},
		{"no tool call", []scriptedTurn{{turn: tools.DraftTurn{Stop: tools.DraftStopEndTurn}}}, "cannot_draft", "The model did not return an agent."},
		{"an unknown tool", []scriptedTurn{called("run_shell", map[string]any{})}, "cannot_draft", "The model did not return an agent."},
		{"an unusable reason", []scriptedTurn{called("cannot_draft_agent", map[string]any{"reason": strings.Repeat("r", 400)})}, "cannot_draft", "The model did not return an agent."},
		{"a reason that is not an object", []scriptedTurn{called("cannot_draft_agent", "why")}, "cannot_draft", "The model did not return an agent."},
		{"a rate limit", []scriptedTurn{{err: &tools.DraftModelError{Failure: tools.DraftFailureRateLimited}}}, "provider_error", "rate limited"},
		{"an agent that stops twice", []scriptedTurn{{err: tools.ErrDraftStopped}, {err: tools.ErrDraftStopped}}, "agent_unavailable", "stopped before it answered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.agentDraft(model, ask, tc.turns...)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.text)
		})
	}
}

func TestDraftAgentRefusesWhatItShouldNotTake(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	model.script(called("submit_agent", agentSubmission(nil)))
	wantCode(t, w.call(w.viewer, "draft_agent", map[string]any{"request": "watch checkout"}), "forbidden_role")
	wantCode(t, w.call(w.editor, "draft_agent", map[string]any{"request": " "}), "invalid_request")
	wantCode(t, w.call(w.editor, "draft_agent", map[string]any{"request": "r", "extra": 1}), "invalid_request")
	wantCode(t, w.call(w.editor, "draft_agent", map[string]any{"request": strings.Repeat("a", 5000)}), "invalid_request")
	wantCode(t, w.call(w.editor, "draft_agent", map[string]any{"request": "r", "previous": map[string]any{"name": strings.Repeat("a", 200000)}}), "invalid_request")
	if len(model.asked) != 0 {
		t.Errorf("the model was asked %d times for refused input", len(model.asked))
	}
}

func TestDraftAgentShowsAMatchingCustomAgentUnlessToldToBuildNew(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	saved := w.customAgent(map[string]any{"name": "Existing watcher", "datasource_uids": []string{"prom"}, "triggers": []any{onNewObservations}})
	submit := called("submit_agent", agentSubmission(map[string]any{"triggers": []any{onNewObservations}}))

	o := w.agentDraft(model, map[string]any{"request": "watch observations"}, submit)
	if o.body["draft"] != nil {
		t.Fatalf("a draft was made over a matching agent: %s", o.raw)
	}
	wantIn(t, o, `"existing":[{"id":"`+saved.str("id")+`"`, `"name":"Existing watcher"`, `"trigger_kind":"event"`)
	if !strings.HasPrefix(o.Step, "Found 1 custom agent") {
		t.Errorf("step = %q", o.Step)
	}

	elsewhere := called("submit_agent", agentSubmission(map[string]any{"datasource_uids": []string{}, "triggers": []any{map[string]any{"kind": "event", "event": map[string]any{"types": []string{"dashboard.created"}}}}}))
	draftOf(t, w.agentDraft(model, map[string]any{"request": "watch dashboards"}, elsewhere))

	o = w.agentDraft(model, map[string]any{"request": "watch observations", "build_new": true}, submit)
	first := draftOf(t, o)
	if first["build_new"] != true {
		t.Fatalf("a build_new draft does not carry it: %s", o.raw)
	}

	o = w.agentDraft(model, map[string]any{"request": "spend less", "previous": first}, submit)
	if second := draftOf(t, o); second["number"] != float64(2) || second["build_new"] != true {
		t.Errorf("a revision of a build_new draft checked again or dropped it: %s", o.raw)
	}

	o = w.agentDraft(model, map[string]any{"request": "watch observations again"}, submit)
	if o.body["draft"] != nil {
		t.Errorf("a new request skipped the check: %s", o.raw)
	}
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action LIKE '%build_new%'`); n != 0 {
		t.Errorf("drafting left %d build_new audit rows, want none: a draft only reads", n)
	}

	w.ok(w.editor, "create_custom_agent", map[string]any{
		"name": first["name"], "instructions": first["instructions"], "datasource_uids": first["datasource_uids"], "triggers": first["triggers"], "build_new": first["build_new"],
	})
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'custom_agent.create' AND data->>'build_new' = 'true'`); n != 1 {
		t.Errorf("the create left %d build_new rows, want 1", n)
	}
}

func TestDraftAgentIsOffWithoutAModel(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	wantCode(t, w.call(w.editor, "draft_agent", map[string]any{"request": "watch checkout"}), "agent_unavailable")
}
