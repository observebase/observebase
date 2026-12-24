package tools_test

import (
	"encoding/json"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/studio"
)

func backtestsOf(t *testing.T, o out) []map[string]any {
	t.Helper()
	items, _ := o.body["backtests"].([]any)
	out := make([]map[string]any, len(items))
	for i, item := range items {
		out[i], _ = item.(map[string]any)
	}
	return out
}

func rowsOf(t *testing.T, draft map[string]any) []map[string]any {
	t.Helper()
	items, _ := changeOf(t, draft)["rows"].([]any)
	rows := make([]map[string]any, len(items))
	for i, item := range items {
		rows[i], _ = item.(map[string]any)
	}
	return rows
}

func rowFor(rows []map[string]any, field, state string) map[string]any {
	for _, row := range rows {
		if row["field"] == field && row["state"] == state {
			return row
		}
	}
	return nil
}

func TestDraftAgentBacktestsEveryTriggerOfANewDraftOverTheWindow(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	submit := called("submit_agent", agentSubmission(map[string]any{"triggers": []any{onNewObservations, everyHour}}))

	o := w.agentDraft(model, map[string]any{"request": "watch checkout", "window_seconds": 86400}, submit)
	draftOf(t, o)
	backtests := backtestsOf(t, o)
	if o.body["window_seconds"] != float64(86400) || len(backtests) != 2 || backtests[0]["trigger_index"] != float64(0) || backtests[1]["trigger_index"] != float64(1) {
		t.Fatalf("backtests = %s", o.raw)
	}
	hourly, _ := backtests[1]["backtest"].(map[string]any)
	if hourly["kind"] != "schedule" || hourly["would_wake"] != float64(24) || backtests[1]["problem"] != nil {
		t.Errorf("hourly schedule over a day = %v", backtests[1])
	}

	o = w.agentDraft(model, map[string]any{"request": "watch checkout"}, submit)
	if o.body["window_seconds"] != float64(604800) {
		t.Errorf("default window = %s", o.raw)
	}
	hourly, _ = backtestsOf(t, o)[1]["backtest"].(map[string]any)
	if hourly["would_wake"] != float64(168) {
		t.Errorf("hourly schedule over a week = %v", hourly)
	}
}

func TestDraftAgentRefusesAWindowOutsideAnHourToThirtyDays(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	model.script(called("submit_agent", agentSubmission(map[string]any{"triggers": []any{everyHour}})))
	for _, seconds := range []int{0, 3599, 2592001, -1} {
		wantCode(t, w.call(w.editor, "draft_agent", map[string]any{"request": "watch checkout", "window_seconds": seconds}), "invalid_request")
	}
	if len(model.asked) != 0 {
		t.Errorf("the model was asked %d times for a refused window", len(model.asked))
	}
	for _, seconds := range []int{3600, 2592000} {
		model.script(called("submit_agent", agentSubmission(map[string]any{"triggers": []any{everyHour}})))
		o := w.call(w.editor, "draft_agent", map[string]any{"request": "watch checkout", "window_seconds": seconds})
		draftOf(t, o)
		if o.body["window_seconds"] != float64(seconds) {
			t.Errorf("window %d = %s", seconds, o.raw)
		}
	}
}

