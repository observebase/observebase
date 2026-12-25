package inboundmcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/sealed"
)

func TestAdminsRegisterChangeAndRemoveSourcesThroughTheAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.api("Root", http.MethodPost, "", `{"uid":"tools","name":" Tools ","description":"Cluster tools","url":"`+toolsURL+`","secret_header":"X-Api-Key","secret":"`+apiKey+`"}`)
	created := decode[sourceJSON](t, rec, http.StatusCreated)
	if rec.Header().Get("Location") != "/api/v1/mcp-sources/tools" || strings.Contains(rec.Body.String(), apiKey) {
		t.Errorf("create headers %v body %s", rec.Header(), rec.Body)
	}
	if created.Name != "Tools" || *created.Description != "Cluster tools" || created.Audience != "everyone" || *created.SecretHeader != "X-Api-Key" || !created.SecretSet ||
		created.Provisioned || created.Private || created.State != "unchecked" || created.Failure != nil || created.CheckedAt != nil || created.Tools != (toolCountsJSON{}) {
		t.Errorf("created = %+v", created)
	}
	if allowed, _ := e.outbound.Allowed(t.Context()); !allowed.Allows("tools.example") {
		t.Errorf("the source's host was not allowed: %v", allowed)
	}
	var id, stored []byte
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT decode(replace(id::text, '-', ''), 'hex'), secrets FROM datasources WHERE kind = 'tools' AND uid = 'tools'`).Scan(&id, &stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), apiKey) {
		t.Error("the secret is stored in plain text")
	}
	row, err := e.svc.row(t.Context(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := sealed.Key(secretKey).Open(t.Context(), sealed.PurposeMCPSourceSecret, row.ID, stored); err != nil || string(plain) != apiKey {
		t.Errorf("the sealed secret does not open with its row id: %v", err)
	}
	other := row.ID
	other.Bytes[0] ^= 1
	if _, err := sealed.Key(secretKey).Open(t.Context(), sealed.PurposeMCPSourceSecret, other, stored); err == nil {
		t.Error("the sealed secret opens for another row")
	}

	e.add("docs", "https://docs.example/mcp", `,"audience":"admins"`)
	list := decode[struct {
		Sources []sourceJSON `json:"mcp_sources"`
	}](t, e.api("Root", http.MethodGet, "", ""), http.StatusOK)
	if len(list.Sources) != 2 || list.Sources[0].UID != "docs" || list.Sources[1].UID != "tools" || list.Sources[0].Name != "docs" || list.Sources[0].SecretHeader != nil {
		t.Errorf("list = %+v", list.Sources)
	}
	if got := decode[sourceJSON](t, e.api("Root", http.MethodGet, "/tools", ""), http.StatusOK); got.UID != "tools" || !got.SecretSet {
		t.Errorf("get = %+v", got)
	}

	for _, tc := range []struct{ body, field string }{
		{`{"url":"https://elsewhere.example/mcp"}`, "a new host needs the secret again; send it, or clear it"},
		{`{"secret_header":""}`, "cannot be empty while a secret is stored; clear the secret to remove both"},
		{`{"secret":""}`, "cannot be empty; clear the secret to remove it"},
		{`{"secret":"x","clear_secret":true}`, "cannot be set and cleared in one change"},
	} {
		rec := e.api("Root", http.MethodPatch, "/tools", tc.body)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tc.field) {
			t.Errorf("PATCH %s = %d %s", tc.body, rec.Code, rec.Body)
		}
	}
	patched := decode[sourceJSON](t, e.api("Root", http.MethodPatch, "/tools", `{"name":"Cluster","audience":"admins","url":"https://tools.example/v2","secret":"new-key"}`), http.StatusOK)
	if patched.Name != "Cluster" || patched.Audience != "admins" || patched.URL != "https://tools.example/v2" || !patched.SecretSet {
		t.Errorf("patched = %+v", patched)
	}
	moved := decode[sourceJSON](t, e.api("Root", http.MethodPatch, "/tools", `{"url":"https://other.example/mcp","clear_secret":true,"secret_header":""}`), http.StatusOK)
	if moved.SecretSet || moved.SecretHeader != nil || moved.URL != "https://other.example/mcp" {
		t.Errorf("moved = %+v", moved)
	}
	allowed, _ := e.outbound.Allowed(t.Context())
	if allowed.Allows("tools.example") || !allowed.Allows("other.example") || !allowed.Allows("docs.example") {
		t.Errorf("allowlist after a move = %v", allowed)
	}
	updates := e.recorded("mcp_source.update")
	if len(updates) != 2 || updates[0].Data["credential_changed"] != true || updates[0].Data["url_changed"] != true || fmt.Sprint(updates[1].Data["changes"]) != "map[host:map[from:tools.example to:other.example]]" {
		t.Errorf("update audit = %+v", updates)
	}
	if rec := e.api("Root", http.MethodDelete, "/docs", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if allowed, _ := e.outbound.Allowed(t.Context()); allowed.Allows("docs.example") {
		t.Error("removing the last source on a host kept the host allowed")
	}
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		body := ""
		if method == http.MethodPatch {
			body = `{"name":"x"}`
		}
		wantBody(t, e.api("Root", method, "/docs", body), http.StatusNotFound, `{"error":"MCP source not found","code":"not_found"}`)
	}
	for _, path := range []string{"", "/tools", "/tools/tools"} {
		wantBody(t, e.api("Vic", http.MethodGet, path, ""), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"admin"}`)
	}
	wantBody(t, e.api("Root", http.MethodPost, "", `{"uid":"tools","url":"https://tools.example/mcp"}`), http.StatusConflict, `{"error":"an MCP source with this uid already exists","code":"uid_taken"}`)
	for action, n := range map[string]int{"mcp_source.create": 2, "mcp_source.delete": 1} {
		if events := e.recorded(action); len(events) != n || events[0].TargetKind != "mcp_source" || events[0].ActorID != e.users["Root"].ID {
			t.Errorf("%s audit = %+v", action, events)
		}
	}
	e.logs.AssertAbsent(t, apiKey, "new-key")
}

