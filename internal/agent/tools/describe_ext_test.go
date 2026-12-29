package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
)

func TestDescribeReadsACardWithItsStateAndSaysWhatItRefuses(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	board := w.dashboard(w.editor, w.general, "Checkout")

	card := w.ok(w.viewer, "describe", map[string]any{"kind": "dashboard", "id": board})
	wantIn(t, card, `"kind":"dashboard"`, `"title":"Checkout"`, "Dashboard in folder General, version 1, 1 panels.", `"links":[{"kind":"panel","id":"note","parent_id":"`+board+`"}]`, `"state":{"name":"saved","allowed_actions":[]}`)
	if card.Step != "Described dashboard "+board {
		t.Errorf("step = %q", card.Step)
	}
	wantIn(t, w.ok(w.viewer, "describe", map[string]any{"kind": "panel", "id": "note", "dashboard_id": board, "budget": 200}), `"title":"note"`, `"parent_id":"`+board+`"`)

	for _, tc := range []struct {
		input map[string]any
		code  string
		says  string
	}{
		{map[string]any{"kind": "team", "id": "x"}, "invalid_request", "kind must be one of alert, answer, block, custom_agent, dashboard, datasource, knowledge, observation, panel, proposal, run, saved_search, service"},
		{map[string]any{"kind": "panel", "id": "note"}, "invalid_request", "a panel needs its dashboard_id"},
		{map[string]any{"kind": "dashboard", "id": board, "observation_id": board}, "invalid_request", "observation_id is only for a block"},
		{map[string]any{"kind": "dashboard", "id": board, "budget": 10}, "invalid_request", "budget must be between 200 and 16000"},
		{map[string]any{"kind": "dashboard", "id": unknownID}, "not_found", "dashboard not found"},
		{map[string]any{"kind": "saved_search", "id": "nope"}, "not_found", "saved search not found"},
	} {
		got := w.call(w.viewer, "describe", tc.input)
		wantCode(t, got, tc.code)
		wantIn(t, got, tc.says)
	}
}

func TestDescribeInAnAdminsRunLeavesOutWhatOnlyAdminsRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	secret := w.folder(w.admin, "Secret")
	w.exec(`UPDATE folders SET admins_only = true WHERE id = $1`, secret)
	payroll := w.dashboard(w.admin, secret, "Payroll")
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil)}

	left := w.okIn(w.admin, run, "describe", map[string]any{"kind": "dashboard", "id": payroll})
	if strings.Contains(left.raw, "Payroll") || strings.Contains(left.raw, "Secret") {
		t.Errorf("an Admin's run described a restricted title: %s", left.raw)
	}
	wantIn(t, left, `"title":""`, "Left out: only Admins can read this dashboard; a private chat reads it.", `"state":null`)
	wantIn(t, w.ok(w.admin, "describe", map[string]any{"kind": "dashboard", "id": payroll}), `"title":"Payroll"`)
	about := tools.Run{Mode: tools.ModeInvestigate, RequestID: run.RequestID, DashboardID: payroll}
	wantIn(t, w.okIn(w.admin, about, "describe", map[string]any{"kind": "dashboard", "id": payroll}), `"title":"Payroll"`)
	wantCode(t, w.call(w.editor, "describe", map[string]any{"kind": "dashboard", "id": payroll}), "not_found")
}

func TestDescribeInARunAboutADashboardShowsItsPanels(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	secret := w.folder(w.admin, "Secret")
	w.exec(`UPDATE folders SET admins_only = true WHERE id = $1`, secret)
	payroll := w.dashboard(w.admin, secret, "Payroll")
	about := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil), DashboardID: payroll}
	panel := w.okIn(w.admin, about, "describe", map[string]any{"kind": "panel", "id": "note", "dashboard_id": payroll})
	if strings.Contains(panel.raw, "Left out") {
		t.Errorf("a run about the dashboard left out its panel: %s", panel.raw)
	}
	wantIn(t, panel, `"title":"note"`)
}

func TestDescribeKeepsToTheRunsDatasources(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	scoped := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil), Datasources: []string{"loki"}}
	for _, input := range []map[string]any{
		{"kind": "datasource", "id": "prom"},
		{"kind": "service", "id": "checkout", "datasource_uid": "prom"},
	} {
		got := w.callIn(w.viewer, scoped, "describe", input)
		wantCode(t, got, tools.CodeOutOfScopeDatasource)
		wantIn(t, got, `datasource \"prom\" is outside this run's scope`)
	}
}
