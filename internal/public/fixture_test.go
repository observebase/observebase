package public_test

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/prometheus"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

const prometheusImage = "prom/prometheus:v3.15.0@sha256:efd719c99d83b060d9daefdcf00360461adf279f45ef5391f8d111892118753e"

var promURL string

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	flag.Parse()
	if testing.Short() {
		os.Exit(dbtest.Main(m))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	prom, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        prometheusImage,
				ExposedPorts: []string{"9090/tcp"},
				WaitingFor:   wait.ForHTTP("/-/ready").WithPort("9090/tcp"),
			},
			Started: true,
		})
	})
	if err == nil {
		promURL, err = prom.PortEndpoint(ctx, "9090/tcp", "http")
	}
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start prometheus:", err)
		_ = testcontainers.TerminateContainer(prom)
		os.Exit(1)
	}
	code := dbtest.Main(m)
	_ = testcontainers.TerminateContainer(prom)
	os.Exit(code)
}

const unknownID = "0190a5c0-0000-7000-8000-00000000abcd"

type freezer struct{}

func (freezer) Freeze(_ context.Context, _ auth.Principal, d *spec.Dashboard, _ string, _, _ time.Time) (observations.Frozen, error) {
	return observations.Frozen{Data: json.RawMessage(`{"frames":[{"name":"up"}]}`), UserScoped: d.Title == "Scoped"}, nil
}

type options struct {
	mu    sync.Mutex
	calls []string
}

func (o *options) VariableOptions(_ context.Context, _ pgtype.UUID, version int, _ *spec.Dashboard, name string, earlier map[string][]string) ([]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, fmt.Sprintf("%s@%d:%v", name, version, earlier))
	if name == "broken" {
		return nil, errors.New("upstream said no at https://secret.example.com")
	}
	return []string{"prod", "staging"}, nil
}

type world struct {
	db      *dbtest.Database
	access  *folders.Access
	dash    *dashboards.Service
	obs     *observations.Service
	links   *public.Service
	options *options
	logs    *logtest.Capture
	api     *client
	general pgtype.UUID
}

func newWorld(t *testing.T, alsoServed ...workspace.Workspace) *world {
	t.Helper()
	d := dbtest.New(t)
	prom, err := prometheus.New(prometheus.Options{URL: promURL})
	if err != nil {
		t.Fatal(err)
	}
	audit, err := prometheus.New(prometheus.Options{URL: promURL})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := datasource.NewRegistry(slog.New(slog.DiscardHandler),
		datasource.Instance{UID: "prom", Name: "Prometheus", Datasource: prom},
		datasource.Instance{UID: "audit", Name: "Audit", Datasource: audit, Audience: datasource.AudienceAdmins})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	logger, logs := logtest.New()
	access := folders.NewAccess(d.DB)
	w := &world{db: d, access: access, logs: logs, options: &options{}}
	w.dash = dashboards.New(d.DB, queryproxy.NewRunner(registry, slog.New(slog.DiscardHandler)), access, slog.New(slog.DiscardHandler))
	served := workspace.NewServed()
	served.Serve(workspace.Default(), "default")
	for i, also := range alsoServed {
		served.Serve(also, "also-"+strconv.Itoa(i))
	}
	base := links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, served, false)
	w.obs = observations.New(d.DB, access, freezer{}, base, logger,
		observations.WithOutputs(w.dash, annotations.New(d.DB, access)), observations.WithPlacement(w.dash.Placement()))
	w.links = public.New(d.DB, access, w.dash, registry, base, logger,
		public.WithRCAs(w.obs), public.WithVariableOptions(w.options))
	w.general = w.uuid(t, `SELECT general_folder_id()`)
	handler := public.NewHandler(w.links, access, served, logger)
	w.api = newClient(handler.Register, handler.RegisterPublic, namedBy(served), handler.InLinkWorkspace)
	return w
}

func (w *world) uuid(t *testing.T, query string, args ...any) pgtype.UUID {
	t.Helper()
	var raw string
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&raw); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return id(t, raw)
}