func TestASourceDefinitionIsCheckedFieldByField(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	long := strings.Repeat("x", 2050)
	for _, tc := range []struct{ body, field, message string }{
		{`{"uid":"-bad","url":"` + toolsURL + `"}`, "uid", "must start with a letter or digit and have at most 40 letters, digits, hyphens or underscores"},
		{`{"uid":"ok","name":"a\u0007b","url":"` + toolsURL + `"}`, "name", "must be 1 to 100 characters without control or format characters"},
		{`{"uid":"ok","description":"` + strings.Repeat("d", 301) + `","url":"` + toolsURL + `"}`, "description", "must be at most 300 characters on one line, without control or format characters"},
		{`{"uid":"ok","audience":"team","url":"` + toolsURL + `"}`, "audience", "must be everyone or admins"},
		{`{"uid":"ok"}`, "url", "must be an https URL of at most 2048 bytes"},
		{`{"uid":"ok","url":"https://` + long + `"}`, "url", "must be an https URL of at most 2048 bytes"},
		{`{"uid":"ok","url":"not a url"}`, "url", "must be an https URL such as https://mcp.example.com/mcp"},
		{`{"uid":"ok","url":"http://tools.example/mcp"}`, "url", "must start with https://"},
		{`{"uid":"ok","url":"https://u:p@tools.example/mcp"}`, "url", "must not contain a login; send the secret in its own field"},
		{`{"uid":"ok","url":"https://tools.example/mcp?key=1"}`, "url", "must not contain a query or a fragment; send the secret in its own field"},
		{`{"uid":"ok","url":"https://10.0.0.1/mcp"}`, "url", "the host must be a domain name; an IP address or localhost cannot be reached"},
		{`{"uid":"ok","url":"https://localhost/mcp"}`, "url", "the host must be a domain name; an IP address or localhost cannot be reached"},
		{`{"uid":"ok","url":"` + toolsURL + `","secret":"s"}`, "secret_header", "is required when a secret is set"},
		{`{"uid":"ok","url":"` + toolsURL + `","secret":"a\nb","secret_header":"X-Key"}`, "secret", "must be 1 to 4096 bytes without control characters"},
		{`{"uid":"ok","url":"` + toolsURL + `","secret_header":"Cookie"}`, "secret_header", "must be a plain HTTP header name that the connection does not already use, such as Authorization or X-Api-Key"},
		{`{"uid":"ok","url":"` + toolsURL + `","secret_header":"Bad Header"}`, "secret_header", "must be a plain HTTP header name that the connection does not already use, such as Authorization or X-Api-Key"},
	} {
		t.Run(tc.field+" "+tc.message[:12], func(t *testing.T) {
			wantBody(t, e.api("Root", http.MethodPost, "", tc.body), http.StatusUnprocessableEntity,
				fmt.Sprintf(`{"error":%q,"code":"invalid_mcp_source","fields":[{"field":%q,"message":%q}]}`, tc.field+": "+tc.message, tc.field, tc.message))
		})
	}
	if rec := e.api("Root", http.MethodPost, "", `{"uid":`); rec.Code != http.StatusBadRequest {
		t.Errorf("broken JSON = %d", rec.Code)
	}
	if n := e.scalar(`SELECT count(*)::text FROM datasources WHERE kind = 'tools'`); n != "0" {
		t.Errorf("refused definitions were stored: %s", n)
	}
}

