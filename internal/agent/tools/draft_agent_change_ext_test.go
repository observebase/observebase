package tools_test

import (
	"maps"
	"strings"
	"testing"
)

var onNewDashboards = map[string]any{"kind": "event", "event": map[string]any{"types": []string{"dashboard.created"}}}

var everyHour = map[string]any{"kind": "schedule", "schedule": map[string]any{"cron": "0 * * * *", "time_zone": "UTC"}}

func changeOf(t *testing.T, draft map[string]any) map[string]any {
	t.Helper()
	change, _ := draft["change"].(map[string]any)
	if change == nil {
		t.Fatalf("no change in %v", draft)
	}
	return change
}

func (w *world) triggerIDs(agentID string) map[string]string {
	w.t.Helper()
	ids := map[string]string{}
	for _, item := range w.ok(w.editor, "list_agent_triggers", map[string]any{"id": agentID}).list("triggers") {
		trigger, _ := item.(map[string]any)
		id, _ := trigger["id"].(string)
		kind, _ := trigger["kind"].(string)
		ids[kind] = id
	}
	return ids
}

func TestDraftAgentChangeStartsFromTheAgentAndNamesWhatMoves(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	saved := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.5, "monthly_cap_usd": 20, "triggers": []any{onNewObservations, everyHour}})
	id := saved.str("id")
	version := w.ok(w.editor, "get_custom_agent", map[string]any{"id": id}).body["version"]
	schedule := w.triggerIDs(id)["schedule"]

	submit := called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.25, "triggers": []any{onNewObservations, onNewDashboards}}))
	o := w.agentDraft(model, map[string]any{"request": "also watch new dashboards, stop the hourly run, spend less", "agent_id": id}, submit)
	first := draftOf(t, o)
	if first["number"] != float64(1) {
		t.Fatalf("draft = %s", o.raw)
	}
	change := changeOf(t, first)
	if change["agent_id"] != id || change["base_version"] != version {
		t.Errorf("change = %v, want agent %s at version %v", change, id, version)
	}
	wantIn(t, o, `"fields":["budget","triggers"]`, `"remove_triggers":["`+schedule+`"]`, `"add_triggers":[{"kind":"event","event":{"types":["dashboard.created"],"dashboard_id":null`, `"existing":[]`, `"changed":["budget","triggers"]`)
	wantIn(t, o, `"acts_as":{"kind":"user","id":"`+w.editor.ID+`"`)
	wantContext(t, model, "the user's current draft", `"name":"Checkout watcher"`, `"cron":"0 * * * *"`)
	if !strings.Contains(o.Step, "change to Checkout watcher") {
		t.Errorf("step = %q", o.Step)
	}

	o = w.agentDraft(model, map[string]any{"request": "keep the budget", "previous": first}, called("submit_agent", agentSubmission(map[string]any{"triggers": []any{onNewObservations, onNewDashboards}})))
	second := draftOf(t, o)
	if second["number"] != float64(2) || changeOf(t, second)["base_version"] != version {
		t.Errorf("revision = %s", o.raw)
	}
	wantIn(t, o, `"fields":["triggers"]`, `"changed":["budget"]`)

	if n := w.count(`SELECT count(*) FROM agent_triggers WHERE agent_id = $1`, id); n != 2 {
		t.Errorf("drafting a change left %d triggers, want the 2 it had", n)
	}
	if again := w.ok(w.editor, "get_custom_agent", map[string]any{"id": id}); again.body["version"] != version {
		t.Errorf("drafting a change moved the agent: %s", again.raw)
	}
}

