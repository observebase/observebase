package agentsview

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/httpapi"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type fixture struct {
	t *testing.T
	d *dbtest.Database
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	return fixture{t: t, d: dbtest.New(t)}
}

func (f fixture) one(sql string, args ...any) string {
	f.t.Helper()
	var out string
	if err := f.d.SQLDB(f.t).QueryRowContext(f.t.Context(), sql, args...).Scan(&out); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (f fixture) user(name string, role auth.Role) auth.Principal {
	f.t.Helper()
	id := f.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role))
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
}

func (f fixture) dashboard(title string, by auth.Principal) string {
	f.t.Helper()
	return f.one(`INSERT INTO dashboards (workspace_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'user', $2, $3, 'direct') RETURNING id`, title, by.ID, by.Name)
}

func (f fixture) grant(owner auth.Principal, client any, live bool) string {
	f.t.Helper()
	clientID := f.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ($1, '{http://127.0.0.1/cb}') RETURNING id`, client)
	expires := "now() + interval '1 day'"
	if !live {
		expires = "now() - interval '1 second'"
	}
	return f.one(`INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'https://observebase.example/mcp', `+expires+`) RETURNING id`, clientID, owner.ID)
}

func (f fixture) serviceAccount(name string, takesRuns bool) string {
	f.t.Helper()
	return f.one(`INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001') RETURNING id`, name, takesRuns)
}

func (f fixture) customAgent(owner auth.Principal, name string) string {
	f.t.Helper()
	return f.one(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, builtin, kind) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'watch checkout', 1, true, 'custom') RETURNING id`, name, owner.ID)
}

type run struct {
	by        auth.Principal
	state     string
	assigned  string
	agentID   string
	dashboard string
	title     string
	prompt    string
	cost      string
	age       time.Duration
	waited    time.Duration
	intent    string
	origin    string
	saved     string
	calls     int
}

func (f fixture) run(r run) string {
	f.t.Helper()
	failure := ""
	if r.state == "failed" {
		failure = "agent_error"
	}
	usage := ""
	if r.cost != "" {
		usage = `{"cost_usd": ` + r.cost + `}`
	} else if r.calls > 0 {
		usage = fmt.Sprintf(`{"model_calls": %d}`, r.calls)
	}
	intent := r.intent
	if intent == "" {
		intent = "ask"
		if r.dashboard != "" {
			intent = "apply"
		}
	}
	if r.assigned == "" {
		r.assigned = "builtin"
	}
	if r.origin == "" {
		r.origin = "user"
	}
	created := time.Now().Add(-r.age - time.Minute)
	var started any
	if r.state != "queued" {
		started = created.Add(r.waited)
	}
	cancel := ""
	if r.state == "canceling" {
		cancel = "now()"
	}
	if r.assigned != "builtin" {
		f.d.Exec(f.t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, service_account_id, kind)
			SELECT '00000000-0000-0000-0000-000000000001', 'Agent ' || $2, 'user', 1, CASE WHEN $1 = 'mcp' THEN $2::uuid END, CASE WHEN $1 = 'service_account' THEN $2::uuid END, $1
			WHERE NOT EXISTS (SELECT 1 FROM agents WHERE grant_id = $2::uuid OR service_account_id = $2::uuid)`, r.assigned, r.agentID)
	}
	id := f.one(`INSERT INTO runs (workspace_id, kind, intent, input, base_version, requested_by_kind, requested_by_id, requested_by_name, origin, state, failure_code,
		agent_id, dashboard_id, title, usage, created_at, started_at, cancel_requested_at)
		VALUES ('00000000-0000-0000-0000-000000000001', CASE WHEN $10 <> '' THEN 'revise' ELSE 'ask' END, $2,
		jsonb_strip_nulls(jsonb_build_object('prompt', $1::text, 'panel_id', CASE WHEN $2 = 'suggest' THEN 'p1' END)), CASE WHEN $2 = 'suggest' THEN 1 END,
		'user', $3, $4, $15, $5, nullif($6, ''),
		coalesce(nullif($16, '')::uuid, (SELECT a.id FROM agents a WHERE ($7 = 'mcp' AND a.grant_id = nullif($8, '')::uuid) OR ($7 = 'service_account' AND a.service_account_id = nullif($8, '')::uuid))),
		nullif($9, '')::uuid, nullif($10, ''), nullif($11, '')::jsonb, $12, $13, CASE WHEN $14 <> '' THEN now() END)
		RETURNING id`,
		cmp.Or(r.prompt, "why is checkout slow"), intent, r.by.ID, r.by.Name, r.state, failure,
		r.assigned, r.agentID, r.dashboard, r.title, usage, created, started, cancel, r.origin, r.saved)
	if cancel != "" {
		f.d.Exec(f.t, `INSERT INTO run_events (workspace_id, run_id, seq, kind, data)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'state', jsonb_build_object('state', 'canceling', 'by', jsonb_build_object('kind', 'user', 'id', $2::uuid, 'name', $3::text)))`, id, r.by.ID, r.by.Name)
		f.d.Exec(f.t, `UPDATE runs SET last_event_seq = 1 WHERE id = $1`, id)
	}
	return id
}