func TestSourceLimitsAndConfigurationAnswerTheirOwnCodes(t *testing.T) {
	t.Parallel()
	t.Run("the 51st source", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.d.Exec(t, `INSERT INTO datasources (uid, kind, type, name, config, workspace_id) SELECT 's' || i, 'tools', 'mcp', 's' || i, jsonb_build_object('url', 'https://tools.example/' || i), '00000000-0000-0000-0000-000000000001' FROM generate_series(1, 50) i`)
		wantBody(t, e.api("Root", http.MethodPost, "", `{"uid":"one","url":"`+toolsURL+`"}`), http.StatusUnprocessableEntity, `{"error":"at most 50 MCP sources can be added","code":"too_many_mcp_sources"}`)
	})
	t.Run("a secret without a server key", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.key = nil })
		wantBody(t, e.api("Root", http.MethodPost, "", `{"uid":"one","url":"`+toolsURL+`","secret_header":"X-Api-Key","secret":"s"}`), http.StatusConflict,
			`{"error":"OBSERVEBASE_SECRET_KEY must be set to store a secret","code":"secret_key_missing"}`)
		e.add("one", toolsURL, "")
		wantBody(t, e.api("Root", http.MethodPatch, "/one", `{"secret_header":"X-Api-Key","secret":"s"}`), http.StatusConflict,
			`{"error":"OBSERVEBASE_SECRET_KEY must be set to store a secret","code":"secret_key_missing"}`)
	})
	t.Run("a host the locked allowlist leaves out", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.locked = true })
		wantBody(t, e.api("Root", http.MethodPost, "", `{"uid":"one","url":"`+toolsURL+`"}`), http.StatusForbidden, `{"error":"tools.example is not on the outbound allowlist.","code":"outbound_domain_not_allowed"}`)
		e.add("one", "https://other.example/mcp", "")
		wantBody(t, e.api("Root", http.MethodPatch, "/one", `{"url":"`+toolsURL+`"}`), http.StatusForbidden, `{"error":"tools.example is not on the outbound allowlist.","code":"outbound_domain_not_allowed"}`)
		if rec := e.api("Root", http.MethodDelete, "/one", ""); rec.Code != http.StatusNoContent {
			t.Errorf("delete = %d", rec.Code)
		}
	})
	t.Run("a full allowlist", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		for i := range 100 {
			if _, err := e.outbound.Add(t.Context(), e.users["Root"], mustPattern(t, fmt.Sprintf("d%d.example", i))); err != nil {
				t.Fatal(err)
			}
		}
		wantBody(t, e.api("Root", http.MethodPost, "", `{"uid":"one","url":"`+toolsURL+`"}`), http.StatusUnprocessableEntity, `{"error":"at most 100 outbound domains can be allowed","code":"too_many_domains"}`)
	})
	t.Run("a broken table", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.addTools()
		e.d.Exec(t, `ALTER TABLE mcp_source_tools RENAME TO broken_tools`)
		internal := `{"error":"internal error","code":"internal"}`
		for _, call := range []struct{ method, path, body string }{
			{http.MethodGet, "", ""}, {http.MethodGet, "/tools", ""}, {http.MethodGet, "/tools/tools", ""},
			{http.MethodPost, "/tools/discover", ""}, {http.MethodPost, "/tools/tools/approve-read-only", ""},
			{http.MethodPost, "/tools/tools/x/approve", `{"hash":"h"}`}, {http.MethodPost, "/tools/tools/x/revoke", ""},
		} {
			wantBody(t, e.api("Root", call.method, call.path, call.body), http.StatusInternalServerError, internal)
		}
		e.logs.AssertSafeFailure(t, e.logs.Find(t, "list MCP sources"), "internal", apiKey)
	})
}

