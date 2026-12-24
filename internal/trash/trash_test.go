package trash_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/trash"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type settings struct {
	retention time.Duration
	err       error
}

func (s settings) For(context.Context) (config.WorkspaceSettings, error) {
	out := config.DefaultWorkspaceSettings()
	out.TrashRetention = s.retention
	return out, s.err
}

type env struct {
	d       *dbtest.Database
	dash    *dashboards.Service
	obs     *observations.Service
	svc     *trash.Service
	engine  *gin.Engine
	users   map[string]auth.Principal
	general pgtype.UUID
}

func newEnv(t *testing.T, s settings) *env {
	t.Helper()
	d := dbtest.New(t)
	logger := slog.New(slog.DiscardHandler)
	registry, err := datasource.NewRegistry(logger)
	if err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(d.DB)
	e := &env{d: d, engine: gin.New(), users: map[string]auth.Principal{}}
	e.dash = dashboards.New(d.DB, queryproxy.NewRunner(registry, logger), access, logger)
	e.obs = observations.New(d.DB, access, nil, links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false), logger)
	e.svc = trash.New(d.DB, access, e.dash, e.obs, s)
	e.engine.Use(func(c *gin.Context) {
		if p, ok := e.users[c.GetHeader("X-As")]; ok {
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		}
	})
	trash.NewHandler(e.svc, logger).Register(auth.NewRoutes(e.engine.Group("/api/v1")))
	var general string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT general_folder_id()::text`).Scan(&general); err != nil {
		t.Fatal(err)
	}
	e.general = uid(t, general)
	return e
}

func uid(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) user(t *testing.T, name string, role auth.Role) auth.Principal {
	t.Helper()
	row, err := e.d.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: name + "@example.com", Name: name})
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2)`, row.ID, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Email: row.Email, Name: name, Role: role}
	e.users[name] = p
	return p
}

func ctxAs(t *testing.T, p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(t.Context(), p), datasource.Access{By: p})
}

func (e *env) dashboard(t *testing.T, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	spec := `{"specVersion":"0","title":"` + title + `","time":{"from":"now-1h","to":"now"},"panels":[{"id":"note","type":"text","gridPos":{"x":0,"y":0,"w":12,"h":4},"content":"hello"}]}`
	d, _, err := e.dash.Create(ctxAs(t, by), by, folder, []byte(spec), "")
	if err != nil {
		t.Fatal(err)
	}
	return uid(t, d.ID)
}