func router(d *dbtest.Database, p auth.Principal, observebase Observebase, mw ...gin.HandlerFunc) *gin.Engine {
	r := gin.New()
	r.Use(mw...)
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	newHandler(d, observebase).Register(auth.NewRoutes(g))
	return r
}

func get(t *testing.T, h http.Handler, path string, out any) int {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("GET %s: %d %s: %v", path, w.Code, w.Body, err)
		}
	}
	return w.Code
}

func ptr[T any](v T) *T { return &v }

func TestServiceAccountKeysCannotReadAnyAgentsRoute(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: f.serviceAccount("ci", true), Name: "ci", Role: auth.RoleAdmin}
	h := router(f.d, key, Observebase{})
	for _, path := range []string{"/api/v1/agents/connected", "/api/v1/agents/service-accounts", "/api/v1/agents/runs?kind=builtin", "/api/v1/agents/working"} {
		var body map[string]any
		if code := get(t, h, path, &body); code != http.StatusForbidden || body["code"] != "user_session_required" {
			t.Errorf("GET %s = %d %v, want 403 user_session_required", path, code, body)
		}
	}
}

func TestTheOverviewCountsOnlyTheCallersOwnRunsUnlessAdminAndNeverPricesAnUnpricedRunAsZero(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	admin := f.user("root", auth.RoleAdmin)
	carol := f.user("carol", auth.RoleViewer)
	f.run(run{by: ada, state: "succeeded", cost: "0.25", waited: 2 * time.Second})
	f.run(run{by: ada, state: "failed", waited: 4 * time.Second, calls: 1})
	f.run(run{by: ada, state: "queued"})
	f.run(run{by: ada, state: "succeeded", cost: "9", age: 8 * 24 * time.Hour})
	f.run(run{by: admin, state: "succeeded", cost: "1", waited: 6 * time.Second})
	f.run(run{by: carol, state: "failed", calls: 1})

	cases := []struct {
		caller      auth.Principal
		observebase Observebase
		want        observebaseJSON
	}{
		{ada, Observebase{Enabled: func(context.Context) bool { return true }, Default: func(context.Context) (string, string) { return "anthropic", "m" }}, observebaseJSON{
			Enabled: true, Provider: ptr("anthropic"), Model: ptr("m"), Runtime: "sidecar", Scope: "you",
			Last7Days: statsJSON{Runs: 3, Failed: 1, CostUSD: ptr(0.25), UnpricedRuns: 1, MedianQueueWaitSeconds: ptr(3.0)},
		}},
		{admin, Observebase{}, observebaseJSON{
			Runtime: "sidecar", Scope: "workspace",
			Last7Days: statsJSON{Runs: 5, Failed: 2, CostUSD: ptr(1.25), UnpricedRuns: 2, MedianQueueWaitSeconds: ptr(3.0)},
		}},
		{carol, Observebase{}, observebaseJSON{
			Runtime: "sidecar", Scope: "you",
			Last7Days: statsJSON{Runs: 1, Failed: 1, UnpricedRuns: 1, MedianQueueWaitSeconds: ptr(0.0)},
		}},
		{f.user("dan", auth.RoleViewer), Observebase{}, observebaseJSON{
			Runtime: "sidecar", Scope: "you", Last7Days: statsJSON{CostUSD: ptr(0.0)},
		}},
	}
	for _, c := range cases {
		var body overviewJSON
		if code := get(t, router(f.d, c.caller, c.observebase), "/api/v1/agents", &body); code != http.StatusOK {
			t.Fatalf("%s: status %d", c.caller.Name, code)
		}
		if body.ObservebaseAgent == nil || !reflect.DeepEqual(*body.ObservebaseAgent, c.want) {
			t.Errorf("%s: observebase_agent = %+v, want %+v", c.caller.Name, js(body.ObservebaseAgent), js(c.want))
		}
	}
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestTheOverviewListsTheCallersLiveGrantsAndRunTakingServiceAccounts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	admin := f.user("root", auth.RoleAdmin)
	claude := f.grant(ada, "claude-code", true)
	anonymous := f.grant(ada, nil, true)
	f.grant(ada, "expired", false)
	f.grant(admin, "admins own", true)
	f.d.Exec(t, `UPDATE oauth_grants SET mode = 'propose' WHERE id = $1`, anonymous)
	f.d.Exec(t, `INSERT INTO presence (id, kind, principal_kind, principal_id, seen_at) VALUES ('mcp:' || $1, 'worker', 'mcp', $1::uuid, now())`, claude)
	ci := f.serviceAccount("ci", true)
	f.serviceAccount("idle", false)
	f.d.Exec(t, `INSERT INTO presence (id, kind, principal_kind, principal_id, seen_at) VALUES ('service_account:' || $1, 'worker', 'service_account', $1::uuid, now() - interval '1 hour')`, ci)
	f.run(run{by: ada, state: "succeeded", assigned: "mcp", agentID: claude, cost: "0.5"})
	working := f.run(run{by: ada, state: "running", assigned: "service_account", agentID: ci})
	f.d.Exec(t, `UPDATE runs SET lease_until = now() + interval '1 minute' WHERE id = $1`, working)

	var connected connectedListJSON
	if code := get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/connected", &connected); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if len(connected.Connected) != 2 || connected.TotalCount != 2 || connected.NextCursor != nil {
		t.Fatalf("connected = %s, want the two live grants of the caller", js(connected))
	}
	byID := map[string]connectedJSON{}
	for _, c := range connected.Connected {
		byID[c.GrantID] = c
	}
	if c := byID[claude]; c.ClientName != "Claude Code" || c.Mode != "direct" || c.Presence != "listening" || !c.Present || c.LastSeenAt == nil || c.Last7Days.Runs != 1 || *c.Last7Days.CostUSD != 0.5 {
		t.Errorf("claude grant = %s", js(c))
	}
	if c := byID[anonymous]; c.ClientName != "MCP" || c.Mode != "propose" || c.Presence != "offline" || c.Present || c.LastSeenAt != nil {
		t.Errorf("anonymous grant = %s", js(c))
	}
	var accounts serviceAccountListJSON
	get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/service-accounts", &accounts)
	want := []serviceAccountJSON{{ID: ci, Name: "ci", Present: true, Presence: "working", LastSeenAt: accounts.ServiceAccounts[0].LastSeenAt}}
	if !reflect.DeepEqual(accounts.ServiceAccounts, want) || want[0].LastSeenAt == nil || accounts.TotalCount != 1 {
		t.Errorf("service accounts for a non-Admin = %s, want %s without stats", js(accounts), js(want))
	}

	connected = connectedListJSON{}
	get(t, router(f.d, admin, Observebase{}), "/api/v1/agents/connected", &connected)
	if len(connected.Connected) != 1 || connected.Connected[0].ClientName != "admins own" {
		t.Errorf("an Admin sees others' grants: %s", js(connected.Connected))
	}
	accounts = serviceAccountListJSON{}
	get(t, router(f.d, admin, Observebase{}), "/api/v1/agents/service-accounts", &accounts)
	if s := accounts.ServiceAccounts; len(s) != 1 || s[0].Last7Days == nil || s[0].Last7Days.Runs != 1 {
		t.Errorf("an Admin's service accounts = %s, want stats", js(s))
	}
}

