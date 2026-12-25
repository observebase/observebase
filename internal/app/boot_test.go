package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/app/apptest"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/extension"
)

type booted struct {
	t    *testing.T
	base string
	key  string
}

func (b booted) do(method, path, bearer, body string) (int, map[string]any) {
	b.t.Helper()
	req, err := http.NewRequestWithContext(b.t.Context(), method, b.base+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		out = map[string]any{"raw": string(raw)}
	}
	return resp.StatusCode, out
}

func eventually(t *testing.T, what string, done <-chan error, cond func() bool) {
	t.Helper()
	deadline := time.After(2 * time.Minute)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case err := <-done:
			t.Fatalf("run returned before %s: %v", what, err)
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

func TestTheServerMigratesServesAndRecordsItsLifecycle(t *testing.T) {
	d := dbtest.NewUnmigrated(t)
	dir := t.TempDir()
	key, _, err := opaquetoken.New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	keyFile := writeFile(t, dir, "ci.key", key, 0o600)
	accounts := writeFile(t, dir, "accounts.yaml", "serviceAccounts:\n  - name: ci-bot\n    role: editor\n    keyFile: "+keyFile+"\n", 0o600)
	sources := writeFile(t, dir, "datasources.yaml", "datasources:\n  - uid: vault\n    type: prometheus\n    audience: admins\n    prometheus:\n      url: http://127.0.0.1:1\n    limits:\n      maxConcurrentQueries: 2\n", 0o600)
	tokenFile := filepath.Join(dir, "harness.token")
	t.Setenv("PATH", fakeHarnessDir(t, tokenFile)+":"+os.Getenv("PATH"))
	addr, metricsAddr := apptest.FreeAddr(t), apptest.FreeAddr(t)
	setSettings(t, map[string]string{
		"OBSERVEBASE_DATABASE_URL":               d.URL(),
		"OBSERVEBASE_PUBLIC_URL":                 "http://" + addr,
		"OBSERVEBASE_HTTP_ADDR":                  addr,
		"OBSERVEBASE_SECRET_KEY":                 strings.Repeat("ab", 32),
		"OBSERVEBASE_LLM_PROVIDER":               "anthropic",
		"OBSERVEBASE_LLM_API_KEY":                "sk-test",
		"OBSERVEBASE_AGENT_RUN_MAX_COST_USD":     "5",
		"OBSERVEBASE_AGENT_WORKERS":              "2",
		"OBSERVEBASE_SERVICE_ACCOUNTS_FILE":      accounts,
		"OBSERVEBASE_DATASOURCES_FILE":           sources,
		"OBSERVEBASE_METRICS":                    "true",
		"OBSERVEBASE_METRICS_ADDR":               metricsAddr,
		"OBSERVEBASE_API_CONTRACT_CHECK":         "true",
		"OBSERVEBASE_OIDC_ISSUER_URL":            "http://127.0.0.1:1",
		"OBSERVEBASE_OIDC_CLIENT_ID":             "observebase",
		"OBSERVEBASE_OIDC_CLIENT_SECRET":         "client-secret-value",
		"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "example.com",
	})

	done := make(chan error, 1)
	go func() { done <- Run(t.Context(), extension.Set{}) }()
	b := booted{t: t, base: "http://" + addr, key: key}
	eventually(t, "readiness", done, func() bool {
		resp, err := http.Get(b.base + "/readyz") //nolint:noctx // a probe loop
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	var stored string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT value FROM workspace_settings WHERE key = 'agent_run_max_cost_usd' AND source = 'environment'`).Scan(&stored); err != nil || stored != "5" {
		t.Errorf("the environment's run cost limit stored as %q, %v", stored, err)
	}
	if code := Healthcheck(lookupOf(map[string]string{"OBSERVEBASE_HTTP_ADDR": addr})); code != 0 {
		t.Errorf("healthcheck against the running server = %d", code)
	}

	if status, me := b.do(http.MethodGet, "/api/v1/me", key, ""); status != http.StatusOK || me["name"] != "ci-bot" || me["role"] != "editor" {
		t.Errorf("me = %d %v", status, me)
	}
	if status, body := b.do(http.MethodGet, "/api/v1/me", "", ""); status != http.StatusUnauthorized || body["code"] != "unauthenticated" {
		t.Errorf("anonymous me = %d %v", status, body)
	}
	if _, page := b.do(http.MethodGet, "/metrics", "", ""); strings.Contains(fmt.Sprint(page["raw"]), "observebase_open_streams") {
		t.Error("the public address serves the metrics")
	}
	status, scraped := booted{t: t, base: "http://" + metricsAddr}.do(http.MethodGet, "/metrics", "", "")
	if status != http.StatusOK {
		t.Fatalf("metrics = %d", status)
	}
	wired := []string{`observebase_open_streams{kind="activity"} 0`, `observebase_open_streams{kind="chat"} 0`, `observebase_open_streams{kind="dashboard"} 0`, `observebase_open_streams{kind="tail"} 0`}
	for _, cache := range []string{"a2a_pushes_seen", "dashboard_specs", "egress_failures", "egress_pages", "panel_data", "services", "signal_failures", "signal_readings", "variable_options", "variable_values"} {
		wired = append(wired, `observebase_cache_entries{cache="`+cache+`"} `)
	}
	for _, line := range wired {
		if !strings.Contains(scraped["raw"].(string), line) {
			t.Errorf("scrape lacks %q", line)
		}
	}

	var harnessToken string
	eventually(t, "the harness token", done, func() bool {
		raw, err := os.ReadFile(tokenFile) //nolint:gosec // a path in the test's own temporary directory
		harnessToken = string(raw)
		return err == nil && harnessToken != ""
	})
	if reached, err := os.ReadFile(tokenFile + ".reached"); err != nil || strings.TrimSpace(string(reached)) != "0" { //nolint:gosec // a path in the test's own temporary directory
		t.Errorf("the harness's first request to the server exited %q, %v: it started before the server listened", reached, err)
	}
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}`
	user, userHash, err := opaquetoken.New("obp_")
	if err != nil {
		t.Fatal(err)
	}
	d.Exec(t, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('http://127.0.0.1:1', 'ada', 'ada@example.com', 'ada') RETURNING id),
		m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'admin' FROM u)
		INSERT INTO sessions (token_hash, user_id, expires_at, kind) SELECT $1, id, now() + interval '1 hour', 'cli' FROM u`, userHash)
	if status, me := b.do(http.MethodGet, "/api/v1/me", user, ""); status != http.StatusOK || me["name"] != "ada" {
		t.Errorf("me with a user token = %d %v", status, me)
	}
	if status, body := b.do(http.MethodPost, "/api/v1/runs", user, `{"prompt":"why is checkout slow?","kind":"ask"}`); status != http.StatusForbidden || body["code"] != "user_token_scope" {
		t.Errorf("observebase with a user token = %d %v", status, body)
	}
	for _, tc := range []struct {
		name, bearer string
		status       int
	}{
		{"a key", key, http.StatusOK},
		{"the harness token from loopback", harnessToken, http.StatusOK},
		{"a stale harness token", "obb_" + strings.Repeat("x", 43), http.StatusUnauthorized},
		{"an unknown run token", "obt_" + strings.Repeat("x", 43), http.StatusUnauthorized},
		{"an unknown OAuth token", "oba_unknown", http.StatusUnauthorized},
		{"a live user token", user, http.StatusUnauthorized},
	} {
		if status, body := b.do(http.MethodPost, "/mcp", tc.bearer, initialize); status != tc.status {
			t.Errorf("/mcp with %s = %d %v", tc.name, status, body)
		}
	}

	status, created := b.do(http.MethodPost, "/api/v1/runs", key, `{"prompt":"why is checkout slow?","kind":"ask"}`)
	request, _ := created["request"].(map[string]any)
	id, _ := request["id"].(string)
	if status != http.StatusAccepted || id == "" {
		t.Fatalf("observebase = %d %v", status, created)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{http.MethodGet, "/api/v1/runs/" + id, "", http.StatusOK, ""},
		{http.MethodGet, "/api/v1/runs/" + id + "/build", "", http.StatusNotFound, "not_found"},
		{http.MethodPost, "/api/v1/runs/" + id + "/build/save", "", http.StatusConflict, "build_running"},
		{http.MethodPost, "/api/v1/runs/" + id + "/observation", "", http.StatusConflict, "no_answer"},
	} {
		status, body := b.do(tc.method, tc.path, key, tc.body)
		if status != tc.status || (tc.code != "" && body["code"] != tc.code) {
			t.Errorf("%s %s = %d %v", tc.method, tc.path, status, body)
		}
	}

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run = %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("the server did not stop")
	}

	migrations, err := filepath.Glob("../../internal/db/migrations/*.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatal(migrations, err)
	}
	if applied := d.AuditEvents(t, "migration.apply"); len(applied) != len(migrations) || applied[0].TargetKind != "migration" || applied[0].TargetID != "1" {
		t.Errorf("%d migrations recorded for %d files: %+v", len(applied), len(migrations), applied)
	}
	for _, action := range []string{"server.start", "server.stop"} {
		events := d.AuditEvents(t, action)
		if len(events) != 1 || events[0].Outcome != "success" || events[0].TargetKind != "server" || !strings.HasPrefix(events[0].TargetID, mustHostname(t)+"-") {
			t.Errorf("%s = %+v", action, events)
		}
	}
}

func mustHostname(t *testing.T) string {
	t.Helper()
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "server"
	}
	return host
}

func toolNamesOf(t *testing.T, b booted, bearer string) []string {
	t.Helper()
	status, body := b.do(http.MethodPost, "/mcp", bearer, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	if raw, ok := body["raw"].(string); ok {
		for line := range strings.SplitSeq(raw, "\n") {
			if data, found := strings.CutPrefix(line, "data: "); found {
				body = map[string]any{}
				_ = json.Unmarshal([]byte(data), &body)
			}
		}
	}
	result, _ := body["result"].(map[string]any)
	listed, _ := result["tools"].([]any)
	if status != http.StatusOK || len(listed) == 0 {
		t.Fatalf("tools/list = %d %v", status, body)
	}
	names := make([]string, len(listed))
	for i, tool := range listed {
		names[i], _ = tool.(map[string]any)["name"].(string)
	}
	return names
}

func bootAdmin(t *testing.T, extra map[string]string) (b booted, key string, stop func()) {
	t.Helper()
	d := dbtest.NewUnmigrated(t)
	dir := t.TempDir()
	key, _, err := opaquetoken.New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	keyFile := writeFile(t, dir, "ci.key", key, 0o600)
	accounts := writeFile(t, dir, "accounts.yaml", "serviceAccounts:\n  - name: ci-bot\n    role: admin\n    keyFile: "+keyFile+"\n", 0o600)
	t.Setenv("PATH", cmp.Or(extra["PATH"], t.TempDir()))
	addr := apptest.FreeAddr(t)
	settings := map[string]string{
		"OBSERVEBASE_DATABASE_URL":               d.URL(),
		"OBSERVEBASE_PUBLIC_URL":                 "http://" + addr,
		"OBSERVEBASE_HTTP_ADDR":                  addr,
		"OBSERVEBASE_SECRET_KEY":                 strings.Repeat("ab", 32),
		"OBSERVEBASE_SERVICE_ACCOUNTS_FILE":      accounts,
		"OBSERVEBASE_OIDC_ISSUER_URL":            "http://127.0.0.1:1",
		"OBSERVEBASE_OIDC_CLIENT_ID":             "observebase",
		"OBSERVEBASE_OIDC_CLIENT_SECRET":         "client-secret-value",
		"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "example.com",
	}
	maps.Copy(settings, extra)
	setSettings(t, settings)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, extension.Set{}) }()
	b = booted{t: t, base: "http://" + addr, key: key}
	eventually(t, "readiness", done, func() bool {
		resp, err := http.Get(b.base + "/readyz") //nolint:noctx // a probe loop
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	stop = func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("run = %v", err)
			}
		case <-time.After(time.Minute):
			t.Fatal("the server did not stop")
		}
	}
	return b, key, stop
}

const pushPath = "/a2a/push/" + workspace.DefaultID + "/00000000-0000-0000-0000-000000000009"

func TestTheServerBootsWithTheBuiltInAgentOffAndServesTheCore(t *testing.T) {
	b, key, stop := bootAdmin(t, map[string]string{"OBSERVEBASE_BUILTIN_AGENT": "off", "OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_API_CONTRACT_CHECK": "true"})

	for _, path := range []string{"/api/v1/me", "/api/v1/dashboards", "/api/v1/runs", "/api/v1/agent"} {
		if status, body := b.do(http.MethodGet, path, key, ""); status != http.StatusOK {
			t.Errorf("GET %s = %d %v", path, status, body)
		}
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/models", ""},
		{http.MethodGet, "/api/v1/model-providers", ""},
		{http.MethodPost, "/api/v1/model-providers", `{}`},
		{http.MethodPost, "/api/v1/model-providers/refresh", ""},
		{http.MethodPost, "/api/v1/datasources/vault/draft-query", `{}`},
		{http.MethodPost, "/api/v1/custom-agents/draft", `{}`},
	} {
		if status, body := b.do(tc.method, tc.path, key, tc.body); status != http.StatusNotFound || body["code"] != "agent_off" {
			t.Errorf("%s %s = %d %v", tc.method, tc.path, status, body)
		}
	}
	if status, body := b.do(http.MethodPost, pushPath, "", `{}`); status != http.StatusNotFound {
		t.Errorf("POST %s = %d %v, want 404 with the module off", pushPath, status, body)
	}
	names := toolNamesOf(t, b, key)
	for _, module := range []string{"draft_agent", "draft_query", "claim_draft", "finish_draft", "claim_model_list", "finish_model_list", "list_models"} {
		if slices.Contains(names, module) {
			t.Errorf("tools/list offers %s with the built-in agent off", module)
		}
	}
	if !slices.Contains(names, "get_dashboard") {
		t.Errorf("tools/list lost a core tool: %v", names)
	}

	stop()
}

func TestTheInstallSwitchOffLocksTheWorkspaceSetting(t *testing.T) {
	b, key, stop := bootAdmin(t, map[string]string{"OBSERVEBASE_BUILTIN_AGENT": "off"})
	body := b.workspaceSetting("builtin_agent", key)
	if body["value"] != "off" || body["source"] != "environment" || body["environment"] != "OBSERVEBASE_BUILTIN_AGENT" {
		t.Errorf("the workspace setting = %v", body)
	}
	if status, refused := b.do(http.MethodPatch, "/api/v1/workspace/settings", key, `{"settings":{"builtin_agent":"on"}}`); status != http.StatusConflict || refused["code"] != "set_by_environment" {
		t.Errorf("turning it on = %d %v", status, refused)
	}
	stop()
}

func (b booted) workspaceSetting(name, key string) map[string]any {
	b.t.Helper()
	_, body := b.do(http.MethodGet, "/api/v1/workspace/settings", key, "")
	entries, _ := body["settings"].([]any)
	for _, entry := range entries {
		if e, _ := entry.(map[string]any); e["key"] == name {
			return e
		}
	}
	b.t.Fatalf("no setting %s in %v", name, body)
	return nil
}

func TestAnAdminTurnsTheBuiltInAgentOffAndOnForTheWorkspaceWhileTheInstallIsOn(t *testing.T) {
	b, key, stop := bootAdmin(t, nil)
	moduleOffered := func() bool { return slices.Contains(toolNamesOf(t, b, key), "draft_query") }
	builtinAgent := func() any {
		_, me := b.do(http.MethodGet, "/api/v1/me", key, "")
		return me["builtin_agent"]
	}
	if status, body := b.do(http.MethodPost, pushPath, "", `{}`); status != http.StatusUnauthorized {
		t.Errorf("POST %s = %d %v, want 401 with the module on", pushPath, status, body)
	}
	if status, _ := b.do(http.MethodGet, "/api/v1/model-providers", key, ""); status != http.StatusOK || !moduleOffered() || builtinAgent() != true {
		t.Fatalf("on: providers %d, draft_query offered %v, me %v", status, moduleOffered(), builtinAgent())
	}
	status, made := b.do(http.MethodPost, "/api/v1/custom-agents", key, `{"name":"Checkout watcher","instructions":"Watch checkout for errors."}`)
	agent, _ := made["id"].(string)
	if status != http.StatusCreated || agent == "" {
		t.Fatalf("create a custom agent = %d %v", status, made)
	}
	customAgent := func() map[string]any {
		_, body := b.do(http.MethodGet, "/api/v1/custom-agents/"+agent, key, "")
		return body
	}
	if got := customAgent(); got["state"] != "active" || got["state_reason"] != nil {
		t.Fatalf("on: the custom agent reads %v / %v", got["state"], got["state_reason"])
	}
	if status, body := b.do(http.MethodPatch, "/api/v1/workspace/settings", key, `{"settings":{"builtin_agent":"off"}}`); status != http.StatusOK {
		t.Fatalf("turn off = %d %v", status, body)
	}
	if got := customAgent(); got["state"] != "paused_admin" || got["state_reason"] != "builtin_agent_off" {
		t.Errorf("off: the custom agent reads %v / %v, want paused_admin / builtin_agent_off", got["state"], got["state_reason"])
	}
	if status, body := b.do(http.MethodPost, "/api/v1/custom-agents/"+agent+"/run", key, ""); status != http.StatusConflict || body["code"] != "builtin_agent_off" {
		t.Errorf("off: Run now = %d %v, want 409 builtin_agent_off", status, body)
	}
	for _, path := range []string{"/api/v1/model-providers", "/api/v1/models"} {
		if status, body := b.do(http.MethodGet, path, key, ""); status != http.StatusNotFound || body["code"] != "agent_off" {
			t.Errorf("off: GET %s = %d %v", path, status, body)
		}
	}
	if moduleOffered() || builtinAgent() != false {
		t.Errorf("off: draft_query offered %v, me %v", moduleOffered(), builtinAgent())
	}
	if status, _ := b.do(http.MethodGet, "/api/v1/dashboards", key, ""); status != http.StatusOK {
		t.Errorf("off: the core answers %d", status)
	}
	if status, body := b.do(http.MethodPatch, "/api/v1/workspace/settings", key, `{"settings":{"builtin_agent":"on"}}`); status != http.StatusOK {
		t.Fatalf("turn on = %d %v", status, body)
	}
	if got := customAgent(); got["state"] != "active" || got["state_reason"] != nil {
		t.Errorf("on again: the custom agent reads %v / %v", got["state"], got["state_reason"])
	}
	if status, _ := b.do(http.MethodGet, "/api/v1/model-providers", key, ""); status != http.StatusOK || !moduleOffered() || builtinAgent() != true {
		t.Errorf("on again: providers %d, draft_query offered %v, me %v", status, moduleOffered(), builtinAgent())
	}
	stop()
}

func TestAServerWithNoProviderVariablesRunsAgentsOnceAnAdminConnectsAProvider(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "harness.token")
	b, key, stop := bootAdmin(t, map[string]string{"PATH": fakeHarnessDir(t, tokenFile) + ":" + os.Getenv("PATH"), "OBSERVEBASE_API_CONTRACT_CHECK": "true"})
	defer stop()
	agent := func() map[string]any {
		t.Helper()
		status, body := b.do(http.MethodGet, "/api/v1/agent", key, "")
		if status != http.StatusOK {
			t.Fatalf("agent = %d %v", status, body)
		}
		return body
	}
	if got := agent(); got["available"] != false || got["model"] != nil || got["provider"] != nil {
		t.Fatalf("before a provider is connected the agent reads %v", got)
	}
	if status, list := b.do(http.MethodGet, "/api/v1/model-providers", key, ""); status != http.StatusOK || list["environment"] != nil || list["default_model"] != nil || list["agent_runtime"] != true {
		t.Fatalf("providers = %d %v", status, list)
	}

	status, made := b.do(http.MethodPost, "/api/v1/model-providers", key, `{"kind":"openai_compatible","label":"vLLM","base_url":"https://vllm.internal.example.com/v1","api_key":"sk-stored-key","models":["llama","qwen"]}`)
	uid, _ := made["uid"].(string)
	if status != http.StatusCreated || uid == "" {
		t.Fatalf("add a provider = %d %v", status, made)
	}
	if got := agent(); got["available"] != true || got["provider"] != "vLLM" || got["model"] != "llama" {
		t.Errorf("after a provider is connected the agent reads %v", got)
	}
	if _, me := b.do(http.MethodGet, "/api/v1/me", key, ""); me["builtin_agent"] != true {
		t.Errorf("me.builtin_agent = %v", me["builtin_agent"])
	}

	status, list := b.do(http.MethodPut, "/api/v1/model-providers/default-model", key, `{"model":"`+uid+`/qwen"}`)
	if status != http.StatusOK || list["default_model"] != uid+"/qwen" {
		t.Fatalf("choose the default = %d %v", status, list)
	}
	if got := agent(); got["model"] != "qwen" {
		t.Errorf("after the default is chosen the agent reads %v", got)
	}
	if status, models := b.do(http.MethodGet, "/api/v1/models", key, ""); status != http.StatusOK || models["default_model"] != uid+"/qwen" {
		t.Errorf("models = %d %v", status, models["default_model"])
	}
}
