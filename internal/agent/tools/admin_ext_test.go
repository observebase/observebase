package tools_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	grafanaJSON = `{"title":"Graf","panels":[{"id":1,"type":"stat","title":"S","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"prom"},"targets":[{"expr":"vector(1)","refId":"A"}]}]}`
	grafanaHTML = `{"title":"Html","panels":[{"id":2,"type":"text","title":"Notes","gridPos":{"x":6,"y":0,"w":6,"h":4},"options":{"mode":"html","content":"<b>imported</b>"}}]}`
)

func TestImportsAreTheOneTolerantFirstSave(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	imported := w.ok(w.editor, "import_grafana_dashboard", map[string]any{"json": grafanaJSON})
	id := imported.str("dashboard_id")
	if imported.body["version"] != 1.0 || imported.str("folder") != "My Dashboards" || imported.body["updated"] != false {
		t.Fatalf("import = %s", imported.raw)
	}
	again := w.ok(w.editor, "import_grafana_dashboard", map[string]any{"json": grafanaJSON, "update_dashboard": id})
	if again.str("dashboard_id") != id {
		t.Errorf("an update import = %s", again.raw)
	}
	if got := w.ok(w.editor, "get_dashboard", map[string]any{"dashboard_id": id}); strings.Contains(got.raw, `"refId"`) {
		t.Errorf("get_dashboard returns the Grafana JSON: %s", got.raw)
	}
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"HTML the agent cannot write", map[string]any{"json": grafanaHTML}, "import_content_not_allowed"},
		{"not JSON", map[string]any{"json": "{"}, "invalid_json"},
		{"an unknown dashboard", map[string]any{"json": grafanaJSON, "update_dashboard": unknownID}, "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, w.call(w.editor, "import_grafana_dashboard", tc.input), tc.code) })
	}
}

func TestAdminOnlyToolsReadTheAuditTrailAndHealth(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	w.folder(w.editor, "Team")
	for _, tool := range []string{"search_audit_events", "list_audit_fields", "get_audit_histogram", "run_dashboard_health"} {
		wantCode(t, w.call(w.editor, tool, nil), "forbidden_role")
	}
	fields := w.ok(w.admin, "list_audit_fields", nil)
	wantIn(t, fields, `"name":"action"`)
	var found out
	eventually(t, "the folder.create audit event", func() bool {
		found = w.ok(w.admin, "search_audit_events", map[string]any{"query": "action:folder.create"})
		return len(found.list("events")) == 1
	})
	wantTotalCount(t, found, 1)
	event := found.list("events")[0].(map[string]any)
	wantIn(t, w.ok(w.admin, "get_audit_event", map[string]any{"id": event["id"]}), `"action":"folder.create"`)
	wantCode(t, w.call(w.admin, "get_audit_event", map[string]any{"id": unknownID}), "not_found")
	wantIn(t, w.ok(w.admin, "list_audit_facets", map[string]any{"field": "action"}), `"value":"folder.create"`)
	if o := w.ok(w.admin, "get_audit_histogram", map[string]any{"query": "action:folder.create"}); o.body["total"] != 1.0 {
		t.Errorf("get_audit_histogram = %.300s", o.raw)
	}
	wantIn(t, w.ok(w.admin, "aggregate_audit_events", map[string]any{"query": `{"aggs":{"by":{"terms":{"field":"action"}}}}`}), "folder.create")
	wantCode(t, w.call(w.admin, "search_audit_events", map[string]any{"query": "action:("}), "query_invalid")

	health := w.ok(w.viewer, "list_dashboard_health", nil)
	wantIn(t, health, `"dashboards":[]`, `"job":{"running":false}`)
	wantCode(t, w.call(w.viewer, "list_dashboard_health", map[string]any{"kind": "sad"}), "invalid_request")
	wantIn(t, w.ok(w.admin, "run_dashboard_health", nil), `"started":true`)
}

