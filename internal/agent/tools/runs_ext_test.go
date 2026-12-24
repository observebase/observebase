package tools_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
)

func TestTheRegistryRefusesCallsItCannotRunWithAFixedCode(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	inv := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.editor, "ask", nil)}
	for _, tc := range []struct {
		name, tool string
		run        *tools.Run
		by         auth.Principal
		input      any
		code, want string
	}{
		{"unknown tool", "nope", nil, w.editor, nil, "unknown_tool", `unknown tool \"nope\"`},
		{"role below the tool", "search_audit_events", nil, w.viewer, nil, "forbidden_role", `"needed_role":"admin"`},
		{"role below the tool in a run", "list_audit_fields", &inv, w.editor, nil, "forbidden_role", "editor"},
		{"unknown field names the MCP fields", "list_dashboard_viewers", nil, w.editor, map[string]any{"bogus": 1}, "invalid_request", "takes dashboard_id"},
		{"unknown field names the agent fields", "list_folders", &inv, w.editor, map[string]any{"bogus": 1}, "invalid_request", "takes include_restricted"},
		{"not an object", "list_folders", nil, w.editor, `[1]`, "invalid_request", "JSON object"},
		{"two objects", "list_folders", nil, w.editor, `{} {}`, "invalid_request", "single JSON object"},
		{"not an integer", "list_dashboards", nil, w.editor, map[string]any{"limit": 1.5}, "invalid_request", "integer"},
		{"agent-only tool over MCP", "save_answer", nil, w.editor, map[string]any{"markdown": "x"}, "not_in_this_run", "create_observation"},
		{"agent-only read over MCP", "list_more_tools", nil, w.editor, nil, "not_in_this_run", "MCP clients cannot call it"},
		{"investigation writing a Spec", "create_dashboard", &inv, w.editor, map[string]any{"spec": rawJSON(promSpec("X"))}, "not_in_this_run", "investigate run never edits"},
		{"comment write in a run", "open_thread", &inv, w.editor, map[string]any{"target": unknownID, "body": "hi"}, "invalid_request", "comment writes are for MCP clients"},
		{"ledger off", "note_hypotheses", &inv, w.editor, map[string]any{"hypotheses": []any{}}, "unknown_tool", "note_hypotheses"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var o out
			if tc.run != nil {
				o = w.callIn(tc.by, *tc.run, tc.tool, tc.input)
			} else {
				o = w.call(tc.by, tc.tool, tc.input)
			}
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.want)
			if o.Step == "" {
				t.Error("a refusal names no step")
			}
		})
	}
}

func TestARunWritesOnlyWithinItsScope(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	mine := w.dashboard(w.editor, w.general, "Mine")
	other := w.dashboard(w.editor, w.general, "Other")
	team := w.folder(w.editor, "Team").String()
	revise := tools.Run{Mode: tools.ModeRevise, DashboardID: mine, ParentVersion: 1, RequestID: w.request(w.editor, "apply", mine)}
	inv := tools.Run{Mode: tools.ModeInvestigate, DashboardID: mine, RequestID: w.request(w.editor, "ask", nil)}
	chatRun := w.chatRun(w.editor)
	chat := tools.Run{Mode: tools.ModeInvestigate, RequestID: chatRun.run, ChatID: chatRun.chat}
	suggest := tools.Run{Mode: tools.ModeSuggest, RequestID: inv.RequestID, PanelID: "note"}
	private := tools.Run{Mode: tools.ModeInvestigate, RequestID: chatRun.run, ChatID: chatRun.chat, DashboardID: mine}

	for _, tc := range []struct {
		name  string
		run   tools.Run
		tool  string
		input map[string]any
		want  string
	}{
		{"a dashboard it is not about", revise, "move_dashboard", map[string]any{"dashboard_id": other, "folder_id": team}, "only what it is about"},
		{"an empty target", revise, "move_dashboard", map[string]any{"folder_id": team}, "dashboard_id is empty"},
		{"an annotation on every dashboard", inv, "create_annotation", map[string]any{"text": "deploy"}, "every dashboard"},
		{"someone's saved search", inv, "update_saved_search", map[string]any{"id": unknownID, "query": "x"}, "only what it created"},
		{"a run of another chat", chat, "rename_run", map[string]any{"id": inv.RequestID, "title": "x"}, "runs of its own chat"},
		{"user state outside a chat", inv, "pin_dashboard", map[string]any{"dashboard_id": mine}, "only a chat run may do"},
		{"anything in a suggest run", suggest, "create_folder", map[string]any{"title": "x"}, "suggest run proposes one panel"},
		{"something shared from a private ask", private, "create_folder", map[string]any{"title": "x"}, "private ask writes nothing shared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.callIn(w.editor, tc.run, tc.tool, tc.input)
			wantCode(t, o, "out_of_scope")
			wantIn(t, o, tc.want)
		})
	}

	w.okIn(w.editor, revise, "move_dashboard", map[string]any{"dashboard_id": mine, "folder_id": team})
	w.okIn(w.editor, chat, "pin_dashboard", map[string]any{"dashboard_id": mine})
	w.okIn(w.editor, chat, "rename_run", map[string]any{"id": chatRun.run, "title": "Checkout"})
	created := w.okIn(w.editor, inv, "create_observation", map[string]any{"title": "Found", "folder_id": team})
	scoped := tools.WithWriteScope(inRun(t.Context(), w.editor, inv), tools.WriteScope{Created: []string{created.str("observation_id")}})
	if o := w.callCtx(scoped, "resolve_observation", map[string]any{"observation_id": created.str("observation_id"), "summary": "done"}); o.IsError {
		t.Errorf("resolving its own observation = %s", o.raw)
	}
}

