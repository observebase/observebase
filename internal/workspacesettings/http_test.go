package workspacesettings_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

type httpEnv struct {
	t      *testing.T
	store  *workspacesettings.Store
	d      *dbtest.Database
	rec    *audit.Recorder
	router *gin.Engine
	caller auth.Principal
	scope  context.Context
}

func newHTTPEnv(t *testing.T, vars map[string]string, opts ...workspacesettings.Option) *httpEnv {
	t.Helper()
	d := dbtest.New(t)
	cfg := loadEnv(t, vars)
	logger, _ := logtest.New()
	store := workspacesettings.New(d.DB, logger, cfg.WorkspaceFromEnv, opts...)
	if err := store.SeedFromEnvironment(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	e := &httpEnv{t: t, store: store, d: d, scope: defaultCtx(t)}
	e.rec = audit.New(audit.Config{DB: d.DB})
	audit.Install(e.rec)
	t.Cleanup(func() { audit.Install(nil) })
	mw, err := e.rec.Middleware()
	if err != nil {
		t.Fatal(err)
	}
	e.caller = e.user("Root", auth.RoleAdmin)
	e.router = gin.New()
	e.router.Use(func(c *gin.Context) {
		ctx := workspace.With(c.Request.Context(), workspace.Default())
		if w, ok := workspace.From(e.scope); ok {
			ctx = workspace.With(ctx, w)
		}
		c.Request = c.Request.WithContext(auth.WithPrincipal(ctx, e.caller))
	}, mw)
	workspacesettings.NewHandler(store, logger).Register(auth.NewRoutes(e.router.Group("/api/v1")))
	return e
}

func (e *httpEnv) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	var id string
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, md5($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role)).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role, ManagesInstall: role == auth.RoleAdmin}
}

func (e *httpEnv) call(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

type view struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Settings []struct {
		Key         string  `json:"key"`
		Value       string  `json:"value"`
		Source      string  `json:"source"`
		Environment *string `json:"environment"`
	} `json:"settings"`
	Limits struct {
		Datasources     int     `json:"datasources"`
		AgentRunsPerDay int     `json:"agent_runs_per_day"`
		DailySpendUSD   float64 `json:"daily_spend_usd"`
	} `json:"limits"`
	CanChangeLimits bool `json:"can_change_limits"`
}