func TestShowPanelDrawsAQueryOrASavedPanel(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	created := w.ok(w.editor, "create_dashboard", map[string]any{"spec": rawJSON(promSpec("Shop")), "folder_id": w.general.String()})
	id := created.str("dashboard_id")
	text := w.dashboard(w.editor, w.general, "Notes")

	adhoc := w.ok(w.viewer, "show_panel", map[string]any{"datasource": "prom", "query": "vector(1)", "title": "One"})
	if !strings.HasPrefix(adhoc.str("open_url"), "https://observebase.example.com/explore/metrics/prom?") {
		t.Errorf("show_panel = %s", adhoc.raw)
	}
	saved := w.ok(w.viewer, "show_panel", map[string]any{"dashboard_id": id, "panel": "up"})
	wantIn(t, saved, `"frames":1`)
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"a text panel", map[string]any{"dashboard_id": text, "panel": "note"}, "invalid_request"},
		{"an unknown panel", map[string]any{"dashboard_id": id, "panel": "nope"}, "panel_not_found"},
		{"a hidden dashboard", map[string]any{"dashboard_id": unknownID, "panel": "up"}, "not_found"},
		{"nothing to show", map[string]any{}, "invalid_request"},
		{"both a query and a panel", map[string]any{"dashboard_id": id, "panel": "up", "query": "vector(1)"}, "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, w.call(w.viewer, "show_panel", tc.input), tc.code) })
	}
}

func TestASuggestRunProposesOnePanelAndSavesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	created := w.ok(w.editor, "create_dashboard", map[string]any{"spec": rawJSON(promSpec("Shop")), "folder_id": w.general.String()})
	id := created.str("dashboard_id")
	base, err := spec.Parse([]byte(promSpec("Shop")))
	if err != nil {
		t.Fatal(err)
	}
	run := tools.Run{Mode: tools.ModeSuggest, RequestID: w.request(w.editor, "ask", nil), DashboardID: id, ParentVersion: 1, PanelID: "up", Base: base}
	changed := strings.Replace(promSpec("Shop"), `"title":"Up"`, `"title":"Up now"`, 1)
	o := w.okIn(w.editor, run, "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(changed)})
	if o.body["suggested"] != true || o.str("panel_id") != "up" || w.latest(id) != 1 {
		t.Errorf("suggest = %s", o.raw)
	}
	patched := w.okIn(w.editor, run, "update_panels", map[string]any{"dashboard_id": id, "parent_version": 1, "summary": "x",
		"upsert": []any{rawJSON(`{"id":"up","type":"stat","title":"Up stat","datasource":"prom","queries":[{"query":"vector(1)"}]}`)}})
	wantIn(t, patched, `"suggested":true`, "Up stat")
	wantCode(t, w.callIn(w.editor, run, "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(fmt.Sprintf(textSpec, "Other"))}), "invalid_request")
	wantCode(t, w.callIn(w.editor, run, "create_dashboard", map[string]any{"spec": rawJSON(promSpec("New"))}), "invalid_request")

	gone := run
	gone.ParentVersion = 9
	failing := `{"id":"up","type":"stat","title":"Up","datasource":"prom","queries":[{"query":"sum(up"}]}`
	for _, tc := range []struct {
		name   string
		run    tools.Run
		tool   string
		change string
		code   string
		says   string
	}{
		{"a row", run, "update_panels", `{"id":"up","type":"row","title":"Group"}`, "invalid_request", "must stay a panel"},
		{"HTML", run, "update_panels", `{"id":"up","type":"text","mode":"html","content":"<b>x</b>"}`, "invalid_spec", "html_not_allowed"},
		{"a panel off the grid", run, "update_panels", `{"id":"up","type":"stat","title":"Up","datasource":"prom","gridPos":{"x":20,"y":0,"w":12,"h":8},"queries":[{"query":"vector(1)"}]}`, "invalid_spec", "gridPos"},
		{"a query that fails", run, "update_panels", failing, "invalid_spec", "query_invalid"},
		{"a query that fails on a withdrawn base", gone, "update_panels", failing, "invalid_spec", "query_invalid"},
		{"a Spec that does not parse", run, "update_dashboard", `{"specVersion":"0","panels":[]}`, "invalid_spec", "title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := map[string]any{"dashboard_id": id, "parent_version": 1, "summary": "x", "upsert": []any{rawJSON(tc.change)}}
			if tc.tool == "update_dashboard" {
				input = map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(tc.change)}
			}
			o := w.callIn(w.editor, tc.run, tc.tool, input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.says)
		})
	}
	if w.latest(id) != 1 {
		t.Errorf("a refused suggestion saved version %d", w.latest(id))
	}
}