func TestDraftAgentChangeListsARowForEachMoveAndBacktestsOnlyTheAddedTriggers(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	saved := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.5, "monthly_cap_usd": 20, "triggers": []any{onNewObservations, everyHour}})
	id := saved.str("id")
	schedule := w.triggerIDs(id)["schedule"]

	submit := called("submit_agent", agentSubmission(map[string]any{
		"instructions": "Watch checkout and the cart.", "cost_cap_usd": 0.25,
		"tools": []string{"list_dashboards"}, "triggers": []any{onNewObservations, onNewDashboards},
	}))
	o := w.agentDraft(model, map[string]any{"request": "also watch the cart", "agent_id": id}, submit)
	draft := draftOf(t, o)
	change := changeOf(t, draft)
	if change["from_version"] != float64(1) || change["to_version"] != float64(2) || change["base_version"] != float64(1) {
		t.Fatalf("change = %v", change)
	}
	rows := rowsOf(t, draft)
	if len(rows) != 5 {
		t.Fatalf("rows = %v", rows)
	}
	if row := rowFor(rows, "instructions", "changed"); row == nil || row["before"] != "Watch checkout for errors." || row["after"] != "Watch checkout and the cart." {
		t.Errorf("instructions row = %v", row)
	}
	if row := rowFor(rows, "tools", "removed"); row == nil || len(row["after"].([]any)) != 1 || len(row["before"].([]any)) != 2 {
		t.Errorf("tools row = %v", row)
	}
	if row := rowFor(rows, "budget", "changed"); row == nil || row["before"].(map[string]any)["cost_cap_usd"] != 0.5 || row["after"].(map[string]any)["cost_cap_usd"] != 0.25 {
		t.Errorf("budget row = %v", row)
	}
	removed := rowFor(rows, "trigger", "removed")
	if removed == nil || removed["trigger_id"] != schedule || removed["after"] != nil || removed["before"].(map[string]any)["kind"] != "schedule" {
		t.Errorf("removed trigger row = %v", removed)
	}
	added := rowFor(rows, "trigger", "added")
	if added == nil || added["trigger_index"] != float64(1) || added["before"] != nil || added["after"].(map[string]any)["kind"] != "event" {
		t.Errorf("added trigger row = %v", added)
	}

	backtests := backtestsOf(t, o)
	if len(backtests) != 1 || backtests[0]["trigger_index"] != float64(1) || backtests[0]["backtest"] == nil {
		t.Errorf("backtests = %v, want only the added trigger", backtests)
	}

	revised := w.agentDraft(model, map[string]any{"request": "keep the budget", "previous": draft}, called("submit_agent", agentSubmission(map[string]any{
		"instructions": "Watch checkout and the cart.", "tools": []string{"list_dashboards"}, "triggers": []any{onNewObservations, onNewDashboards},
	})))
	if rowFor(rowsOf(t, draftOf(t, revised)), "budget", "changed") != nil {
		t.Errorf("a revision still lists the budget it put back: %s", revised.raw)
	}
}

func TestDraftAgentChangeMarksWhatItAddsAndTakesAway(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.5, "monthly_cap_usd": 20}).str("id")

	o := w.agentDraft(model, map[string]any{"request": "read nothing and use no tools", "agent_id": id}, called("submit_agent", agentSubmission(map[string]any{"datasource_uids": []string{}, "tools": []string{}})))
	rows := rowsOf(t, draftOf(t, o))
	if reads := rowFor(rows, "reads", "removed"); reads == nil || reads["before"].(map[string]any)["datasource_uids"].([]any)[0] != "prom" || len(reads["after"].(map[string]any)["datasource_uids"].([]any)) != 0 {
		t.Errorf("reads row = %v", reads)
	}
	if rowFor(rows, "tools", "removed") == nil {
		t.Errorf("tools row missing in %v", rows)
	}
	if len(backtestsOf(t, o)) != 0 {
		t.Errorf("a change that adds no trigger backtested %s", o.raw)
	}
}

func TestEditingATriggerOfADraftAnswersItsBacktestsAndAnEditOfAnotherFieldDoesNot(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "watch checkout"}, called("submit_agent", agentSubmission(map[string]any{"triggers": []any{onNewObservations}}))))
	runID := runIDOf(t, draft)
	ctx := as(t.Context(), w.editor)

	var triggers []studio.TriggerRequest
	if err := json.Unmarshal([]byte(`[{"kind":"schedule","schedule":{"interval_seconds":3600}},{"kind":"schedule","schedule":{"interval_seconds":7200}}]`), &triggers); err != nil {
		t.Fatal(err)
	}
	window := int64(86400)
	edited, err := w.reg.EditAgentDraft(ctx, runID, tools.AgentDraftEdit{Triggers: &triggers, WindowSeconds: &window})
	if err != nil {
		t.Fatal(err)
	}
	if edited.WindowSeconds != 86400 || len(edited.Backtests) != 2 || edited.Backtests[0].TriggerIndex != 0 || edited.Backtests[1].Backtest == nil || edited.Backtests[1].Backtest.WouldWake != 12 {
		t.Errorf("backtests = %+v over %d seconds", edited.Backtests, edited.WindowSeconds)
	}

	renamed, err := w.reg.EditAgentDraft(ctx, runID, tools.AgentDraftEdit{Name: pointerTo("Renamed")})
	if err != nil {
		t.Fatal(err)
	}
	if len(renamed.Backtests) != 0 {
		t.Errorf("an edit that leaves the triggers alone answered backtests %+v", renamed.Backtests)
	}

	bad := int64(60)
	if _, err := w.reg.EditAgentDraft(ctx, runID, tools.AgentDraftEdit{Triggers: &triggers, WindowSeconds: &bad}); err == nil {
		t.Error("a window under an hour was taken")
	}
	if n := w.count(`SELECT count(*) FROM run_drafts WHERE run_id = $1 AND body::text LIKE '%backtests%'`, runID); n != 0 {
		t.Errorf("%d stored drafts hold backtests", n)
	}
}