func TestDraftAgentChangeRefusesWhatItShouldNotTake(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(nil).str("id")
	other := w.customAgent(map[string]any{"name": "Other watcher"}).str("id")
	model.script(called("submit_agent", agentSubmission(nil)))
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"an id that is not one", map[string]any{"agent_id": "nope"}, "invalid_request"},
		{"an unknown agent", map[string]any{"agent_id": "00000000-0000-0000-0000-000000000001"}, "not_found"},
		{"an old version", map[string]any{"agent_id": id, "base_version": 99}, "version_conflict"},
		{"build_new on a change", map[string]any{"agent_id": id, "build_new": true}, "invalid_request"},
		{"a version without an agent", map[string]any{"base_version": 1}, "invalid_request"},
		{"a previous change to another agent", map[string]any{"agent_id": other, "previous": map[string]any{"number": 1, "change": map[string]any{"agent_id": id, "base_version": 1}}}, "invalid_request"},
		{"a previous change made on an older version", map[string]any{"previous": map[string]any{"number": 1, "change": map[string]any{"agent_id": id, "base_version": 99}}}, "version_conflict"},
		{"a previous change moved to a newer version", map[string]any{"base_version": 1, "previous": map[string]any{"number": 1, "change": map[string]any{"agent_id": id, "base_version": 0}}}, "version_conflict"},
		{"a previous draft of a new agent", map[string]any{"agent_id": id, "previous": map[string]any{"number": 1, "name": "Checkout watcher"}}, "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := map[string]any{"request": "spend less"}
			for k, v := range tc.input {
				input[k] = v
			}
			wantCode(t, w.call(w.editor, "draft_agent", input), tc.code)
		})
	}
	wantCode(t, w.call(w.viewer, "draft_agent", map[string]any{"request": "spend less", "agent_id": id}), "forbidden_role")
	if len(model.asked) != 0 {
		t.Errorf("the model was asked %d times for refused input", len(model.asked))
	}
	draftOf(t, w.call(w.admin, "draft_agent", map[string]any{"request": "spend less", "agent_id": id}))
}

func TestDraftAgentChangeCanTurnALimitOffAndMergingADraftWithoutLimitsKeepsThem(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.3, "monthly_cap_usd": 7, "triggers": []any{onNewObservations}}).str("id")
	off := agentSubmission(map[string]any{"cost_cap_usd": nil, "monthly_cap_usd": 7, "triggers": []any{onNewObservations}})
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "no limit a run", "agent_id": id}, called("submit_agent", off)))
	if limit, sent := draft["cost_cap_usd"]; !sent || limit != nil || draft["monthly_cap_usd"] != float64(7) {
		t.Errorf("draft limits %v and %v, want none a run and 7 a month", draft["cost_cap_usd"], draft["monthly_cap_usd"])
	}

	bare := maps.Clone(draft)
	delete(bare, "cost_cap_usd")
	delete(bare, "monthly_cap_usd")
	bare["instructions"] = "Watch checkout and the cart."
	merged := w.ok(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": bare})
	if merged.body["cost_cap_usd"] != 0.3 || merged.body["monthly_cap_usd"] != float64(7) {
		t.Errorf("limits %v and %v after a draft that left them out, want both kept", merged.body["cost_cap_usd"], merged.body["monthly_cap_usd"])
	}
}

func TestDraftAgentChangeKeepsWhatTheModelLeftOutAndRefusesNoChange(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.3, "monthly_cap_usd": 7, "triggers": []any{onNewObservations}}).str("id")

	noBudget := agentSubmission(map[string]any{"instructions": "Watch checkout and the cart.", "triggers": []any{onNewObservations}})
	delete(noBudget, "cost_cap_usd")
	delete(noBudget, "monthly_cap_usd")
	o := w.agentDraft(model, map[string]any{"request": "watch the cart too", "agent_id": id}, called("submit_agent", noBudget))
	draft := draftOf(t, o)
	if draft["cost_cap_usd"] != 0.3 || draft["monthly_cap_usd"] != float64(7) {
		t.Errorf("a draft that left out the budget reset it: %s", o.raw)
	}
	wantIn(t, o, `"fields":["instructions"]`, `"changed":["instructions"]`, `"add_triggers":[]`, `"remove_triggers":[]`)

	same := agentSubmission(map[string]any{"cost_cap_usd": 0.3, "monthly_cap_usd": 7, "triggers": []any{onNewObservations}})
	o = w.agentDraft(model, map[string]any{"request": "leave it", "agent_id": id}, called("submit_agent", same))
	wantCode(t, o, "cannot_draft")
	wantIn(t, o, "changes nothing on Checkout watcher")
}