func (e *httpEnv) read() view {
	e.t.Helper()
	w := e.call(http.MethodGet, "/workspace/settings", "")
	if w.Code != http.StatusOK {
		e.t.Fatalf("GET = %d %s", w.Code, w.Body)
	}
	var v view
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (v view) setting(key string) (value, source string) {
	for _, s := range v.Settings {
		if s.Key == key {
			return s.Value, s.Source
		}
	}
	return "", ""
}

func (e *httpEnv) auditRows() string {
	e.t.Helper()
	stopped, stop := context.WithCancel(context.Background())
	stop()
	e.rec.Run(stopped)
	var out string
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `SELECT coalesce(string_agg(action || ' ' || outcome || ' ' || coalesce(data::text, ''), E'\n' ORDER BY id), '') FROM audit_events WHERE action LIKE 'workspace.%' OR action = 'agent_module.toggle'`).Scan(&out)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestOnlyAnAdminReadsOrChangesTheSettings(t *testing.T) {
	e := newHTTPEnv(t, nil)
	e.caller = e.user("Ed", auth.RoleEditor)
	for _, c := range [][3]string{
		{http.MethodGet, "/workspace/settings", ""},
		{http.MethodPatch, "/workspace/settings", `{"settings":{"agent_run_max_model_calls":"40"}}`},
		{http.MethodPatch, "/workspace", `{"name":"x"}`},
	} {
		if w := e.call(c[0], c[1], c[2]); w.Code != http.StatusForbidden {
			t.Errorf("%s %s as an Editor = %d", c[0], c[1], w.Code)
		}
	}
	e.caller = e.user("Root2", auth.RoleAdmin)
	if got := e.read(); got.Slug != "default" || !got.CanChangeLimits {
		t.Errorf("view = %+v", got)
	}
}

func TestAnAdminChangesSettingsAndLimitsAndEachChangeIsAudited(t *testing.T) {
	e := newHTTPEnv(t, nil)
	w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"agent_run_max_model_calls":"40","activity_retention":"48h"},"limits":{"datasources":7,"daily_spend_usd":50}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", w.Code, w.Body)
	}
	got := e.read()
	if v, src := got.setting("agent_run_max_model_calls"); v != "40" || src != "workspace" {
		t.Errorf("model calls = %q from %q", v, src)
	}
	if v, _ := got.setting("agent_daily_max_cost_usd"); v != "0" {
		t.Errorf("the stored daily spend was changed by the limit: %q", v)
	}
	if got.Limits.Datasources != 7 || got.Limits.DailySpendUSD != 50 {
		t.Errorf("limits = %+v", got.Limits)
	}
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"agent_run_max_model_calls":null}}`); w.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", w.Code, w.Body)
	}
	if v, src := e.read().setting("agent_run_max_model_calls"); src != "default" || v == "40" {
		t.Errorf("after a reset: %q from %q", v, src)
	}
	rows := e.auditRows()
	if strings.Count(rows, "workspace.settings_update success") != 2 || !strings.Contains(rows, "agent_run_max_model_calls") || !strings.Contains(rows, "limits_changed") {
		t.Errorf("audit rows:\n%s", rows)
	}
	if strings.Contains(rows, "48h") || strings.Contains(rows, `"7"`) {
		t.Errorf("an audit row holds a value:\n%s", rows)
	}
}

func TestWhoMayAnswerAPrivateChatIsOnByDefaultChangedByAnAdminAndAudited(t *testing.T) {
	e := newHTTPEnv(t, nil)
	keys := []string{"private_chat_connected_agents", "private_chat_service_accounts", "private_chat_a2a_agents"}
	for _, key := range keys {
		if v, src := e.read().setting(key); v != "on" || src != "default" {
			t.Errorf("%s = %q from %q, want on from default", key, v, src)
		}
	}
	e.caller = e.user("Ed", auth.RoleEditor)
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"private_chat_a2a_agents":"off"}}`); w.Code != http.StatusForbidden {
		t.Errorf("an Editor's change = %d", w.Code)
	}
	e.caller = e.user("Root3", auth.RoleAdmin)
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"private_chat_a2a_agents":"maybe"}}`); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"invalid_setting"`) {
		t.Errorf("a value that is neither on nor off = %d %s", w.Code, w.Body)
	}
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"private_chat_a2a_agents":"off","private_chat_connected_agents":"off"}}`); w.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", w.Code, w.Body)
	}
	got := e.read()
	for key, want := range map[string]string{"private_chat_a2a_agents": "off", "private_chat_connected_agents": "off", "private_chat_service_accounts": "on"} {
		if v, _ := got.setting(key); v != want {
			t.Errorf("%s = %q, want %q", key, v, want)
		}
	}
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"private_chat_a2a_agents":null}}`); w.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", w.Code, w.Body)
	}
	if v, src := e.read().setting("private_chat_a2a_agents"); v != "on" || src != "default" {
		t.Errorf("after a reset: %q from %q", v, src)
	}
	rows := e.auditRows()
	if strings.Count(rows, "workspace.settings_update success") != 2 || !strings.Contains(rows, "private_chat_a2a_agents") || !strings.Contains(rows, "private_chat_connected_agents") {
		t.Errorf("audit rows:\n%s", rows)
	}
}

