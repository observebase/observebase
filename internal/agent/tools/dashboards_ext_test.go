package tools_test

import (
	"fmt"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestDashboardToolsCreateReadListAndVersionADashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	team := w.folder(w.editor, "Team").String()

	created := w.ok(w.editor, "create_dashboard", map[string]any{"spec": rawJSON(promSpec("Shop")), "folder_id": team, "summary": "First cut"})
	id := created.str("dashboard_id")
	if created.body["version"] != 1.0 || created.str("url") != "https://observebase.example.com/d/"+id+"/shop" {
		t.Fatalf("create = %s", created.raw)
	}
	again := w.ok(w.editor, "create_dashboard", map[string]any{"spec": rawJSON(promSpec("Shop")), "folder_id": team})
	if again.str("dashboard_id") != id || again.body["replayed"] != true {
		t.Errorf("an identical create = %s, want the saved dashboard replayed", again.raw)
	}

	got := w.ok(w.viewer, "get_dashboard", map[string]any{"dashboard_id": id})
	if got.str("title") != "Shop" || got.str("folder") != "Team" || got.str("summary") != "First cut" || got.str("saved_by") != "eve" {
		t.Errorf("get = %s", got.raw)
	}
	listed := w.ok(w.viewer, "list_dashboards", map[string]any{"order": "name"})
	if items := listed.list("dashboards"); len(items) != 1 || items[0].(map[string]any)["id"] != id {
		t.Errorf("list = %s", listed.raw)
	}
	wantTotalCount(t, listed, 1)

	saved := w.ok(w.editor, "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(promSpec("Shop two"))})
	if saved.body["version"] != 2.0 {
		t.Fatalf("update = %s", saved.raw)
	}
	stale := w.call(w.editor, "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(promSpec("Shop three"))})
	if stale.IsError {
		wantCode(t, stale, "version_conflict")
	}
	patched := w.ok(w.editor, "update_panels", map[string]any{"dashboard_id": id, "parent_version": w.latest(id), "summary": "Add a note",
		"upsert": []any{rawJSON(`{"id":"note","type":"text","title":"Note","content":"hello","gridPos":{"x":12,"y":0,"w":12,"h":8}}`)}})
	if patched.body["version"] != float64(w.latest(id)) {
		t.Errorf("update_panels = %s", patched.raw)
	}
	panels := w.ok(w.viewer, "get_panels", map[string]any{"dashboard_id": id, "ids": []string{"note", "gone"}})
	wantIn(t, panels, `"note"`, `"gone"`)

	versions := w.ok(w.viewer, "list_dashboard_versions", map[string]any{"dashboard_id": id, "limit": 1})
	if len(versions.list("versions")) != 1 || versions.body["next_cursor"] == nil {
		t.Errorf("versions = %s", versions.raw)
	}
	wantTotalCount(t, versions, w.latest(id))
	diff := w.ok(w.viewer, "diff_dashboard_versions", map[string]any{"dashboard_id": id, "from": 1, "to": 2})
	wantIn(t, diff, `/title`, `Shop two`)
	old := w.ok(w.viewer, "get_dashboard", map[string]any{"dashboard_id": id, "version": 1})
	if old.str("title") != "Shop" {
		t.Errorf("version 1 = %s", old.raw)
	}
	wantCode(t, w.call(w.viewer, "get_dashboard", map[string]any{"dashboard_id": id, "version": 99}), "version_not_found")

	latest := w.latest(id)
	restored := w.ok(w.editor, "restore_dashboard_version", map[string]any{"dashboard_id": id, "version": 1, "parent_version": latest})
	if restored.body["version"] != float64(latest+1) {
		t.Errorf("restore = %s", restored.raw)
	}
	copied := w.ok(w.editor, "duplicate_dashboard", map[string]any{"dashboard_id": id, "title": "Shop copy"})
	if copied.str("dashboard_id") == id {
		t.Errorf("duplicate = %s", copied.raw)
	}
	other := w.folder(w.editor, "Other").String()
	moved := w.ok(w.editor, "move_dashboard", map[string]any{"dashboard_id": id, "folder_id": other})
	if w.text(`SELECT folder_id::text FROM dashboards WHERE id = $1`, id) != other {
		t.Errorf("move = %s", moved.raw)
	}
	wantCode(t, w.call(w.editor, "move_dashboard", map[string]any{"dashboard_id": id, "folder_id": unknownID}), "not_found")
	wantCode(t, w.call(w.editor, "move_dashboard", map[string]any{"dashboard_id": id, "folder_id": w.privateFolder(w.editor).String()}), "personal_folder")
}

func (w *world) latest(id string) int {
	w.t.Helper()
	return w.count(`SELECT latest_version FROM dashboards WHERE id = $1`, id)
}

func TestAHiddenDashboardAnswersEveryDashboardToolLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	hidden := w.dashboard(w.editor, w.privateFolder(w.editor), "Mine")
	for _, tc := range []struct {
		tool  string
		input func(id string) map[string]any
	}{
		{"get_dashboard", func(id string) map[string]any { return map[string]any{"dashboard_id": id} }},
		{"get_panels", func(id string) map[string]any { return map[string]any{"dashboard_id": id, "ids": []string{"note"}} }},
		{"list_dashboard_versions", func(id string) map[string]any { return map[string]any{"dashboard_id": id} }},
		{"diff_dashboard_versions", func(id string) map[string]any { return map[string]any{"dashboard_id": id} }},
		{"update_dashboard", func(id string) map[string]any {
			return map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(fmt.Sprintf(textSpec, "X"))}
		}},
		{"update_panels", func(id string) map[string]any {
			return map[string]any{"dashboard_id": id, "parent_version": 1, "summary": "x", "delete": []string{"note"}}
		}},
		{"move_dashboard", func(id string) map[string]any {
			return map[string]any{"dashboard_id": id, "folder_id": w.general.String()}
		}},
		{"duplicate_dashboard", func(id string) map[string]any { return map[string]any{"dashboard_id": id, "title": "Copy"} }},
		{"restore_dashboard_version", func(id string) map[string]any {
			return map[string]any{"dashboard_id": id, "version": 1, "parent_version": 1}
		}},
		{"list_proposals", func(id string) map[string]any { return map[string]any{"dashboard_id": id} }},
		{"list_dashboard_viewers", func(id string) map[string]any { return map[string]any{"dashboard_id": id} }},
		{"pin_dashboard", func(id string) map[string]any { return map[string]any{"dashboard_id": id} }},
		{"set_home_dashboard", func(id string) map[string]any { return map[string]any{"dashboard_id": id} }},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			hiddenOut := w.call(w.admin, tc.tool, tc.input(hidden))
			unknownOut := w.call(w.admin, tc.tool, tc.input(unknownID))
			wantCode(t, unknownOut, "not_found")
			if hiddenOut.raw != unknownOut.raw {
				t.Errorf("hidden %s, unknown %s", hiddenOut.raw, unknownOut.raw)
			}
		})
	}
}