func TestDiscoveryOffersNewToolsAndApprovesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.addTools()
	found := e.discover("tools")
	if found.Tally != (Tally{Found: 3, New: 3, Ignored: 1}) || found.Superseded || found.Source.State != "ready" || found.Source.CheckedAt == nil ||
		found.Source.Tools != (toolCountsJSON{Offered: 3}) {
		t.Fatalf("discovery = %+v", found)
	}
	tools := e.tools("tools")
	logs, note, restart := tools["read_logs"], tools["write_note"], tools["restart_pod"]
	if len(tools) != 3 || logs.State != "offered" || !logs.ReadOnly || note.State != "offered" || note.ReadOnly || note.Destructive || restart.State != "offered" || !restart.Destructive || restart.ReadOnly {
		t.Errorf("tools = %+v", tools)
	}
	if fmt.Sprint(logs.AllowedActions) != "[approve]" || fmt.Sprint(restart.AllowedActions) != "[approve]" || logs.ApprovedBy != nil || logs.ApprovedAt != nil || logs.Seen != nil {
		t.Errorf("read_logs = %+v restart_pod = %+v", logs, restart)
	}
	logsSchema, _ := canonicalSchema(logs.InputSchema)
	noteSchema, _ := canonicalSchema(note.InputSchema)
	if logs.Hash != hashOf("read_logs", logs.Description, logsSchema, true, false) || note.Hash != hashOf("write_note", note.Description, noteSchema, false, false) {
		t.Errorf("hashes do not cover the definitions")
	}
	if keys := e.up.keysSeen(); len(keys) == 0 || keys[0] != apiKey {
		t.Errorf("the secret header was not sent: %v", keys)
	}
	if again := e.discover("tools"); again.Tally != (Tally{Found: 3, Ignored: 1}) {
		t.Errorf("a repeated discovery = %+v", again.Tally)
	}
	events := e.recorded("mcp_source.discover")
	if len(events) != 2 || events[0].Outcome != "success" || fmt.Sprint(events[0].Data) != "map[changed:0 found:3 gone:0 host:tools.example ignored:1 new:3]" {
		t.Errorf("discover audit = %+v", events)
	}
	wantBody(t, e.api("Root", http.MethodPost, "/missing/discover", ""), http.StatusNotFound, `{"error":"MCP source not found","code":"not_found"}`)

	e.up.set(
		readLogs(strings.Repeat("é", 4001)),
		mcp.NewToolWithRawSchema("write_note", "Write a note on the incident.", json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","description":"`+strings.Repeat("t", 33<<10)+`"}}}`)),
		marked(plain("restart_pod", "Restart a pod."), nil, new(false)),
	)
	if got := e.discover("tools").Tally; got != (Tally{Found: 3}) {
		t.Errorf("tally = %+v", got)
	}
	tools = e.tools("tools")
	if *tools["read_logs"].Refusal != "The description is longer than 4000 characters." || *tools["write_note"].Refusal != "The input schema is larger than 32 KiB." || tools["restart_pod"].State != "offered" {
		t.Errorf("tools after growing = %+v", tools)
	}
	e.up.set(plain("other", "Another tool."))
	if got := e.discover("tools").Tally; got != (Tally{Found: 1, New: 1}) {
		t.Errorf("tally = %+v", got)
	}
	if tools := e.tools("tools"); len(tools) != 1 || tools["other"].State != "offered" {
		t.Errorf("unapproved tools the server dropped were kept: %+v", tools)
	}
	if n := e.scalar(`SELECT count(*)::text FROM mcp_source_tools WHERE state = 'approved'`); n != "0" {
		t.Errorf("discovery approved %s tools", n)
	}
}