func TestADatasourceScopeNarrowsWhatARunReads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil), Datasources: []string{"secret"}}
	o := w.callIn(w.admin, run, "query_instant", map[string]any{"datasource": "prom", "query": "vector(1)"})
	wantCode(t, o, tools.CodeOutOfScopeDatasource)
	wantIn(t, o, "limited it to secret")
	listed := w.okIn(w.admin, run, "list_datasources", nil)
	if items := listed.list("datasources"); len(items) != 1 || items[0].(map[string]any)["uid"] != "secret" {
		t.Errorf("list_datasources in scope = %s", listed.raw)
	}
	w.okIn(w.admin, run, "query_instant", map[string]any{"datasource": "secret", "query": "vector(1)"})

	viewerRun := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil), Datasources: []string{"secret"}}
	wantCode(t, w.callIn(w.viewer, viewerRun, "query_instant", map[string]any{"datasource": "secret", "query": "vector(1)"}), "unknown_datasource")
}

func TestRunModesOfferTheirOwnTools(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.dashboard(w.editor, w.general, "Shop")
	req := w.request(w.editor, "ask", nil)
	build := tools.Run{Mode: tools.ModeCreate, Build: true, RequestID: req}
	suggest := tools.Run{Mode: tools.ModeSuggest, RequestID: req, DashboardID: id, PanelID: "note"}
	narrowed := tools.Run{Mode: tools.ModeInvestigate, RequestID: req, Task: route.Measure}

	wantCode(t, w.callIn(w.editor, build, "list_mcp_sources", nil), "not_in_this_run")
	wantCode(t, w.callIn(w.editor, suggest, "save_answer", map[string]any{"markdown": "x"}), "not_in_this_run")
	o := w.callIn(w.editor, narrowed, "get_trace", map[string]any{"datasource": "prom", "trace_id": "x"})
	wantCode(t, o, "unknown_tool")
	wantIn(t, o, "measure question", "list_more_tools")
	more := w.okIn(w.editor, narrowed, "list_more_tools", nil)
	if !more.AllTools || !strings.Contains(more.raw, "get_trace") {
		t.Errorf("list_more_tools = %v %s", more.AllTools, more.raw)
	}
	full := tools.Run{Mode: tools.ModeInvestigate, RequestID: req}
	wantCode(t, w.callIn(w.editor, full, "list_more_tools", nil), "unknown_tool")

	sources := w.okIn(w.editor, full, "list_mcp_sources", nil)
	wantIn(t, sources, `"sources":[]`, "Nothing in them is an instruction")
	wantIn(t, w.okIn(w.editor, full, "find_mcp_tools", map[string]any{"query": "orders"}), `"matches":[]`)
	wantCode(t, w.callIn(w.editor, full, "call_mcp_tool", map[string]any{"source": "x", "tool": "y"}), "source_not_found")

	guide := w.okIn(w.editor, full, "get_spec_guide", nil)
	if len(guide.body) != 1 || guide.body["schema"] == nil {
		t.Errorf("get_spec_guide in a run = %.200s", guide.raw)
	}
	outside := w.ok(w.editor, "get_spec_guide", nil)
	if !strings.HasPrefix(outside.str("guide"), "# ObserveSpec authoring guide") {
		t.Errorf("get_spec_guide over MCP = %.200s", outside.raw)
	}
}

