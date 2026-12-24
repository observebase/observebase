package grafanaconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/api"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/imports"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/grafana"
	"github.com/observebase/observebase/pkg/spec"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

const (
	glsa = "glsa_secret-token-value"
	base = "http://grafana.example.com/grafana"
)

var (
	testKey  = sealed.Key("0123456789abcdef0123456789abcdef")
	otherKey = sealed.Key("fedcba9876543210fedcba9876543210")
)

type fakeGrafana struct {
	mu       sync.Mutex
	token    string
	folders  []apiHit
	hits     []apiHit
	versions map[string]int
	sources  map[string]string
	fail     map[string]int
	raw      map[string]string
	gate     chan struct{}
	fetching chan string
	seen     []string
}

func (g *fakeGrafana) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.seen = append(g.seen, r.Header.Get("Authorization"))
	wantToken, status, raw, gate := g.token, g.fail[r.URL.Path], g.raw[r.URL.Path], g.gate
	folderHits, hits := slices.Clone(g.folders), slices.Clone(g.hits)
	version, known := g.versions[strings.TrimPrefix(r.URL.Path, "/grafana/api/dashboards/uid/")]
	source := g.sources[strings.TrimPrefix(r.URL.Path, "/grafana/api/dashboards/uid/")]
	g.mu.Unlock()
	switch {
	case r.Header.Get("Authorization") != "Bearer "+wantToken:
		w.WriteHeader(http.StatusUnauthorized)
		return
	case status != 0:
		w.Header().Set("Location", "/login")
		w.WriteHeader(status)
		return
	case raw != "":
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(raw, "<") {
			w.Header().Set("Content-Type", "text/html")
		}
		_, _ = w.Write([]byte(raw))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	path := strings.TrimPrefix(r.URL.Path, "/grafana/api/")
	switch {
	case path == "health":
		reply(map[string]string{"database": "ok"})
	case path == "folders":
		roots := []apiFolder{}
		for _, f := range folderHits {
			if f.FolderUID == "" {
				roots = append(roots, apiFolder{UID: f.UID, Title: f.Title})
			}
		}
		reply(roots)
	case path == "search" && r.URL.Query().Get("page") != "1":
		reply([]apiHit{})
	case path == "search" && r.URL.Query().Get("type") == "dash-folder":
		reply(folderHits)
	case path == "search":
		reply(hits)
	case path == "datasources":
		reply([]apiDatasource{{UID: "prom", Name: "Prometheus", Type: "prometheus"}, {UID: "mystery", Name: "Mystery", Type: "prometheus"}})
	case strings.HasPrefix(path, "dashboards/uid/") && known:
		select {
		case g.fetching <- path:
		default:
		}
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		reply(map[string]any{"dashboard": dashboardJSON(strings.TrimPrefix(path, "dashboards/uid/"), version, source), "meta": map[string]any{}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (g *fakeGrafana) set(fn func(*fakeGrafana)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fn(g)
}

func dashboardJSON(uid string, version int, source string) map[string]any {
	ds := map[string]string{"type": "prometheus", "uid": source}
	return map[string]any{
		"uid": uid, "title": "Dash " + uid, "version": version, "schemaVersion": 41, "time": map[string]string{"from": "now-6h", "to": "now"},
		"panels": []any{map[string]any{
			"id": 1, "type": "timeseries", "title": "Requests", "gridPos": map[string]int{"x": 0, "y": 0, "w": 12, "h": 8}, "datasource": ds,
			"targets": []any{map[string]any{"refId": "A", "expr": "rate(up[5m])", "datasource": ds}},
		}},
	}
}

type users struct {
	mu  sync.Mutex
	by  map[string]auth.Principal
	err error
}

func (p *users) Principal(_ context.Context, _ auth.PrincipalKind, id string) (auth.Principal, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return auth.Principal{}, p.err
	}
	found, ok := p.by[id]
	if !ok {
		return auth.Principal{}, auth.ErrPrincipalGone
	}
	return found, nil
}

func (p *users) set(fn func(*users)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn(p)
}

type env struct {
	t       *testing.T
	ws      workspace.Workspace
	d       *dbtest.Database
	fake    *fakeGrafana
	addr    string
	logger  *slog.Logger
	logs    *logtest.Capture
	domains *allowlist.Store
	imports *imports.Service
	access  *folders.Access
	users   *users
	svc     *Service
	stop    context.CancelFunc
	admin   auth.Principal
	editor  auth.Principal
	viewer  auth.Principal
	caller  auth.Principal
	seen    []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	captured, logs := logtest.New()
	logger := slog.New(workspace.LogHandler(captured.Handler()))
	fake := &fakeGrafana{
		token:    glsa,
		folders:  []apiHit{{UID: "ops", Title: "Ops"}, {UID: "pay", Title: " Payments ", FolderUID: "ops"}, {UID: "misc", Title: "misc"}},
		versions: map[string]int{"d1": 1, "d2": 1, "d3": 1, "d4": 1},
		sources:  map[string]string{"d1": "prom", "d2": "mystery", "d3": "prom", "d4": "prom"},
		hits: []apiHit{
			{UID: "d1", Title: "Dash d1", FolderUID: "ops"}, {UID: "d2", Title: "Dash d2", FolderUID: "pay"}, {UID: "d3", Title: "Dash d3"},
			{UID: "d4", Title: "Dash d4", FolderUID: "misc"}, {UID: "d1", Title: "Dash d1", FolderUID: "ops"},
		},
		fetching: make(chan string, 16),
	}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	var instances []datasource.Instance
	for _, uid := range []string{"prom", "prom-b"} {
		instances = append(instances, datasource.Instance{
			UID: uid, Name: uid, Source: "file", Audience: datasource.AudienceEveryone,
			Datasource: datasource.NewUnavailable("prometheus", errors.New("upstream down")),
		})
	}
	reg, err := datasource.NewRegistry(logger, instances...)
	if err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(d.DB)
	dash := dashboards.New(d.DB, queryproxy.NewRunner(reg, logger), access, logger)
	e := &env{
		t: t, d: d, fake: fake, addr: srv.Listener.Addr().String(), logger: logger, logs: logs, access: access,
		domains: allowlist.New(d.DB, allowlist.Lock{}, logger), imports: imports.New(d.DB, dash, access, reg, logger),
		users: &users{by: map[string]auth.Principal{}},
	}
	e.svc, e.stop = e.service(func(*Deps) {})
	e.admin = e.user("Ada", auth.RoleAdmin)
	e.editor = e.user("Eve", auth.RoleEditor)
	e.viewer = e.user("Vic", auth.RoleViewer)
	e.caller = e.admin
	return e
}

func (e *env) service(edit func(*Deps)) (*Service, context.CancelFunc) {
	life, stop := context.WithCancel(workspace.With(context.Background(), serverWorkspace))
	deps := Deps{
		DB: e.d.DB, Egress: egress.NewDialingTo(e.domains, egress.Options{}, e.addr, nil), Domains: e.domains, Imports: e.imports,
		Access: e.access, Principals: e.users, Served: workspace.NewServed(serverWorkspace), InstanceID: "test", SecretKey: testKey, Logger: e.logger,
	}
	edit(&deps)
	svc := New(life, deps)
	e.t.Cleanup(func() {
		stop()
		svc.Wait()
	})
	return svc, stop
}

func (e *env) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	id := e.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
	e.users.set(func(pp *users) { pp.by[id] = p })
	return p
}

func (e *env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (e *env) connect(svc *Service, name string) string {
	e.t.Helper()
	created, err := svc.Create(e.t.Context(), e.admin, Input{Name: name, URL: base, Token: glsa})
	if err != nil {
		e.t.Fatal(err)
	}
	return created.ID
}

type reply struct {
	status int
	raw    string
	header http.Header
	body   map[string]any
	list   []any
}

func (e *env) do(svc *Service, method, path, body string) reply {
	e.t.Helper()
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		ctx := auth.WithPrincipal(c.Request.Context(), e.caller)
		c.Request = c.Request.WithContext(datasource.WithAccess(ctx, datasource.Access{By: e.caller}))
	})
	NewHandler(svc, links.Base{}).Register(auth.NewRoutes(g))
	w := httptest.NewRecorder()
	ws := e.ws
	if ws.ID == uuid.Nil {
		ws = serverWorkspace
	}
	r.ServeHTTP(w, httptest.NewRequestWithContext(workspace.With(e.t.Context(), ws), method, "/api/v1/grafana"+path, strings.NewReader(body)))
	out := reply{status: w.Code, raw: w.Body.String(), header: w.Header()}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	_ = json.Unmarshal(w.Body.Bytes(), &out.list)
	e.seen = append(e.seen, out.raw)
	return out
}

func (e *env) problem(r reply, status int, code, message string) {
	e.t.Helper()
	if r.status != status || r.body["code"] != code || (message != "" && r.body["error"] != message) {
		e.t.Errorf("got %d %s, want %d %s %q", r.status, r.raw, status, code, message)
	}
}

func uuidOf(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	u, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func at(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func outcomes(r reply) []string {
	var out []string
	results, _ := r.body["results"].([]any)
	for _, res := range results {
		line := fmt.Sprint(at(res, "uid"), " ", at(res, "outcome"))
		if msg, ok := at(res, "error").(string); ok {
			line += ": " + msg
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return out
}

func counts(r reply) string {
	return fmt.Sprint(r.body["state"], " total=", r.body["total"], " done=", r.body["done"], " failed=", r.body["failed"], " skipped=", r.body["skipped"])
}

func TestAnAdminConnectsGrafanaAndTheTokenNeverLeaves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	created := e.do(e.svc, http.MethodPost, "", `{"name":"  Prod ","url":" HTTP://Grafana.Example.com/grafana/ ","token":" `+glsa+` "}`)
	id, _ := created.body["id"].(string)
	if created.status != http.StatusCreated || created.header.Get("Location") != "/api/v1/grafana/"+id || created.body["name"] != "Prod" ||
		created.body["url"] != base || created.body["created_by"] != e.admin.ID || created.body["last_test"] != nil || created.body["last_sync"] != nil ||
		fmt.Sprint(created.body["test"]) != "map[failure_kind:<nil> state:untested]" {
		t.Fatalf("create = %d %s", created.status, created.raw)
	}
	if allowed := e.logs.Find(t, "allowed an outbound domain"); allowed["domain"] != "grafana.example.com" {
		t.Errorf("allowed = %v", allowed)
	}
	if got := e.one(`SELECT string_agg(domain || ' ' || for_connection, ',') FROM outbound_domains`); got != "grafana.example.com true" {
		t.Errorf("outbound domains = %q", got)
	}
	if list := e.do(e.svc, http.MethodGet, "", ""); list.status != http.StatusOK || len(at(list.body, "connections").([]any)) != 1 {
		t.Errorf("list = %d %s", list.status, list.raw)
	}
	if got := e.do(e.svc, http.MethodGet, "/"+id, ""); got.status != http.StatusOK || got.body["id"] != id {
		t.Errorf("get = %d %s", got.status, got.raw)
	}

	tested := e.do(e.svc, http.MethodPost, "/"+id+"/test", "")
	if tested.status != http.StatusOK || at(tested.body, "last_test", "ok") != true ||
		at(tested.body, "last_test", "message") != "Connected: 2 top-level folders, 5 dashboards." || at(tested.body, "test", "state") != TestOK {
		t.Errorf("test = %d %s", tested.status, tested.raw)
	}
	renamed := e.do(e.svc, http.MethodPatch, "/"+id, `{"name":"Renamed"}`)
	if renamed.body["name"] != "Renamed" || at(renamed.body, "test", "state") != TestOK {
		t.Errorf("a rename keeps the last test: %s", renamed.raw)
	}
	if same := e.do(e.svc, http.MethodPatch, "/"+id, `{"url":"`+base+`/"}`); same.status != http.StatusOK || at(same.body, "test", "state") != TestOK {
		t.Errorf("the same url needs no token: %d %s", same.status, same.raw)
	}
	rotated := e.do(e.svc, http.MethodPatch, "/"+id, `{"token":"glsa_rotated"}`)
	if rotated.body["last_test"] != nil || at(rotated.body, "test", "state") != TestUntested {
		t.Errorf("a new token resets the test: %s", rotated.raw)
	}
	refused := e.do(e.svc, http.MethodPost, "/"+id+"/test", "")
	if at(refused.body, "last_test", "ok") != false || at(refused.body, "last_test", "message") != "Grafana refused the token (status 401)." ||
		fmt.Sprint(refused.body["test"]) != "map[failure_kind:credentials state:failing]" {
		t.Errorf("refused token = %s", refused.raw)
	}
	moved := e.do(e.svc, http.MethodPatch, "/"+id, `{"url":"https://grafana2.example.com:8443","token":"`+glsa+`"}`)
	if moved.status != http.StatusOK || moved.body["url"] != "https://grafana2.example.com:8443" {
		t.Errorf("move = %d %s", moved.status, moved.raw)
	}
	if got := e.one(`SELECT string_agg(domain, ',') FROM outbound_domains`); got != "grafana2.example.com" {
		t.Errorf("after a move the outbound domains are %q", got)
	}
	var stored []byte
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT secrets FROM datasources WHERE id = $1 AND kind = 'import'`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), glsa) {
		t.Error("the token is stored in the clear")
	}
	if r := e.do(e.svc, http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
		t.Errorf("delete = %d %s", r.status, r.raw)
	}
	e.problem(e.do(e.svc, http.MethodGet, "/"+id, ""), http.StatusNotFound, "not_found", "grafana connection not found")
	if got := e.one(`SELECT count(*) FROM outbound_domains`); got != "0" {
		t.Errorf("a deleted connection keeps %s outbound domains", got)
	}

	rows, err := e.d.SQLDB(t).QueryContext(t.Context(), `SELECT type || ' ' || data::text FROM activity WHERE target_id = $1 ORDER BY seq`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var events []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		events = append(events, line)
	}
	want := []string{
		`grafana_connection.created {"host": "grafana.example.com", "name": "Prod"}`,
		`grafana_connection.updated {"host": "grafana.example.com", "name": "Renamed", "changes": {"name": {"to": "Renamed", "from": "Prod"}}}`,
		`grafana_connection.updated {"host": "grafana.example.com", "name": "Renamed", "changes": {}, "token_changed": true}`,
		`grafana_connection.updated {"host": "grafana2.example.com:8443", "name": "Renamed", "changes": {"host": {"to": "grafana2.example.com:8443", "from": "grafana.example.com"}}, "token_changed": true}`,
		`grafana_connection.deleted {"host": "grafana2.example.com:8443", "name": "Renamed"}`,
	}
	if !slices.Equal(events, want) {
		t.Errorf("activity =\n%s", strings.Join(events, "\n"))
	}
	for _, raw := range e.seen {
		if strings.Contains(raw, glsa) || strings.Contains(raw, "glsa_rotated") || strings.Contains(raw, "token_ciphertext") {
			t.Errorf("a response holds the token: %s", raw)
		}
	}
	e.logs.AssertAbsent(t, glsa, "glsa_rotated", "/grafana/api")
	for _, sent := range e.fake.seen {
		if sent != "Bearer "+glsa && sent != "Bearer glsa_rotated" {
			t.Errorf("grafana got Authorization %q", sent)
		}
	}
}

func TestEveryConnectionRouteRefusesABadRequestWithItsProblem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	unknown := "00000000-0000-4000-8000-000000000000"
	keyless, _ := e.service(func(d *Deps) { d.SecretKey = nil })
	rekeyed, _ := e.service(func(d *Deps) { d.SecretKey = otherKey })
	locked, _ := e.service(func(d *Deps) {
		d.Domains = allowlist.New(e.d.DB, allowlist.Lock{Locked: true}, e.logger)
	})
	closedDB, err := db.Open(t.Context(), db.Config{URL: e.d.URL(), TestWorkspace: workspace.Default()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closedDB.Close()
	broken, _ := e.service(func(d *Deps) { d.DB = closedDB })
	sa := auth.Principal{Kind: auth.KindServiceAccount, ID: unknown, Name: "robot", Role: auth.RoleAdmin}
	create := func(name, url, tok string) string {
		b, _ := json.Marshal(map[string]string{"name": name, "url": url, "token": tok})
		return string(b)
	}
	badURL := "url must be an http or https address with a domain name and no user info, query or fragment"
	badName := "name must be 1 to 100 characters without control characters"
	badGlsa := "token must be 1 to 4096 visible ASCII characters"
	badFolders := `folders must be "all" or a list of 1 to 1000 folder uids`
	badMapping := "mapping keys and values must be 1 to 200 bytes"
	manyFolders, _ := json.Marshal(map[string]any{"folders": slices.Repeat([]string{"f"}, 1001)})
	manyMappings := map[string]string{}
	for i := range 201 {
		manyMappings[fmt.Sprint("k", i)] = "prom"
	}
	tooManyMappings, _ := json.Marshal(map[string]any{"folders": "all", "mapping": manyMappings})
	cases := []struct {
		svc                *Service
		caller             auth.Principal
		method, path, body string
		status             int
		code, message      string
	}{
		{e.svc, e.admin, http.MethodPost, "", `{`, http.StatusBadRequest, "invalid_request", ""},
		{e.svc, e.admin, http.MethodPost, "", `{"name":"x","url":"http://grafana.example.com"}`, http.StatusBadRequest, "invalid_request", "name, url and token are required"},
		{e.svc, e.admin, http.MethodPost, "", create(" ", base, glsa), http.StatusBadRequest, "invalid_request", badName},
		{e.svc, e.admin, http.MethodPost, "", create("a\u0007b", base, glsa), http.StatusBadRequest, "invalid_request", badName},
		{e.svc, e.admin, http.MethodPost, "", create(strings.Repeat("n", 101), base, glsa), http.StatusBadRequest, "invalid_request", badName},
		{e.svc, e.admin, http.MethodPost, "", create("x", "", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "ftp://grafana.example.com", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://u:p@grafana.example.com", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://grafana.example.com/?org=1", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://grafana.example.com/?", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://grafana.example.com/#top", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http:grafana.example.com", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://grafana.example.com:0", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://grafana.example.com:70000", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://grafana.example.com:http", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://bad_host!/", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://10.0.0.1:3000", glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", "http://"+strings.Repeat("a", 2049), glsa), http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPost, "", create("x", base, "two words"), http.StatusBadRequest, "invalid_request", badGlsa},
		{e.svc, e.admin, http.MethodPost, "", create("x", base, strings.Repeat("t", 4097)), http.StatusBadRequest, "invalid_request", badGlsa},
		{keyless, e.admin, http.MethodPost, "", create("x", base, glsa), http.StatusConflict, "secret_key_missing", ErrNoSecretKey.Error()},
		{locked, e.admin, http.MethodPost, "", create("x", "http://elsewhere.example.com", glsa), http.StatusForbidden, "outbound_domain_not_allowed", "elsewhere.example.com is not on the outbound allowlist."},
		{e.svc, sa, http.MethodPost, "", create("x", base, glsa), http.StatusForbidden, "forbidden", "service accounts cannot use this endpoint"},
		{e.svc, sa, http.MethodPatch, "/" + id, `{}`, http.StatusForbidden, "forbidden", ""},
		{e.svc, sa, http.MethodDelete, "/" + id, ``, http.StatusForbidden, "forbidden", ""},
		{e.svc, sa, http.MethodPost, "/" + id + "/test", ``, http.StatusForbidden, "forbidden", ""},
		{e.svc, sa, http.MethodPost, "/link", `{"url":"` + base + `/d/d1"}`, http.StatusForbidden, "forbidden", "service accounts cannot use this endpoint"},
		{e.svc, e.admin, http.MethodGet, "/nope", ``, http.StatusBadRequest, "invalid_request", "id must be a UUID"},
		{e.svc, e.admin, http.MethodGet, "/" + unknown, ``, http.StatusNotFound, "not_found", "grafana connection not found"},
		{e.svc, e.admin, http.MethodPatch, "/" + unknown, `{}`, http.StatusNotFound, "not_found", ""},
		{e.svc, e.admin, http.MethodPatch, "/" + id, `[`, http.StatusBadRequest, "invalid_request", ""},
		{e.svc, e.admin, http.MethodPatch, "/" + id, `{"name":""}`, http.StatusBadRequest, "invalid_request", badName},
		{e.svc, e.admin, http.MethodPatch, "/" + id, `{"url":"ftp://x"}`, http.StatusBadRequest, "invalid_request", badURL},
		{e.svc, e.admin, http.MethodPatch, "/" + id, `{"token":" "}`, http.StatusBadRequest, "invalid_request", badGlsa},
		{e.svc, e.admin, http.MethodPatch, "/" + id, `{"url":"http://grafana3.example.com"}`, http.StatusBadRequest, "invalid_request", "token is required when the url changes"},
		{keyless, e.admin, http.MethodPatch, "/" + id, `{"token":"t"}`, http.StatusConflict, "secret_key_missing", ""},
		{locked, e.admin, http.MethodPatch, "/" + id, `{"url":"http://grafana3.example.com","token":"t"}`, http.StatusForbidden, "outbound_domain_not_allowed", ""},
		{e.svc, e.admin, http.MethodDelete, "/" + unknown, ``, http.StatusNotFound, "not_found", ""},
		{e.svc, e.admin, http.MethodPost, "/" + unknown + "/test", ``, http.StatusNotFound, "not_found", ""},
		{keyless, e.admin, http.MethodPost, "/" + id + "/test", ``, http.StatusConflict, "secret_key_missing", ""},
		{rekeyed, e.admin, http.MethodPost, "/" + id + "/test", ``, http.StatusConflict, "token_unreadable", ErrUnreadableToken.Error()},
		{rekeyed, e.admin, http.MethodGet, "/" + id + "/folders", ``, http.StatusConflict, "token_unreadable", ""},
		{rekeyed, e.admin, http.MethodGet, "/" + id + "/datasources", ``, http.StatusConflict, "token_unreadable", ""},
		{rekeyed, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":"all"}`, http.StatusConflict, "token_unreadable", ""},
		{e.svc, e.admin, http.MethodGet, "/" + unknown + "/folders", ``, http.StatusNotFound, "not_found", ""},
		{e.svc, e.admin, http.MethodGet, "/" + unknown + "/datasources", ``, http.StatusNotFound, "not_found", ""},
		{e.svc, e.admin, http.MethodPost, "/" + unknown + "/imports", `{"folders":"all"}`, http.StatusNotFound, "not_found", ""},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{`, http.StatusBadRequest, "invalid_request", ""},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{}`, http.StatusBadRequest, "invalid_request", badFolders},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":"some"}`, http.StatusBadRequest, "invalid_request", badFolders},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":[]}`, http.StatusBadRequest, "invalid_request", badFolders},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", string(manyFolders), http.StatusBadRequest, "invalid_request", badFolders},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":[""]}`, http.StatusBadRequest, "invalid_request", "folder uids must be 1 to 64 bytes"},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":["` + strings.Repeat("f", 65) + `"]}`, http.StatusBadRequest, "invalid_request", "folder uids must be 1 to 64 bytes"},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":"all","mapping":{"mystery":""}}`, http.StatusBadRequest, "invalid_request", badMapping},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":"all","mapping":{"":"prom"}}`, http.StatusBadRequest, "invalid_request", badMapping},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", string(tooManyMappings), http.StatusBadRequest, "invalid_request", "mapping can have at most 200 entries"},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports", `{"folders":"all","mapping":{"mystery":"nope"}}`, http.StatusBadRequest, "invalid_request", "mapping for mystery names nope, which is not a configured datasource"},
		{e.svc, e.admin, http.MethodGet, "/" + id + "/imports/nope", ``, http.StatusNotFound, "not_found", "import run not found"},
		{e.svc, e.admin, http.MethodGet, "/" + id + "/imports/" + unknown, ``, http.StatusNotFound, "not_found", "import run not found"},
		{e.svc, e.admin, http.MethodGet, "/nope/imports/" + unknown, ``, http.StatusBadRequest, "invalid_request", ""},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports/nope/cancel", ``, http.StatusNotFound, "not_found", "import run not found"},
		{e.svc, e.admin, http.MethodPost, "/" + id + "/imports/" + unknown + "/cancel", ``, http.StatusNotFound, "not_found", "import run not found"},
		{e.svc, e.viewer, http.MethodGet, "/resolve/d1", ``, http.StatusNotFound, "not_found", "no imported dashboard has this grafana uid"},
		{e.svc, e.admin, http.MethodPost, "/link", `{`, http.StatusBadRequest, "invalid_request", ""},
		{e.svc, e.admin, http.MethodPost, "/link", `{}`, http.StatusBadRequest, "invalid_request", "url is required and at most 2048 characters"},
		{e.svc, e.admin, http.MethodPost, "/link", `{"url":"  "}`, http.StatusBadRequest, "invalid_request", "url is required and at most 2048 characters"},
		{e.svc, e.admin, http.MethodPost, "/link", `{"url":"` + base + `/d/` + strings.Repeat("u", 2048) + `"}`, http.StatusBadRequest, "invalid_request", ""},
		{broken, e.admin, http.MethodGet, "", ``, http.StatusInternalServerError, "internal", "internal error"},
		{broken, e.admin, http.MethodGet, "/syncs", ``, http.StatusInternalServerError, "internal", "internal error"},
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, ""}, {http.MethodGet, "/syncs"}, {http.MethodPost, ""}, {http.MethodPost, "/link"}, {http.MethodGet, "/" + id}, {http.MethodPatch, "/" + id},
		{http.MethodDelete, "/" + id}, {http.MethodPost, "/" + id + "/test"}, {http.MethodGet, "/" + id + "/folders"},
		{http.MethodGet, "/" + id + "/datasources"}, {http.MethodPost, "/" + id + "/imports"}, {http.MethodGet, "/" + id + "/imports/" + unknown},
		{http.MethodPost, "/" + id + "/imports/" + unknown + "/cancel"},
	} {
		cases = append(cases, struct {
			svc                *Service
			caller             auth.Principal
			method, path, body string
			status             int
			code, message      string
		}{e.svc, e.editor, route.method, route.path, `{}`, http.StatusForbidden, "forbidden_role", ""})
	}
	for _, tc := range cases {
		e.caller = tc.caller
		r := e.do(tc.svc, tc.method, tc.path, tc.body)
		if r.status != tc.status || r.body["code"] != tc.code || (tc.message != "" && r.body["error"] != tc.message) {
			t.Errorf("%s %s %.80s as %s = %d %s, want %d %s %q", tc.method, tc.path, tc.body, tc.caller.Name, r.status, r.raw, tc.status, tc.code, tc.message)
		}
	}
	if got := e.one(`SELECT count(*) FROM datasources WHERE kind = 'import'`); got != "1" {
		t.Errorf("refused requests left %s connections", got)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "list grafana connections"), "internal", glsa)
	e.caller = e.admin
	e.d.Exec(t, `INSERT INTO outbound_domains (domain, created_by_name, workspace_id) SELECT 'd' || n || '.example.com', 'x', '00000000-0000-0000-0000-000000000001' FROM generate_series(1, 100) n`)
	e.problem(e.do(e.svc, http.MethodPost, "", create("x", "http://full.example.com", glsa)), http.StatusUnprocessableEntity, "too_many_domains", "at most 100 outbound domains can be allowed")
}

