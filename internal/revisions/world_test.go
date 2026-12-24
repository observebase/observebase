package revisions

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

var builtin = Claimant{Kind: AssignBuiltin}

func testCatalogue(models ...string) catalogue.Catalogue {
	return catalogue.New(catalogue.Input{
		Provider:       "anthropic",
		Models:         models,
		Efforts:        []string{"low", "medium", "high", "xhigh", "max"},
		Effort:         "medium",
		QuestionEffort: "high",
	})
}

type world struct {
	t    *testing.T
	d    *dbtest.Database
	svc  *Service
	h    http.Handler
	logs *logtest.Capture
	opts ObservebaseOptions
	n    int
}

type recordedMetrics struct {
	mu   sync.Mutex
	runs []string
}

func (m *recordedMetrics) AgentRun(kind, outcome string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs = append(m.runs, kind+" "+outcome)
}
func (*recordedMetrics) RequestClaimed(string, time.Duration) {}
func (*recordedMetrics) ThreadRepliesAbandoned(int)           {}

func newWorld(t *testing.T, opts ...Option) *world {
	t.Helper()
	return newWorldWith(t, ObservebaseOptions{}, opts...)
}

func newWorldWith(t *testing.T, observebase ObservebaseOptions, opts ...Option) *world {
	t.Helper()
	gin.SetMode(gin.TestMode)
	d := dbtest.New(t)
	logger, logs := logtest.New()
	principals, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.example"}, IssuerURL: "https://idp.example"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	base := []Option{WithConversations(chatWriter{}), WithPrincipals(principals), WithAccess(folders.NewAccess(d.DB)), WithBuiltInAgentWhen(func(context.Context) bool { return true }), WithClaimSweepEvery(0)}
	svc := NewService(d.DB, logger, append(base, opts...)...)
	svc.ObjectsWith(contextObjects(svc))
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		var p auth.Principal
		if json.Unmarshal([]byte(c.GetHeader("X-Test-Principal")), &p) == nil {
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		}
	})
	routes := auth.NewRoutes(g)
	svc.Register(routes)
	NewObservebaseHandler(svc, observebase).Register(routes)
	return &world{t: t, d: d, svc: svc, h: r, logs: logs, opts: observebase}
}

func (w *world) user(name string, role auth.Role) auth.Principal {
	w.t.Helper()
	row, err := w.d.Queries().UpsertUser(w.t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example", OidcSubject: name, Email: strings.ToLower(name) + "@example.com", Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT id, $1, $2 FROM workspaces ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Name: name, Email: row.Email, Role: role}
}

func (w *world) superuser(name string) auth.Principal {
	w.t.Helper()
	p := w.user(name, auth.RoleAdmin)
	w.d.Exec(w.t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, p.ID)
	p.Role, p.InstallSuperuser, p.ManagesInstall = auth.RoleSuperuser, true, true
	return p
}

func (w *world) dashboard(title string, folder pgtype.UUID) pgtype.UUID {
	w.t.Helper()
	q := w.d.Queries()
	row, err := q.CreateDashboard(w.t.Context(), dbsqlc.CreateDashboardParams{Title: title, Tags: []string{}, CreatedByKind: "user", CreatedByID: uuidOf(uuid.New()), CreatedByName: "seed", CreatedVia: "direct", FolderID: folder})
	if err != nil {
		w.t.Fatal(err)
	}
	_, err = q.InsertDashboardVersion(w.t.Context(), dbsqlc.InsertDashboardVersionParams{
		DashboardID: row.ID, Version: 1, Spec: []byte(`{"title":"` + title + `","panels":[]}`), Summary: "Created", AuthorKind: "user", AuthorID: uuidOf(uuid.New()), AuthorName: "seed",
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return row.ID
}

func uuidOf(u uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: u, Valid: true} }

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatalf("uuid %q: %v", s, err)
	}
	return id
}

func (w *world) do(p auth.Principal, method, path string, body any) (int, map[string]any) {
	w.t.Helper()
	var buf bytes.Buffer
	switch b := body.(type) {
	case nil:
	case string:
		buf.WriteString(b)
	default:
		if err := json.NewEncoder(&buf).Encode(b); err != nil {
			w.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/api/v1"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	principal, _ := json.Marshal(p)
	req.Header.Set("X-Test-Principal", string(principal))
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	out := map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			w.t.Fatalf("%s %s: body %q: %v", method, path, rec.Body, err)
		}
	}
	return rec.Code, out
}

func (w *world) want(p auth.Principal, method, path string, body any, status int) map[string]any {
	w.t.Helper()
	code, out := w.do(p, method, path, body)
	if code != status {
		w.t.Fatalf("%s %s = %d, want %d: %v", method, path, code, status, out)
	}
	return out
}

func (w *world) start(p auth.Principal, req map[string]any) map[string]any {
	w.t.Helper()
	return w.want(p, http.MethodPost, "/runs", req, http.StatusAccepted)["request"].(map[string]any)
}

func (w *world) ask(p auth.Principal, prompt string) string {
	w.t.Helper()
	return w.start(p, map[string]any{"prompt": prompt})["id"].(string)
}

func (w *world) row(id string) Run {
	w.t.Helper()
	row, err := w.svc.GetByID(w.t.Context(), mustUUID(w.t, id))
	if err != nil {
		w.t.Fatal(err)
	}
	return row
}

func (w *world) claim(c Claimant) Claimed {
	w.t.Helper()
	claimed, found, err := w.svc.Claim(w.t.Context(), c)
	if err != nil || !found {
		w.t.Fatalf("claim = %v, %v", found, err)
	}
	return claimed
}

func (w *world) noClaim(c Claimant) {
	w.t.Helper()
	if claimed, found, err := w.svc.Claim(w.t.Context(), c); err != nil || found {
		w.t.Fatalf("claim = %s, %v, %v; want nothing", claimed.Row.ID, found, err)
	}
}

func (w *world) expireLease(id pgtype.UUID) {
	w.t.Helper()
	w.d.Exec(w.t, `UPDATE runs SET lease_until = now() - interval '1 second' WHERE id = $1`, id)
}

func (w *world) get(p auth.Principal, id string) map[string]any {
	w.t.Helper()
	return w.want(p, http.MethodGet, "/runs/"+id, nil, http.StatusOK)["request"].(map[string]any)
}

func (w *world) sweep() {
	w.t.Helper()
	if err := w.svc.Sweep(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

func strs(v any) []string {
	var out []string
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	return out
}

func (w *world) exec(sql string, args ...any) error {
	w.t.Helper()
	_, err := w.d.SQLDB(w.t).ExecContext(w.t.Context(), sql, args...)
	return err
}