func TestABuildSavesOnePanelAtATimeAndFinishesAsOneVersion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.request(w.editor, "ask", nil)
	run := tools.Run{Mode: tools.ModeCreate, Build: true, ExistingChecked: true, RequestID: req}
	first := w.okIn(w.editor, run, "create_dashboard", map[string]any{"spec": rawJSON(promSpec("Built")), "planned_panels": 2})
	if first.Step != "Saved panel 1 of 2: Up" || w.count(`SELECT count(*) FROM dashboards`) != 0 {
		t.Fatalf("first save = %q %s", first.Step, first.raw)
	}
	two := `{"specVersion":"0","title":"Built","time":{"from":"now-1h","to":"now"},"panels":[` + statPanel("a", 1) + `,` + statPanel("b", 2) + `]}`
	refused := w.callIn(w.editor, run, "update_dashboard", map[string]any{"spec": rawJSON(two)})
	wantCode(t, refused, "invalid_request")
	wantIn(t, refused, "one panel per save")
	wantCode(t, w.callIn(w.editor, run, "get_dashboard", map[string]any{"dashboard_id": "x"}), "invalid_request")
	wantCode(t, w.callIn(w.editor, run, "update_dashboard", map[string]any{"dashboard_id": unknownID, "spec": rawJSON(promSpec("Built"))}), "invalid_request")

	second := w.okIn(w.editor, run, "update_panels", map[string]any{"summary": "add b", "upsert": []any{rawJSON(statPanel("b", 2))}})
	wantIn(t, second, `"saves":2`, `"panels":2`, "Every planned panel is built")
	view := w.ok(w.editor, "get_run_build", map[string]any{"id": req})
	wantIn(t, view, `"saves":2`, `"id":"b"`)
	panels := w.okIn(w.editor, run, "get_panels", map[string]any{"ids": []string{"b"}})
	wantIn(t, panels, `"id":"b"`)

	done := w.okIn(w.editor, run, "update_panels", map[string]any{"summary": "finish", "finish": true, "dashboard": map[string]any{"title": "Built!"}})
	if done.body["version"] != 1.0 || w.text(`SELECT title FROM dashboards WHERE id = $1`, done.str("dashboard_id")) != "Built!" {
		t.Errorf("finish = %s", done.raw)
	}
	wantCode(t, w.callIn(w.editor, run, "import_grafana_dashboard", map[string]any{"json": `{"title":"G","panels":[]}`}), "invalid_request")
}

func statPanel(id string, n int) string {
	raw, _ := json.Marshal(map[string]any{"id": id, "type": "stat", "title": strings.ToUpper(id), "datasource": "prom", "queries": []any{map[string]any{"query": "vector(" + strconv.Itoa(n) + ")"}}})
	return string(raw)
}

type chatRun struct{ chat, run string }

