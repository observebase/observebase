package viewers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	d       *dbtest.Database
	service *Service
	engine  *gin.Engine
	users   map[string]auth.Principal
}

func newEnv(t *testing.T) *env {
	d := dbtest.New(t)
	e := &env{d: d, service: New(d.DB), engine: gin.New(), users: map[string]auth.Principal{}}
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.users[c.GetHeader("X-As")]))
	})
	NewHandler(e.service, folders.NewAccess(d.DB), slog.Default()).Register(auth.NewRoutes(group))
	return e
}

func scalar[T any](t *testing.T, d *dbtest.Database, query string, args ...any) T {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), d.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var v T
	if err := conn.QueryRow(t.Context(), query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (e *env) user(t *testing.T, name, display string) auth.Principal {
	id := scalar[string](t, e.d, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', $1, lower($1) || '@example.com', $2) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'viewer' FROM u) SELECT id::text FROM u`, name, display)
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: auth.RoleViewer}
	e.users[name] = p
	return p
}

func (e *env) dashboard(t *testing.T) pgtype.UUID {
	id, err := db.ParseUUID(scalar[string](t, e.d, `INSERT INTO dashboards (workspace_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ('00000000-0000-0000-0000-000000000001', 'CPU', 1, 'user', gen_random_uuid(), 'Seed', 'direct') RETURNING id::text`))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) do(as, method, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func wantBody(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status {
		t.Fatalf("%d %s, want %d", rec.Code, rec.Body, status)
	}
	_ = json.Unmarshal([]byte(body), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s\nwant %s", rec.Body, body)
	}
}

func TestEachViewerSeesTheOthersOnADashboardByName(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.user(t, "Bob", "")
	ann := e.user(t, "Ann", "Ann Lee")
	e.user(t, "Late", "Late")
	dash := e.dashboard(t)
	path := "/api/v1/dashboards/" + dash.String() + "/viewers"
	wantBody(t, e.do("Ann", http.MethodPost, path), 200, `{"viewers":[]}`)
	wantBody(t, e.do("Bob", http.MethodPost, path), 200, `{"viewers":[{"id":"`+ann.ID+`","name":"Ann Lee"}]}`)
	wantBody(t, e.do("Ann", http.MethodGet, path), 200, `{"viewers":[{"id":"`+bob.ID+`","name":"bob@example.com"}]}`)
	wantBody(t, e.do("Late", http.MethodGet, path), 200, `{"viewers":[{"id":"`+ann.ID+`","name":"Ann Lee"},{"id":"`+bob.ID+`","name":"bob@example.com"}]}`)

	e.d.Exec(t, `UPDATE dashboard_views SET last_viewed_at = now() - interval '2 hours' WHERE user_id = $1`, bob.ID)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: bob.ID, Role: auth.RoleAdmin}
	if err := e.service.Record(t.Context(), key, dash); err != nil {
		t.Fatal(err)
	}
	others, err := e.service.Others(t.Context(), key, dash)
	if err != nil || !reflect.DeepEqual(others, []Viewer{{ID: ann.ID, Name: "Ann Lee"}}) {
		t.Errorf("a key sees %+v, %v; a stale viewer stays or a key is recorded", others, err)
	}
	if err := e.service.Record(t.Context(), ann, dash); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](t, e.d, `SELECT count(*)::int FROM dashboard_views`); n != 2 {
		t.Errorf("%d view rows, want one for each user and day however often they report in", n)
	}
	if err := e.service.Record(t.Context(), ann, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}); err != nil {
		t.Errorf("a viewer of a deleted dashboard: %v", err)
	}
	if err := e.service.Record(t.Context(), auth.Principal{Kind: auth.KindUser, ID: "x"}, dash); err == nil {
		t.Error("a malformed viewer id is recorded")
	}
}

func TestOthersStopsAtFiftyViewers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dash := e.dashboard(t)
	e.d.Exec(t, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) SELECT 'test', 'u' || n, 'u' || n || '@example.com', 'U' || lpad(n::text, 2, '0') FROM generate_series(1, 52) n RETURNING id)
INSERT INTO dashboard_views (workspace_id, dashboard_id, user_id) SELECT '00000000-0000-0000-0000-000000000001', $1, id FROM u`, dash)
	first := auth.Principal{Kind: auth.KindUser, ID: scalar[string](t, e.d, `SELECT id::text FROM users WHERE name = 'U01'`)}
	others, err := e.service.Others(t.Context(), first, dash)
	if err != nil || len(others) != 50 || others[0].Name != "U02" || others[49].Name != "U51" {
		t.Errorf("others = %d, first %+v, %v", len(others), others[0], err)
	}
}

func TestViewersOfAHiddenDashboardAnswerNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user(t, "Vic", "Vic")
	dash := e.dashboard(t)
	notFound := `{"error":"dashboard not found","code":"not_found"}`
	foldertest.Move(t, e.d, dash, foldertest.Restricted(t, e.d, "Hidden", "nobody"))
	for _, id := range []string{dash.String(), "0190a000-0000-7000-8000-00000000abcd"} {
		wantBody(t, e.do("Vic", http.MethodGet, "/api/v1/dashboards/"+id+"/viewers"), 404, notFound)
		wantBody(t, e.do("Vic", http.MethodPost, "/api/v1/dashboards/"+id+"/viewers"), 404, notFound)
	}
	foldertest.Move(t, e.d, dash, scalarUUID(t, e.d, `SELECT id FROM folders WHERE general`))
	e.d.Exec(t, `ALTER TABLE dashboard_views RENAME TO gone`)
	internal := `{"error":"internal error","code":"internal"}`
	wantBody(t, e.do("Vic", http.MethodPost, "/api/v1/dashboards/"+dash.String()+"/viewers"), 500, internal)
	wantBody(t, e.do("Vic", http.MethodGet, "/api/v1/dashboards/"+dash.String()+"/viewers"), 500, internal)
}

func scalarUUID(t *testing.T, d *dbtest.Database, query string) pgtype.UUID {
	return scalar[pgtype.UUID](t, d, query)
}
