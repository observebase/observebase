package stars

import (
	"context"
	"encoding/json"
	"errors"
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

func newEnv(t *testing.T, requireView func(*folders.Access) gin.HandlerFunc) *env {
	d := dbtest.New(t)
	access := folders.NewAccess(d.DB)
	e := &env{d: d, service: New(d.DB, access), engine: gin.New(), users: map[string]auth.Principal{}}
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.users[c.GetHeader("X-As")]))
	})
	NewHandler(e.service, requireView(access), slog.Default()).Register(auth.NewRoutes(group))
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

func (e *env) user(t *testing.T, name string, kind auth.PrincipalKind) auth.Principal {
	id := scalar[string](t, e.d, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'viewer' FROM u) SELECT id::text FROM u`, name)
	p := auth.Principal{Kind: kind, ID: id, Name: name, Role: auth.RoleViewer}
	e.users[name] = p
	return p
}

func (e *env) dashboard(t *testing.T, title string, folder any) pgtype.UUID {
	id, err := db.ParseUUID(scalar[string](t, e.d, `INSERT INTO dashboards (workspace_id, title, folder_id, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ('00000000-0000-0000-0000-000000000001', $1, coalesce($2::uuid, general_folder_id()), 1, 'user', gen_random_uuid(), 'Seed', 'direct') RETURNING id::text`, title, folder))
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

func TestAStarredDashboardIsListedOnlyWhileItsFolderIsVisible(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(a *folders.Access) gin.HandlerFunc { return a.RequireDashboard(folders.NeedView) })
	vic := e.user(t, "Vic", auth.KindUser)
	e.user(t, "Other", auth.KindUser)
	cpu := e.dashboard(t, "CPU", nil)
	mem := e.dashboard(t, "Memory", nil)
	for _, id := range []pgtype.UUID{cpu, mem, mem} {
		if rec := e.do("Vic", http.MethodPut, "/api/v1/dashboards/"+id.String()+"/star"); rec.Code != http.StatusNoContent {
			t.Fatalf("star: %d %s", rec.Code, rec.Body)
		}
	}
	rec := e.do("Vic", http.MethodGet, "/api/v1/stars")
	var list listJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 2 {
		t.Fatalf("list: %s", rec.Body)
	}
	general := scalar[string](t, e.d, `SELECT id::text FROM folders WHERE general`)
	if got := list.Items[1]; got.ID != cpu.String() || got.Title != "CPU" || got.FolderID != general || got.FolderTitle != "General" || got.StarredAt == "" {
		t.Errorf("oldest star = %+v", got)
	}
	wantBody(t, e.do("Other", http.MethodGet, "/api/v1/stars"), 200, `{"items":[]}`)

	foldertest.Move(t, e.d, mem, foldertest.Restricted(t, e.d, "Hidden", "nobody"))
	stars, err := e.service.List(t.Context(), vic)
	if err != nil || len(stars) != 1 || stars[0].DashboardID != cpu.String() {
		t.Errorf("after the move: %+v, %v", stars, err)
	}
	wantBody(t, e.do("Vic", http.MethodPut, "/api/v1/dashboards/"+mem.String()+"/star"), 404, `{"error":"dashboard not found","code":"not_found"}`)
	wantBody(t, e.do("Vic", http.MethodPut, "/api/v1/dashboards/0190a000-0000-7000-8000-00000000abcd/star"), 404, `{"error":"dashboard not found","code":"not_found"}`)
	if rec := e.do("Vic", http.MethodDelete, "/api/v1/dashboards/"+cpu.String()+"/star"); rec.Code != http.StatusNoContent {
		t.Fatalf("unstar: %d", rec.Code)
	}
	wantBody(t, e.do("Vic", http.MethodGet, "/api/v1/stars"), 200, `{"items":[]}`)
	if n := scalar[int](t, e.d, `SELECT count(*)::int FROM user_bookmarks WHERE kind = 'star'`); n != 1 {
		t.Errorf("%d star rows remain, want the hidden one", n)
	}
}

func TestAKeyCannotStar(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(a *folders.Access) gin.HandlerFunc { return a.RequireDashboard(folders.NeedView) })
	e.users["key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: "0190a000-0000-7000-8000-000000000001", Role: auth.RoleAdmin}
	cpu := e.dashboard(t, "CPU", nil)
	refused := `{"error":"` + sessionRequiredMessage + `","code":"user_session_required"}`
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		wantBody(t, e.do("key", method, "/api/v1/dashboards/"+cpu.String()+"/star"), 403, refused)
	}
	wantBody(t, e.do("key", http.MethodGet, "/api/v1/stars"), 403, refused)
}

func TestStarringADashboardDeletedMeanwhileAnswers404(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(*folders.Access) gin.HandlerFunc { return func(c *gin.Context) { c.Next() } })
	vic := e.user(t, "Vic", auth.KindUser)
	unknown := "0190a000-0000-7000-8000-00000000abcd"
	wantBody(t, e.do("Vic", http.MethodPut, "/api/v1/dashboards/"+unknown+"/star"), 404, `{"error":"dashboard not found","code":"not_found"}`)
	wantBody(t, e.do("Vic", http.MethodPut, "/api/v1/dashboards/nope/star"), 400, `{"error":"id must be a UUID","code":"invalid_request"}`)
	wantBody(t, e.do("Vic", http.MethodDelete, "/api/v1/dashboards/nope/star"), 400, `{"error":"id must be a UUID","code":"invalid_request"}`)
	broken := auth.Principal{Kind: auth.KindUser, ID: "x"}
	if err := e.service.Star(t.Context(), broken, pgtype.UUID{}); err == nil {
		t.Error("a malformed user id stars")
	}
	if err := e.service.Unstar(t.Context(), broken, pgtype.UUID{}); err == nil {
		t.Error("a malformed user id unstars")
	}
	if _, err := e.service.List(t.Context(), broken); err == nil {
		t.Error("a malformed user id lists")
	}
	e.d.Exec(t, `ALTER TABLE user_bookmarks RENAME TO gone`)
	internal := `{"error":"internal error","code":"internal"}`
	wantBody(t, e.do("Vic", http.MethodPut, "/api/v1/dashboards/"+unknown+"/star"), 500, internal)
	wantBody(t, e.do("Vic", http.MethodDelete, "/api/v1/dashboards/"+unknown+"/star"), 500, internal)
	wantBody(t, e.do("Vic", http.MethodGet, "/api/v1/stars"), 500, internal)
	e.d.Exec(t, `ALTER TABLE folders RENAME TO gone_folders`)
	if _, err := e.service.List(t.Context(), vic); errors.Is(err, ErrNotFound) || err == nil {
		t.Errorf("a failing level read: %v", err)
	}
}