func TestTheConnectedAgentsAndServiceAccountsPageByOffsetAndByCursor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	for _, name := range []string{"one", "two", "three"} {
		f.grant(ada, name, true)
		f.serviceAccount(name, true)
	}
	h := router(f.d, ada, Observebase{})
	for _, path := range []string{"/api/v1/agents/connected", "/api/v1/agents/service-accounts"} {
		var first map[string]any
		if code := get(t, h, path+"?limit=2", &first); code != http.StatusOK || first["total_count"] != float64(3) || first["next_cursor"] == nil {
			t.Fatalf("GET %s?limit=2 = %d %v, want 3 in total and a next cursor", path, code, first)
		}
		cursor, _ := first["next_cursor"].(string)
		var rest map[string]any
		if code := get(t, h, path+"?limit=2&cursor="+cursor, &rest); code != http.StatusOK || rest["next_cursor"] != nil {
			t.Errorf("GET %s by cursor = %d %v, want the last page", path, code, rest)
		}
		var offset map[string]any
		if code := get(t, h, path+"?limit=2&offset=2", &offset); code != http.StatusOK || offset["next_cursor"] != nil || offset["total_count"] != float64(3) {
			t.Errorf("GET %s by offset = %d %v, want the last page", path, code, offset)
		}
		var both map[string]any
		if code := get(t, h, path+"?offset=1&cursor="+cursor, &both); code != http.StatusBadRequest || both["code"] != "invalid_request" {
			t.Errorf("GET %s with both = %d %v, want 400 invalid_request", path, code, both)
		}
	}
}