func (w *world) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (w *world) user(t *testing.T, name string, role auth.Role, groups ...string) auth.Principal {
	t.Helper()
	row, err := w.db.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: name + "@example.com", Name: name, Groups: groups})
	if err != nil {
		t.Fatal(err)
	}
	w.db.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2) ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Email: row.Email, Name: name, Role: role, Groups: groups}
	w.api.as(name, p)
	return p
}

func (w *world) managedBy(t *testing.T, title, group string) pgtype.UUID {
	t.Helper()
	folder, err := w.db.Queries().CreateFolder(t.Context(), dbsqlc.CreateFolderParams{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	err = w.db.Queries().InsertFolderPermission(t.Context(), dbsqlc.InsertFolderPermissionParams{FolderID: folder.ID, GroupName: pgtype.Text{String: group, Valid: true}, Level: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	return folder.ID
}

const boardSpec = `{"specVersion":"0","title":"Shop","tags":["team"],"links":[{"title":"Runbook","url":"https://runbook.example.com"}],
	"time":{"from":"now-1h","to":"now"},
	"variables":[{"name":"env","type":"custom","options":["prod","staging"],"multi":true,"includeAll":true},{"name":"broken","type":"custom","options":["x"]}],
	"panels":[{"id":"errors","type":"timeseries","title":"Errors","datasource":"prom","gridPos":{"x":0,"y":0,"w":12,"h":8},"queries":[{"query":"vector(1)"}]}]}`

func (w *world) dashboard(t *testing.T, by auth.Principal, folder pgtype.UUID, raw string) pgtype.UUID {
	t.Helper()
	d, _, err := w.dash.Create(ctxAs(t, by), by, folder, []byte(raw), "")
	if err != nil {
		t.Fatal(err)
	}
	return id(t, d.ID)
}

func ctxAs(t *testing.T, p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(t.Context(), p), datasource.Access{By: p})
}

func id(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	parsed, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

type client struct {
	engine *gin.Engine
	mu     sync.Mutex
	users  map[string]auth.Principal
}

func namedBy(served *workspace.Served) gin.HandlerFunc {
	return func(g *gin.Context) {
		slug := g.GetHeader(namedHeader)
		if slug == "" {
			return
		}
		w, ok := served.BySlug(slug)
		if !ok {
			w = workspace.Nowhere()
		}
		g.Request = g.Request.WithContext(workspace.WithNamed(g.Request.Context(), workspace.Name{Slug: slug, Workspace: w}))
	}
}

const namedHeader = "X-Named-Workspace"

func newClient(register func(auth.Routes), registerPublic func(*gin.RouterGroup), inLinkWorkspace ...gin.HandlerFunc) *client {
	c := &client{engine: gin.New(), users: map[string]auth.Principal{}}
	registerPublic(c.engine.Group("/api/v1/public", inLinkWorkspace...))
	c.engine.Use(func(g *gin.Context) {
		c.mu.Lock()
		p, ok := c.users[g.GetHeader("X-As")]
		c.mu.Unlock()
		if ok {
			g.Request = g.Request.WithContext(datasource.WithAccess(auth.WithPrincipal(g.Request.Context(), p), datasource.Access{By: p}))
		}
	})
	register(auth.NewRoutes(c.engine.Group("/api/v1")))
	return c
}

func (c *client) as(name string, p auth.Principal) {
	c.mu.Lock()
	c.users[name] = p
	c.mu.Unlock()
}

func (c *client) do(t *testing.T, as, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, target, r)
	req.Header.Set("X-As", as)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	c.engine.ServeHTTP(rec, req)
	return rec
}

func (c *client) getIn(t *testing.T, slug, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	req.Header.Set(namedHeader, slug)
	rec := httptest.NewRecorder()
	c.engine.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return v
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	got := decode[map[string]any](t, rec)
	if rec.Code != status || got["code"] != code || (message != "" && got["error"] != message) {
		t.Errorf("got %d %s, want %d %s %q", rec.Code, rec.Body, status, code, message)
	}
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("got %d %s, want %d", rec.Code, rec.Body, status)
	}
}
