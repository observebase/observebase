package tools_test

import (
	"maps"
	"strings"
	"testing"
)

const strangerRun = "0a1b2c3d-0000-4000-8000-000000000042"

func copyOf(m map[string]any) map[string]any { return maps.Clone(m) }

func TestMergeAgentDraftSavesTheChangeAsOneVersion(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.5, "monthly_cap_usd": 20, "triggers": []any{onNewObservations, everyHour}}).str("id")
	version := w.ok(w.editor, "get_custom_agent", map[string]any{"id": id}).body["version"].(float64)

	submit := called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.25, "triggers": []any{onNewObservations, onNewDashboards}}))
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "watch new dashboards, stop the hourly run, spend less", "agent_id": id}, submit))

	wantCode(t, w.call(w.viewer, "merge_agent_draft", map[string]any{"agent_id": id, "draft": draft}), "not_found")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": w.customAgent(map[string]any{"name": "Other watcher"}).str("id"), "draft": draft}), "invalid_request")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": map[string]any{"number": 1, "name": "Checkout watcher"}}), "invalid_request")

	partial := map[string]any{"number": draft["number"], "change": draft["change"], "cost_cap_usd": 0.25}
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": partial}), "invalid_request")
	badFolder := copyOf(draft)
	badFolder["folder_ids"] = []string{"not-a-folder"}
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": badFolder}), "invalid_request")
	keepsHourly := copyOf(draft)
	keepsHourly["change"] = copyOf(changeOf(t, draft))
	keepsHourly["change"].(map[string]any)["remove_triggers"] = []string{}
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": keepsHourly}), "version_conflict")
	upper := copyOf(draft)
	upper["change"] = copyOf(changeOf(t, draft))
	upper["change"].(map[string]any)["agent_id"] = strings.ToUpper(id)

	merged := w.ok(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": upper})
	if merged.body["version"] != version+1 || merged.body["cost_cap_usd"] != 0.25 {
		t.Errorf("merged = %s, want version %v with the new budget", merged.raw, version+1)
	}
	if kinds := w.triggerIDs(id); kinds["schedule"] != "" || kinds["event"] == "" {
		t.Errorf("triggers after the merge = %v, want the hourly run gone", kinds)
	}
	if n := w.count(`SELECT count(*) FROM agent_triggers WHERE agent_id = $1`, id); n != 2 {
		t.Errorf("the merge left %d triggers, want 2", n)
	}
	wantIn(t, w.ok(w.editor, "list_agent_versions", map[string]any{"id": id}), `"how":"asked_observer"`, `"run_id":"`+draft["run_id"].(string)+`"`)

	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": draft}), "version_conflict")
}

func TestMergeAgentDraftRefusesADraftThatChangesNothing(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.3, "monthly_cap_usd": 7, "triggers": []any{onNewObservations}}).str("id")
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "spend less", "agent_id": id}, called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.2, "monthly_cap_usd": 7, "triggers": []any{onNewObservations}}))))
	draft["cost_cap_usd"] = 0.3
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": draft}), "invalid_request")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": "nope", "draft": draft}), "not_found")
}

func TestMergeAgentDraftRefusesADraftWhoseTriggerWasEditedSince(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.5, "monthly_cap_usd": 20, "triggers": []any{everyHour}}).str("id")
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "spend less", "agent_id": id}, called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.25, "triggers": []any{everyHour}}))))
	w.ok(w.editor, "update_agent_trigger", map[string]any{"id": id, "trigger_id": w.triggerIDs(id)["schedule"], "schedule": map[string]any{"interval_seconds": 7200}})
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": draft}), "version_conflict")
}

func TestMergeAgentDraftKeepsNoRunThatIsNotTheCallersOwnDraftOfThatAgent(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.5, "monthly_cap_usd": 20, "triggers": []any{onNewObservations}}).str("id")
	submit := called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.25, "triggers": []any{onNewObservations}}))
	draft := copyOf(draftOf(t, w.agentDraft(model, map[string]any{"request": "spend less", "agent_id": id}, submit)))
	draft["run_id"] = strangerRun

	w.ok(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": draft})
	got := w.ok(w.editor, "list_agent_versions", map[string]any{"id": id})
	wantIn(t, got, `"how":"asked_observer"`, `"run_id":null`)
}
