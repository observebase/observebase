package tools_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
)

const upPanel = `{"type":"timeseries","title":"Up","datasource":"prom","queries":[{"query":"vector(1)"}]}`

func TestObservationToolsKeepAnInvestigationAndPublishItsRCA(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	team := w.folder(w.editor, "Team").String()
	created := w.ok(w.editor, "create_observation", map[string]any{"title": "Checkout", "folder_id": team, "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T01:00:00Z",
		"blocks": []any{map[string]any{"kind": "text", "markdown": "Started"}}})
	oid := created.str("observation_id")
	if created.str("state") != "open" || created.str("url") != "https://observebase.example.com/o/"+oid {
		t.Fatalf("create = %s", created.raw)
	}
	panel := w.ok(w.editor, "add_block", map[string]any{"observation_id": oid, "kind": "panel", "panel": rawJSON(upPanel)})
	bid := panel.str("block_id")
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"html", map[string]any{"observation_id": oid, "kind": "text", "markdown": "<b>x</b>"}, "html_not_allowed"},
		{"an empty panel", map[string]any{"observation_id": oid, "kind": "panel", "panel": rawJSON(`{"type":"timeseries","title":"None","datasource":"prom","queries":[{"query":"absent_x"}]}`)}, "invalid_spec"},
		{"no observation", map[string]any{"observation_id": unknownID, "kind": "text", "markdown": "x"}, "not_found"},
		{"a bad id", map[string]any{"observation_id": "x", "kind": "text", "markdown": "x"}, "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, w.call(w.editor, "add_block", tc.input), tc.code) })
	}
	wantCode(t, w.call(w.viewer, "add_block", map[string]any{"observation_id": oid, "kind": "text", "markdown": "x"}), "forbidden_role")

	read := w.ok(w.viewer, "get_observation", map[string]any{"observation_id": oid})
	if len(read.list("blocks")) != 2 || read.str("title") != "Checkout" {
		t.Errorf("get_observation = %s", read.raw)
	}
	if o := w.ok(w.editor, "update_block", map[string]any{"block_id": bid, "version": 1, "width": "half"}); o.body["version"] != 2.0 {
		t.Errorf("update_block = %s", o.raw)
	}
	w.ok(w.editor, "add_block", map[string]any{"observation_id": oid, "kind": "snapshot", "from_block_id": bid})
	wantIn(t, w.ok(w.viewer, "get_observation", map[string]any{"observation_id": oid}), `"kind":"snapshot"`, `"data":{"series":[{"name":"Value","points":241,"min":1`)
	arranged := w.ok(w.editor, "arrange_blocks", map[string]any{"observation_id": oid, "blocks": []any{map[string]any{"block_id": bid, "width": "third"}}})
	if !strings.Contains(arranged.raw, `"block_id":"`+bid+`","position":1,"width":"third"`) {
		t.Errorf("arrange_blocks = %s", arranged.raw)
	}
	blocks := map[string]map[string]any{}
	for _, b := range w.ok(w.viewer, "get_observation", map[string]any{"observation_id": oid}).list("blocks") {
		block := b.(map[string]any)
		blocks[block["kind"].(string)] = block
	}
	text, panelVersion := blocks["text"]["id"], blocks["panel"]["version"]
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"markdown and a panel", map[string]any{"block_id": text, "version": 1, "markdown": "x", "panel": rawJSON(upPanel)}, "invalid_request"},
		{"a range with markdown", map[string]any{"block_id": text, "version": 1, "markdown": "x", "from": "now-1h"}, "invalid_request"},
		{"a range alone", map[string]any{"block_id": text, "version": 1, "from": "now-1h"}, "invalid_request"},
		{"following the page with a body", map[string]any{"block_id": bid, "version": panelVersion, "follow_page": true, "markdown": "x"}, "invalid_request"},
		{"a panel with no data", map[string]any{"block_id": bid, "version": panelVersion, "panel": rawJSON(`{"type":"timeseries","title":"None","datasource":"prom","queries":[{"query":"absent_x"}]}`)}, "invalid_spec"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, w.call(w.editor, "update_block", tc.input), tc.code) })
	}
	wantIn(t, w.ok(w.editor, "update_block", map[string]any{"block_id": text, "version": 1, "markdown": "Started at noon"}), `"version":2`)
	retitled := strings.Replace(upPanel, `"title":"Up"`, `"title":"Up again"`, 1)
	if o := w.ok(w.editor, "update_block", map[string]any{"block_id": bid, "version": panelVersion, "panel": rawJSON(retitled), "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T00:30:00Z"}); o.body["version"] == panelVersion {
		t.Errorf("a panel change = %s", o.raw)
	}
	wantCode(t, w.call(w.editor, "keep_block", map[string]any{"block_id": bid, "version": 2}), "invalid_transition")
	wantCode(t, w.call(w.editor, "discard_block", map[string]any{"block_id": bid}), "invalid_transition")

	w.ok(w.editor, "update_observation", map[string]any{"observation_id": oid, "title": "Checkout OOM"})
	w.ok(w.editor, "resolve_observation", map[string]any{"observation_id": oid, "summary": "OOM"})
	published := w.ok(w.editor, "publish_rca", map[string]any{"observation_id": oid})
	if published.body["revision"] != 1.0 || published.body["snapshots"] != 2.0 {
		t.Errorf("publish_rca = %s", published.raw)
	}
	rcas := w.ok(w.viewer, "list_rcas", map[string]any{"observation_id": oid})
	if len(rcas.list("rcas")) != 1 {
		t.Errorf("list_rcas = %s", rcas.raw)
	}
	rca := w.ok(w.viewer, "get_rca", map[string]any{"observation_id": oid, "revision": 1})
	wantIn(t, rca, `"title":"Checkout OOM"`, `"kind":"snapshot"`)
	if strings.Contains(rca.raw, "vector(1)") {
		t.Errorf("an RCA carries query text: %s", rca.raw)
	}
	wantCode(t, w.call(w.viewer, "get_rca", map[string]any{"observation_id": oid, "revision": 9}), "not_found")

	w.ok(w.editor, "reopen_observation", map[string]any{"observation_id": oid})
	latest := w.ok(w.viewer, "get_observation_timeline", map[string]any{"observation_id": oid, "limit": 1})
	wantIn(t, latest, `"kind":"reopened"`)
	earlier := w.ok(w.viewer, "get_observation_timeline", map[string]any{"observation_id": oid, "cursor": latest.str("next_cursor")})
	if len(earlier.list("entries")) != 1 {
		t.Errorf("get_observation_timeline = %s", earlier.raw)
	}
	wantIn(t, earlier, `"kind":"resolved"`, `"text":"OOM"`)
	for _, bad := range []map[string]any{{"observation_id": oid, "cursor": "x"}, {"observation_id": oid, "limit": 201}, {"observation_id": "x"}} {
		wantCode(t, w.call(w.viewer, "get_observation_timeline", bad), "invalid_request")
	}
	moved := w.ok(w.editor, "move_observation", map[string]any{"observation_id": oid, "folder_id": w.general.String()})
	if moved.str("folder_id") != w.general.String() {
		t.Errorf("move_observation = %s", moved.raw)
	}
	wantCode(t, w.call(w.editor, "pin_observation", map[string]any{"observation_id": oid}), "observation_has_no_dashboard")
	listed := w.ok(w.viewer, "list_observations", map[string]any{"state": "open"})
	if len(listed.list("observations")) != 1 {
		t.Errorf("list_observations = %s", listed.raw)
	}
	wantTotalCount(t, listed, 1)
	made := w.ok(w.editor, "make_dashboard", map[string]any{"observation_id": oid})
	wantIn(t, made, `"version":1`, `"id":"evidence-1"`)
}