func TestATestSaysWhoCanFixAFailure(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := uuidOf(t, e.connect(e.svc, "Prod"))
	cases := []struct {
		name          string
		fail          map[string]int
		raw           map[string]string
		message, kind string
	}{
		{"health refused", map[string]int{"/grafana/api/health": 401}, nil, "Grafana refused the token (status 401).", "credentials"},
		{"folders forbidden", map[string]int{"/grafana/api/folders": 403}, nil, "Grafana refused the token (status 403).", "credentials"},
		{"search missing", map[string]int{"/grafana/api/search": 404}, nil, "Grafana answered 404; check the URL and that the dashboard still exists.", "configuration"},
		{"health down", map[string]int{"/grafana/api/health": 503}, nil, "Grafana answered with status 503.", "transient"},
		{"rate limited", map[string]int{"/grafana/api/health": 429}, nil, "Grafana answered with status 429.", "transient"},
		{"teapot", map[string]int{"/grafana/api/health": 418}, nil, "Grafana answered with status 418.", "unknown"},
		{"redirect", map[string]int{"/grafana/api/health": 302}, nil, "Grafana answered with a redirect, which is not followed; check the URL.", "configuration"},
		{"not a list", nil, map[string]string{"/grafana/api/folders": `{"uid":"x"}`}, "Grafana did not answer with the JSON its HTTP API returns; check the URL.", "configuration"},
		{"html", nil, map[string]string{"/grafana/api/health": "<html>login</html>"}, "Grafana did not answer with the JSON its HTTP API returns; check the URL.", "configuration"},
		{"too large", nil, map[string]string{"/grafana/api/health": `"` + strings.Repeat("a", 9<<20) + `"`}, "Grafana's answer is larger than 8 MiB.", "unsupported"},
	}
	for _, tc := range cases {
		e.fake.set(func(g *fakeGrafana) { g.fail, g.raw = tc.fail, tc.raw })
		tested, err := e.svc.Test(t.Context(), id)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		state, kind := testStateOf(tested.LastTest)
		if tested.LastTest.OK || tested.LastTest.Message != tc.message || state != TestFailing || string(kind) != tc.kind {
			t.Errorf("%s: %+v %s %s", tc.name, tested.LastTest, state, kind)
		}
	}
	e.fake.set(func(g *fakeGrafana) { g.fail, g.raw = nil, nil })
	unreachable, _ := e.service(func(d *Deps) { d.Egress = egress.NewDialingTo(e.domains, egress.Options{}, "127.0.0.1:1", nil) })
	if tested, err := unreachable.Test(t.Context(), id); err != nil || tested.LastTest.Message != "grafana.example.com could not be reached." || tested.LastTest.FailureKind != FailureTransient {
		t.Errorf("unreachable = %+v, %v", tested.LastTest, err)
	}
	e.d.Exec(t, `DELETE FROM outbound_domains`)
	if tested, err := e.svc.Test(t.Context(), id); err != nil || tested.LastTest.Message != "grafana.example.com is not on the outbound allowlist." || tested.LastTest.FailureKind != FailureConfiguration {
		t.Errorf("not allowed = %+v, %v", tested.LastTest, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.svc.Test(canceled, id); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled test = %v", err)
	}
}

func TestFoldersAndDatasourcesShowWhatAnImportCanChoose(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	want := `{"folders":[{"uid":"general","title":"General","dashboards":1},{"uid":"misc","title":"misc","dashboards":1},` +
		`{"uid":"ops","title":"Ops","dashboards":1},{"uid":"pay","title":"Ops / Payments","dashboards":1}],"next_cursor":null,"total_count":4}`
	for _, query := range []string{"", "?limit=3", "?limit=3&offset=3"} {
		if got := e.do(e.svc, http.MethodGet, "/"+id+"/folders"+query, ""); got.status != http.StatusOK || got.raw != want {
			t.Errorf("folders%s = %d %s, want every folder in one response", query, got.status, got.raw)
		}
	}
	e.problem(e.do(e.svc, http.MethodGet, "/"+id+"/folders?offset=1&cursor=x", ""), http.StatusBadRequest, "invalid_request", "use cursor or offset, not both")
	sources := e.do(e.svc, http.MethodGet, "/"+id+"/datasources", "")
	want = `[{"uid":"mystery","name":"Mystery","type":"prometheus","kind":"prometheus","candidates":["prom","prom-b"],"matched_uid":null},` +
		`{"uid":"prom","name":"Prometheus","type":"prometheus","kind":"prometheus","candidates":["prom","prom-b"],"matched_uid":"prom"}]`
	if sources.status != http.StatusOK || sources.raw != want {
		t.Errorf("datasources = %d %s", sources.status, sources.raw)
	}
	e.fake.set(func(g *fakeGrafana) {
		g.fail = map[string]int{"/grafana/api/search": 500, "/grafana/api/datasources": 401}
	})
	e.problem(e.do(e.svc, http.MethodGet, "/"+id+"/folders", ""), http.StatusBadGateway, "grafana_unavailable", "Grafana answered with status 500.")
	e.problem(e.do(e.svc, http.MethodGet, "/"+id+"/datasources", ""), http.StatusBadGateway, "grafana_unavailable", "Grafana refused the token (status 401).")
	e.fake.set(func(g *fakeGrafana) {
		g.fail = map[string]int{"/grafana/api/folders": 500}
		g.hits = slices.Repeat([]apiHit{{UID: "same"}}, searchPageSize)
	})
	if tested, err := e.svc.Test(t.Context(), uuidOf(t, id)); err != nil || tested.LastTest.Message != "Grafana answered with status 500." {
		t.Errorf("test = %+v, %v", tested.LastTest, err)
	}
	if folderList, err := e.svc.Folders(t.Context(), uuidOf(t, id)); err != nil || len(folderList) != 4 || folderList[0] != (Folder{UID: "general", Title: "General", Dashboards: 1}) {
		t.Errorf("a page of one repeated hit = %+v, %v", folderList, err)
	}
}

func TestAnImportBringsInTheChosenFoldersOnceAndUpdatesNewerVersions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	run := func(body string) reply {
		t.Helper()
		started := e.do(e.svc, http.MethodPost, "/"+id+"/imports", body)
		syncID, _ := started.body["id"].(string)
		if started.status != http.StatusAccepted || started.header.Get("Location") != "/api/v1/grafana/"+id+"/imports/"+syncID ||
			started.body["connection_id"] != id || started.body["state"] != "running" || fmt.Sprint(started.body["allowed_actions"]) != "[cancel]" {
			t.Fatalf("start = %d %s", started.status, started.raw)
		}
		e.svc.Wait()
		return e.do(e.svc, http.MethodGet, "/"+id+"/imports/"+syncID, "")
	}
	first := run(`{"folders":["ops","general","gone"]}`)
	if counts(first) != "finished total=3 done=3 failed=1 skipped=0" || first.body["finished_at"] == nil || fmt.Sprint(first.body["allowed_actions"]) != "[]" ||
		!slices.Equal(outcomes(first), []string{"d1 imported", "d2 failed: 1 datasources have no match; map them and import again.", "d3 imported"}) {
		t.Errorf("first = %s", first.raw)
	}
	folderOf := func(uid string) string {
		return e.one(`SELECT f.title FROM dashboards d JOIN folders f ON f.id = d.folder_id WHERE d.import->>'grafana_uid' = $1`, uid)
	}
	if folderOf("d1") != "Ops" || folderOf("d3") != "General" {
		t.Errorf("d1 went to %q and d3 to %q", folderOf("d1"), folderOf("d3"))
	}

	e.fake.set(func(g *fakeGrafana) { g.fail = map[string]int{"/grafana/api/dashboards/uid/d4": 500} })
	second := run(`{"folders":"all","mapping":{"Mystery":"prom"}}`)
	if counts(second) != "finished total=4 done=4 failed=1 skipped=2" ||
		!slices.Equal(outcomes(second), []string{"d1 skipped", "d2 imported", "d3 skipped", "d4 failed: Grafana answered with status 500."}) {
		t.Errorf("second = %s", second.raw)
	}
	if folderOf("d2") != "Ops / Payments" {
		t.Errorf("d2 went to %q", folderOf("d2"))
	}

	e.fake.set(func(g *fakeGrafana) {
		g.fail = nil
		g.versions["d1"] = 2
	})
	third := run(`{"folders":["misc","ops"]}`)
	if counts(third) != "finished total=3 done=3 failed=0 skipped=1" || !slices.Equal(outcomes(third), []string{"d1 updated", "d2 skipped", "d4 imported"}) {
		t.Errorf("third = %s", third.raw)
	}

	e.fake.set(func(g *fakeGrafana) { g.fail = map[string]int{"/grafana/api/search": 500} })
	failed := run(`{"folders":"all"}`)
	if counts(failed) != "failed total=0 done=0 failed=0 skipped=0" || failed.body["error"] != "Grafana answered with status 500." {
		t.Errorf("failed = %s", failed.raw)
	}
	list := e.do(e.svc, http.MethodGet, "", "")
	if last := at(list.body["connections"].([]any)[0], "last_sync"); at(last, "id") != failed.body["id"] || at(last, "state") != "failed" {
		t.Errorf("last_sync = %v", last)
	}
	if n := len(e.d.AuditEvents(t, "grafana_import.start")); n != 4 {
		t.Errorf("%d grafana_import.start audit events", n)
	}
	finished := slices.DeleteFunc(e.logs.Records(t), func(r map[string]any) bool { return r["msg"] != "grafana sync finished" })
	if len(finished) != 3 || finished[0]["total"] != 3.0 || finished[0]["failed"] != 1.0 {
		t.Errorf("finished logs = %v", finished)
	}
	e.logs.Find(t, "grafana sync failed")

	resolved := e.do(e.svc, http.MethodGet, "/resolve/d1", "")
	d1, _ := resolved.body["dashboard_id"].(string)
	if resolved.status != http.StatusOK || resolved.body["url"] != "/d/"+d1 {
		t.Errorf("resolve = %d %s", resolved.status, resolved.raw)
	}
	redirect := e.svc.DashboardRedirect(func(*http.Request) (auth.Principal, bool, error) { return e.viewer, true, nil })
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/grafana/d/d1", nil)
	if to, ok := redirect(req, "d1"); !ok || to != "/d/"+d1 {
		t.Errorf("redirect = %q %v", to, ok)
	}
	foldertest.Move(t, e.d, uuidOf(t, d1), foldertest.AdminsOnly(t, e.d, "Secret"))
	e.caller = e.viewer
	e.problem(e.do(e.svc, http.MethodGet, "/resolve/d1", ""), http.StatusNotFound, "not_found", "no imported dashboard has this grafana uid")
	if to, ok := redirect(req, "d1"); ok || to != "" {
		t.Errorf("a hidden dashboard redirects to %q", to)
	}
	if _, ok := e.svc.DashboardRedirect(func(*http.Request) (auth.Principal, bool, error) { return auth.Principal{}, false, nil })(req, "d3"); ok {
		t.Error("a signed-out request was redirected")
	}
	if _, ok := e.svc.DashboardRedirect(func(*http.Request) (auth.Principal, bool, error) {
		return auth.Principal{}, false, errors.New("session store down")
	})(req, "d3"); ok {
		t.Error("a failed sign-in check was redirected")
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "redirect grafana dashboard address"), "grafana_redirect_failed", "session store down")
	e.logs.AssertAbsent(t, glsa)
}

