package answers_test

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/answers"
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
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/internal/tctest"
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

var (
	from = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	to   = time.Date(2026, 11, 20, 11, 0, 0, 0, time.UTC)
)

type freezer struct{}

func (freezer) Freeze(context.Context, auth.Principal, *spec.Dashboard, string, time.Time, time.Time) (observations.Frozen, error) {
	return observations.Frozen{Data: json.RawMessage(`{"frames":[]}`)}, nil
}

type world struct {
	db      *dbtest.Database
	access  *folders.Access
	dash    *dashboards.Service
	obs     *observations.Service
	svc     *answers.Service
	logs    *logtest.Capture
	api     *client
	general pgtype.UUID
}

func newWorld(t *testing.T) *world {
	t.Helper()
	d := dbtest.New(t)
	prom, err := prometheus.New(prometheus.Options{URL: promURL})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := datasource.NewRegistry(slog.New(slog.DiscardHandler), datasource.Instance{UID: "prom", Name: "Prometheus", Datasource: prom})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	logger, logs := logtest.New()
	access := folders.NewAccess(d.DB)
	w := &world{db: d, access: access, logs: logs}
	w.dash = dashboards.New(d.DB, queryproxy.NewRunner(registry, slog.New(slog.DiscardHandler)), access, slog.New(slog.DiscardHandler))
	w.obs = observations.New(d.DB, access, freezer{}, links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false), logger,
		observations.WithOutputs(w.dash, annotations.New(d.DB, access)), observations.WithPlacement(w.dash.Placement()))
	w.svc, err = answers.New(d.DB, access, w.dash, w.obs, logger)
	if err != nil {
		t.Fatal(err)
	}
	w.svc.ResolveExistingWith(search.New(d.DB, access, links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false)))
	w.general = w.uuid(t, `SELECT general_folder_id()`)
	w.api = newClient(func(api auth.Routes) {
		answers.NewHandler(w.svc, func(_ context.Context, f answers.Answer) string {
			if !f.Saved() {
				return ""
			}
			return "https://observebase.example.com/o/" + f.ObservationID
		}, logger).Register(api)
	})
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

func (w *world) text(t *testing.T, query string, args ...any) string {
	t.Helper()
	var s string
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

func (w *world) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := w.db.SQLDB(t).ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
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

func (w *world) superuser(t *testing.T, name string) auth.Principal {
	t.Helper()
	p := w.user(t, name, auth.RoleAdmin)
	w.db.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, p.ID)
	p.Role, p.InstallSuperuser, p.ManagesInstall = auth.RoleSuperuser, true, true
	w.api.as(name, p)
	return p
}

func (w *world) dashboard(t *testing.T, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	raw := `{"specVersion":"0","title":"` + title + `","time":{"from":"now-1h","to":"now"},"panels":[{"id":"note","type":"text","gridPos":{"x":0,"y":0,"w":12,"h":4},"content":"hello"}]}`
	d, _, err := w.dash.Create(ctxAs(t, by), by, folder, []byte(raw), "")
	if err != nil {
		t.Fatal(err)
	}
	return id(t, d.ID)
}

func (w *world) run(t *testing.T, by auth.Principal, dashboard any) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, base_version, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, CASE WHEN $1::uuid IS NULL THEN 'ask' ELSE 'revise' END, CASE WHEN $1::uuid IS NULL THEN 'ask' ELSE 'apply' END,
			'{"prompt": "why"}', CASE WHEN $1::uuid IS NOT NULL THEN 1 END, $2, $3, $4, 'user') RETURNING id`,
		dashboard, string(by.Kind), by.ID, by.Name)
}

func (w *world) chatRun(t *testing.T, by auth.Principal) pgtype.UUID {
	t.Helper()
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'private', 'user', $1) RETURNING id`, by.ID)
	run := w.run(t, by, nil)
	w.exec(t, `INSERT INTO messages (id, workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ($1, '00000000-0000-0000-0000-000000000001', $2, $3, $4, $5, 'why')`, run, chat, string(by.Kind), by.ID, by.Name)
	w.exec(t, `UPDATE runs SET conversation_id = $1, message_id = $2, input = input - 'prompt', state = 'succeeded' WHERE id = $2`, chat, run)
	return run
}

func (w *world) observation(t *testing.T, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	o, err := w.obs.Create(ctxAs(t, by), by, observations.CreateInput{FolderID: folder, Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return id(t, o.ID)
}

func (w *world) save(t *testing.T, by auth.Principal, in answers.SaveInput) answers.Answer {
	t.Helper()
	if in.Title == "" {
		in.Title = "Checkout errors"
	}
	if in.Markdown == "" {
		in.Markdown = "The checkout pod ran out of memory."
	}
	if in.From.IsZero() {
		in.From, in.To = from, to
	}
	f, existed, err := w.svc.Save(ctxAs(t, by), by, in)
	if err != nil {
		t.Fatal(err)
	}
	if existed {
		t.Fatal("the save found an earlier answer")
	}
	return f
}

func evidence(t *testing.T, n int) []spec.Panel {
	t.Helper()
	raw := make([]json.RawMessage, n)
	for i := range raw {
		raw[i] = json.RawMessage(fmt.Sprintf(`{"type":"timeseries","title":"Errors %d","datasource":"prom","queries":[{"query":"vector(%d)"}]}`, i+1, i+1))
	}
	d, err := answers.EvidenceSpecWith("e", from, to, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d.Panels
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

func newClient(register func(auth.Routes)) *client {
	c := &client{engine: gin.New(), users: map[string]auth.Principal{}}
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

func (c *client) do(t *testing.T, as, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if method != "GET" {
		r = strings.NewReader("")
	}
	req := httptest.NewRequestWithContext(t.Context(), method, target, r)
	req.Header.Set("X-As", as)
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
