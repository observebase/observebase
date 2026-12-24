package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/workspace"
)

type logLines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logLines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (l *logLines) entries(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(l.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		out = append(out, entry)
	}
	return out
}

func (l *logLines) withMessage(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range l.entries(t) {
		if e["msg"] == msg {
			out = append(out, e)
		}
	}
	return out
}

func newLogger() (*slog.Logger, *logLines) {
	lines := &logLines{}
	return slog.New(slog.NewJSONHandler(lines, &slog.HandlerOptions{Level: slog.LevelDebug})), lines
}

var principalID = uuid.MustParse("0190a0a0-0000-7000-8000-000000000001")

type fakeAuth struct{ principal *auth.Principal }

func (a fakeAuth) Mount(g *gin.RouterGroup) auth.Routes {
	authed := g.Group("")
	authed.Use(func(c *gin.Context) {
		if a.principal != nil {
			ctx := auth.WithPrincipal(c.Request.Context(), *a.principal)
			audit.Update(ctx, func(s *audit.Scope) {
				s.Actor = audit.Actor{Kind: audit.ActorUser, ID: uuid.NullUUID{UUID: principalID, Valid: true}}
			})
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	})
	return auth.NewRoutes(authed)
}

func as(role auth.Role) fakeAuth {
	return fakeAuth{principal: &auth.Principal{Kind: auth.KindUser, ID: principalID.String(), Name: "Ada", Role: role}}
}

type routesFunc func(auth.Routes)

func (f routesFunc) Register(r auth.Routes) { f(r) }

type publicFunc func(*gin.RouterGroup)

func (f publicFunc) RegisterPublic(g *gin.RouterGroup) { f(g) }

var testWorkspace = workspace.Workspace{ID: uuid.MustParse(workspace.DefaultID)}

func testOptions(opts Options) Options {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Auth == nil {
		opts.Auth = fakeAuth{}
	}
	if opts.Workspace == (workspace.Workspace{}) {
		opts.Workspace = testWorkspace
	}
	return opts
}

func newServer(t *testing.T, opts Options) http.Handler {
	t.Helper()
	h, err := New(testOptions(opts))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

func serve(h http.Handler, method, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return out
}

func ok(c *gin.Context) { c.String(http.StatusOK, "ok") }

func TestLoggedPathHidesPublicTokens(t *testing.T) {
	t.Parallel()
	const link = "pl_Zq8sEcReTt0k3n"
	logger, lines := newLogger()
	h := newServer(t, Options{Logger: logger, Public: []PublicRegistrar{publicFunc(func(g *gin.RouterGroup) {
		g.GET("/:token", ok)
		g.GET("/:token/panels/:panel_id/data", ok)
		g.GET("/:token/rca", func(*gin.Context) { panic("boom") })
	})}})

	cases := []struct {
		path, logged string
		status       int
	}{
		{"/api/v1/public/" + link, "/api/v1/public/:token", http.StatusOK},
		{"/api/v1/public/" + link + "/panels/p1/data", "/api/v1/public/:token/panels/p1/data", http.StatusOK},
		{"/api/v1/public/" + link + "/rca", "/api/v1/public/:token/rca", http.StatusInternalServerError},
		{"/p/" + link, "/p/:token", http.StatusServiceUnavailable},
		{"/p/" + link + "/panels/p1", "/p/:token/panels/p1", http.StatusServiceUnavailable},
		{"/rca/" + link, "/rca/:token", http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		if rec := serve(h, http.MethodGet, tc.path); rec.Code != tc.status {
			t.Errorf("GET %s = %d, want %d", tc.path, rec.Code, tc.status)
		}
	}
	if strings.Contains(lines.String(), link) {
		t.Fatalf("a log line holds the token:\n%s", lines.String())
	}
	var logged []string
	for _, e := range lines.withMessage(t, "http request") {
		logged = append(logged, e["path"].(string))
	}
	want := make([]string, len(cases))
	for i, tc := range cases {
		want[i] = tc.logged
	}
	if !reflect.DeepEqual(logged, want) {
		t.Errorf("logged paths = %q, want %q", logged, want)
	}
	panics := lines.withMessage(t, "panic serving request")
	if len(panics) != 1 || panics[0]["path"] != "/api/v1/public/:token/rca" || panics[0]["panic_type"] != "string" {
		t.Errorf("panic lines = %v", panics)
	}
}

func TestLoggedPathKeepsPathsWithoutAToken(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"/api/v1/public/", "/p/", "/rca/", "/api/v1/dashboards/abc", "/pp/abc", "/d/abc", "/"} {
		if got := loggedPath(p); got != p {
			t.Errorf("loggedPath(%q) = %q", p, got)
		}
	}
}

func TestRequestLogsCarryStatusSizeRouteAndProbesLogAtDebug(t *testing.T) {
	t.Parallel()
	logger, lines := newLogger()
	h := newServer(t, Options{Logger: logger, Auth: as(auth.RoleViewer), API: []Registrar{routesFunc(func(r auth.Routes) {
		r.GET("/things/:id", auth.RoleViewer, auth.Read, ok)
	})}})
	serve(h, http.MethodGet, "/healthz")
	serve(h, http.MethodGet, "/api/v1/things/7")
	entries := lines.withMessage(t, "http request")
	if len(entries) != 2 {
		t.Fatalf("entries = %v", entries)
	}
	if entries[0]["level"] != "DEBUG" || entries[0]["route"] != "/healthz" {
		t.Errorf("probe line = %v", entries[0])
	}
	got := entries[1]
	if got["level"] != "INFO" || got["method"] != "GET" || got["path"] != "/api/v1/things/7" || got["status"] != 200.0 || got["bytes"] != 2.0 || got["route"] != "/api/v1/things/:id" {
		t.Errorf("request line = %v", got)
	}
	if _, has := got["request_id"]; has {
		t.Errorf("request_id without an audit scope: %v", got)
	}
}

func TestRequestLogsNameTheAuditRequestAndPrincipal(t *testing.T) {
	t.Parallel()
	logger, lines := newLogger()
	h := newServer(t, Options{Logger: logger, Auth: as(auth.RoleViewer), Audit: audit.New(audit.Config{})})
	rec := serve(h, http.MethodGet, "/api/v1/datasources")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	entries := lines.withMessage(t, "http request")
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
	got := entries[0]
	if got["request_id"] != rec.Header().Get(audit.RequestIDHeader) || got["route"] != "/api/v1/datasources" || got["principal"] != "user:"+principalID.String() {
		t.Errorf("line = %v, request id header %q", got, rec.Header().Get(audit.RequestIDHeader))
	}
}

func TestEveryRequestRunsInTheServersWorkspaceWithItsAuditScope(t *testing.T) {
	t.Parallel()
	inner, lines := newLogger()
	logger := slog.New(workspace.LogHandler(inner.Handler()))
	w := workspace.Workspace{ID: uuid.New()}
	var mu sync.Mutex
	seen := map[string]bool{}
	note := func(ctx context.Context, name string) {
		got, ok := workspace.From(ctx)
		_, scoped := audit.ScopeOf(ctx)
		mu.Lock()
		defer mu.Unlock()
		seen[name] = ok && got == w && (scoped || name == "health")
	}
	h := newServer(t, Options{
		Logger: logger, Workspace: w, Auth: as(auth.RoleViewer), Audit: audit.New(audit.Config{}),
		API: []Registrar{routesFunc(func(r auth.Routes) {
			r.GET("/here", auth.RoleViewer, auth.Read, func(c *gin.Context) { note(c.Request.Context(), "api"); ok(c) })
		})},
		Public: []PublicRegistrar{publicFunc(func(g *gin.RouterGroup) {
			g.GET("/:token", func(c *gin.Context) { note(c.Request.Context(), "public"); ok(c) })
		})},
		Mounts: []Mount{{Path: "/mcp", Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			note(r.Context(), "mount")
			rw.WriteHeader(http.StatusOK)
		})}},
		Readiness: []Check{{Name: "probe", Run: func(ctx context.Context) error { note(ctx, "health"); return nil }}},
	})
	for _, target := range []string{"/api/v1/here", "/api/v1/public/tok", "/mcp", "/readyz"} {
		if rec := serve(h, http.MethodGet, target); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, rec.Code, rec.Body)
		}
	}
	for _, name := range []string{"api", "public", "mount", "health"} {
		if !seen[name] {
			t.Errorf("the %s request did not run in the workspace with its audit scope: %v", name, seen)
		}
	}
	entries := lines.withMessage(t, "http request")
	if len(entries) != 4 {
		t.Fatalf("request lines = %v", entries)
	}
	for _, line := range entries {
		if line["workspace_id"] != w.ID.String() {
			t.Errorf("a request line without the workspace: %v", line)
		}
	}
}