func (e *env) gate() chan struct{} {
	gate := make(chan struct{})
	e.fake.set(func(g *fakeGrafana) { g.gate = gate })
	return gate
}

var serverWorkspace = workspace.Workspace{ID: uuid.MustParse(workspace.DefaultID)}

func TestAnImportSettlesAndLogsInTheServersWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	if started := e.do(e.svc, http.MethodPost, "/"+id+"/imports", `{"folders":"all"}`); started.status != http.StatusAccepted {
		t.Fatalf("start = %d %s", started.status, started.raw)
	}
	e.svc.Wait()
	e.gate()
	e.svc.renewEvery = 20 * time.Millisecond
	e.do(e.svc, http.MethodPost, "/"+id+"/imports", `{"folders":"all"}`)
	<-e.fake.fetching
	e.d.Exec(t, `UPDATE grafana_syncs SET lease_id = gen_random_uuid() WHERE state = 'running'`)
	e.svc.Wait()
	for _, msg := range []string{"grafana sync finished", "grafana sync lease lost"} {
		if line := e.logs.Find(t, msg); line["workspace_id"] != workspace.DefaultID {
			t.Errorf("%q was logged outside the server's workspace: %v", msg, line)
		}
	}
}

func TestAnImportRunsOneAtATimeAndAnAdminCanCancelIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	gate := e.gate()
	started := e.do(e.svc, http.MethodPost, "/"+id+"/imports", `{"folders":"all"}`)
	syncID, _ := started.body["id"].(string)
	<-e.fake.fetching
	e.problem(e.do(e.svc, http.MethodPost, "/"+id+"/imports", `{"folders":"all"}`), http.StatusConflict, "import_running", ErrSyncRunning.Error())
	if status := e.do(e.svc, http.MethodGet, "/"+id+"/imports/"+syncID, ""); counts(status) != "running total=4 done=0 failed=0 skipped=0" {
		t.Errorf("status = %s", status.raw)
	}
	canceled := e.do(e.svc, http.MethodPost, "/"+id+"/imports/"+syncID+"/cancel", "")
	if canceled.status != http.StatusOK || canceled.body["state"] != "canceled" || canceled.body["finished_at"] == nil || fmt.Sprint(canceled.body["allowed_actions"]) != "[]" {
		t.Errorf("cancel = %d %s", canceled.status, canceled.raw)
	}
	again := e.do(e.svc, http.MethodPost, "/"+id+"/imports/"+syncID+"/cancel", "")
	if again.status != http.StatusConflict || again.body["code"] != "invalid_transition" || again.body["state"] != "canceled" {
		t.Errorf("cancel twice = %d %s", again.status, again.raw)
	}
	close(gate)
	e.svc.Wait()
	e.logs.Find(t, "grafana sync canceled")
	e.logs.Find(t, "grafana sync lease lost")
	if after := e.do(e.svc, http.MethodGet, "/"+id+"/imports/"+syncID, ""); after.body["state"] != "canceled" || float64(len(after.body["results"].([]any))) != after.body["done"] {
		t.Errorf("after cancel = %s", after.raw)
	}
	if events := e.d.AuditEvents(t, "grafana_import.cancel"); len(events) != 1 || events[0].TargetID != syncID || events[0].Data["connection_id"] != id {
		t.Errorf("cancel audit = %+v", events)
	}
	if next := e.do(e.svc, http.MethodPost, "/"+id+"/imports", `{"folders":"all"}`); next.status != http.StatusAccepted {
		t.Errorf("start after cancel = %d %s", next.status, next.raw)
	}
	e.svc.Wait()
}

