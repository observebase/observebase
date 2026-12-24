package annotations_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/queryproxy"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type world struct {
	db      *dbtest.Database
	access  *folders.Access
	dash    *dashboards.Service
	general pgtype.UUID
}

func newWorld(t *testing.T) *world {
	t.Helper()
	d := dbtest.New(t)
	registry, err := datasource.NewRegistry(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(d.DB)
	w := &world{db: d, access: access, dash: dashboards.New(d.DB, queryproxy.NewRunner(registry, slog.New(slog.DiscardHandler)), access, slog.New(slog.DiscardHandler))}
	w.general = w.uuid(t, `SELECT general_folder_id()`)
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

func (w *world) user(t *testing.T, name string, role auth.Role, groups ...string) auth.Principal {
	t.Helper()
	row, err := w.db.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: name + "@example.com", Name: name, Groups: groups})
	if err != nil {
		t.Fatal(err)
	}
	w.db.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2) ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Email: row.Email, Name: name, Role: role, Groups: groups}
}

func (w *world) key(t *testing.T, name string, role auth.Role) auth.Principal {
	t.Helper()
	row, err := w.db.Queries().CreateServiceAccount(t.Context(), dbsqlc.CreateServiceAccountParams{Name: name, Role: string(role)})
	if err != nil {
		t.Fatal(err)
	}
	return auth.Principal{Kind: auth.KindServiceAccount, ID: row.ID.String(), Name: name, Role: role}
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

func ctxAs(t *testing.T, p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(t.Context(), p), datasource.Access{By: p})
}

type client struct {
	engine *gin.Engine
	users  map[string]auth.Principal
}

func newClient(register func(auth.Routes)) *client {
	c := &client{engine: gin.New(), users: map[string]auth.Principal{}}
	c.engine.Use(func(g *gin.Context) {
		if p, ok := c.users[g.GetHeader("X-As")]; ok {
			g.Request = g.Request.WithContext(datasource.WithAccess(auth.WithPrincipal(g.Request.Context(), p), datasource.Access{By: p}))
		}
	})
	register(auth.NewRoutes(c.engine.Group("/api/v1")))
	return c
}

func (c *client) as(name string, p auth.Principal) {
	c.users[name] = p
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