func (e *env) observation(t *testing.T, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	o, err := e.obs.Create(ctxAs(t, by), by, observations.CreateInput{FolderID: folder, Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return uid(t, o.ID)
}

func (e *env) do(t *testing.T, as, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func (e *env) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type item struct {
	Kind          string  `json:"kind"`
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	ObservationID *string `json:"observation_id"`
	Revision      *int    `json:"revision"`
	Folder        struct {
		Title   string `json:"title"`
		General bool   `json:"general"`
	} `json:"folder"`
	DeletedAt string `json:"deleted_at"`
	DeletedBy struct {
		Label string `json:"label"`
	} `json:"deleted_by"`
	PurgeAt string `json:"purge_at"`
}

type page struct {
	Items      []item  `json:"items"`
	NextCursor *string `json:"next_cursor"`
	TotalCount int     `json:"total_count"`
}

func list(t *testing.T, e *env, as, query string) page {
	t.Helper()
	rec := e.do(t, as, http.MethodGet, "/api/v1/trash"+query)
	if rec.Code != http.StatusOK {
		t.Fatalf("list %s = %d %s", query, rec.Code, rec.Body)
	}
	var out page
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheTrashListsWhatTheCallerCouldRestoreNewestFirst(t *testing.T) {
	t.Parallel()
	e := newEnv(t, settings{retention: 48 * time.Hour})
	ed := e.user(t, "ed", auth.RoleEditor)
	other := e.user(t, "other", auth.RoleEditor)
	e.user(t, "vi", auth.RoleViewer)
	root := e.user(t, "root", auth.RoleAdmin)
	board := e.dashboard(t, ed, e.general, "Board")
	theirs := e.observation(t, other, e.general, "Theirs")
	mine := e.observation(t, ed, e.general, "Mine")
	private := e.dashboard(t, other, uid(t, e.text(t, `SELECT id::text FROM folders WHERE personal AND owner_id = $1`, other.ID)), "Private")
	if _, err := e.obs.Publish(ctxAs(t, ed), ed, mine); err != nil {
		t.Fatal(err)
	}
	rca := uid(t, e.text(t, `SELECT id::text FROM observation_rcas WHERE observation_id = $1`, mine))
	if err := e.dash.Delete(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}
	if err := e.obs.Delete(ctxAs(t, other), other, theirs); err != nil {
		t.Fatal(err)
	}
	if err := e.obs.WithdrawRCA(ctxAs(t, ed), ed, mine, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.dash.Delete(ctxAs(t, other), other, private); err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `UPDATE dashboards SET deleted_at = now() - interval '3 minutes' WHERE id = $1`, board)
	e.d.Exec(t, `UPDATE observations SET deleted_at = now() - interval '2 minutes' WHERE id = $1`, theirs)
	e.d.Exec(t, `UPDATE observation_rcas SET deleted_at = now() - interval '1 minute' WHERE id = $1`, rca)

	if _, err := e.svc.List(ctxAs(t, ed), ed, "", httpapi.PageRequest{Limit: 50}); err != nil {
		t.Fatal(err)
	}
	got := list(t, e, "ed", "")
	if got.TotalCount != 2 || len(got.Items) != 2 || got.Items[0].Kind != "rca" || got.Items[1].Kind != "dashboard" {
		t.Fatalf("ed sees %+v", got)
	}
	r := got.Items[0]
	if r.ID != rca.String() || r.ObservationID == nil || *r.ObservationID != mine.String() || r.Revision == nil || *r.Revision != 1 || r.Title != "Mine" || r.DeletedBy.Label != "ed" {
		t.Errorf("the revision reads %+v", r)
	}
	b := got.Items[1]
	if b.ID != board.String() || b.Title != "Board" || !b.Folder.General || b.ObservationID != nil || b.Revision != nil {
		t.Errorf("the dashboard reads %+v", b)
	}
	deleted, _ := time.Parse(time.RFC3339, b.DeletedAt)
	purge, _ := time.Parse(time.RFC3339, b.PurgeAt)
	if purge.Sub(deleted) != 48*time.Hour {
		t.Errorf("purge_at %s is not 48h after deleted_at %s", b.PurgeAt, b.DeletedAt)
	}

	if got := list(t, e, "other", ""); got.TotalCount != 4 {
		t.Errorf("other sees %d items, want their observation, their private dashboard and the two in General", got.TotalCount)
	}
	if got := list(t, e, "root", "?kind=observation"); got.TotalCount != 1 || got.Items[0].ID != theirs.String() {
		t.Errorf("an admin's observations = %+v", got)
	}
	if got := list(t, e, "vi", ""); got.TotalCount != 0 {
		t.Errorf("a viewer sees %+v", got)
	}

	first := list(t, e, "root", "?limit=1")
	if first.TotalCount != 3 || len(first.Items) != 1 || first.NextCursor == nil || first.Items[0].Kind != "rca" {
		t.Fatalf("first page = %+v", first)
	}
	second := list(t, e, "root", "?limit=1&cursor="+url.QueryEscape(*first.NextCursor))
	if len(second.Items) != 1 || second.Items[0].Kind != "observation" {
		t.Errorf("second page = %+v", second)
	}
	if rec := e.do(t, "ed", http.MethodGet, "/api/v1/trash?kind=folder"); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown kind = %d", rec.Code)
	}
	if rec := e.do(t, "ed", http.MethodGet, "/api/v1/trash?cursor=nope"); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad cursor = %d", rec.Code)
	}

	if err := e.obs.Delete(ctxAs(t, root), root, mine); err != nil {
		t.Fatal(err)
	}
	if got := list(t, e, "ed", "?kind=rca"); got.TotalCount != 0 {
		t.Errorf("a revision of a trashed observation is listed: %+v", got)
	}
}

func (e *env) text(t *testing.T, query string, args ...any) string {
	t.Helper()
	var s string
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDeletingForGoodNeedsWhatDeletingNeeded(t *testing.T) {
	t.Parallel()
	e := newEnv(t, settings{retention: 720 * time.Hour})
	ed := e.user(t, "ed", auth.RoleEditor)
	e.user(t, "other", auth.RoleEditor)
	e.user(t, "vi", auth.RoleViewer)
	board := e.dashboard(t, ed, e.general, "Board")
	mine := e.observation(t, ed, e.general, "Mine")
	if err := e.dash.Delete(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}
	if err := e.obs.Delete(ctxAs(t, ed), ed, mine); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		as, path string
		status   int
	}{
		{"vi", "/api/v1/trash/dashboard/" + board.String(), http.StatusForbidden},
		{"other", "/api/v1/trash/observation/" + mine.String(), http.StatusForbidden},
		{"ed", "/api/v1/trash/folder/" + board.String(), http.StatusNotFound},
		{"ed", "/api/v1/trash/rca/" + board.String(), http.StatusNotFound},
		{"ed", "/api/v1/trash/observation/" + board.String(), http.StatusNotFound},
		{"ed", "/api/v1/trash/dashboard/x", http.StatusBadRequest},
		{"ed", "/api/v1/trash/dashboard/" + board.String(), http.StatusNoContent},
		{"ed", "/api/v1/trash/observation/" + mine.String(), http.StatusNoContent},
		{"ed", "/api/v1/trash/dashboard/" + board.String(), http.StatusNotFound},
	} {
		if rec := e.do(t, c.as, http.MethodDelete, c.path); rec.Code != c.status {
			t.Errorf("%s DELETE %s = %d %s, want %d", c.as, c.path, rec.Code, rec.Body, c.status)
		}
	}
	if n := e.count(t, `SELECT (SELECT count(*) FROM dashboards WHERE id = $1) + (SELECT count(*) FROM observations WHERE id = $2)`, board, mine); n != 0 {
		t.Errorf("%d rows outlived the purge", n)
	}
}

func TestTheJobDeletesWhatOutlivedTheWorkspacesRetention(t *testing.T) {
	t.Parallel()
	e := newEnv(t, settings{retention: 24 * time.Hour})
	ed := e.user(t, "ed", auth.RoleEditor)
	oldBoard := e.dashboard(t, ed, e.general, "Old board")
	newBoard := e.dashboard(t, ed, e.general, "New board")
	oldNote := e.observation(t, ed, e.general, "Old note")
	for _, id := range []pgtype.UUID{oldBoard, newBoard} {
		if err := e.dash.Delete(ctxAs(t, ed), ed, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.obs.Delete(ctxAs(t, ed), ed, oldNote); err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `UPDATE dashboards SET deleted_at = now() - interval '25 hours' WHERE id = $1`, oldBoard)
	e.d.Exec(t, `UPDATE observations SET deleted_at = now() - interval '25 hours' WHERE id = $1`, oldNote)
	if err := e.svc.PurgeJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT (SELECT count(*) FROM dashboards WHERE id = $1) + (SELECT count(*) FROM observations WHERE id = $2)`, oldBoard, oldNote); n != 0 {
		t.Errorf("%d expired rows outlived the job", n)
	}
	if n := e.count(t, `SELECT count(*) FROM dashboards WHERE id = $1`, newBoard); n != 1 {
		t.Errorf("the job deleted a dashboard inside the retention")
	}
}

func TestTheJobAndTheListStopOnAnUnreadableSetting(t *testing.T) {
	t.Parallel()
	refused := errors.New("refused")
	e := newEnv(t, settings{err: refused})
	e.user(t, "ed", auth.RoleEditor)
	if err := e.svc.PurgeJob(t.Context()); !errors.Is(err, refused) {
		t.Errorf("job = %v", err)
	}
	if rec := e.do(t, "ed", http.MethodGet, "/api/v1/trash"); rec.Code != http.StatusInternalServerError {
		t.Errorf("list = %d", rec.Code)
	}
}

func TestParseKindKnowsTheThreeKinds(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{"dashboard": true, "observation": true, "rca": true, "folder": false, "": false} {
		if _, ok := trash.ParseKind(raw); ok != want {
			t.Errorf("ParseKind(%q) = %v", raw, ok)
		}
	}
	if err := trash.New(nil, nil, nil, nil, nil).Purge(t.Context(), auth.Principal{}, "folder", pgtype.UUID{}); err == nil {
		t.Error("an unknown kind purged")
	}
}