func TestAStoppedServerHandsItsImportToTheNext(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	gate := e.gate()
	begun, err := e.svc.StartSync(t.Context(), e.admin, uuidOf(t, id), SyncRequest{All: true})
	if err != nil {
		t.Fatal(err)
	}
	<-e.fake.fetching
	e.stop()
	e.svc.Wait()
	if got := e.one(`SELECT state || ' ' || (lease_id IS NULL) || ' ' || lease_losses FROM grafana_syncs WHERE id = $1`, begun.ID); got != "running true 0" {
		t.Errorf("a stopped import = %q", got)
	}
	e.logs.Find(t, "grafana sync released")
	close(gate)

	next, _ := e.service(func(*Deps) {})
	next.resumePass(t.Context(), serverWorkspace)
	next.Wait()
	resumed := e.logs.Find(t, "grafana sync resumed")
	if resumed["sync_id"] != begun.ID || resumed["lease_losses"] != 0.0 {
		t.Errorf("resumed = %v", resumed)
	}
	if got, err := next.SyncStatus(t.Context(), uuidOf(t, id), begun.ID); err != nil || got.State != SyncFinished || got.Done != 4 || len(got.Results) != 4 {
		t.Errorf("resumed import = %+v, %v", got, err)
	}

	looping, stop := e.service(func(*Deps) {})
	looping.Start()
	stop()
	looping.Wait()
}

