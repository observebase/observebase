package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/observebase/observebase/internal/agent/prompts"
	"github.com/observebase/observebase/internal/agent/prompts/skill"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
)

const textSpec = `{"specVersion":"0","title":"Notes","time":{"from":"now-1h","to":"now"},"panels":[{"id":"n","type":"text","title":"Notes","gridPos":{"x":0,"y":0,"w":6,"h":4},"content":"On call notes."}]}`

func TestAKeyListsItsToolsWithoutUserOnlyOnesWhileAUserSeesThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	_, key := w.key("bot", auth.RoleViewer, false)
	ed := w.user("ed", auth.RoleEditor)
	_, oauth := w.oauthGrant(ed, "Cursor", "direct")

	byKey, byUser := w.connect(key, nil).names(), w.connect(oauth, nil).names()

	for _, name := range []string{"list_inbox", "pin_dashboard", "list_pinned_dashboards", "set_agent_run_wait"} {
		if _, listed := byKey[name]; listed {
			t.Errorf("a key lists the user-only tool %s", name)
		}
		if _, listed := byUser[name]; !listed {
			t.Errorf("a user does not list %s", name)
		}
	}
	for _, name := range []string{"save_answer", "save_result", "claim_draft", "claim_model_list", "note_hypotheses", "list_more_tools"} {
		if _, listed := byUser[name]; listed {
			t.Errorf("/mcp serves the agent-only tool %s", name)
		}
	}
	served := 0
	for _, tool := range w.registry.List() {
		if !tool.AgentOnly {
			served++
		}
	}
	if len(byUser) != served || len(byKey) != served-6 {
		t.Errorf("a user lists %d tools and a key %d, of %d served", len(byUser), len(byKey), served)
	}
	for name, tool := range byUser {
		readOnly := tool.Annotations.ReadOnlyHint != nil && *tool.Annotations.ReadOnlyHint
		if readOnly == (tool.Annotations.DestructiveHint != nil) {
			t.Errorf("%s: read only %v but destructive hint %v", name, readOnly, tool.Annotations.DestructiveHint)
		}
	}
	if d := byUser["update_dashboard"].Annotations.DestructiveHint; d == nil || !*d {
		t.Error("update_dashboard is not advertised destructive")
	}
	if meta := byUser["show_panel"].Meta; meta != nil {
		t.Errorf("show_panel carries %v without a built panel", meta.AdditionalFields)
	}
}