func TestTheObservationsOfCustomAgentsAreListedOnRequest(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	w.ok(w.editor, "create_observation", map[string]any{"title": "Checkout"})
	notes := w.customAgent(map[string]any{"name": "Watcher"}).str("observation_id")
	left := w.ok(w.editor, "list_observations", map[string]any{})
	if len(left.list("observations")) != 1 || strings.Contains(left.raw, notes) {
		t.Errorf("list_observations = %s", left.raw)
	}
	wantTotalCount(t, left, 1)
	all := w.ok(w.editor, "list_observations", map[string]any{"include_agents": true})
	if len(all.list("observations")) != 2 {
		t.Errorf("list_observations with agents = %s", all.raw)
	}
	wantIn(t, all, notes)
	wantTotalCount(t, all, 2)
}

func TestAHiddenObservationAnswersLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	hidden := w.ok(w.editor, "create_observation", map[string]any{"title": "Mine", "folder_id": w.privateFolder(w.editor).String()}).str("observation_id")
	for _, tc := range []struct {
		tool  string
		input func(id string) map[string]any
	}{
		{"get_observation", func(id string) map[string]any { return map[string]any{"observation_id": id} }},
		{"get_observation_timeline", func(id string) map[string]any { return map[string]any{"observation_id": id} }},
		{"list_rcas", func(id string) map[string]any { return map[string]any{"observation_id": id} }},
		{"update_observation", func(id string) map[string]any { return map[string]any{"observation_id": id, "title": "x"} }},
		{"resolve_observation", func(id string) map[string]any { return map[string]any{"observation_id": id, "summary": "x"} }},
		{"publish_rca", func(id string) map[string]any { return map[string]any{"observation_id": id} }},
		{"make_dashboard", func(id string) map[string]any { return map[string]any{"observation_id": id} }},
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

func TestAFindingIsSavedFromARunAndKeptAsAnObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.request(w.editor, "ask", nil)
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: req, BuiltIn: true}
	finding := map[string]any{"title": "Why", "markdown": "OOM in checkout", "evidence": []any{rawJSON(upPanel)}, "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T01:00:00Z"}
	saved := w.okIn(w.editor, run, "save_answer", finding)
	if saved.body["evidence"] != 1.0 || saved.str("url") != "https://observebase.example.com/c/"+req || saved.body["replayed"] != false {
		t.Fatalf("save_answer = %s", saved.raw)
	}
	wantCode(t, w.callIn(w.editor, run, "save_answer", map[string]any{"markdown": "x", "evidence": []any{rawJSON(`{"type":"timeseries","title":"N","datasource":"prom","queries":[{"query":"absent_x"}]}`)}}), "invalid_spec")
	wantCode(t, w.callIn(w.editor, run, "save_answer", map[string]any{"markdown": "x", "ask_on_dashboard_id": unknownID}), "invalid_request")
	if saved.str("answer_id") != req {
		t.Errorf("save_answer names the answer by its run %s: %s", req, saved.raw)
	}
	again := w.okIn(w.editor, run, "save_answer", finding)
	if again.str("answer_id") != req || again.body["replayed"] != true {
		t.Errorf("a second save_answer carries the run id and replays: %s", again.raw)
	}

	kept := w.ok(w.editor, "save_run_answer", map[string]any{"run_id": req})
	if kept.str("outcome") != "created" || w.count(`SELECT count(*) FROM observations WHERE id = $1`, kept.str("observation_id")) != 1 {
		t.Errorf("save_run_answer = %s", kept.raw)
	}
	wantCode(t, w.call(w.viewer, "save_run_answer", map[string]any{"run_id": req}), "no_answer")
	wantCode(t, w.call(w.editor, "save_run_answer", map[string]any{"run_id": w.request(w.editor, "ask", nil)}), "no_answer")
}