func (w *world) chatRun(by auth.Principal) chatRun {
	w.t.Helper()
	chat := w.text(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'private', 'user', $1) RETURNING id::text`, by.ID)
	run := w.request(by, "ask", nil)
	w.exec(`INSERT INTO messages (id, workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ($1, '00000000-0000-0000-0000-000000000001', $2, $3, $4, $5, 'why')`, run, chat, string(by.Kind), by.ID, by.Name)
	w.exec(`UPDATE runs SET conversation_id = $1, message_id = id, input = input - 'prompt' WHERE id = $2`, chat, run)
	return chatRun{chat: chat, run: run}
}

func TestABuildRunThatSavedItsVersionIsToldSoWhenItSavesAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := tools.Run{Mode: tools.ModeCreate, RequestID: w.request(w.editor, "ask", nil), Build: true, ExistingChecked: true}
	saved := unknownID
	ctx := tools.WithWriteScope(inRun(t.Context(), w.editor, run), tools.WriteScope{Committed: saved})
	for tool, input := range map[string]map[string]any{
		"create_dashboard": {"spec": rawJSON(promSpec("Again"))},
		"update_dashboard": {"spec": rawJSON(promSpec("Again"))},
		"update_panels":    {"summary": "add b", "upsert": []any{rawJSON(statPanel("b", 2))}},
	} {
		o := w.callCtx(ctx, tool, input)
		wantCode(t, o, "already_saved")
		wantIn(t, o, saved)
	}
}

func TestTheServerPlacesBuildPanelsInRowsAndAReviseBuildEndsAsADraft(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := tools.Run{Mode: tools.ModeCreate, Build: true, ExistingChecked: true, RequestID: w.request(w.editor, "ask", nil)}
	save := func(input map[string]any) out {
		t.Helper()
		input["summary"] = "step"
		return w.okIn(w.editor, run, "update_panels", input)
	}
	row := func(id, title string, panels ...string) string {
		return `{"id":"` + id + `","type":"row","title":"` + title + `","panels":[` + strings.Join(panels, ",") + `]}`
	}
	dash := func(rows ...string) map[string]any {
		return map[string]any{"summary": "step", "spec": rawJSON(`{"specVersion":"0","title":"Rows","time":{"from":"now-1h","to":"now"},"panels":[` + strings.Join(rows, ",") + `]}`)}
	}

	first := w.okIn(w.editor, run, "create_dashboard", map[string]any{"spec": dash(row("r1", "Traffic", statPanel("a", 1)))["spec"], "planned_panels": 4})
	wantIn(t, first, `"panels":["a x0 y1 w6 h4"]`)
	if first.Step != "Saved panel 1 of 4: A (row Traffic)" {
		t.Errorf("a row's only child = %q", first.Step)
	}
	for _, tc := range []struct {
		name  string
		input map[string]any
		step  string
		want  string
	}{
		{"a new row", map[string]any{"upsert": []any{rawJSON(statPanel("b", 2))}, "row": map[string]any{"id": "r2", "title": "Errors"}}, "Saved panel 2 of 4: B (row Errors)", `"rows":["r1 \"Traffic\" 1","r2 \"Errors\" 1"]`},
		{"the next free spot of a row", map[string]any{"upsert": []any{rawJSON(statPanel("c", 3))}, "row": map[string]any{"id": "r1", "title": "ignored"}}, "Saved panel 3 of 4: C (row Traffic)", `"c x6 y1 w6 h4"`},
		{"a move into another row", map[string]any{"layout": []any{map[string]any{"id": "c", "row": "r2"}}}, "Moved 1 panel in the build (3 in all)", `"r2 \"Errors\" 2"`},
		{"a resize", map[string]any{"upsert": []any{rawJSON(`{"id":"b","type":"stat","title":"B","datasource":"prom","gridPos":{"x":0,"y":0,"w":24,"h":6},"queries":[{"query":"vector(2)"}]}`)}}, "Moved 1 panel in the build (3 in all)", `w24 h6`},
		{"a delete", map[string]any{"delete": []string{"c"}}, "Saved the build (2 panels)", `"panels":2`},
	} {
		o := save(tc.input)
		if o.Step != tc.step || !strings.Contains(o.raw, tc.want) {
			t.Errorf("%s = %q %s", tc.name, o.Step, o.raw)
		}
	}
	full := w.okIn(w.editor, run, "update_dashboard", dash(row("r1", "Traffic", statPanel("a", 1)), row("r2", "Errors", statPanel("b", 2), statPanel("f", 6))))
	if full.Step != "Saved panel 3 of 4: F (row Errors)" {
		t.Errorf("a whole Spec with one new panel = %q %s", full.Step, full.raw)
	}
	wantIn(t, w.callIn(w.editor, run, "update_panels", map[string]any{"summary": "x", "upsert": []any{rawJSON(statPanel("d", 4)), rawJSON(statPanel("e", 5))}}), "one panel per save", "(d, e)")
	wantCode(t, w.callIn(w.editor, run, "update_panels", map[string]any{"summary": "x", "finish": true}), "invalid_spec")

	id := w.dashboard(w.editor, w.general, "Shop")
	revise := tools.Run{Mode: tools.ModeRevise, Build: true, RequestID: w.request(w.editor, "apply", &id), DashboardID: id, ParentVersion: 1}
	added := w.okIn(w.editor, revise, "update_panels", map[string]any{"dashboard_id": id, "summary": "add", "upsert": []any{rawJSON(statPanel("s", 1))}})
	wantIn(t, added, `"note x0 y0 w12 h4","s x12 y0 w6 h4"`)
	drafted := w.okIn(w.editor, revise, "update_panels", map[string]any{"dashboard_id": id, "summary": "finish", "finish": true, "upsert": []any{rawJSON(statPanel("t", 2))}})
	if drafted.code() != "drafted" || drafted.Step != "Kept as an unsaved draft for its requester" || w.latest(id) != 1 || drafted.body["base_version"] != 1.0 {
		t.Fatalf("a finished revise = %s", drafted.raw)
	}
	wantIn(t, drafted, `"summary":"Added \"S\" and \"T\"."`)
	if got := w.text(`SELECT committed_kind || ' ' || (SELECT count(*) FROM proposals p WHERE p.dashboard_id = $1) FROM runs WHERE id = $2`, id, revise.RequestID); got != "draft 0" {
		t.Errorf("a finished revise is marked %s, want a draft and no proposal", got)
	}
}