func TestARefusalAnswersACodeAndAMessageAndIsAuditedByItsOutcome(t *testing.T) {
	w := newWorld(t, options{audit: true})
	bot, key := w.key("bot", auth.RoleViewer, false)
	s := w.connect(key, nil)

	inbox := s.call("list_inbox", map[string]any{}, nil)
	missing := s.call("get_dashboard", map[string]any{"dashboard_id": "8f6a0d0c-7c0e-4f5c-9d33-2f1b8b8f0d11"}, nil)
	listed := s.call("list_folders", map[string]any{}, nil)
	claimed := s.call("claim_run", map[string]any{"wait_seconds": 0}, nil)

	if got := body(t, inbox); !inbox.IsError || got["code"] != "user_session_required" || got["message"] == "" || got["error"] != nil {
		t.Errorf("list_inbox by a key = %v %v", inbox.IsError, got)
	}
	if got := body(t, missing); !missing.IsError || got["code"] != "not_found" || text(missing) == "" {
		t.Errorf("an unknown dashboard = %v %v", missing.IsError, got)
	}
	if listed.IsError || !strings.Contains(text(listed), `"general":true`) {
		t.Errorf("list_folders = %s", text(listed))
	}
	if got := body(t, claimed); !claimed.IsError || got["code"] != "not_a_worker" {
		t.Errorf("claim_run by a key that takes no runs = %v", got)
	}
	w.flush()
	type event struct{ outcome, reason, target, origin, actor string }
	var got []event
	rows, err := w.d.SQLDB(t).QueryContext(t.Context(), `SELECT outcome, coalesce(reason, ''), target_id, origin, actor_id::text FROM audit_events WHERE action = 'agent.tool_call' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.outcome, &e.reason, &e.target, &e.origin, &e.actor); err != nil {
			t.Fatal(err)
		}
		got = append(got, e)
	}
	want := []event{
		{"denied", "user_session_required", "list_inbox", "mcp", bot.ID},
		{"failed", "not_found", "get_dashboard", "mcp", bot.ID},
		{"success", "", "list_folders", "mcp", bot.ID},
		{"failed", "not_a_worker", "claim_run", "mcp", bot.ID},
	}
	if len(got) != len(want) {
		t.Fatalf("tool call events = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestAKeyClientIsNamedByItsInitializeAndAnOAuthClientByItsRegistration(t *testing.T) {
	w := newWorld(t, options{audit: true})
	_, key := w.key("bot", auth.RoleEditor, false)
	ed := w.user("ed", auth.RoleEditor)
	_, oauth := w.oauthGrant(ed, "Cursor", "direct")
	named := func(name string) func(*mcplib.InitializeRequest) {
		return func(r *mcplib.InitializeRequest) { r.Params.ClientInfo.Name = name }
	}

	for _, s := range []*session{w.connect(key, named("Claude Code")), w.connect(oauth, named("Spoofed"))} {
		if res := s.call("create_dashboard", map[string]any{"spec": json.RawMessage(textSpec), "folder_id": w.general.String()}, nil); res.IsError {
			t.Fatalf("create_dashboard = %s", text(res))
		}
	}

	rows, err := w.d.SQLDB(t).QueryContext(t.Context(), `SELECT actor_name, origin, origin_client FROM activity WHERE type = 'dashboard.created' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var name, origin, client string
		if err := rows.Scan(&name, &origin, &client); err != nil {
			t.Fatal(err)
		}
		got = append(got, name+"/"+origin+"/"+client)
	}
	if strings.Join(got, ",") != "bot/mcp/Claude Code,ed/mcp/Cursor" {
		t.Errorf("created by %v", got)
	}
	w.flush()
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND origin_client = 'Cursor' AND auth_method = 'oauth'`); n != 1 {
		t.Errorf("OAuth tool calls audited with the registered client = %d", n)
	}
}

func TestAProposeModeGrantTurnsASaveIntoAProposalWhileADirectOneSaves(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	ed := w.user("ed", auth.RoleEditor)
	_, direct := w.oauthGrant(ed, "Direct", "direct")
	_, propose := w.oauthGrant(ed, "Proposer", "propose")
	d := w.connect(direct, nil)
	created := body(t, d.call("create_dashboard", map[string]any{"spec": json.RawMessage(textSpec), "folder_id": w.general.String()}, nil))
	id, _ := created["dashboard_id"].(string)
	if id == "" {
		t.Fatalf("create_dashboard = %v", created)
	}
	update := func(s *session, title string, parent int) map[string]any {
		changed := strings.Replace(textSpec, `"title":"Notes"`, `"title":"`+title+`"`, 1)
		return body(t, s.call("update_dashboard", map[string]any{"dashboard_id": id, "parent_version": parent, "summary": "Rename", "spec": json.RawMessage(changed)}, nil))
	}

	proposed := update(w.connect(propose, nil), "Proposed", 1)
	saved := update(d, "Saved", 1)

	if proposed["outcome"] != "proposed" || saved["outcome"] == "proposed" {
		t.Errorf("propose grant = %v; direct grant = %v", proposed, saved)
	}
	if n := w.count(`SELECT count(*) FROM proposals WHERE dashboard_id = $1`, id); n != 1 {
		t.Errorf("proposals = %d", n)
	}
	if n := w.count(`SELECT latest_version FROM dashboards WHERE id = $1`, id); n != 2 {
		t.Errorf("latest version = %d", n)
	}
}

func TestTheObservebasePromptServesTheGuideOrTheRunTextOfAKind(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	_, key := w.key("bot", auth.RoleViewer, false)
	s := w.connect(key, nil)
	listed, err := s.c.ListPrompts(t.Context(), mcplib.ListPromptsRequest{})
	if err != nil || len(listed.Prompts) != 2 || listed.Prompts[0].Name != "investigate" || len(listed.Prompts[0].Arguments) != 1 || listed.Prompts[1].Name != "observebase" || len(listed.Prompts[1].Arguments) != 2 {
		t.Fatalf("prompts = %+v, %v", listed, err)
	}
	for _, tc := range []struct {
		name string
		args map[string]string
		want string
	}{
		{"investigate", nil, skill.Investigate("")},
		{"investigate", map[string]string{"question": "why did errors rise?"}, skill.Investigate("why did errors rise?")},
		{"observebase", nil, skill.Body()},
		{"observebase", map[string]string{"ask": " checkout p99 "}, skill.Prompt("checkout p99")},
		{"observebase", map[string]string{"kind": "build"}, prompts.Build(w.registry.DatasourceTypes(t.Context()))},
		{"observebase", map[string]string{"kind": " investigate "}, prompts.Investigate()},
	} {
		req := mcplib.GetPromptRequest{}
		req.Params.Name, req.Params.Arguments = tc.name, tc.args
		got, err := s.c.GetPrompt(t.Context(), req)
		if err != nil || len(got.Messages) != 1 || got.Messages[0].Role != mcplib.RoleUser {
			t.Fatalf("%v: %+v, %v", tc.args, got, err)
		}
		if text := got.Messages[0].Content.(mcplib.TextContent).Text; text != tc.want {
			t.Errorf("%v: prompt starts %.60q", tc.args, text)
		}
	}
	req := mcplib.GetPromptRequest{}
	req.Params.Name, req.Params.Arguments = "observebase", map[string]string{"kind": "suggest"}
	if _, err := s.c.GetPrompt(t.Context(), req); err == nil || !strings.Contains(err.Error(), "kind must be build or investigate") {
		t.Errorf("an unknown kind = %v", err)
	}
	if n := len(w.logs.Records(t)); n == 0 || !strings.Contains(w.logs.String(), `"kind":"build"`) {
		t.Errorf("prompt reads were not logged: %s", w.logs)
	}
}

func TestTheHandlerRefusesForeignOriginsAndMissingOrUnknownCredentials(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	const challenge = `Bearer realm="observebase", resource_metadata="https://observebase.example/.well-known/oauth-protected-resource/mcp"`
	for _, tc := range []struct {
		name      string
		req       raw
		status    int
		code      string
		challenge string
	}{
		{"a foreign origin", raw{origin: "https://evil.example", header: "Bearer x"}, http.StatusForbidden, "forbidden_origin", ""},
		{"an origin with a path", raw{origin: "https://observebase.example/x", header: "Bearer x"}, http.StatusForbidden, "forbidden_origin", ""},
		{"no credential from the public origin", raw{origin: "https://Observebase.example:443"}, http.StatusUnauthorized, "unauthenticated", challenge},
		{"an unknown token", raw{header: "Bearer obk_nope"}, http.StatusUnauthorized, "unauthenticated", challenge + `, error="invalid_token"`},
		{"the harness token from another host", raw{header: "Bearer " + harnessToken, remote: "192.0.2.7:4000"}, http.StatusUnauthorized, "unauthenticated", challenge + `, error="invalid_token"`},
		{"the harness token through a proxy", raw{header: "Bearer " + harnessToken, remote: "127.0.0.1:4000", extra: http.Header{"X-Forwarded-For": {"192.0.2.7"}}}, http.StatusUnauthorized, "unauthenticated", challenge + `, error="invalid_token"`},
		{"a failing credential store", raw{header: "Bearer " + brokenToken}, http.StatusInternalServerError, "internal", ""},
		{"a client that went away", raw{header: "Bearer " + brokenToken, ctx: cancelled}, clientgone.Status, "", ""},
	} {
		res := w.raw(tc.req)
		if res.StatusCode != tc.status || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("WWW-Authenticate") != tc.challenge {
			t.Errorf("%s: %d %v", tc.name, res.StatusCode, res.Header)
		}
		if tc.code != "" {
			if got := readAll(t, res); got["code"] != tc.code || got["error"] == "" {
				t.Errorf("%s: body %v", tc.name, got)
			}
		}
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "resolve bearer key"), "key_lookup_failed", "key store down")
	if !strings.Contains(w.logs.String(), "resolve bearer key: client went away") {
		t.Error("the client going away was not logged")
	}
}

func TestAHandlerWithoutResourceMetadataChallengesWithTheRealmOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{noMetaURL: true})
	for _, header := range []string{"", "Bearer obk_nope"} {
		if res := w.raw(raw{header: header}); res.StatusCode != http.StatusUnauthorized || res.Header.Get("WWW-Authenticate") != `Bearer realm="observebase"` {
			t.Errorf("%q: %d %q", header, res.StatusCode, res.Header.Get("WWW-Authenticate"))
		}
	}
}

func TestRequestBodiesAreCheckedBeforeTheProtocolSeesThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	_, key := w.key("bot", auth.RoleViewer, false)
	auth := "Bearer " + key
	rpc := func(res reply) (int, string) {
		got := readAll(t, res)
		e, _ := got["error"].(map[string]any)
		data, _ := e["data"].(map[string]any)
		code, _ := e["code"].(float64)
		reason, _ := data["code"].(string)
		return int(code), reason
	}

	batch := w.raw(raw{header: auth, body: `[{"jsonrpc":"2.0","id":1,"method":"tools/list"}]`})
	large := w.raw(raw{header: auth, body: `{"x":"` + strings.Repeat("a", maxBodyBytes) + `"}`})
	listed := w.raw(raw{header: auth, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"cursor":"not-a-cursor"}}`})

	if code, reason := rpc(batch); batch.StatusCode != http.StatusBadRequest || code != mcplib.INVALID_REQUEST || reason != "invalid_request" {
		t.Errorf("a batch = %d %d %s", batch.StatusCode, code, reason)
	}
	if code, reason := rpc(large); large.StatusCode != http.StatusRequestEntityTooLarge || code != mcplib.INVALID_REQUEST || reason != "too_large" {
		t.Errorf("a large body = %d %d %s", large.StatusCode, code, reason)
	}
	got := readAll(t, listed)
	result, _ := got["result"].(map[string]any)
	if found, _ := result["tools"].([]any); listed.StatusCode != http.StatusOK || len(found) == 0 || result["nextCursor"] != nil {
		t.Errorf("a list with a made-up cursor = %d %v", listed.StatusCode, got["error"])
	}
}