func TestDashboardSavesAreRefusedWithTheirReasons(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.dashboard(w.editor, w.general, "Shop")
	html := `{"specVersion":"0","title":"H","time":{"from":"now-1h","to":"now"},"panels":[{"id":"h","type":"text","mode":"html","content":"<b>x</b>","gridPos":{"x":0,"y":0,"w":6,"h":4}}]}`
	placeholder := `{"specVersion":"0","title":"P","time":{"from":"now-1h","to":"now"},"panels":[{"id":"p","type":"placeholder","title":"Gone","reason":"unsupported","sourceType":"x","gridPos":{"x":0,"y":0,"w":6,"h":4}}]}`
	actions := `{"specVersion":"0","title":"A","time":{"from":"now-1h","to":"now"},"panels":[{"id":"a","type":"stat","title":"A","datasource":"prom","queries":[{"query":"vector(1)"}],"actions":[{"title":"Go","url":"https://example.com/hook"}],"gridPos":{"x":0,"y":0,"w":6,"h":4}}]}`
	for _, tc := range []struct {
		name, tool string
		input      map[string]any
		code, want string
	}{
		{"html", "create_dashboard", map[string]any{"spec": rawJSON(html)}, "invalid_spec", "html_not_allowed"},
		{"placeholder", "create_dashboard", map[string]any{"spec": rawJSON(placeholder)}, "invalid_spec", "placeholder_not_allowed"},
		{"actions", "create_dashboard", map[string]any{"spec": rawJSON(actions)}, "invalid_spec", "action_not_allowed"},
		{"html on update", "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(html)}, "invalid_spec", "html_not_allowed"},
		{"html in a patch", "update_panels", map[string]any{"dashboard_id": id, "parent_version": 1, "summary": "x",
			"upsert": []any{rawJSON(`{"id":"note","type":"text","mode":"html","content":"<i>x</i>"}`)}}, "invalid_spec", "html_not_allowed"},
		{"missing spec", "create_dashboard", map[string]any{}, "invalid_request", "spec"},
		{"build fields", "create_dashboard", map[string]any{"spec": rawJSON(promSpec("B")), "finish": true}, "invalid_request", "finish"},
		{"bad folder", "create_dashboard", map[string]any{"spec": rawJSON(promSpec("B")), "folder_id": "x"}, "invalid_request", "folder_id"},
		{"unknown folder", "create_dashboard", map[string]any{"spec": rawJSON(promSpec("B")), "folder_id": unknownID}, "not_found", "folder"},
		{"bad schema", "create_dashboard", map[string]any{"spec": rawJSON(`{"title":1}`)}, "invalid_spec", "issues"},
		{"empty query", "create_dashboard", map[string]any{"spec": rawJSON(`{"specVersion":"0","title":"E","time":{"from":"now-1h","to":"now"},"panels":[{"id":"e","type":"stat","title":"E","datasource":"prom","queries":[{"query":"absent_metric_x"}],"gridPos":{"x":0,"y":0,"w":6,"h":4}}]}`)}, "invalid_spec", "query_empty"},
		{"no summary", "update_panels", map[string]any{"dashboard_id": id, "parent_version": 1}, "invalid_request", "summary"},
		{"bad parent", "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 0, "spec": rawJSON(promSpec("B"))}, "invalid_request", "parent_version"},
		{"bad order", "list_dashboards", map[string]any{"order": "size"}, "invalid_request", "order"},
		{"bad cursor", "list_dashboards", map[string]any{"cursor": "nope"}, "invalid_request", "cursor"},
		{"bad limit", "list_dashboards", map[string]any{"limit": 0}, "invalid_request", "limit"},
		{"bad version", "get_dashboard", map[string]any{"dashboard_id": id, "version": 0}, "invalid_request", "version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.call(w.editor, tc.tool, tc.input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.want)
		})
	}
}

func TestACommenterChangeToADashboardBecomesAProposal(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	carl := w.user("carl", auth.RoleCommenter)
	id := w.dashboard(w.editor, w.general, "Shop")
	wantCode(t, w.call(w.viewer, "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(fmt.Sprintf(textSpec, "V"))}), "forbidden_role")
	o := w.call(carl, "update_dashboard", map[string]any{"dashboard_id": id, "parent_version": 1, "spec": rawJSON(fmt.Sprintf(textSpec, "Shop by vic"))})
	if o.IsError || o.code() != "proposed" || w.latest(id) != 1 || o.str("proposal_id") == "" {
		t.Fatalf("proposal = %s", o.raw)
	}
	listed := w.ok(w.editor, "list_proposals", map[string]any{"dashboard_id": id})
	wantIn(t, listed, o.str("proposal_id"))
	got := w.ok(carl, "get_proposal", map[string]any{"proposal_id": o.str("proposal_id")})
	wantIn(t, got, "Shop by vic")
	wantCode(t, w.call(carl, "merge_proposal", map[string]any{"proposal_id": o.str("proposal_id"), "revision": 1}), "forbidden_role")
	merged := w.ok(w.editor, "merge_proposal", map[string]any{"proposal_id": o.str("proposal_id"), "revision": 1})
	if w.latest(id) != 2 {
		t.Errorf("merge = %s", merged.raw)
	}

	second := w.call(carl, "update_panels", map[string]any{"dashboard_id": id, "parent_version": 2, "summary": "Retitle",
		"dashboard": map[string]any{"title": "Retitled"}})
	if second.code() != "proposed" {
		t.Fatalf("second proposal = %s", second.raw)
	}
	discarded := w.ok(carl, "discard_proposal", map[string]any{"proposal_id": second.str("proposal_id"), "reason": "never mind"})
	wantIn(t, discarded, "discarded")
	wantCode(t, w.call(carl, "get_proposal", map[string]any{"proposal_id": unknownID}), "not_found")
}