func TestADestructiveToolIsApprovedByNameAloneAndAskedAboutAgainWhenItsMarkComesLater(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.addTools()
	both := marked(plain("purge", "Purge a queue."), new(true), new(true))
	e.up.set(readLogs("Read recent log lines."), plain("restart_pod", "Restart a pod."), both)
	e.discover("tools")
	if purge := e.tools("tools")["purge"]; purge.ReadOnly || !purge.Destructive {
		t.Errorf("a tool marked both read-only and destructive = %+v", purge)
	}
	if done, err := e.svc.ApproveReadOnly(t.Context(), e.users["Root"], "tools"); err != nil || len(done) != 1 || done[0].Name != "read_logs" {
		t.Errorf("approving every read-only tool approved %+v, %v", done, err)
	}
	e.approved("tools", "purge")
	e.approved("tools", "restart_pod")

	e.up.set(readLogs("Read recent log lines."), marked(plain("restart_pod", "Restart a pod."), nil, new(true)), both)
	if got := e.discover("tools").Tally; got != (Tally{Found: 3, Changed: 1}) {
		t.Errorf("tally = %+v", got)
	}
	tools := e.tools("tools")
	if restart := tools["restart_pod"]; restart.State != "changed" || restart.Destructive || !restart.Seen.Destructive || tools["purge"].State != "approved" {
		t.Errorf("tools after one became destructive = %+v", tools)
	}
	if _, err := e.svc.PlanAction(e.as("Vic"), "tools", "restart_pod", nil); failureOf(t, err).Code != "tool_not_approved" {
		t.Errorf("proposing the changed tool = %v", err)
	}
	decode[toolJSON](t, e.approve("tools", "restart_pod", tools["restart_pod"].Seen.Hash), http.StatusOK)
	action, err := e.svc.PlanAction(e.as("Vic"), "tools", "restart_pod", nil)
	if err != nil || !action.Destructive {
		t.Errorf("proposing the tool once an Admin approved its mark = %+v, %v", action, err)
	}
}