func TestAResumedImportFailsWhenItCannotContinueAsItsStarter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rekeyed, _ := e.service(func(d *Deps) { d.SecretKey = otherKey })
	unknown := "00000000-0000-4000-8000-000000000000"
	cases := []struct {
		name, request, starter, lease, message string
	}{
		{"gone", `{"all":true}`, unknown, "", starterGoneMessage},
		{"demoted", `{"all":true}`, e.editor.ID, "", starterGoneMessage},
		{"unreadable", `{"all":"yes"}`, e.admin.ID, "", internalMessage},
		{"mapping", `{"all":true,"mapping":{"a":"nope"}}`, e.admin.ID, "", "mapping for a names nope, which is not a configured datasource"},
		{"exhausted", `{"all":true}`, e.admin.ID, "1", exhaustedMessage},
		{"rekeyed", `{"all":true}`, e.admin.ID, "", ErrUnreadableToken.Error()},
		{"expired", `{"all":true}`, e.admin.ID, "0", ""},
	}
	ids := map[string]string{}
	for _, tc := range cases {
		svc := e.svc
		if tc.name == "rekeyed" {
			svc = rekeyed
		}
		conn := e.connect(svc, tc.name)
		ids[tc.name] = e.one(`INSERT INTO grafana_syncs (datasource_id, state, request, started_by_kind, started_by_id, workspace_id) VALUES ($1, 'running', $2, 'user', $3, '00000000-0000-0000-0000-000000000001') RETURNING id`, conn, tc.request, tc.starter)
		if tc.lease != "" {
			e.d.Exec(t, `UPDATE grafana_syncs SET lease_id = gen_random_uuid(), leased_by = 'old', lease_until = now() - interval '1 minute', lease_losses = $2 WHERE id = $1`, ids[tc.name], tc.lease)
		}
	}
	e.svc.resumePass(t.Context(), serverWorkspace)
	e.svc.Wait()
	for _, tc := range cases {
		state, message := "failed", tc.message
		if message == "" {
			state = "finished"
		}
		got := e.one(`SELECT state || ' ' || coalesce(error, '') || ' ' || lease_losses FROM grafana_syncs WHERE id = $1`, ids[tc.name])
		if !strings.HasPrefix(got, state+" "+message+" ") {
			t.Errorf("%s = %q", tc.name, got)
		}
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "read grafana sync request"), "grafana_sync_request_unreadable")
	e.logs.Find(t, "grafana sync lease expired twice")
	if got := e.one(`SELECT lease_losses FROM grafana_syncs WHERE id = $1`, ids["expired"]); got != "1" {
		t.Errorf("a claimed expired lease counts %s losses", got)
	}

	conn := e.connect(e.svc, "directory down")
	held := e.one(`INSERT INTO grafana_syncs (datasource_id, state, request, started_by_kind, started_by_id, workspace_id) VALUES ($1, 'running', '{"all":true}', 'user', $2, '00000000-0000-0000-0000-000000000001') RETURNING id`, conn, e.admin.ID)
	e.users.set(func(p *users) { p.err = errors.New("directory down") })
	e.svc.resumePass(t.Context(), serverWorkspace)
	if got := e.one(`SELECT state || ' ' || (lease_id IS NULL) FROM grafana_syncs WHERE id = $1`, held); got != "running true" {
		t.Errorf("a starter that cannot be read leaves the import %q", got)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "read grafana sync starter"), "grafana_sync_starter_failed", "directory down")

	closedDB, err := db.Open(t.Context(), db.Config{URL: e.d.URL(), TestWorkspace: workspace.Default()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closedDB.Close()
	broken, _ := e.service(func(d *Deps) { d.DB = closedDB })
	broken.resumePass(t.Context(), serverWorkspace)
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "fail grafana syncs that lost their lease twice"), "grafana_sync_exhaust_failed")
}