func TestASettingFromTheEnvironmentShowsItsVariableAndRefusesAChange(t *testing.T) {
	e := newHTTPEnv(t, map[string]string{"OBSERVEBASE_AGENT_RUN_TIMEOUT": "20m"})
	var env *string
	for _, s := range e.read().Settings {
		if s.Key == "agent_run_timeout" {
			if s.Source != "environment" || s.Value != "20m" {
				t.Fatalf("entry = %+v", s)
			}
			env = s.Environment
		}
	}
	if env == nil || *env != "OBSERVEBASE_AGENT_RUN_TIMEOUT" {
		t.Fatalf("environment = %v", env)
	}
	w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"agent_run_timeout":"30m"}}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"set_by_environment"`) || !strings.Contains(w.Body.String(), "OBSERVEBASE_AGENT_RUN_TIMEOUT") {
		t.Errorf("PATCH = %d %s", w.Code, w.Body)
	}
	if v, _ := e.read().setting("agent_run_timeout"); v != "20m" {
		t.Errorf("value = %q", v)
	}
	if rows := e.auditRows(); strings.Contains(rows, "workspace.settings_update success") {
		t.Errorf("a refused change was audited as a success:\n%s", rows)
	}
}

func TestAPrivateChatSwitchFromTheEnvironmentShowsItsVariableAndRefusesAChange(t *testing.T) {
	e := newHTTPEnv(t, map[string]string{"OBSERVEBASE_PRIVATE_CHAT_A2A_AGENTS": "off"})
	var env *string
	for _, s := range e.read().Settings {
		if s.Key == "private_chat_a2a_agents" {
			if s.Source != "environment" || s.Value != "off" {
				t.Fatalf("entry = %+v", s)
			}
			env = s.Environment
		}
	}
	if env == nil || *env != "OBSERVEBASE_PRIVATE_CHAT_A2A_AGENTS" {
		t.Fatalf("environment = %v", env)
	}
	w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"private_chat_a2a_agents":"on"}}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"set_by_environment"`) {
		t.Errorf("PATCH = %d %s", w.Code, w.Body)
	}
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"private_chat_connected_agents":"off"}}`); w.Code != http.StatusOK {
		t.Errorf("a switch the environment leaves alone = %d %s", w.Code, w.Body)
	}
}

func TestARefusedRequestIsPlainAndChangesNothing(t *testing.T) {
	e := newHTTPEnv(t, nil)
	e.call(http.MethodPatch, "/workspace/settings", `{"limits":{"daily_spend_usd":10}}`)
	for _, c := range []struct {
		body string
		code int
		text string
	}{
		{`{"settings":{"agent_run_max_cost_usd":"lots"}}`, http.StatusUnprocessableEntity, `"invalid_setting"`},
		{`{"settings":{"agent_daily_max_cost_usd":"11"}}`, http.StatusUnprocessableEntity, `"over_limit"`},
		{`{"settings":{"nope":"1"}}`, http.StatusBadRequest, `"invalid_request"`},
		{`{"limits":{"nope":1}}`, http.StatusBadRequest, `"invalid_request"`},
		{`{}`, http.StatusBadRequest, `"invalid_request"`},
		{`{"settings":{}, "extra":1}`, http.StatusBadRequest, ``},
	} {
		w := e.call(http.MethodPatch, "/workspace/settings", c.body)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.text) {
			t.Errorf("%s = %d %s", c.body, w.Code, w.Body)
		}
	}
	if v, src := e.read().setting("agent_daily_max_cost_usd"); v != "0" || src != "default" {
		t.Errorf("daily spend = %q from %q", v, src)
	}
}

func TestTwoWorkspacesAreChangedThroughTheSameRoutesApart(t *testing.T) {
	e := newHTTPEnv(t, nil)
	other, otherID := otherWorkspace(t, e.d)
	w, _ := workspace.From(other)
	if w.ID != otherID {
		t.Fatal("setup")
	}
	e.scope = other
	if r := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"agent_run_max_model_calls":"41"},"limits":{"datasources":3}}`); r.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", r.Code, r.Body)
	}
	if r := e.call(http.MethodPatch, "/workspace", `{"name":"Second"}`); r.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", r.Code, r.Body)
	}
	second := e.read()
	e.scope = defaultCtx(t)
	first := e.read()
	if v, _ := second.setting("agent_run_max_model_calls"); v != "41" || second.Limits.Datasources != 3 || second.Name != "Second" {
		t.Errorf("second = %+v", second)
	}
	if v, src := first.setting("agent_run_max_model_calls"); src != "default" || v == "41" || first.Limits.Datasources != 0 || first.Name == "Second" {
		t.Errorf("first = %+v", first)
	}
}