func TestPanicsAnswer500OrAbortQuietly(t *testing.T) {
	t.Parallel()
	logger, lines := newLogger()
	var panicWith any
	var mu sync.Mutex
	h := newServer(t, Options{Logger: logger, Auth: as(auth.RoleViewer), API: []Registrar{routesFunc(func(r auth.Routes) {
		r.GET("/boom", auth.RoleViewer, auth.Read, func(*gin.Context) {
			mu.Lock()
			defer mu.Unlock()
			panic(panicWith)
		})
	})}})
	set := func(v any) { mu.Lock(); panicWith = v; mu.Unlock() }

	set(errors.New("broken"))
	if rec := serve(h, http.MethodGet, "/api/v1/boom"); rec.Code != http.StatusInternalServerError {
		t.Errorf("error panic status = %d", rec.Code)
	}
	for _, gone := range []error{syscall.EPIPE, syscall.ECONNRESET} {
		set(gone)
		if rec := serve(h, http.MethodGet, "/api/v1/boom"); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Errorf("%v: status = %d body %q", gone, rec.Code, rec.Body)
		}
	}
	panics := lines.withMessage(t, "panic serving request")
	if len(panics) != 1 || panics[0]["panic_type"] != "*errors.errorString" || panics[0]["method"] != "GET" {
		t.Errorf("panic lines = %v", panics)
	}

	set(http.ErrAbortHandler)
	defer func() {
		if err, _ := recover().(error); !errors.Is(err, http.ErrAbortHandler) {
			t.Errorf("recovered %v, want ErrAbortHandler", err)
		}
	}()
	serve(h, http.MethodGet, "/api/v1/boom")
	t.Error("ErrAbortHandler did not propagate")
}

