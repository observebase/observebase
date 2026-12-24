package observations_test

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

type freezer struct {
	mu    sync.Mutex
	err   error
	data  json.RawMessage
	calls []string
}

func (f *freezer) Freeze(_ context.Context, by auth.Principal, d *spec.Dashboard, panelID string, from, to time.Time) (observations.Frozen, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, by.Name+":"+d.Title+":"+panelID)
	if f.err != nil {
		return observations.Frozen{}, f.err
	}
	data := f.data
	if data == nil {
		data = json.RawMessage(`{"frames":[{"name":"up","points":[[1,2]]}]}`)
	}
	return observations.Frozen{Data: data, Datasources: []string{"extra"}}, nil
}

func (f *freezer) fail(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

type checker struct {
	mu    sync.Mutex
	err   error
	calls int
}

func (c *checker) CheckPanel(context.Context, auth.Principal, observations.PanelBody, *time.Time, *time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return c.err
}

type world struct {
	db      *dbtest.Database
	access  *folders.Access
	dash    *dashboards.Service
	notes   *annotations.Service
	svc     *observations.Service
	freezer *freezer
	checker *checker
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
	w := &world{db: d, access: access, logs: logs, freezer: &freezer{}, checker: &checker{}}
	w.dash = dashboards.New(d.DB, queryproxy.NewRunner(registry, slog.New(slog.DiscardHandler)), access, slog.New(slog.DiscardHandler))
	w.notes = annotations.New(d.DB, access)
	w.svc = observations.New(d.DB, access, w.freezer, links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false), logger,
		observations.WithOutputs(w.dash, w.notes), observations.WithPlacement(w.dash.Placement()))
	w.general = w.uuid(t, `SELECT general_folder_id()`)
	w.api = newClient(func(api auth.Routes) {
		observations.NewHandler(w.svc, logger, observations.WithPanelChecker(w.checker)).Register(api)
		observations.NewRCAHandler(w.svc, logger).Register(api)
	})
	return w
}

func (w *world) uuid(t *testing.T, query string, args ...any) pgtype.UUID {
	t.Helper()
	var raw string
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&raw); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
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

func (w *world) key(t *testing.T, name string, role auth.Role) auth.Principal {
	t.Helper()
	row, err := w.db.Queries().CreateServiceAccount(t.Context(), dbsqlc.CreateServiceAccountParams{Name: name, Role: string(role)})
	if err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{Kind: auth.KindServiceAccount, ID: row.ID.String(), Name: name, Role: role}
	w.api.as(name, p)
	return p
}

func textSpec(title string) []byte {
	return []byte(`{"specVersion":"0","title":"` + title + `","time":{"from":"now-1h","to":"now"},"panels":[{"id":"note","type":"text","gridPos":{"x":0,"y":0,"w":12,"h":4},"content":"hello"}]}`)
}

func (w *world) dashboard(t *testing.T, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	d, _, err := w.dash.Create(ctxAs(t, by), by, folder, textSpec(title), "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.ParseUUID(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (w *world) run(t *testing.T, by auth.Principal, dashboard any, prompt string) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, base_version, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, CASE WHEN $1::uuid IS NULL THEN 'ask' ELSE 'revise' END, CASE WHEN $1::uuid IS NULL THEN 'ask' ELSE 'apply' END,
			jsonb_build_object('prompt', $2::text), CASE WHEN $1::uuid IS NOT NULL THEN 1 END, $3, $4, $5, 'user') RETURNING id`, dashboard, prompt, string(by.Kind), by.ID, by.Name)
}

func (w *world) chatOf(t *testing.T, run pgtype.UUID) {
	t.Helper()
	w.db.Exec(t, `INSERT INTO conversations (workspace_id, id, subject_kind, visibility, owner_kind, owner_id) SELECT workspace_id, id, 'home', 'private', 'user', requested_by_id FROM runs WHERE id = $1`, run)
	w.db.Exec(t, `INSERT INTO messages (workspace_id, id, conversation_id, author_kind, author_id, author_name, body)
		SELECT workspace_id, id, id, requested_by_kind, requested_by_id, requested_by_name, input->>'prompt' FROM runs WHERE id = $1`, run)
	w.db.Exec(t, `UPDATE runs SET conversation_id = id, message_id = id, input = input - 'prompt' WHERE id = $1`, run)
}

func (w *world) runOn(t *testing.T, run pgtype.UUID, observation any) {
	t.Helper()
	w.db.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, body)
		SELECT workspace_id, id, (SELECT coalesce(max(o.seq), 0) + 1 FROM run_outputs o WHERE o.run_id = $1), 'block', 'observation', $2::uuid, '{}' FROM runs WHERE id = $1`, run, observation)
	w.db.Exec(t, `UPDATE runs SET observation_id = coalesce(observation_id, $2) WHERE id = $1`, run, observation)
}

func ctxAs(t *testing.T, p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(t.Context(), p), datasource.Access{By: p})
}

func (w *world) create(t *testing.T, by auth.Principal, folder pgtype.UUID, title string, blocks ...observations.BlockInput) observations.Observation {
	t.Helper()
	o, err := w.svc.Create(ctxAs(t, by), by, observations.CreateInput{FolderID: folder, Title: title, Blocks: blocks})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func id(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	parsed, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func textBlock(markdown string) observations.BlockInput {
	body, _ := json.Marshal(map[string]string{"markdown": markdown})
	return observations.BlockInput{Kind: observations.KindText, Body: body}
}

const errorsPanel = `{"type":"timeseries","title":"Errors","datasource":"prom","queries":[{"query":"vector(1)"}]}`

func panelBlock(panel string) observations.BlockInput {
	return observations.BlockInput{Kind: observations.KindPanel, Body: json.RawMessage(`{"panel":` + panel + `}`)}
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

func (c *client) do(t *testing.T, as, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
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