func TestABuiltInFindingKeepsTheAgentsOwnFieldsAndCaveats(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.dashboard(w.editor, w.general, "Shop")
	investigation := func(builtIn bool) tools.Run {
		req := w.request(w.editor, "ask", nil)
		w.exec(`UPDATE runs SET dashboard_id = $1 WHERE id = $2`, id, req)
		return tools.Run{Mode: tools.ModeInvestigate, RequestID: req, BuiltIn: builtIn, Investigation: true, DashboardID: id}
	}
	finding := map[string]any{
		"title": "Why", "markdown": "Checkout ran out of memory.\n\nSuggested change: add a memory panel.", "suggested_change": "Add a memory panel.",
		"evidence": []any{rawJSON(upPanel)}, "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T01:00:00Z",
		"unverified":    []any{map[string]any{"kind": "figure", "text": "37/min"}, map[string]any{"kind": "bogus", "text": "x"}},
		"reads_refused": 2, "unchecked": []any{map[string]any{"datasource": "prom", "code": "query_timeout"}},
		"causes": []any{map[string]any{"component": map[string]any{"kind": "service", "name": "checkout"}, "kind": "resource", "mechanism": "The heap filled.",
			"score": 0.8, "band": "high", "signals": map[string]any{"kinds": []string{"metrics"}, "component": true}, "evidence": map[string]any{"panels": []string{"evidence-1"}}}},
		"onset": "2026-12-04T00:10:00Z", "impact": "Checkout failed for 5 minutes.", "confidence": "high",
	}
	stored := func(o out) map[string]any {
		t.Helper()
		var row map[string]any
		if err := json.Unmarshal([]byte(w.text(`SELECT row_to_json(f)::text FROM answers f WHERE run_id = $1`, o.str("answer_id"))), &row); err != nil {
			t.Fatal(err)
		}
		return row
	}

	builtIn := w.okIn(w.editor, investigation(true), "save_answer", finding)
	wantIn(t, builtIn, `"causes":[{"component":"checkout","confidence":0.8,"band":"high","stated":true}]`)
	row := stored(builtIn)
	markdown, _ := row["markdown"].(string)
	if strings.Contains(markdown, "Suggested change:") || !strings.Contains(markdown, "2 reads were refused") || !strings.Contains(markdown, "Could not check prom (a read timed out)") {
		t.Errorf("markdown = %q", markdown)
	}
	got, _ := json.Marshal([]any{row["unverified"], row["coverage"], row["suggested_change"]})
	if want := `[[{"kind":"figure","text":"37/min"}],{"not_checked":[{"datasource":"prom","name":"prom","note":"a read timed out","reason":"timed_out"}],"reads_refused":2},"Add a memory panel."]`; string(got) != want {
		t.Errorf("stored = %s, want %s", got, want)
	}

	connected := stored(w.okIn(w.editor, investigation(false), "save_answer", finding))
	if connected["unverified"] != nil || strings.Contains(connected["markdown"].(string), "reads were refused") {
		t.Errorf("a connected agent's built-in fields were kept: %v", connected)
	}
	wantCode(t, w.callIn(w.editor, tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.editor, "ask", nil)}, "save_answer", map[string]any{"markdown": "x", "suggested_change": "Do it."}), "invalid_request")
}