func TestAToolThatBreaksAnswersAnInternalErrorAndLogsOnlyItsCode(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{noRunner: true})
	_, key := w.key("bot", auth.RoleAdmin, false)

	res := w.connect(key, nil).call("query_instant", map[string]any{"datasource": "observebase-audit", "query": "secret-filter"}, nil)

	if !res.IsError || text(res) != internalErrorMsg {
		t.Errorf("a broken tool = %v %s", res.IsError, text(res))
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "mcp tool call failed"), "tool_panicked", "secret-filter")
}

func TestAUserListsNoModuleToolsWhileTheBuiltInAgentIsOffAndListsThemAgainWhenItIsOn(t *testing.T) {
	t.Parallel()
	var on atomic.Bool
	on.Store(true)
	w := newWorld(t, options{builtin: func(context.Context) bool { return on.Load() }})
	ed := w.user("ed", auth.RoleEditor)
	_, oauth := w.oauthGrant(ed, "Cursor", "direct")
	module := map[string]bool{}
	for _, tool := range w.registry.List() {
		if tool.Module() && !tool.AgentOnly {
			module[tool.Name] = true
		}
	}
	if len(module) == 0 {
		t.Fatal("no module tool is served on /mcp")
	}
	for _, listing := range []struct {
		builtin bool
		want    int
	}{{true, len(module)}, {false, 0}} {
		on.Store(listing.builtin)
		got := 0
		for name := range w.connect(oauth, nil).names() {
			if module[name] {
				got++
			}
		}
		if got != listing.want {
			t.Errorf("built-in agent %v: %d module tools listed, want %d", listing.builtin, got, listing.want)
		}
	}
}

func TestAModuleToolCalledWhileTheBuiltInAgentIsOffAnswersUnknownToolAndIsAudited(t *testing.T) {
	w := newWorld(t, options{builtin: func(context.Context) bool { return false }, audit: true})
	ed := w.user("ed", auth.RoleEditor)
	_, oauth := w.oauthGrant(ed, "Cursor", "direct")

	res := w.connect(oauth, nil).call("list_models", map[string]any{}, nil)
	if got := body(t, res); !res.IsError || got["code"] != "unknown_tool" {
		t.Errorf("list_models with the agent off = %v %v, want an unknown_tool answer", res.IsError, got)
	}
	w.flush()
	var rows int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND target_id = 'list_models'`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d audit rows for the call, want 1 (%v)", rows, err)
	}
}