func TestRunsRefuseMalformedQueries(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := router(f.d, f.user("ada", auth.RoleEditor), Observebase{})
	for _, q := range []string{
		"", "kind=robot", "kind=builtin&id=" + f.serviceAccount("ci", true), "kind=mcp", "kind=mcp&id=nope",
		"kind=service_account&id=", "kind=builtin&limit=0", "kind=builtin&limit=51", "kind=builtin&cursor=!!!", "kind=builtin&cursor=bm9jb2xvbg",
	} {
		var body map[string]any
		if code := get(t, h, "/api/v1/agents/runs?"+q, &body); code != http.StatusBadRequest || body["code"] != "invalid_request" {
			t.Errorf("?%s = %d %v, want 400 invalid_request", q, code, body)
		}
	}
}

func TestRunsOfAnAgentTheCallerCannotNameAnswerNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bobs := f.grant(f.user("bob", auth.RoleEditor), "bob's agent", true)
	h := router(f.d, ada, Observebase{})
	for _, q := range []string{"kind=mcp&id=" + bobs, "kind=service_account&id=0190a0a0-0000-7000-8000-000000000001"} {
		var body map[string]any
		if code := get(t, h, "/api/v1/agents/runs?"+q, &body); code != http.StatusNotFound || body["code"] != "not_found" {
			t.Errorf("?%s = %d %v, want 404 not_found", q, code, body)
		}
	}
}

func TestRunsArePagedNewestFirstAndShowOnlyVisibleDashboards(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	admin := f.user("root", auth.RoleAdmin)
	shown := f.dashboard("Checkout", ada)
	hidden := f.dashboard("Payroll", ada)
	foldertest.Move(t, f.d, pgUUID(t, hidden), foldertest.AdminsOnly(t, f.d, "Finance"))
	long := strings.Repeat("é", 130)
	ids := []string{
		f.run(run{by: ada, state: "succeeded", dashboard: shown, title: "Titled", cost: "0.1", age: 4 * time.Hour}),
		f.run(run{by: ada, state: "failed", dashboard: hidden, prompt: "\n  first line  \nsecond", age: 3 * time.Hour}),
		f.run(run{by: ada, state: "queued", prompt: long, age: 2 * time.Hour}),
		f.run(run{by: bob, state: "queued", prompt: "  ", age: time.Hour}),
	}
	f.run(run{by: ada, state: "queued", dashboard: shown, intent: "suggest"})

	var page runPageJSON
	if code := get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/runs?kind=builtin&limit=2", &page); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if page.Scope != "you" || len(page.Items) != 2 || page.Items[0].ID != ids[2] || page.Items[1].ID != ids[1] || page.NextCursor == nil {
		t.Fatalf("first page = %s", js(page))
	}
	if got := page.Items[0].Title; got != string([]rune(long)[:120]) {
		t.Errorf("long prompt title has %d runes, want 120", len([]rune(got)))
	}
	if it := page.Items[1]; it.Title != "first line" || it.Dashboard != nil || it.FailureCode == nil || *it.FailureCode != "agent_error" || it.CostUSD != nil || !it.Openable || it.StartedAt == nil {
		t.Errorf("run on a hidden dashboard = %s", js(it))
	}
	var next runPageJSON
	get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/runs?kind=builtin&limit=2&cursor="+*page.NextCursor, &next)
	if len(next.Items) != 1 || next.NextCursor != nil {
		t.Fatalf("second page = %s", js(next))
	}
	if it := next.Items[0]; it.ID != ids[0] || it.Title != "Titled" || it.Dashboard == nil || it.Dashboard.Title != "Checkout" || *it.CostUSD != 0.1 || it.Intent != "apply" {
		t.Errorf("titled run = %s", js(it))
	}

	var own runPageJSON
	get(t, router(f.d, admin, Observebase{}), "/api/v1/agents/runs?kind=builtin", &own)
	if own.Scope != "you" || len(own.Items) != 0 {
		t.Errorf("an Admin's page = %s", js(own))
	}
	admin.Role = auth.RoleSuperuser
	var all runPageJSON
	get(t, router(f.d, admin, Observebase{}), "/api/v1/agents/runs?kind=builtin", &all)
	if all.Scope != "workspace" || len(all.Items) != 4 || all.Items[0].ID != ids[3] || all.Items[0].Title != "ask" || all.Items[0].Openable {
		t.Errorf("a Superuser's page = %s", js(all))
	}
	if all.Items[2].Dashboard == nil {
		t.Error("a Superuser does not see the dashboard in an admins-only folder")
	}
}

func pgUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRunsOfAGrantAndAServiceAccountAreScopedToTheirAgent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	grant := f.grant(ada, "cursor", true)
	ci := f.serviceAccount("ci", true)
	viaGrant := f.run(run{by: ada, state: "succeeded", assigned: "mcp", agentID: grant})
	viaCI := f.run(run{by: ada, state: "running", assigned: "service_account", agentID: ci})
	f.run(run{by: f.user("bob", auth.RoleEditor), state: "queued", assigned: "service_account", agentID: ci})
	f.run(run{by: ada, state: "queued"})

	cases := []struct{ query, want, scope string }{
		{"kind=mcp&id=" + grant, viaGrant, "you"},
		{"kind=service_account&id=" + ci, viaCI, "you"},
	}
	for _, c := range cases {
		var page runPageJSON
		get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/runs?"+c.query, &page)
		if page.Scope != c.scope || len(page.Items) != 1 || page.Items[0].ID != c.want {
			t.Errorf("?%s = %s, want only %s", c.query, js(page), c.want)
		}
	}
}

func TestListingRunsRecordsOneReadPerCallerAgentAndScope(t *testing.T) {
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	ci := f.serviceAccount("ci", true)
	rec := audit.New(audit.Config{DB: f.d.DB})
	audit.Install(rec)
	defer audit.Install(nil)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rec.Run(ctx)
	}()
	mw, err := rec.Middleware()
	if err != nil {
		t.Fatal(err)
	}
	h := router(f.d, ada, Observebase{}, mw)
	for _, q := range []string{"kind=builtin", "kind=builtin", "kind=service_account&id=" + ci} {
		if code := get(t, h, "/api/v1/agents/runs?"+q, nil); code != http.StatusOK {
			t.Fatalf("?%s = %d", q, code)
		}
	}
	stop()
	<-done
	events := f.d.AuditEvents(t, "run.list")
	if len(events) != 2 {
		t.Fatalf("recorded %d run.list events, want one per distinct read: %+v", len(events), events)
	}
	if e := events[1]; e.TargetKind != "service_account" || e.TargetID != ci || e.Data["scope"] != "you" {
		t.Errorf("service account read = %+v", e)
	}
	if e := events[0]; e.TargetKind != "" || e.Data["scope"] != "you" {
		t.Errorf("built-in read = %+v", e)
	}
}

