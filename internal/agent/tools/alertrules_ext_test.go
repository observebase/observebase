package tools_test

import (
	"fmt"
	"strings"
	"testing"
)

func (w *world) alertRule(name string) string {
	w.t.Helper()
	var id string
	if err := w.db.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO alert_rules (workspace_id, name, kind, source, comparison, threshold, hold_seconds, interval_seconds, state, created_by_kind, created_by_id, created_by_name)
		SELECT id, $1, 'service_signal', '{"datasource_uid":"prom","signal":"error_rate","service":"checkout"}', 'above', 5, 60, 60, 'active', 'user', $2, 'Ed' FROM workspaces LIMIT 1 RETURNING id::text`, name, w.editor.ID).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestListAlertRulesShowsWhatEachWatches(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	wantIn(t, w.ok(w.viewer, "list_alert_rules", nil), `"alert_rules":[]`)
	id := w.alertRule("Checkout errors")
	w.alertRule("Slow carts")

	wantIn(t, w.ok(w.viewer, "list_alert_rules", nil), `"name":"Checkout errors"`, `"name":"Slow carts"`, `"left_out":0`)
	one := w.ok(w.viewer, "list_alert_rules", map[string]any{"name": "CHECKOUT"})
	wantIn(t, one, `"id":"`+id+`"`, `"signal":"error_rate"`, `"comparison":"above"`, `"threshold":5`, `"hold_seconds":60`, `"state":"active"`, `"status":"ok"`)
	if strings.Contains(one.raw, "Slow carts") {
		t.Errorf("a rule of another name came back: %s", one.raw)
	}
}

func TestListAlertRulesCountsWhatDoesNotFit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	for i := range 200 {
		w.alertRule(fmt.Sprintf("%s %d", strings.Repeat("long ", 60), i))
	}
	all := w.ok(w.viewer, "list_alert_rules", nil)
	leftOut, _ := all.body["left_out"].(float64)
	if shown := len(all.list("alert_rules")); leftOut == 0 || shown+int(leftOut) != 200 {
		t.Errorf("%d shown and %v left out, want 200 together", shown, leftOut)
	}
}

func TestDraftAgentWakesOnAnAlertRuleOfTheContext(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.alertRule("Checkout errors")
	trigger := map[string]any{"kind": "event", "event": map[string]any{"types": []string{"alert.opened"}, "alert_rule_id": id}}
	o := w.agentDraft(model, map[string]any{"request": "look into checkout errors"}, called("submit_agent", agentSubmission(map[string]any{"triggers": []any{trigger}})))
	draftOf(t, o)
	wantIn(t, o, `"alert_rule_id":"`+id+`"`)
	wantContext(t, model, "alert rules a trigger may name", "- "+id+" Checkout errors", "error_rate")
}