func TestAnImportWhoseLeaseIsTakenStops(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	e.gate()
	e.svc.renewEvery = 20 * time.Millisecond
	begun, err := e.svc.StartSync(t.Context(), e.admin, uuidOf(t, id), SyncRequest{Folders: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	<-e.fake.fetching
	e.d.Exec(t, `UPDATE grafana_syncs SET lease_id = gen_random_uuid() WHERE id = $1`, begun.ID)
	e.svc.Wait()
	lost := e.logs.Find(t, "grafana sync lease lost")
	if lost["sync_id"] != begun.ID || e.one(`SELECT state || ' ' || done FROM grafana_syncs WHERE id = $1`, begun.ID) != "running 0" {
		t.Errorf("lost = %v", lost)
	}
}

func TestALinkFetchesTheDashboardItPointsTo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	e.fake.set(func(g *fakeGrafana) {
		g.fail = map[string]int{"/grafana/api/dashboards/uid/d3": 500}
		g.raw = map[string]string{"/grafana/api/dashboards/uid/d4": `{"dashboard":[]}`}
	})
	cases := []struct {
		link          string
		status        int
		code, message string
	}{
		{"ftp://grafana.example.com/grafana/d/d1", http.StatusUnprocessableEntity, "not_a_dashboard_link", "Paste a link to a Grafana dashboard, like https://grafana.example.com/d/<uid>."},
		{"https://grafana.example.com/grafana/d/d1", http.StatusNotFound, "no_connection", "No Grafana connection matches this link. An Admin can add one in Settings."},
		{"http://other.example.com/grafana/d/d1", http.StatusNotFound, "no_connection", ""},
		{base + "/explore", http.StatusUnprocessableEntity, "not_a_dashboard_link", ""},
		{base + "/d/bad.uid", http.StatusUnprocessableEntity, "not_a_dashboard_link", ""},
		{base + "/d/d1/slug/extra", http.StatusUnprocessableEntity, "not_a_dashboard_link", ""},
		{base + "/d/d1/..", http.StatusUnprocessableEntity, "not_a_dashboard_link", ""},
		{"http://grafana.example.com/d/d1", http.StatusUnprocessableEntity, "not_a_dashboard_link", ""},
		{base + "/d/missing", http.StatusNotFound, "dashboard_not_found", "Grafana has no dashboard at this link that the connection's token can read."},
		{base + "/d/d3", http.StatusBadGateway, "grafana_unavailable", "Grafana answered with status 500."},
		{base + "/d/d4", http.StatusBadGateway, "grafana_unavailable", "Grafana did not answer with the JSON its HTTP API returns; check the URL."},
	}
	for _, tc := range cases {
		b, _ := json.Marshal(map[string]string{"url": tc.link})
		r := e.do(e.svc, http.MethodPost, "/link", string(b))
		if r.status != tc.status || r.body["code"] != tc.code || (tc.message != "" && r.body["error"] != tc.message) {
			t.Errorf("%s = %d %s", tc.link, r.status, r.raw)
		}
	}
	got := e.do(e.svc, http.MethodPost, "/link", `{"url":"HTTP://GRAFANA.example.com:80/grafana/d-solo/d1/requests?orgId=1&panelId=2"}`)
	var envelope struct {
		Dashboard struct {
			UID     string `json:"uid"`
			Version int    `json:"version"`
		} `json:"dashboard"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(got.body["json"])), &envelope); err != nil || got.status != http.StatusOK ||
		got.body["connection_id"] != id || got.body["uid"] != "d1" || got.body["title"] != "Dash d1" || envelope.Dashboard.UID != "d1" {
		t.Errorf("fetch = %d %s", got.status, got.raw)
	}
	if strings.Contains(got.raw, glsa) {
		t.Error("the fetched dashboard holds the token")
	}
	e.logs.AssertSafeFailure(t, e.logs.Records(t)[slices.IndexFunc(e.logs.Records(t), func(r map[string]any) bool {
		return r["msg"] == "fetch grafana dashboard from a link"
	})], "grafana_link_fetch_failed", glsa, "/grafana/api")
	e.d.Exec(t, `DELETE FROM outbound_domains`)
	e.problem(e.do(e.svc, http.MethodPost, "/link", `{"url":"`+base+`/d/d1"}`), http.StatusForbidden, "outbound_domain_not_allowed", "grafana.example.com is not on the outbound allowlist.")
}

func TestNoAgentOrMCPToolReachesAGrafanaConnection(t *testing.T) {
	t.Parallel()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for path, item := range doc.Paths.Map() {
		if !strings.HasPrefix(path, "/grafana") {
			continue
		}
		for method, op := range item.Operations() {
			seen++
			raw, _ := json.Marshal(op.Extensions["x-surfaces"])
			var surfaces map[string]any
			_ = json.Unmarshal(raw, &surfaces)
			if _, mcp := surfaces["mcp"]; mcp {
				t.Errorf("%s %s is offered to agents as an MCP tool: %s", method, path, raw)
			}
		}
	}
	if seen != 14 {
		t.Errorf("found %d grafana operations, want 14", seen)
	}
}

func TestDescriptionsAndFailureKinds(t *testing.T) {
	t.Parallel()
	host := func(err error) error { return &egress.HostError{Host: "g.example.com", Err: err} }
	kind := "prometheus"
	cases := []struct {
		err     error
		message string
		kind    FailureKind
	}{
		{&egress.StatusError{Status: 401}, "Grafana refused the token (status 401).", FailureCredentials},
		{&egress.StatusError{Status: 404}, "Grafana answered 404; check the URL and that the dashboard still exists.", FailureConfiguration},
		{&egress.StatusError{Status: 502}, "Grafana answered with status 502.", FailureTransient},
		{&egress.StatusError{Status: 400}, "Grafana answered with status 400.", FailureUnknown},
		{host(egress.ErrNotAllowed), "g.example.com is not on the outbound allowlist.", FailureConfiguration},
		{egress.ErrNotAllowed, "Grafana is not on the outbound allowlist.", FailureConfiguration},
		{egress.ErrInvalidURL, "The connection URL is not an address this server may fetch.", FailureConfiguration},
		{host(egress.ErrBlockedAddress), "g.example.com points to an address this server may not reach.", FailureConfiguration},
		{egress.ErrUnavailable, "Grafana could not be reached.", FailureTransient},
		{context.DeadlineExceeded, "The import stopped before this dashboard.", FailureTransient},
		{context.Canceled, "The import stopped before this dashboard.", FailureUnknown},
		{&InvalidError{Message: "bad input"}, "bad input", FailureUnknown},
		{ErrNoSecretKey, ErrNoSecretKey.Error(), FailureUnknown},
		{&grafana.InputError{Code: "not_json", Message: "not a dashboard"}, "not a dashboard", FailureUnknown},
		{&imports.UnresolvedError{Datasources: []grafana.SourceDatasource{{Kind: &kind, Candidates: []string{"a"}}, {Kind: &kind}}}, "1 datasources have no match; map them and import again.", FailureUnknown},
		{&dashboards.InvalidSpecError{Issues: []spec.Issue{{}, {}}}, "The dashboard has 2 issues that block saving it; later versions run every query, so the newer Grafana version was not saved.", FailureUnknown},
		{&folders.RestrictedContentError{Datasource: "secret"}, `The dashboard reads the datasource "secret", which only Admins can query; import it into a folder only Admins can read.`, FailureUnknown},
		{folders.ErrForbidden, "You cannot save this dashboard in its folder.", FailureUnknown},
		{imports.ErrNotFound, "The dashboard or its folder was deleted during the import.", FailureUnknown},
		{errors.New("boom"), internalMessage, FailureUnknown},
	}
	for _, tc := range cases {
		if got := describe(tc.err); got != tc.message {
			t.Errorf("describe(%v) = %q", tc.err, got)
		}
		if got := failureKindOf(tc.err); got != tc.kind {
			t.Errorf("failureKindOf(%v) = %q", tc.err, got)
		}
	}
	states := []struct {
		last        *TestResult
		state       string
		failureKind FailureKind
	}{
		{nil, TestUntested, ""},
		{&TestResult{OK: true}, TestOK, ""},
		{&TestResult{}, TestFailing, FailureUnknown},
		{&TestResult{FailureKind: FailureCredentials}, TestFailing, FailureCredentials},
	}
	for _, tc := range states {
		if state, k := testStateOf(tc.last); state != tc.state || k != tc.failureKind {
			t.Errorf("testStateOf(%+v) = %s %s", tc.last, state, k)
		}
	}
	if (&InvalidError{Message: "m"}).Error() != "m" {
		t.Error("InvalidError.Error")
	}
	if got := connectedMessage(1, searchPageSize); got != "Connected: 1 top-level folders, 5000 or more dashboards." {
		t.Errorf("connectedMessage = %q", got)
	}
	if got := syncActions(SyncRunning, auth.Principal{Role: auth.RoleEditor}); len(got) != 0 {
		t.Errorf("an editor may %v", got)
	}
}

func TestFolderTreesMappingsAndLinks(t *testing.T) {
	t.Parallel()
	tree := folderTree{byUID: map[string]apiHit{
		"a": {UID: "a", Title: "A"}, "b": {UID: "b", Title: "B", FolderUID: "a"}, "c": {UID: "c", Title: "C", FolderUID: "b"},
		"x": {UID: "x", Title: "X", FolderUID: "y"}, "y": {UID: "y", Title: "Y", FolderUID: "x"}, "o": {UID: "o", Title: "O", FolderUID: "lost"},
	}}
	titles := map[string]string{"": "General", "c": "A / B / C", "o": "O", "lost": ""}
	for uid, want := range titles {
		if got := tree.title(uid); got != want {
			t.Errorf("title(%q) = %q", uid, got)
		}
	}
	if got := tree.title("x"); strings.Count(got, "/") != maxFolderDepth-1 {
		t.Errorf("a cycle titles as %q", got)
	}
	within := []struct {
		uid, ancestor string
		want          bool
	}{{"c", "a", true}, {"c", "c", true}, {"a", "c", false}, {"o", "a", false}, {"x", "a", false}, {"", "a", false}}
	for _, tc := range within {
		if got := tree.within(tc.uid, tc.ancestor); got != tc.want {
			t.Errorf("within(%q, %q) = %v", tc.uid, tc.ancestor, got)
		}
	}
	mapping := expandMapping(map[string]string{"prom-uid": "ours", "Loki": "logs", "Shared": "first"},
		[]apiDatasource{{UID: "prom-uid", Name: "Prometheus"}, {UID: "loki-uid", Name: "Loki"}, {UID: "s", Name: "Shared"}, {UID: "Shared", Name: "Other"}, {Name: "Nameless"}})
	if fmt.Sprint(mapping) != "map[Loki:logs Other:first Prometheus:ours Shared:first loki-uid:logs prom-uid:ours s:first]" {
		t.Errorf("expandMapping = %v", mapping)
	}
	links := []struct {
		link, base, uid string
		ok              bool
	}{
		{"https://g.example.com/d/abc", "https://g.example.com", "abc", true},
		{"https://g.example.com:443/d/abc/slug/", "https://G.example.com/", "abc", true},
		{"https://g.example.com/sub/d-solo/abc", "https://g.example.com/sub", "abc", true},
		{"https://g.example.com/d/abc", "https://g.example.com/sub", "", false},
		{"https://g.example.com:8443/d/abc", "https://g.example.com", "", false},
		{"http://g.example.com/d/abc", "https://g.example.com", "", false},
		{"https://g.example.com/d/abc", "::bad", "", false},
		{"https://g.example.com/x/abc", "https://g.example.com", "", false},
		{"https://g.example.com/d/" + strings.Repeat("a", 41), "https://g.example.com", "", false},
		{"https://g.example.com/d/abc/.", "https://g.example.com", "", false},
	}
	for _, tc := range links {
		if uid, ok := dashboardUID(tc.link, tc.base); uid != tc.uid || ok != tc.ok {
			t.Errorf("dashboardUID(%q, %q) = %q %v", tc.link, tc.base, uid, ok)
		}
	}
	if u, host, err := cleanURL(" https://Grafana.Example.com:3000/a//b/ "); err != nil || u.String() != "https://grafana.example.com:3000/a//b" || host != "grafana.example.com" {
		t.Errorf("cleanURL = %v %q %v", u, host, err)
	}
	if hostOf("::bad") != "" || hostOf("https://g.example.com:1/x") != "g.example.com:1" {
		t.Error("hostOf")
	}
}

func TestAnImportWaitsForAFreeSlot(t *testing.T) {
	t.Parallel()
	calls := 0
	got, err := whenFree(t.Context(), func() (imports.Imported, error) {
		calls++
		if calls == 1 {
			return imports.Imported{}, imports.ErrBusy
		}
		return imports.Imported{Updated: true}, nil
	})
	if err != nil || !got.Updated || calls != 2 {
		t.Errorf("whenFree = %+v, %v after %d calls", got, err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := whenFree(ctx, func() (imports.Imported, error) { return imports.Imported{}, imports.ErrBusy }); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled wait = %v", err)
	}
}

func TestAConnectionIsCheckedAgainstTheAllowlistOfItsOwnWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	inA := e.connect(e.svc, "Prod")
	created, err := e.svc.Create(workspace.With(t.Context(), other), e.admin, Input{Name: "Prod", URL: base, Token: glsa})
	if err != nil {
		t.Fatal(err)
	}
	inB := created.ID
	e.d.Exec(t, `DELETE FROM outbound_domains WHERE workspace_id = $1`, other.ID)

	lastTest := func(r reply) map[string]any {
		last, _ := r.body["last_test"].(map[string]any)
		return last
	}
	if r := e.do(e.svc, http.MethodPost, "/"+inA+"/test", ""); r.status != http.StatusOK || lastTest(r)["ok"] != true {
		t.Errorf("workspace A tests its connection = %d %s", r.status, r.raw)
	}
	e.ws = other
	r := e.do(e.svc, http.MethodPost, "/"+inB+"/test", "")
	if r.status != http.StatusOK || lastTest(r)["ok"] != false || lastTest(r)["message"] != "grafana.example.com is not on the outbound allowlist." {
		t.Errorf("workspace B tests its connection = %d %s", r.status, r.raw)
	}
}

func TestAnImportOfAnotherWorkspaceSettlesAndLogsInThatWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	created, err := e.svc.Create(workspace.With(t.Context(), other), e.admin, Input{Name: "Prod", URL: base, Token: glsa})
	if err != nil {
		t.Fatal(err)
	}
	e.ws = other
	if started := e.do(e.svc, http.MethodPost, "/"+created.ID+"/imports", `{"folders":"all"}`); started.status != http.StatusAccepted {
		t.Fatalf("start = %d %s", started.status, started.raw)
	}
	e.svc.Wait()
	if got := e.one(`SELECT state FROM grafana_syncs WHERE workspace_id = $1`, other.ID); got != "finished" {
		t.Errorf("the import of workspace B ends %q", got)
	}
	if line := e.logs.Find(t, "grafana sync finished"); line["workspace_id"] != other.ID.String() {
		t.Errorf("the finish was logged in %v, want workspace B", line["workspace_id"])
	}
}

func TestConcurrentItemRecordsOfOneImportLoseNoWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	h, conn, syncID := e.runningSync(t)

	const writers = 40
	var wg sync.WaitGroup
	for i := range writers {
		res := SyncResult{UID: fmt.Sprintf("d%d", i), Title: "Dash", Outcome: OutcomeImported, DashboardID: uuid.NewString()}
		switch i % 4 {
		case 1:
			res.Outcome, res.DashboardID = OutcomeSkipped, ""
		case 2:
			res.Outcome, res.DashboardID, res.Error = OutcomeFailed, "", "it failed"
		}
		for range 2 {
			wg.Go(func() {
				if holds, err := e.svc.flush(t.Context(), h, []SyncResult{res}); holds != syncHeld || err != nil {
					t.Errorf("record %s = %v, %v", res.UID, holds, err)
				}
			})
		}
	}
	wg.Wait()

	if got := e.one(`SELECT done || ' ' || failed || ' ' || skipped || ' ' || jsonb_array_length(items) FROM grafana_syncs WHERE id = $1`, syncID); got != "40 10 10 40" {
		t.Errorf("done, failed, skipped and items after %d writers recording each result twice = %q, want 40 10 10 40", writers, got)
	}
	if got := e.one(`SELECT count(DISTINCT item ->> 'uid') FROM grafana_syncs, jsonb_array_elements(items) item WHERE id = $1`, syncID); got != "40" {
		t.Errorf("%s distinct uids recorded, want 40", got)
	}
	status, err := e.svc.SyncStatus(t.Context(), uuidOf(t, conn), syncID)
	if err != nil || len(status.Results) != 40 || status.Done != 40 || status.Failed != 10 || status.Skipped != 10 {
		t.Errorf("status = %+v, %v", status, err)
	}
}

func TestARecordAfterTheLeaseMovedIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	e.gate()
	begun, err := e.svc.StartSync(t.Context(), e.admin, uuidOf(t, id), SyncRequest{Folders: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	<-e.fake.fetching
	row, err := e.svc.store.db.Queries().GetGrafanaSync(t.Context(), dbsqlc.GetGrafanaSyncParams{ID: uuidOf(t, begun.ID), DatasourceID: uuidOf(t, id)})
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `UPDATE grafana_syncs SET lease_id = gen_random_uuid() WHERE id = $1`, begun.ID)
	holds, err := e.svc.flush(t.Context(), held{ws: serverWorkspace, row: row}, []SyncResult{{UID: "late", Title: "Late", Outcome: OutcomeImported}})
	if holds != syncLost || err != nil {
		t.Errorf("a record under a lost lease = %v, %v, want lost", holds, err)
	}
	if got := e.one(`SELECT done || ' ' || jsonb_array_length(items) FROM grafana_syncs WHERE id = $1`, begun.ID); got != "0 0" {
		t.Errorf("done and items after a refused record = %q", got)
	}
}

func TestAnItemNeedsAUIDAnOutcomeAndAnErrorExactlyWhenItFailed(t *testing.T) {
	t.Parallel()
	for name, res := range map[string]SyncResult{
		"no uid":             {Outcome: OutcomeImported},
		"unknown outcome":    {UID: "a", Outcome: "lost"},
		"failed no error":    {UID: "a", Outcome: OutcomeFailed},
		"error without fail": {UID: "a", Outcome: OutcomeImported, Error: "x"},
		"bad dashboard id":   {UID: "a", Outcome: OutcomeImported, DashboardID: "nope"},
	} {
		if _, err := encodeItem(res); err == nil {
			t.Errorf("%s was encoded", name)
		}
	}
	raw, err := encodeItem(SyncResult{UID: "a", Title: "A", Outcome: OutcomeUpdated, DashboardID: "0190A0A0-0000-7000-8000-000000000001", UnverifiedPanels: 2})
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeItems([]byte("[" + string(raw) + "]"))
	want := []SyncResult{{UID: "a", Title: "A", Outcome: OutcomeUpdated, DashboardID: "0190a0a0-0000-7000-8000-000000000001", UnverifiedPanels: 2}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("round trip = %+v, %v, want %+v", got, err, want)
	}
}

func (e *env) runningSync(t *testing.T) (held, string, string) {
	t.Helper()
	conn := e.connect(e.svc, "Prod")
	syncID := e.one(`INSERT INTO grafana_syncs (datasource_id, state, request, started_by_kind, started_by_id, lease_id, leased_by, lease_until, workspace_id)
		VALUES ($1, 'running', '{"all":true}', 'user', $2, gen_random_uuid(), 'test', now() + interval '1 hour', '00000000-0000-0000-0000-000000000001') RETURNING id`, conn, e.admin.ID)
	row, err := e.svc.store.db.Queries().GetGrafanaSync(t.Context(), dbsqlc.GetGrafanaSyncParams{ID: uuidOf(t, syncID), DatasourceID: uuidOf(t, conn)})
	if err != nil {
		t.Fatal(err)
	}
	return held{ws: serverWorkspace, row: row, by: e.admin}, conn, syncID
}

func TestABatchKeepsTheFirstOfARepeatedUIDAndSkipsWhatIsRecorded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	h, conn, syncID := e.runningSync(t)
	if holds, err := e.svc.flush(t.Context(), h, []SyncResult{{UID: "a", Title: "A", Outcome: OutcomeImported}, {UID: "b", Title: "B", Outcome: OutcomeSkipped}}); holds != syncHeld || err != nil {
		t.Fatalf("first batch = %v, %v", holds, err)
	}
	batch := []SyncResult{
		{UID: "c", Title: "C first", Outcome: OutcomeFailed, Error: "boom"},
		{UID: "a", Title: "A again", Outcome: OutcomeFailed, Error: "late"},
		{UID: "d", Title: "D", Outcome: OutcomeUpdated},
		{UID: "c", Title: "C second", Outcome: OutcomeImported},
	}
	if holds, err := e.svc.flush(t.Context(), h, batch); holds != syncHeld || err != nil {
		t.Fatalf("second batch = %v, %v", holds, err)
	}
	status, err := e.svc.SyncStatus(t.Context(), uuidOf(t, conn), syncID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range status.Results {
		got = append(got, r.UID+":"+r.Title+":"+r.Outcome)
	}
	want := []string{"a:A:imported", "b:B:skipped", "c:C first:failed", "d:D:updated"}
	if !slices.Equal(got, want) || status.Done != 4 || status.Failed != 1 || status.Skipped != 1 {
		t.Errorf("results %q and counts %d/%d/%d, want %q and 4/1/1", got, status.Done, status.Failed, status.Skipped, want)
	}
	if holds, err := e.svc.flush(t.Context(), h, nil); holds != syncHeld || err != nil {
		t.Errorf("an empty batch = %v, %v", holds, err)
	}
}

func TestResultsReachTheRowInBatchesAndOnTheTimer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	h, _, syncID := e.runningSync(t)
	e.svc.flushBatch = 3
	e.svc.flushEvery = 50 * time.Millisecond
	incoming := make(chan fetched)
	finished := make(chan struct{})
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	go func() {
		defer close(finished)
		e.svc.importAll(ctx, h, syncPlan{}, incoming, cancel)
	}()
	send := func(uid string) {
		incoming <- fetched{hit: apiHit{UID: uid, Title: uid}, err: errors.New("fetch failed")}
	}
	progress := func() string {
		return e.one(`SELECT done::text FROM grafana_syncs WHERE id = $1`, syncID)
	}
	send("a")
	send("b")
	deadline := time.Now().Add(10 * time.Second)
	for progress() != "2" {
		if time.Now().After(deadline) {
			t.Fatalf("two results never reached the row on the timer, done = %s", progress())
		}
		time.Sleep(10 * time.Millisecond)
	}
	send("c")
	close(incoming)
	<-finished
	if got := progress(); got != "3" {
		t.Errorf("done after the stream ended = %s, want the last result flushed", got)
	}
	if got := e.one(`SELECT jsonb_array_length(items)::text FROM grafana_syncs WHERE id = $1`, syncID); got != "3" {
		t.Errorf("%s items, want 3", got)
	}
}

func TestAnImportThatLosesItsLeaseDropsWhatItBuffered(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	h, _, syncID := e.runningSync(t)
	e.svc.flushBatch = 1000
	e.svc.flushEvery = time.Hour
	incoming := make(chan fetched)
	finished := make(chan struct{})
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	go func() {
		defer close(finished)
		e.svc.importAll(ctx, h, syncPlan{}, incoming, cancel)
	}()
	incoming <- fetched{hit: apiHit{UID: "a", Title: "a"}, err: errors.New("fetch failed")}
	e.d.Exec(t, `UPDATE grafana_syncs SET lease_id = gen_random_uuid() WHERE id = $1`, syncID)
	close(incoming)
	<-finished
	if got := e.one(`SELECT done || ' ' || jsonb_array_length(items) FROM grafana_syncs WHERE id = $1`, syncID); got != "0 0" {
		t.Errorf("done and items after the lease moved = %q, want nothing written", got)
	}
	if !errors.Is(context.Cause(ctx), errLeaseLost) {
		t.Errorf("cause = %v, want the lost lease", context.Cause(ctx))
	}
}

type cancelledImport struct {
	e        *env
	h        held
	conn     string
	syncID   string
	incoming chan fetched
	finished chan struct{}
	ctx      context.Context
	cancel   context.CancelCauseFunc
}

func startImportToCancel(t *testing.T, flushEvery time.Duration) *cancelledImport {
	t.Helper()
	e := newEnv(t)
	h, conn, syncID := e.runningSync(t)
	e.svc.flushBatch = 1000
	e.svc.flushEvery = flushEvery
	c := &cancelledImport{e: e, h: h, conn: conn, syncID: syncID, incoming: make(chan fetched), finished: make(chan struct{})}
	var stop context.CancelCauseFunc
	c.ctx, stop = context.WithCancelCause(t.Context())
	c.cancel = stop
	t.Cleanup(func() { stop(nil) })
	go func() {
		defer close(c.finished)
		e.svc.importAll(c.ctx, h, syncPlan{}, c.incoming, stop)
	}()
	return c
}

func (c *cancelledImport) send(uids ...string) {
	for _, uid := range uids {
		c.incoming <- fetched{hit: apiHit{UID: uid, Title: uid}, err: errors.New("fetch failed")}
	}
}

func (c *cancelledImport) userCancels(t *testing.T) {
	t.Helper()
	if _, err := c.e.svc.CancelSync(t.Context(), c.e.admin, uuidOf(t, c.conn), c.syncID); err != nil {
		t.Fatal(err)
	}
}

func (c *cancelledImport) wantRecorded(t *testing.T, n int) {
	t.Helper()
	want := fmt.Sprintf("canceled %d %d %d", n, n, n)
	if got := c.e.one(`SELECT state || ' ' || done || ' ' || failed || ' ' || jsonb_array_length(items) FROM grafana_syncs WHERE id = $1`, c.syncID); got != want {
		t.Errorf("state, done, failed and items = %q, want %q", got, want)
	}
	if !errors.Is(context.Cause(c.ctx), errLeaseLost) {
		t.Errorf("cause = %v, want the import to stop as a lost lease", context.Cause(c.ctx))
	}
}

func TestACancelKeepsWhatWasImportedBeforeTheWorkerSawIt(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(*cancelledImport){
		"the stream ends":       func(c *cancelledImport) { close(c.incoming) },
		"the heartbeat sees it": func(c *cancelledImport) { c.cancel(errLeaseLost) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := startImportToCancel(t, time.Hour)
			c.send("a", "b", "c")
			c.userCancels(t)
			stop(c)
			<-c.finished
			c.wantRecorded(t, 3)
		})
	}
}

func TestAWorkerThatSeesACancelOnItsTimerFlushesAndStops(t *testing.T) {
	t.Parallel()
	c := startImportToCancel(t, 20*time.Millisecond)
	c.send("a", "b", "c")
	c.userCancels(t)
	select {
	case <-c.finished:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker kept going after a cancel")
	}
	c.wantRecorded(t, 3)
}

func TestOnAServerWithSeveralWorkspacesOnlyASuperusersConnectionReachesAPrivateGrafana(t *testing.T) {
	e := newEnv(t)
	limited := egress.PrivateTargets{Limited: true}
	svc, _ := e.service(func(d *Deps) {
		d.Private = limited
		d.Egress = egress.NewDialingTo(e.domains, egress.Options{Private: limited}, e.addr, nil)
	})
	id := e.connect(e.svc, "Shared")
	test := func() string { return e.do(svc, http.MethodPost, "/"+id+"/test", "").raw }
	if got := test(); !strings.Contains(got, "is at a private address, so a Superuser must save this connection again.") {
		t.Errorf("an Admin's connection to a private address answered %s", got)
	}
	e.caller.Role = auth.RoleSuperuser
	if saved := e.do(svc, http.MethodPatch, "/"+id, `{"url":"http://grafana2.example.com","token":"`+glsa+`"}`); saved.status != http.StatusOK {
		t.Fatalf("a Superuser saves it: %d %s", saved.status, saved.raw)
	}
	e.caller.Role = auth.RoleAdmin
	if got := test(); strings.Contains(got, "private address") {
		t.Errorf("after a Superuser saved it, an Admin's test answered %s", got)
	}
}