func TestWorkingRunsAreTheCallersOwnOrOnTheirThingsAndOnlyTheirOwnShowATitle(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	admin := f.user("root", auth.RoleAdmin)
	adas := f.dashboard("Ada's", ada)
	grant := f.grant(ada, nil, true)
	ci := f.serviceAccount("ci", true)
	mine := f.run(run{by: ada, state: "running", assigned: "mcp", agentID: grant, title: "Mine", age: 3 * time.Hour})
	onMine := f.run(run{by: bob, state: "canceling", assigned: "service_account", agentID: ci, dashboard: adas, age: 2 * time.Hour})
	again := f.run(run{by: bob, state: "queued", assigned: "service_account", agentID: ci, dashboard: adas, age: time.Hour})
	f.run(run{by: bob, state: "queued"})
	f.run(run{by: ada, state: "succeeded"})
	f.run(run{by: ada, state: "queued", dashboard: adas, intent: "suggest"})

	var page workingPageJSON
	if code := get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/working", &page); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if len(page.Items) != 3 || page.Truncated {
		t.Fatalf("working = %s", js(page))
	}
	if it := page.Items[2]; it.ID != mine || !it.Mine || it.Title == nil || *it.Title != "Mine" || it.Agent != (workingAgentJSON{Kind: "mcp", Name: "MCP"}) {
		t.Errorf("own run = %s", js(it))
	}
	for _, it := range page.Items[:2] {
		if it.Mine || it.Title != nil || it.Agent != (workingAgentJSON{Kind: "service_account", Name: "ci"}) || it.Dashboard == nil || it.Dashboard.ID != adas {
			t.Errorf("run on the caller's dashboard = %s", js(it))
		}
	}
	if page.Items[0].ID != again || page.Items[1].ID != onMine {
		t.Errorf("order = %s, want newest first", js(page))
	}

	var short workingPageJSON
	get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/working?limit=1", &short)
	if len(short.Items) != 1 || !short.Truncated {
		t.Errorf("limit 1 = %s, want one truncated item", js(short))
	}
	var none workingPageJSON
	get(t, router(f.d, admin, Observebase{}), "/api/v1/agents/working", &none)
	if len(none.Items) != 0 {
		t.Errorf("an Admin gets a wider view: %s", js(none))
	}
	if code := get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/working?limit=x", nil); code != http.StatusBadRequest {
		t.Errorf("limit=x = %d, want 400", code)
	}
	var builtin workingPageJSON
	f.run(run{by: ada, state: "queued", prompt: "the built-in"})
	get(t, router(f.d, ada, Observebase{}), "/api/v1/agents/working?limit=1", &builtin)
	if a := builtin.Items[0].Agent; a != (workingAgentJSON{Kind: "builtin", Name: "Observer"}) {
		t.Errorf("built-in agent = %+v", a)
	}
}

func TestAMalformedCallerIDIsAnInternalError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	bad := auth.Principal{Kind: auth.KindUser, ID: "not-a-uuid", Role: auth.RoleAdmin}
	for _, path := range []string{"/api/v1/agents", "/api/v1/agents/connected", "/api/v1/agents/runs?kind=builtin", "/api/v1/agents/working"} {
		var body map[string]any
		if code := get(t, router(f.d, bad, Observebase{}), path, &body); code != http.StatusInternalServerError || body["code"] != "internal" {
			t.Errorf("GET %s = %d %v, want 500 internal", path, code, body)
		}
	}
}

func TestACursorPastTheLastRunEndsThePage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	f.run(run{by: ada, state: "queued"})
	cursor := httpapi.EncodeTimeCursor(time.Now().Add(-24*time.Hour), "0190a0a0-0000-7000-8000-000000000001")
	var page runPageJSON
	get(t, router(f.d, ada, Observebase{}), fmt.Sprintf("/api/v1/agents/runs?kind=builtin&cursor=%s", cursor), &page)
	if len(page.Items) != 0 || page.NextCursor != nil {
		t.Errorf("page = %s, want empty", js(page))
	}
}

func TestAListThatCannotBeReadIsAnInternalError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleAdmin)
	for _, table := range []string{"service_accounts", "oauth_grants"} {
		if _, err := f.d.SQLDB(t).ExecContext(t.Context(), "REVOKE SELECT ON "+table+" FROM "+pgx.Identifier{f.d.AppRole()}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/api/v1/agents/service-accounts", "/api/v1/agents/connected"} {
		var body map[string]any
		if code := get(t, router(f.d, ada, Observebase{}), path, &body); code != http.StatusInternalServerError || body["code"] != "internal" {
			t.Errorf("GET %s = %d %v, want 500 internal", path, code, body)
		}
	}
}