func TestSecurityHeadersAndHSTSOnlyOverHTTPS(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		public string
		hsts   string
	}{
		{"", ""},
		{"http://observebase.example.com", ""},
		{"https://observebase.example.com", "max-age=31536000"},
	} {
		opts := Options{}
		if tc.public != "" {
			u, _ := url.Parse(tc.public)
			opts.PublicURL = u
		}
		rec := serve(newServer(t, opts), http.MethodGet, "/healthz")
		want := map[string]string{
			"X-Content-Type-Options":    "nosniff",
			"Referrer-Policy":           "strict-origin-when-cross-origin",
			"X-Frame-Options":           "DENY",
			"Strict-Transport-Security": tc.hsts,
		}
		for name, value := range want {
			if got := rec.Header().Get(name); got != value {
				t.Errorf("%q: %s = %q, want %q", tc.public, name, got, value)
			}
		}
	}
}

func TestHealthAndReadiness(t *testing.T) {
	t.Parallel()
	logger, lines := newLogger()
	phase := PhaseReady
	var mu sync.Mutex
	failing := errors.New("db gone")
	h := newServer(t, Options{
		Logger: logger,
		Phase:  func() Phase { mu.Lock(); defer mu.Unlock(); return phase },
		Readiness: []Check{
			{Name: "postgres", Run: func(context.Context) error { return nil }},
			{Name: "queue", Run: func(context.Context) error { return failing }},
		},
	})
	cases := []struct {
		method, path string
		phase        Phase
		status       int
		body         string
	}{
		{http.MethodGet, "/healthz", PhaseReady, 200, `{"status":"ok"}`},
		{http.MethodHead, "/healthz", PhaseReady, 200, `{"status":"ok"}`},
		{http.MethodGet, "/readyz", PhaseProvisioning, 503, `{"status":"unavailable","checks":{"postgres":"ok","queue":"error"},"phase":"provisioning"}`},
		{http.MethodHead, "/readyz", PhaseReady, 503, `{"status":"unavailable","checks":{"postgres":"ok","queue":"error"},"phase":"ready"}`},
		{http.MethodGet, "/readyz", PhaseStopping, 503, `{"status":"stopping","checks":{},"phase":"stopping"}`},
	}
	for _, tc := range cases {
		mu.Lock()
		phase = tc.phase
		mu.Unlock()
		rec := serve(h, tc.method, tc.path)
		if rec.Code != tc.status || rec.Body.String() != tc.body || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s in %s = %d %q cache %q", tc.method, tc.path, tc.phase, rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
		}
	}
	warned := lines.withMessage(t, "readiness check failed")
	if len(warned) != 2 || warned[0]["check"] != "queue" {
		t.Errorf("warnings = %v", warned)
	}

	plain := newServer(t, Options{Readiness: []Check{{Name: "postgres", Run: func(context.Context) error { return nil }}}})
	if rec := serve(plain, http.MethodGet, "/readyz"); rec.Code != 200 || rec.Body.String() != `{"status":"ok","checks":{"postgres":"ok"},"phase":"ready"}` {
		t.Errorf("without phases = %d %s", rec.Code, rec.Body)
	}

	detailed := newServer(t, Options{Readiness: []Check{{Name: "postgres", Run: func(context.Context) error { return nil }}}, ReadyDetails: map[string]string{"row_security": "enforced"}})
	if rec := serve(detailed, http.MethodGet, "/readyz"); rec.Code != 200 || rec.Body.String() != `{"status":"ok","checks":{"postgres":"ok"},"phase":"ready","details":{"row_security":"enforced"}}` {
		t.Errorf("with details = %d %s", rec.Code, rec.Body)
	}
}

