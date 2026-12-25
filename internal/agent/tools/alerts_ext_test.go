package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/revisions"
)

func TestListAlertsNarrowsAndPages(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	fired := func(name, severity, startsAt string) alerts.Incoming {
		return alerts.Incoming{
			Labels:      map[string]string{"alertname": name, "severity": severity, "service": "checkout"},
			Annotations: map[string]string{"summary": name + " is firing"},
			StartsAt:    startsAt,
		}
	}
	if _, err := alerts.New(w.db.DB, w.access).Receive(t.Context(), w.editor, []alerts.Incoming{
		fired("DiskFull", "Critical", "2026-12-01T10:00:00Z"),
		fired("SlowCarts", "warning", "2026-12-01T11:00:00Z"),
	}); err != nil {
		t.Fatal(err)
	}

	first := w.ok(w.viewer, "list_alerts", map[string]any{"limit": 1})
	wantIn(t, first, `"title":"SlowCarts"`, `"state":"firing"`, `"summary":"SlowCarts is firing"`)
	if strings.Contains(first.raw, "DiskFull") {
		t.Errorf("the first page holds the second alert: %s", first.raw)
	}
	second := w.ok(w.viewer, "list_alerts", map[string]any{"limit": 1, "cursor": first.str("next_cursor")})
	wantIn(t, second, `"title":"DiskFull"`, `"next_cursor":null`)

	critical := w.ok(w.viewer, "list_alerts", map[string]any{"severity": "CRITICAL", "service": "checkout"})
	wantIn(t, critical, "DiskFull")
	if strings.Contains(critical.raw, "SlowCarts") {
		t.Errorf("a warning came back for critical: %s", critical.raw)
	}
	wantIn(t, w.ok(w.viewer, "list_alerts", map[string]any{"state": "resolved"}), `"alerts":[]`)

	for _, input := range []map[string]any{{"cursor": "nope"}, {"limit": 201}, {"state": "open"}} {
		wantCode(t, w.call(w.viewer, "list_alerts", input), "invalid_request")
	}
}

func TestARunThatAnAlertStartedEndsWithAVerdictForThoseWhoSeeItsFinding(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	service := alerts.New(w.db.DB, w.access)
	if _, err := service.Receive(t.Context(), w.editor, []alerts.Incoming{{Labels: map[string]string{"alertname": "DiskFull"}}}); err != nil {
		t.Fatal(err)
	}
	alert := w.uuid(`SELECT id FROM alerts`)
	created := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}})
	runID := mustID(t, w.ok(w.editor, "run_custom_agent", map[string]any{"id": created.str("id")}).str("run_id"))
	w.exec(`UPDATE runs SET input = jsonb_set(input, '{scope,agent,alert_id}', to_jsonb($2::text)) WHERE id = $1`, runID, alert.String())
	row, err := revisions.LoadRun(t.Context(), w.db.Queries(), runID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := tools.RunFor(revisions.RequestOf(row))
	if err != nil {
		t.Fatal(err)
	}

	finding := map[string]any{"title": "Disk use", "markdown": "The disk is at 91%."}
	wantIn(t, w.callIn(w.editor, run, "save_answer", finding), "verdict is required, because an alert started this run")
	finding["verdict"] = map[string]any{"action": "act_later", "reason": "The disk fills in nine days."}
	manual := run
	manual.AlertID = ""
	wantIn(t, w.callIn(w.editor, manual, "save_answer", finding), "verdict applies only to a run that an alert started")
	w.okIn(w.editor, run, "save_answer", finding)

	given, err := service.Verdicts(t.Context(), w.editor, alert)
	if err != nil || len(given) != 1 {
		t.Fatalf("verdicts = %+v, %v", given, err)
	}
	if got := given[0]; got.Action != alerts.ActLater || got.Reason != "The disk fills in nine days." || got.RunID != runID.String() || got.ObservationID != created.str("observation_id") || got.AgentName == "" {
		t.Errorf("verdict = %+v", got)
	}
	if got := w.text(`SELECT data - 'run_id' FROM activity WHERE type = 'alert.verdict_given' AND target_id = $1`, alert); got != `{"title": "DiskFull", "verdict": "act_later"}` {
		t.Errorf("event data = %s", got)
	}
	card := map[string]any{"kind": "alert", "id": alert.String()}
	wantIn(t, w.ok(w.editor, "describe", card), "act_later. The disk fills in nine days.")

	w.exec(`UPDATE observations SET folder_id = $2 WHERE id = $1`, created.str("observation_id"), w.folder(w.editor, "Shared"))
	if given, err := service.Verdicts(t.Context(), w.viewer, alert); err != nil || len(given) != 1 {
		t.Errorf("a viewer reads %+v, %v, want the verdict", given, err)
	}
	w.exec(`UPDATE runs SET read_restricted = true WHERE id = $1`, runID)
	if given, err := service.Verdicts(t.Context(), w.viewer, alert); err != nil || len(given) != 0 {
		t.Errorf("a viewer reads a verdict from Admin-only data: %+v, %v", given, err)
	}
	if given, err := service.Verdicts(t.Context(), w.admin, alert); err != nil || len(given) != 1 {
		t.Errorf("an Admin reads %+v, %v, want the verdict", given, err)
	}
	if seen := w.ok(w.admin, "describe", card); strings.Contains(seen.raw, "nine days") {
		t.Errorf("a card without the Admin-only mark shows an Admin-only verdict: %s", seen.raw)
	}
	w.exec(`UPDATE runs SET read_restricted = false WHERE id = $1`, runID)

	w.exec(`UPDATE observations SET folder_id = $2 WHERE id = $1`, created.str("observation_id"), w.privateFolder(w.editor))
	if given, err := service.Verdicts(t.Context(), w.viewer, alert); err != nil || len(given) != 0 {
		t.Errorf("a viewer who can't see the observation reads %+v, %v", given, err)
	}
	if seen := w.ok(w.viewer, "describe", card); strings.Contains(seen.raw, "nine days") {
		t.Errorf("the card shows a hidden verdict: %s", seen.raw)
	}
}