func TestTheObserversStatsCountOnlyUserAndMentionRunsAndItsListsLeaveOutOnlyAgentAndSystemRuns(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleAdmin)
	saved := f.customAgent(ada, "Nightly")
	ci := f.serviceAccount("ci", true)
	user := f.run(run{by: ada, state: "queued", cost: "0.5", prompt: "typed"})
	mention := f.run(run{by: ada, state: "queued", origin: "mention", prompt: "mentioned"})
	scheduled := f.run(run{by: ada, state: "queued", origin: "agent", saved: saved, prompt: "scheduled"})
	f.run(run{by: ada, state: "queued", origin: "system", prompt: "repair"})
	remote := f.run(run{by: ada, state: "queued", origin: "a2a", prompt: "remote"})
	onAccount := f.run(run{by: ada, state: "queued", origin: "user", assigned: "service_account", agentID: ci})
	f.run(run{by: ada, state: "queued", origin: "system", assigned: "service_account", agentID: ci})
	h := router(f.d, ada, Observebase{})

	var overview overviewJSON
	get(t, h, "/api/v1/agents", &overview)
	if got := overview.ObservebaseAgent.Last7Days.Runs; got != 2 {
		t.Errorf("the Observer's 7 day stats count %d runs, want the user and the mention run", got)
	}

	var list runPageJSON
	get(t, h, "/api/v1/agents/runs?kind=builtin", &list)
	ids := map[string]bool{}
	for _, it := range list.Items {
		ids[it.ID] = true
	}
	if len(list.Items) != 3 || !ids[user] || !ids[mention] || !ids[remote] {
		t.Errorf("the Observer's runs = %s, want the user, mention and a2a runs and not the custom agent's or the system's", js(list))
	}

	var onCI runPageJSON
	get(t, h, "/api/v1/agents/runs?kind=service_account&id="+ci, &onCI)
	if len(onCI.Items) != 1 || onCI.Items[0].ID != onAccount {
		t.Errorf("the service account's runs = %s, want its user run and not its system run", js(onCI))
	}

	var working workingPageJSON
	get(t, h, "/api/v1/agents/working", &working)
	seen := map[string]workingRunJSON{}
	for _, it := range working.Items {
		seen[it.ID] = it
	}
	if len(working.Items) != 5 || seen[user].Origin != "user" || seen[mention].Origin != "mention" || seen[remote].Origin != "a2a" || seen[onAccount].ID == "" || seen[scheduled].Origin != "agent" {
		t.Errorf("working = %s, want every run but the system ones, each with its origin", js(working))
	}
}

func TestCustomAgentsReadAsAdminPausedInTheListAndItsStateFilterWhileTheModuleIsOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	admin := f.user("root", auth.RoleAdmin)
	active := f.customAgent(admin, "Active one")
	paused := f.customAgent(admin, "Paused one")
	f.d.Exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1::uuid`, paused)
	moduleOn := true
	handler := router(f.d, admin, Observebase{ModuleOn: func(context.Context) bool { return moduleOn }})
	listed := func(state string) map[string]string {
		t.Helper()
		var out struct {
			Agents []struct{ ID, State string } `json:"agents"`
			Total  int                          `json:"total_count"`
		}
		if code := get(t, handler, "/api/v1/agents?kind=custom&state="+state, &out); code != http.StatusOK {
			t.Fatalf("state=%q = %d", state, code)
		}
		got := map[string]string{}
		for _, a := range out.Agents {
			got[a.ID] = a.State
		}
		if out.Total != len(got) {
			t.Errorf("state=%q: total_count %d for %d agents", state, out.Total, len(got))
		}
		return got
	}

	if got := listed("active"); got[active] != "active" || len(got) != 1 {
		t.Errorf("on: state=active lists %v", got)
	}
	moduleOn = false
	if got := listed("active"); len(got) != 0 {
		t.Errorf("off: state=active lists %v, want none", got)
	}
	if got := listed("paused_admin"); got[active] != "paused_admin" || len(got) != 1 {
		t.Errorf("off: state=paused_admin lists %v, want the active agent as paused_admin", got)
	}
	if got := listed("paused"); got[paused] != "paused" || len(got) != 1 {
		t.Errorf("off: state=paused lists %v, want the owner-paused agent unchanged", got)
	}
	moduleOn = true
	if got := listed("paused_admin"); len(got) != 0 {
		t.Errorf("on again: state=paused_admin lists %v", got)
	}
}