type observed struct {
	route, method string
	status        int
}

type fakeMetrics struct {
	mu   sync.Mutex
	seen []observed
}

func (m *fakeMetrics) ObserveRequest(route, method string, status int, _ time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen = append(m.seen, observed{route, method, status})
}

func TestRequestsAreObservedByRouteTemplate(t *testing.T) {
	t.Parallel()
	m := &fakeMetrics{}
	h := newServer(t, Options{Metrics: m, Auth: as(auth.RoleViewer)})
	serve(h, http.MethodGet, "/healthz")
	serve(h, http.MethodPost, "/api/v1/datasources/nope/recheck")
	want := []observed{{"/healthz", "GET", 200}, {"/api/v1/datasources/:uid/recheck", "POST", 404}}
	if !reflect.DeepEqual(m.seen, want) {
		t.Errorf("observed %v, want %v", m.seen, want)
	}
}

func TestNewRefusesAServerWithoutAWorkspace(t *testing.T) {
	t.Parallel()
	opts := testOptions(Options{})
	opts.Workspace = workspace.Workspace{}
	if _, err := New(opts); !errors.Is(err, errNoWorkspace) {
		t.Fatalf("err = %v, want errNoWorkspace", err)
	}
}

func TestNewRefusesAnInvalidTrustedProxy(t *testing.T) {
	t.Parallel()
	_, err := New(testOptions(Options{TrustedProxies: []netip.Prefix{{}}}))
	if err == nil || !strings.HasPrefix(err.Error(), "trust proxies: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestClientAddressComesFromForwardedForOnlyBehindTrustedProxies(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		proxies []netip.Prefix
		want    string
	}{
		{nil, "192.0.2.1"},
		{[]netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}, "203.0.113.9"},
		{[]netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")}, "192.0.2.1"},
	} {
		engine := gin.New()
		if err := trustProxies(engine, tc.proxies); err != nil {
			t.Fatal(err)
		}
		engine.GET("/ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
		if got := serve(engine, http.MethodGet, "/ip", "X-Forwarded-For", "203.0.113.9").Body.String(); got != tc.want {
			t.Errorf("proxies %v: client = %q, want %q", tc.proxies, got, tc.want)
		}
	}
}

type fakeUsage struct {
	counts map[string]int
	err    error
}

func (u fakeUsage) DatasourceUsage(context.Context, auth.Principal) (map[string]int, error) {
	return u.counts, u.err
}

func newRegistry(t *testing.T) *datasource.Registry {
	t.Helper()
	r, err := datasource.NewRegistry(slog.New(slog.DiscardHandler),
		datasource.Instance{UID: "prom", Name: "Prometheus", Datasource: datasource.NewUnavailable("prometheus", nil)},
		datasource.Instance{UID: "vault", Name: "Vault", Datasource: datasource.NewUnavailable("loki", nil), Audience: datasource.AudienceAdmins},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func listed(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var body struct {
		Datasources []struct {
			UID      string `json:"uid"`
			Count    int    `json:"dashboard_count"`
			Audience string `json:"audience"`
			Healthy  bool   `json:"healthy"`
		} `json:"datasources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range body.Datasources {
		out = append(out, d.UID+"/"+strconv.Itoa(d.Count)+"/"+d.Audience+"/"+strconv.FormatBool(d.Healthy))
	}
	return out
}

func TestDatasourceListShowsUsageAndTheAudienceOnlyToAdmins(t *testing.T) {
	t.Parallel()
	registry := newRegistry(t)
	usage := fakeUsage{counts: map[string]int{"prom": 3, "vault": 1}}
	cases := []struct {
		role auth.Role
		want []string
	}{
		{auth.RoleViewer, []string{"prom/3//true"}},
		{auth.RoleAdmin, []string{"prom/3/everyone/true", "vault/1/admins/true"}},
	}
	for _, tc := range cases {
		h := newServer(t, Options{Auth: as(tc.role), Datasources: registry, DatasourceUsage: usage})
		rec := serve(h, http.MethodGet, "/api/v1/datasources")
		if got := listed(t, rec); rec.Code != 200 || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %d %v, want %v", tc.role, rec.Code, got, tc.want)
		}
	}
	if rec := serve(newServer(t, Options{Auth: as(auth.RoleViewer)}), http.MethodGet, "/api/v1/datasources"); rec.Body.String() != `{"datasources":[],"next_cursor":null,"total_count":0}` {
		t.Errorf("without a registry = %s", rec.Body)
	}
	if rec := serve(newServer(t, Options{Datasources: registry}), http.MethodGet, "/api/v1/datasources"); rec.Code != http.StatusForbidden {
		t.Errorf("without a principal = %d", rec.Code)
	}
}

func TestDatasourceListPagesByOffsetAndByCursor(t *testing.T) {
	t.Parallel()
	h := newServer(t, Options{Auth: as(auth.RoleAdmin), Datasources: newRegistry(t)})
	first := decode(t, serve(h, http.MethodGet, "/api/v1/datasources?limit=1"))
	if len(first["datasources"].([]any)) != 1 || first["total_count"] != float64(2) || first["next_cursor"] == nil {
		t.Fatalf("first page = %v", first)
	}
	cursor := first["next_cursor"].(string)
	followed := decode(t, serve(h, http.MethodGet, "/api/v1/datasources?limit=1&cursor="+cursor))
	jumped := decode(t, serve(h, http.MethodGet, "/api/v1/datasources?limit=1&offset=1"))
	if followed["next_cursor"] != nil || followed["total_count"] != float64(2) || !reflect.DeepEqual(followed["datasources"], jumped["datasources"]) {
		t.Errorf("followed %v, jumped %v", followed, jumped)
	}
	if reflect.DeepEqual(first["datasources"], jumped["datasources"]) {
		t.Errorf("the second page repeats the first: %v", first["datasources"])
	}
	past := decode(t, serve(h, http.MethodGet, "/api/v1/datasources?limit=1&offset=5"))
	if len(past["datasources"].([]any)) != 0 || past["total_count"] != float64(2) {
		t.Errorf("past the end = %v", past)
	}
	for _, query := range []string{"limit=0", "limit=251", "offset=-1", "cursor=%25%25", "offset=1&cursor=" + cursor} {
		if rec := serve(h, http.MethodGet, "/api/v1/datasources?"+query); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", query, rec.Code)
		}
	}
}

func TestDatasourceRecheck(t *testing.T) {
	t.Parallel()
	registry := newRegistry(t)
	usage := fakeUsage{counts: map[string]int{"vault": 2}}
	notFound := `{"code":"not_found","error":"datasource not found"}`
	cases := []struct {
		name     string
		role     auth.Role
		registry *datasource.Registry
		uid      string
		status   int
		body     string
	}{
		{"no registry", auth.RoleAdmin, nil, "prom", 404, notFound},
		{"unknown uid", auth.RoleAdmin, registry, "nope", 404, notFound},
		{"hidden from a viewer", auth.RoleViewer, registry, "vault", 404, notFound},
		{"admin", auth.RoleAdmin, registry, "vault", 200, ""},
	}
	for _, tc := range cases {
		h := newServer(t, Options{Auth: as(tc.role), Datasources: tc.registry, DatasourceUsage: usage})
		rec := serve(h, http.MethodPost, "/api/v1/datasources/"+tc.uid+"/recheck")
		if rec.Code != tc.status || (tc.body != "" && rec.Body.String() != tc.body) {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body)
		}
	}
	h := newServer(t, Options{Auth: as(auth.RoleAdmin), Datasources: registry, DatasourceUsage: usage})
	got := decode(t, serve(h, http.MethodPost, "/api/v1/datasources/vault/recheck"))
	if got["uid"] != "vault" || got["dashboard_count"] != 2.0 || got["audience"] != "admins" || got["health_state"] != "healthy" {
		t.Errorf("recheck = %v", got)
	}
}

func TestDatasourceUsageFailures(t *testing.T) {
	t.Parallel()
	registry := newRegistry(t)
	logger, lines := newLogger()
	failing := newServer(t, Options{Logger: logger, Auth: as(auth.RoleViewer), Datasources: registry, DatasourceUsage: fakeUsage{err: errors.New("db down")}})
	for _, req := range [][2]string{{http.MethodGet, "/api/v1/datasources"}, {http.MethodPost, "/api/v1/datasources/prom/recheck"}} {
		rec := serve(failing, req[0], req[1])
		if rec.Code != 500 || rec.Body.String() != `{"code":"internal","error":"internal error"}` {
			t.Errorf("%s %s = %d %s", req[0], req[1], rec.Code, rec.Body)
		}
	}
	if got := lines.withMessage(t, "count dashboards per datasource"); len(got) != 2 || got[0]["level"] != "ERROR" {
		t.Errorf("logged %v", got)
	}

	gone := newServer(t, Options{Auth: as(auth.RoleViewer), Datasources: registry, DatasourceUsage: fakeUsage{err: context.Canceled}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/datasources", nil)
	rec := httptest.NewRecorder()
	gone.ServeHTTP(rec, req)
	if rec.Code != clientgone.Status {
		t.Errorf("client gone status = %d", rec.Code)
	}
}

func TestAGrafanaDashboardAddressRedirectsToItsImport(t *testing.T) {
	t.Parallel()
	const id = "0190a0a0-0000-7000-8000-0000000000aa"
	grafana := Redirects{GrafanaDashboard: func(_ *http.Request, uid string) (string, bool) {
		if uid == "graf uid" {
			return "/d/" + id, true
		}
		return "", false
	}}
	h := newServer(t, Options{Redirects: grafana})
	cases := []struct {
		path     string
		status   int
		location string
	}{
		{"/dashboards/" + id, 503, ""},
		{"/d/graf%20uid", 302, "/d/" + id},
		{"/d/graf%20uid/cpu-usage?orgId=1", 302, "/d/" + id + "/cpu-usage?orgId=1"},
		{"/d/unknown", 503, ""},
		{"/d/" + id, 503, ""},
		{"/d/", 503, ""},
		{"/dashboards", 503, ""},
	}
	for _, tc := range cases {
		rec := serve(h, http.MethodGet, tc.path)
		if rec.Code != tc.status || rec.Header().Get("Location") != tc.location {
			t.Errorf("GET %s = %d %q, want %d %q", tc.path, rec.Code, rec.Header().Get("Location"), tc.status, tc.location)
		}
		if wantNoStore := tc.status == 302; (rec.Header().Get("Cache-Control") == "no-store") != wantNoStore {
			t.Errorf("GET %s cache = %q", tc.path, rec.Header().Get("Cache-Control"))
		}
	}
	if rec := serve(newServer(t, Options{}), http.MethodGet, "/d/graf%20uid"); rec.Code != 503 {
		t.Errorf("without a Grafana lookup = %d", rec.Code)
	}
}

func TestOnlyGetAndHeadResponsesOfAKilobyteAreCompressed(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("secret-ish text ", 100)
	h := newServer(t, Options{Mounts: []Mount{
		{Path: "/big", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, big)
		})},
		{Path: "/small", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, big[:compressMinBytes-1])
		})},
		{Path: "/stream", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, big)
		})},
	}})
	cases := []struct {
		method, path string
		gzipped      bool
	}{
		{http.MethodGet, "/big", true},
		{http.MethodPost, "/big", false},
		{http.MethodPut, "/big", false},
		{http.MethodGet, "/small", false},
		{http.MethodGet, "/stream", false},
	}
	for _, tc := range cases {
		rec := serve(h, tc.method, tc.path, "Accept-Encoding", "gzip")
		if got := rec.Header().Get("Content-Encoding") == "gzip"; got != tc.gzipped {
			t.Errorf("%s %s gzipped = %v", tc.method, tc.path, got)
			continue
		}
		body := rec.Body.String()
		if tc.gzipped {
			zr, err := gzip.NewReader(rec.Body)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(zr)
			body = string(raw)
		}
		if !strings.HasPrefix(big, body) || body == "" {
			t.Errorf("%s %s body = %q", tc.method, tc.path, body)
		}
	}
}

func TestPublicRoutesAreNeverStored(t *testing.T) {
	t.Parallel()
	h := newServer(t, Options{Public: []PublicRegistrar{publicFunc(func(g *gin.RouterGroup) { g.GET("/:token", ok) })}})
	if rec := serve(h, http.MethodGet, "/api/v1/public/abc"); rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("public = %d cache %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestPublicRoutesRunAfterThePublicWorkspaceMiddleware(t *testing.T) {
	t.Parallel()
	linked := workspace.Workspace{ID: uuid.New()}
	var seen workspace.Workspace
	h := newServer(t, Options{
		PublicWorkspace: func(c *gin.Context) {
			c.Request = c.Request.WithContext(workspace.With(c.Request.Context(), linked))
			c.Next()
		},
		Public: []PublicRegistrar{publicFunc(func(g *gin.RouterGroup) {
			g.GET("/:token", func(c *gin.Context) {
				seen, _ = workspace.From(c.Request.Context())
				c.Status(http.StatusOK)
			})
		})},
	})
	if rec := serve(h, http.MethodGet, "/api/v1/public/abc"); rec.Code != 200 || seen != linked {
		t.Errorf("public = %d in workspace %v, want the link's %v", rec.Code, seen, linked)
	}
}

func TestPhasesMoveOnlyAlongTheMachine(t *testing.T) {
	t.Parallel()
	logger, lines := newLogger()
	p := StartPhases(logger, slog.String("version", "1.2.3"))
	steps := []struct {
		next Phase
		want Phase
	}{
		{PhaseMigrating, PhaseMigrating},
		{PhaseReady, PhaseMigrating},
		{PhaseProvisioning, PhaseProvisioning},
		{PhaseReady, PhaseReady},
		{PhaseBooting, PhaseReady},
		{PhaseStopping, PhaseStopping},
		{PhaseStopped, PhaseStopped},
		{PhaseStopping, PhaseStopped},
	}
	for _, s := range steps {
		p.Enter(s.next)
		if got := p.Current(); got != s.want {
			t.Errorf("Enter(%s) left %s, want %s", s.next, got, s.want)
		}
	}
	var got []string
	for _, e := range lines.entries(t) {
		got = append(got, e["msg"].(string)+"|"+e["phase"].(string)+"|"+fmt.Sprint(e["refused_phase"]))
	}
	want := []string{
		"starting observebase-server|booting|<nil>",
		"migrating database|migrating|<nil>",
		"server phase move refused|migrating|ready",
		"provisioning|provisioning|<nil>",
		"listening|ready|<nil>",
		"server phase move refused|ready|booting",
		"shutting down|stopping|<nil>",
		"server stopped|stopped|<nil>",
		"server phase move refused|stopped|stopping",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines = %q", got)
	}
	if first := lines.entries(t)[0]; first["version"] != "1.2.3" {
		t.Errorf("boot line = %v", first)
	}

	early := StartPhases(slog.New(slog.DiscardHandler))
	if early.Enter(PhaseStopped); early.Current() != PhaseStopped {
		t.Errorf("exit while booting left %s", early.Current())
	}
	if want := []string{"booting", "migrating", "provisioning", "ready", "stopping", "stopped"}; !reflect.DeepEqual(PhaseNames(), want) {
		t.Errorf("PhaseNames = %v", PhaseNames())
	}
}

func TestARequestRunsInThePickedWorkspaceOrTheFixedOne(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	fixed, picked := workspace.Default(), workspace.Workspace{ID: uuid.New()}
	for _, c := range []struct {
		pick func(*gin.Context) workspace.Workspace
		want workspace.Workspace
	}{
		{nil, fixed},
		{func(*gin.Context) workspace.Workspace { return picked }, picked},
	} {
		var got workspace.Workspace
		r := gin.New()
		r.Use(inWorkspace(fixed, c.pick))
		r.GET("/", func(ctx *gin.Context) { got, _ = workspace.From(ctx.Request.Context()) })
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if got != c.want {
			t.Errorf("request ran in %v, want %v", got.ID, c.want.ID)
		}
	}
}