func TestARenameIsValidatedAndAudited(t *testing.T) {
	e := newHTTPEnv(t, nil)
	if w := e.call(http.MethodPatch, "/workspace", `{"name":"Platform team"}`); w.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", w.Code, w.Body)
	}
	if got := e.read(); got.Name != "Platform team" || got.Slug != "default" {
		t.Errorf("view = %+v", got)
	}
	if w := e.call(http.MethodPatch, "/workspace", `{"name":"  "}`); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"invalid_name"`) {
		t.Errorf("blank = %d %s", w.Code, w.Body)
	}
	if rows := e.auditRows(); !strings.Contains(rows, "workspace.rename success") || !strings.Contains(rows, "Platform team") {
		t.Errorf("audit rows:\n%s", rows)
	}
}

func TestOnlyAnInstallSuperuserMayChangeLimits(t *testing.T) {
	for _, c := range []struct {
		by   auth.Principal
		want bool
	}{
		{auth.Principal{Role: auth.RoleAdmin, ManagesInstall: true}, true},
		{auth.Principal{Role: auth.RoleAdmin}, false},
		{auth.Principal{Role: auth.RoleViewer, ManagesInstall: true}, true},
		{auth.Principal{Role: auth.RoleEditor}, false},
	} {
		if got := workspacesettings.MayChangeLimits(c.by); got != c.want {
			t.Errorf("%+v = %v, want %v", c.by, got, c.want)
		}
	}
}

func TestAWorkspaceThatCannotBeReadAnswersAPlainFailure(t *testing.T) {
	e := newHTTPEnv(t, nil)
	e.scope = workspace.With(e.scope, workspace.Workspace{ID: uuid.New()})
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/workspace/settings", ""},
		{http.MethodPatch, "/workspace", `{"name":"Renamed"}`},
	} {
		w := e.call(c.method, c.path, c.body)
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), `"code":"internal"`) {
			t.Errorf("%s %s = %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
}

func TestARequestWithABadLimitChangesNothingAndIsNotAudited(t *testing.T) {
	e := newHTTPEnv(t, nil)
	w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"agent_run_max_model_calls":"30"},"limits":{"datasources":-1}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH = %d %s", w.Code, w.Body)
	}
	if value, source := e.read().setting("agent_run_max_model_calls"); value != "0" || source != "default" {
		t.Errorf("the settings half of a refused request stayed: %q from %s", value, source)
	}
	if rows := e.auditRows(); strings.Contains(rows, "success") {
		t.Errorf("a refused request was audited as done: %s", rows)
	}
}

func TestAnAdminTurnsTheBuiltInAgentOffForOneWorkspaceAndTheToggleIsAudited(t *testing.T) {
	e := newHTTPEnv(t, nil)
	if v, src := e.read().setting("builtin_agent"); v != "on" || src != "default" {
		t.Fatalf("builtin_agent = %q from %q", v, src)
	}
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"builtin_agent":"maybe"}}`); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a bad value = %d %s", w.Code, w.Body)
	}
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"builtin_agent":"off"}}`); w.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", w.Code, w.Body)
	}
	if v, src := e.read().setting("builtin_agent"); v != "off" || src != "workspace" {
		t.Errorf("after off: %q from %q", v, src)
	}
	if got, err := e.store.For(e.scope); err != nil || got.BuiltinAgent {
		t.Errorf("the workspace reads %+v, %v", got, err)
	}
	other, _ := otherWorkspace(t, e.d)
	if got, err := e.store.For(other); err != nil || !got.BuiltinAgent {
		t.Errorf("another workspace reads %+v, %v", got, err)
	}
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"builtin_agent":null}}`); w.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", w.Code, w.Body)
	}
	if v, src := e.read().setting("builtin_agent"); v != "on" || src != "default" {
		t.Errorf("after a reset: %q from %q", v, src)
	}
	rows := e.auditRows()
	if !strings.Contains(rows, `agent_module.toggle success {"enabled": false}`) || !strings.Contains(rows, `agent_module.toggle success {"enabled": true}`) {
		t.Errorf("audit rows:\n%s", rows)
	}
}

func TestASettingThatDoesNotChangeTheBuiltInAgentIsNotAudited(t *testing.T) {
	e := newHTTPEnv(t, nil)
	for _, body := range []string{
		`{"settings":{"builtin_agent":"on"}}`,
		`{"settings":{"builtin_agent":null}}`,
		`{"settings":{"builtin_agent":"off"}}`,
		`{"settings":{"builtin_agent":"off"}}`,
		`{"settings":{"builtin_agent":"on"}}`,
		`{"settings":{"builtin_agent":null}}`,
	} {
		if w := e.call(http.MethodPatch, "/workspace/settings", body); w.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d %s", body, w.Code, w.Body)
		}
	}
	rows := e.auditRows()
	if got := strings.Count(rows, "agent_module.toggle"); got != 2 {
		t.Errorf("%d toggle rows, want one off and one on:\n%s", got, rows)
	}
}

func TestAnEditorCannotToggleTheBuiltInAgent(t *testing.T) {
	e := newHTTPEnv(t, nil)
	e.caller = e.user("Ed", auth.RoleEditor)
	if w := e.call(http.MethodPatch, "/workspace/settings", `{"settings":{"builtin_agent":"off"}}`); w.Code != http.StatusForbidden {
		t.Errorf("PATCH as an Editor = %d", w.Code)
	}
}

func TestTheInstallSwitchOffLocksTheBuiltInAgentSettingAndOverridesAStoredOn(t *testing.T) {
	e := newHTTPEnv(t, nil, workspacesettings.WithBuiltinAgentOffForInstall())
	storeRow(t, e.d, "00000000-0000-0000-0000-000000000001", "builtin_agent", "on", "workspace")
	var env *string
	for _, s := range e.read().Settings {
		if s.Key == "builtin_agent" {
			if s.Value != "off" || s.Source != "environment" {
				t.Fatalf("entry = %+v", s)
			}
			env = s.Environment
		}
	}
	if env == nil || *env != "OBSERVEBASE_BUILTIN_AGENT" {
		t.Fatalf("environment = %v", env)
	}
	for _, body := range []string{`{"settings":{"builtin_agent":"on"}}`, `{"settings":{"builtin_agent":null}}`} {
		w := e.call(http.MethodPatch, "/workspace/settings", body)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"set_by_environment"`) || !strings.Contains(w.Body.String(), "OBSERVEBASE_BUILTIN_AGENT") {
			t.Errorf("PATCH %s = %d %s", body, w.Code, w.Body)
		}
	}
	if got, err := e.store.For(e.scope); err != nil || got.BuiltinAgent {
		t.Errorf("the workspace reads %+v, %v", got, err)
	}
}