func TestToolsAreApprovedByHashAndStopBeingServedWhenChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.addTools()
	e.discover("tools")
	hash := e.tools("tools")["read_logs"].Hash
	wantBody(t, e.approve("tools", "read_logs", strings.Repeat("0", 64)), http.StatusConflict, `{"error":"the tool changed since it was read; review it again","code":"tool_changed"}`)
	wantBody(t, e.api("Root", http.MethodPost, "/tools/tools/read_logs/approve", ""), http.StatusBadRequest, `{"error":"the hash of the tool definition that was read is required","code":"tool_hash_required"}`)
	e.up.set(append(standardTools(), plain("too_long", strings.Repeat("d", 4001)))...)
	e.discover("tools")
	wantBody(t, e.approve("tools", "too_long", e.tools("tools")["too_long"].Hash), http.StatusConflict,
		`{"error":"tool too_long is refused: The description is longer than 4000 characters.","code":"tool_refused","refusal":"The description is longer than 4000 characters."}`)
	wantBody(t, e.approve("tools", "nothing", hash), http.StatusNotFound, `{"error":"tool not found","code":"not_found"}`)
	wantBody(t, e.approve("missing", "read_logs", hash), http.StatusNotFound, `{"error":"MCP source not found","code":"not_found"}`)
	wantBody(t, e.api("Vic", http.MethodPost, "/tools/tools/read_logs/approve", `{"hash":"`+hash+`"}`), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"admin"}`)

	approved := decode[toolJSON](t, e.approve("tools", "read_logs", hash), http.StatusOK)
	if approved.State != "approved" || *approved.ApprovedBy != e.users["Root"].ID || approved.ApprovedAt == nil || fmt.Sprint(approved.AllowedActions) != "[revoke]" {
		t.Errorf("approved = %+v", approved)
	}
	again := decode[map[string]any](t, e.approve("tools", "read_logs", hash), http.StatusConflict)
	if again["code"] != "invalid_transition" || again["state"] != "approved" || fmt.Sprint(again["allowed_actions"]) != "[revoke]" {
		t.Errorf("approving twice = %v", again)
	}
	if res, err := e.svc.Call(e.as("Vic"), "tools", "read_logs", json.RawMessage(`{"query":"error"}`)); err != nil || res.Text != `echo {"query":"error"}` {
		t.Fatalf("call = %+v %v", res, err)
	}

	e.up.set(readLogs("Read recent log lines, newest first."), plain("write_note", "Write a note on the incident."))
	if got := e.discover("tools").Tally; got != (Tally{Found: 2, Changed: 1}) {
		t.Errorf("tally = %+v", got)
	}
	changed := e.tools("tools")["read_logs"]
	if changed.State != "changed" || changed.Hash != hash || changed.Seen == nil || changed.Seen.Description != "Read recent log lines, newest first." || fmt.Sprint(changed.AllowedActions) != "[approve revoke]" {
		t.Fatalf("changed = %+v", changed)
	}
	_, err := e.svc.Call(e.as("Vic"), "tools", "read_logs", json.RawMessage(`{"query":"error"}`))
	if f := failureOf(t, err); f.Code != "tool_not_approved" || f.Message != "the tool read_logs of tools is not approved: the server describes it differently from what an Admin approved, so it is not served until an Admin approves it again" {
		t.Errorf("call of a changed tool = %+v", f)
	}
	if got := e.discover("tools").Tally; got != (Tally{Found: 2}) {
		t.Errorf("an unchanged re-discovery = %+v", got)
	}
	wantBody(t, e.approve("tools", "read_logs", hash), http.StatusConflict, `{"error":"the tool changed since it was read; review it again","code":"tool_changed"}`)
	reapproved := decode[toolJSON](t, e.approve("tools", "read_logs", changed.Seen.Hash), http.StatusOK)
	if reapproved.Description != "Read recent log lines, newest first." || reapproved.Hash != changed.Seen.Hash || reapproved.Seen != nil {
		t.Errorf("reapproved = %+v", reapproved)
	}

	e.up.set(mcp.NewToolWithRawSchema("read_logs", "Read recent log lines, newest first.", json.RawMessage(logsSchema)), plain("write_note", "Write a note on the incident."))
	unmarked := e.discover("tools")
	if unmarked.Tally.Changed != 1 || e.tools("tools")["read_logs"].Seen.ReadOnly {
		t.Errorf("a tool that lost its read-only mark did not become changed: %+v", unmarked.Tally)
	}
	e.up.set(plain("write_note", "Write a note on the incident."))
	if got := e.discover("tools").Tally; got != (Tally{Found: 1, Gone: 1}) {
		t.Errorf("tally = %+v", got)
	}
	_, err = e.svc.Call(e.as("Vic"), "tools", "read_logs", nil)
	if f := failureOf(t, err); f.Message != "the tool read_logs of tools is not approved: the server no longer lists it" {
		t.Errorf("call of a gone tool = %+v", f)
	}
	e.up.set(readLogs("Read recent log lines, newest first."), plain("write_note", "Write a note on the incident."))
	e.discover("tools")
	if state := e.tools("tools")["read_logs"].State; state != "approved" {
		t.Errorf("a tool listed again unchanged is %s", state)
	}

	revoked := decode[toolJSON](t, e.api("Root", http.MethodPost, "/tools/tools/read_logs/revoke", ""), http.StatusOK)
	if revoked.State != "offered" || revoked.ApprovedBy != nil || revoked.ApprovedAt != nil {
		t.Errorf("revoked = %+v", revoked)
	}
	refusal := decode[map[string]any](t, e.api("Root", http.MethodPost, "/tools/tools/read_logs/revoke", ""), http.StatusConflict)
	if refusal["code"] != "invalid_transition" || refusal["state"] != "offered" {
		t.Errorf("revoking an offered tool = %v", refusal)
	}
	wantBody(t, e.api("Root", http.MethodPost, "/tools/tools/nothing/revoke", ""), http.StatusNotFound, `{"error":"tool not found","code":"not_found"}`)
	_, err = e.svc.Call(e.as("Vic"), "tools", "read_logs", nil)
	if f := failureOf(t, err); f.Message != "the tool read_logs of tools is not approved: an Admin has not approved it" {
		t.Errorf("call of a revoked tool = %+v", f)
	}
	approvals, revokes := e.recorded("mcp_source.approve"), e.recorded("mcp_source.revoke")
	if len(approvals) != 2 || approvals[0].Data["hash"] != hash || approvals[1].Data["hash"] != changed.Seen.Hash || len(revokes) != 1 || revokes[0].Data["tool"] != "read_logs" {
		t.Errorf("approve audit %+v revoke audit %+v", approvals, revokes)
	}
}

func TestApproveReadOnlyApprovesOnlyOfferedToolsMarkedReadOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.addTools()
	e.discover("tools")
	got := decode[struct {
		Approved []toolJSON `json:"approved"`
	}](t, e.api("Root", http.MethodPost, "/tools/tools/approve-read-only", ""), http.StatusOK)
	if len(got.Approved) != 1 || got.Approved[0].Name != "read_logs" || got.Approved[0].State != "approved" {
		t.Fatalf("approved = %+v", got.Approved)
	}
	tools := e.tools("tools")
	if tools["write_note"].State != "offered" || tools["restart_pod"].State != "offered" {
		t.Errorf("tools = %+v", tools)
	}
	got = decode[struct {
		Approved []toolJSON `json:"approved"`
	}](t, e.api("Root", http.MethodPost, "/tools/tools/approve-read-only", ""), http.StatusOK)
	if len(got.Approved) != 0 {
		t.Errorf("a second bulk approval approved %+v", got.Approved)
	}
	if note := e.approved("tools", "write_note"); note.State != "approved" || note.ReadOnly {
		t.Errorf("write_note = %+v", note)
	}
	wantBody(t, e.api("Root", http.MethodPost, "/missing/tools/approve-read-only", ""), http.StatusNotFound, `{"error":"MCP source not found","code":"not_found"}`)
	wantBody(t, e.api("Root", http.MethodGet, "/missing/tools", ""), http.StatusNotFound, `{"error":"MCP source not found","code":"not_found"}`)
}

func TestADiscoveryThatFailsMarksTheSourceUnreachableAndSaysWhy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		cause   func(e *env)
		failure string
		call    string
	}{
		{"the server refuses the secret", func(e *env) { e.up.requireKey("another") }, FailureUnauthorized, ""},
		{"the host left the allowlist", func(e *env) {
			if _, err := e.outbound.Remove(e.t.Context(), e.users["Root"], mustPattern(e.t, "tools.example")); err != nil {
				e.t.Fatal(err)
			}
		}, FailureNotAllowed, ""},
		{"the server is not MCP", func(e *env) { e.up.answer(http.StatusNotFound) }, FailureNotMCP, ""},
		{"the server fails", func(e *env) { e.up.answer(http.StatusBadGateway) }, FailureUnreachable, ""},
		{"the server lists too many tools", func(e *env) {
			many := make([]mcp.Tool, 201)
			for i := range many {
				many[i] = plain(fmt.Sprintf("t%d", i), "")
			}
			e.up.set(many...)
		}, FailureTooManyTools, FailureUnreachable},
		{"the secret key changed", func(e *env) {
			e.svc.key = sealed.Key("another key entirely")
		}, FailureUnreadable, ""},
		{"the secret key is gone", func(e *env) { e.svc.key = sealed.Key(nil) }, FailureNoSecretKey, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.ready()
			tc.cause(e)
			found := e.discover("tools")
			if found.Source.State != "unreachable" || found.Source.Failure == nil || *found.Source.Failure != tc.failure || found.Tally != (Tally{}) {
				t.Errorf("discovery = %+v", found)
			}
			if state := e.tools("tools")["read_logs"].State; state != "approved" {
				t.Errorf("a failed discovery moved an approved tool to %s", state)
			}
			events := e.recorded("mcp_source.discover")
			if last := events[len(events)-1]; last.Outcome != "failed" || last.Reason != tc.failure {
				t.Errorf("discover audit = %+v", last)
			}
			_, err := e.svc.Call(e.as("Vic"), "tools", "read_logs", json.RawMessage(`{"query":"x"}`))
			if f := failureOf(t, err); f.Code != "source_unavailable" || f.Reason != cmp.Or(tc.call, tc.failure) || !strings.HasPrefix(f.Message, "the MCP source tools is not available: ") {
				t.Errorf("call = %+v", f)
			}
			e.logs.AssertAbsent(t, apiKey)
		})
	}
}

func TestALegacySSEServerIsReachedWhenTheStreamablePOSTAnswers4xx(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.up.requireKey("")
	e.add("legacy", "https://tools.example/sse", "")
	found := e.discover("legacy")
	if found.Source.State != "ready" || found.Tally.Found != 3 {
		t.Fatalf("discovery = %+v", found)
	}
	e.approved("legacy", "read_logs")
	if res, err := e.svc.Call(e.as("Vic"), "legacy", "read_logs", json.RawMessage(`{"query":"q"}`)); err != nil || res.Text != `echo {"query":"q"}` {
		t.Errorf("call = %+v %v", res, err)
	}
}

type interleaved struct {
	Connector
	mu     sync.Mutex
	before func()
}

func (c *interleaved) Tools(ctx context.Context, target Target) ([]Found, error) {
	c.mu.Lock()
	before := c.before
	c.before = nil
	c.mu.Unlock()
	if before != nil {
		before()
	}
	return c.Connector.Tools(ctx, target)
}

func TestADiscoveryOverlappedByAnotherIsSupersededAndOneOverlappedByAChangeIsRefused(t *testing.T) {
	t.Parallel()
	var hook *interleaved
	e := newEnv(t, func(o *options) {
		o.connect = func(t *testing.T, up *upstream, allow egress.Allowlist) Connector {
			hook = &interleaved{Connector: tlsConnector(t, up, allow)}
			return hook
		}
	})
	e.addTools()
	hook.before = func() {
		if _, err := e.svc.Discover(t.Context(), e.users["Root"], "tools"); err != nil {
			t.Error(err)
		}
	}
	found := e.discover("tools")
	if !found.Superseded || found.Tally != (Tally{}) || found.Source.Tools.Offered != 3 {
		t.Errorf("overlapped discovery = %+v", found)
	}
	if events := e.recorded("mcp_source.discover"); len(events) != 1 {
		t.Errorf("a superseded discovery was recorded: %+v", events)
	}
	hook.before = func() {
		if _, err := e.svc.Update(t.Context(), e.users["Root"], "tools", Patch{Description: new("Changed meanwhile")}); err != nil {
			t.Error(err)
		}
	}
	wantBody(t, e.api("Root", http.MethodPost, "/tools/discover", ""), http.StatusConflict,
		`{"error":"the MCP source changed while the server was being asked; run discovery again","code":"source_changed"}`)
}

func TestMCPSourcesPageByOffsetAndByCursorWithTheTotalOfAllSources(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, uid := range []string{"alpha", "bravo", "charlie"} {
		e.add(uid, "https://"+uid+".example/mcp", "")
	}
	type page struct {
		Sources []sourceJSON `json:"mcp_sources"`
		Next    *string      `json:"next_cursor"`
		Total   int          `json:"total_count"`
	}
	first := decode[page](t, e.api("Root", http.MethodGet, "?limit=2", ""), http.StatusOK)
	if len(first.Sources) != 2 || first.Sources[0].UID != "alpha" || first.Next == nil || first.Total != 3 {
		t.Fatalf("first page = %+v", first)
	}
	followed := decode[page](t, e.api("Root", http.MethodGet, "?limit=2&cursor="+*first.Next, ""), http.StatusOK)
	jumped := decode[page](t, e.api("Root", http.MethodGet, "?limit=2&offset=2", ""), http.StatusOK)
	if len(followed.Sources) != 1 || followed.Sources[0].UID != "charlie" || followed.Next != nil || len(jumped.Sources) != 1 || jumped.Sources[0].UID != "charlie" || jumped.Total != 3 {
		t.Errorf("followed %+v, jumped %+v", followed, jumped)
	}
	if past := decode[page](t, e.api("Root", http.MethodGet, "?limit=2&offset=50", ""), http.StatusOK); len(past.Sources) != 0 || past.Total != 3 {
		t.Errorf("past the end = %+v", past)
	}
	for _, query := range []string{"limit=0", "limit=251", "offset=-1", "cursor=%25%25", "offset=1&cursor=" + *first.Next} {
		if rec := e.api("Root", http.MethodGet, "?"+query, ""); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
			t.Errorf("%s = %d %s", query, rec.Code, rec.Body)
		}
	}
}