func TestAnObservationReadInARunNeverCarriesAPrivateAgentName(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	team := w.folder(w.editor, "Team").String()
	created := w.ok(w.editor, "create_observation", map[string]any{"title": "Checkout", "folder_id": team, "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T01:00:00Z"})
	oid := created.str("observation_id")
	agent := w.uuid(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES ('00000000-0000-0000-0000-000000000001', 'Incident bot', 'user', $1, 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, w.editor.ID)
	made := w.request(w.editor, "ask", nil)
	w.exec(`UPDATE runs SET agent_id = $2 WHERE id = $1`, mustID(t, made), agent)
	w.exec(`UPDATE observations SET run_id = $2 WHERE id = $1`, mustID(t, oid), mustID(t, made))

	outside := w.ok(w.editor, "get_observation", map[string]any{"observation_id": oid})
	if !strings.Contains(outside.raw, "Incident bot") {
		t.Errorf("the owner reading outside a run: %s", outside.raw)
	}
	inside := w.okIn(w.editor, tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.editor, "ask", nil)}, "get_observation", map[string]any{"observation_id": oid})
	if strings.Contains(inside.raw, "Incident bot") || !strings.Contains(inside.raw, "A2A agent") {
		t.Errorf("a run reading the observation: %s", inside.raw)
	}
}
