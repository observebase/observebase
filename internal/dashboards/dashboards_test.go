package dashboards

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type upstream struct {
	mu      sync.Mutex
	ran     []string
	failing map[string]bool
}

func (u *upstream) answer(text string) ([]datasource.Frame, error) {
	u.mu.Lock()
	u.ran = append(u.ran, text)
	failing := u.failing[text]
	u.mu.Unlock()
	switch {
	case failing || strings.Contains(text, "fail"):
		return nil, errors.New("upstream refused the query")
	case strings.Contains(text, "empty"):
		return []datasource.Frame{}, nil
	}
	return []datasource.Frame{{Fields: []datasource.Field{{Name: "v", Type: datasource.FieldNumber, Values: []any{1.0}}}}}, nil
}

func (u *upstream) take() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	ran := u.ran
	u.ran = nil
	slices.Sort(ran)
	return slices.Compact(ran)
}

func (u *upstream) fail(text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.failing[text] = true
}

type fakeDS struct {
	typ string
	up  *upstream
}

func (f fakeDS) Type() string                      { return f.typ }
func (f fakeDS) CheckHealth(context.Context) error { return nil }
func (f fakeDS) Close() error                      { return nil }
func (f fakeDS) Discover(context.Context, datasource.DiscoverRequest) (*datasource.Catalog, error) {
	return nil, nil
}
func (f fakeDS) Lint(context.Context, string) ([]datasource.Diagnostic, error) { return nil, nil }
func (f fakeDS) VariableValues(context.Context, datasource.Query, datasource.TimeRange) ([]string, error) {
	return []string{"a"}, nil
}
func (f fakeDS) QueryRange(_ context.Context, q datasource.Query, _ datasource.TimeRange, _ time.Duration) ([]datasource.Frame, error) {
	return f.up.answer(q.Text)
}
func (f fakeDS) QueryInstant(_ context.Context, q datasource.Query, _ datasource.TimeRange) ([]datasource.Frame, error) {
	return f.up.answer(q.Text)
}

type env struct {
	t       *testing.T
	d       *dbtest.Database
	svc     *Service
	engine  *gin.Engine
	users   map[string]auth.Principal
	up      *upstream
	general pgtype.UUID
}

func newEnv(t *testing.T) *env {
	d := dbtest.New(t)
	up := &upstream{failing: map[string]bool{}}
	logger := slog.New(slog.DiscardHandler)
	reg, err := datasource.NewRegistry(logger,
		datasource.Instance{UID: "prom", Datasource: fakeDS{"prometheus", up}},
		datasource.Instance{UID: "secret", Datasource: fakeDS{"prometheus", up}, Audience: datasource.AudienceAdmins},
	)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, d: d, svc: New(d.DB, queryproxy.NewRunner(reg, logger), folders.NewAccess(d.DB), logger), engine: gin.New(), users: map[string]auth.Principal{}, up: up}
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		p := e.users[c.GetHeader("X-As")]
		ctx := datasource.WithAccess(auth.WithPrincipal(c.Request.Context(), p), datasource.Access{By: p})
		if c.GetHeader("X-Mode") == "propose" {
			ctx = grantmode.With(ctx, grantmode.Propose)
		}
		c.Request = c.Request.WithContext(ctx)
	})
	e.svc.Register(auth.NewRoutes(group))
	e.general = uid(t, e.scalar(`SELECT general_folder_id()::text`))
	return e
}

func uid(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatalf("uuid %q: %v", s, err)
	}
	return id
}

func (e *env) scalar(query string, args ...any) string {
	e.t.Helper()
	conn := e.conn()
	defer func() { _ = conn.Close(context.Background()) }()
	var v string
	if err := conn.QueryRow(e.t.Context(), query, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (e *env) conn() *pgx.Conn {
	e.t.Helper()
	conn, err := pgx.Connect(e.t.Context(), e.d.URL())
	if err != nil {
		e.t.Fatal(err)
	}
	return conn
}

func (e *env) user(name string, role auth.Role, groups ...string) auth.Principal {
	id := e.scalar(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, lower($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`, name, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role, Groups: groups}
	e.users[name] = p
	return p
}

func (e *env) personal(p auth.Principal) pgtype.UUID {
	return uid(e.t, e.scalar(`SELECT id::text FROM folders WHERE personal AND owner_id = $1`, p.ID))
}

func (e *env) ctx(p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(e.t.Context(), p), datasource.Access{By: p})
}

func (e *env) create(p auth.Principal, folder pgtype.UUID, raw string) (pgtype.UUID, Version) {
	e.t.Helper()
	dash, ver, err := e.svc.Create(e.ctx(p), p, folder, []byte(raw), "")
	if err != nil {
		e.t.Fatalf("create %s: %v", raw, err)
	}
	return uid(e.t, dash.ID), ver
}

func (e *env) do(as, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/dashboards"+path, strings.NewReader(body))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func (e *env) activity(id pgtype.UUID) string {
	return e.scalar(`SELECT coalesce(string_agg(a.type || '@' || f.title, ' ' ORDER BY a.seq), '') FROM activity a JOIN folders f ON f.id = a.folder_id WHERE a.dashboard_id = $1`, id)
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var v T
	if rec.Code != status {
		t.Fatalf("status %d %s, want %d", rec.Code, rec.Body, status)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func wantBody(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status {
		t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body, status, body)
	}
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatalf("want %s: %v", body, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s\nwant   %s", rec.Body, body)
	}
}

func issuesOf(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	body := decode[httpapiInvalid](t, rec, http.StatusUnprocessableEntity)
	out := []string{}
	for _, is := range body.Issues {
		out = append(out, is.Path+" "+string(is.Code))
	}
	return out
}

type httpapiInvalid struct {
	Error  string       `json:"error"`
	Code   string       `json:"code"`
	Issues []spec.Issue `json:"issues"`
}

func panelJSON(i int, query string) string {
	return titledPanel(i, fmt.Sprintf("Panel %d", i), query)
}

func titledPanel(i int, title, query string) string {
	return fmt.Sprintf(`{"id":"p%d","type":"stat","title":%q,"gridPos":{"x":%d,"y":%d,"w":6,"h":4},"datasource":"prom","queries":[{"query":%q}]}`, i, title, (i-1)%4*6, (i-1)/4*4, query)
}

func boardAt(title, from string, queries ...string) string {
	panels := make([]string, len(queries))
	for i, q := range queries {
		panels[i] = panelJSON(i+1, q)
	}
	return fmt.Sprintf(`{"specVersion":"0","title":%q,"time":{"from":%q,"to":"now"},"panels":[%s]}`, title, from, strings.Join(panels, ","))
}

func board(title string, queries ...string) string {
	return boardAt(title, "now-1h", queries...)
}

func saveBody(raw string, parent int, extra string) string {
	return fmt.Sprintf(`{"spec":%s,"summary":"edit","parent_version":%d%s}`, raw, parent, extra)
}

func unverifiedOf(v Unverified) []string {
	out := []string{}
	for _, p := range v.Panels {
		out = append(out, p.PanelID+" "+string(p.Reason))
	}
	for _, x := range v.Variables {
		out = append(out, "$"+x.Name+" "+string(x.Reason))
	}
	return out
}

func TestEveryChangeIsASavedVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ed", auth.RoleEditor)
	created := decode[DashboardVersionJSON](t, e.do("Ed", "POST", "", fmt.Sprintf(`{"spec":%s,"folder_id":%q}`, board("Shop", "up"), e.general)), http.StatusCreated)
	id := uid(t, created.Dashboard.ID)
	if v := created.Version; v.Version != 1 || v.ParentVersion != nil || v.Summary != "Create dashboard" || created.Dashboard.Creator.Via != "direct" || created.Dashboard.Folder.Title != "General" || !created.Dashboard.CanDelete {
		t.Errorf("created = %+v", created)
	}

	saved := decode[versionSavedJSON](t, e.do("Ed", "POST", "/"+created.Dashboard.ID+"/versions", saveBody(board("Shop v2", "up"), 1, "")), http.StatusCreated)
	if saved.Version.Version != 2 || *saved.Version.ParentVersion != 1 || saved.Outcome != OutcomeCreated || saved.Dashboard.Title != "Shop v2" {
		t.Errorf("saved = %+v", saved)
	}
	restored := e.do("Ed", "POST", "/"+created.Dashboard.ID+"/versions/1/restore", `{"parent_version":2}`)
	back := decode[versionSavedJSON](t, restored, http.StatusCreated)
	if back.Version.Version != 3 || *back.Version.RestoredFrom != 1 || back.Version.Summary != "Restore version 1" || back.Version.Spec.Title != "Shop" ||
		restored.Header().Get("Location") != "/api/v1/dashboards/"+created.Dashboard.ID+"/versions/3" {
		t.Errorf("restored = %+v %v", back, restored.Header())
	}

	page := decode[versionListJSON](t, e.do("Ed", "GET", "/"+created.Dashboard.ID+"/versions?limit=2", ""), http.StatusOK)
	if len(page.Versions) != 2 || page.Versions[0].Version != 3 || page.Versions[1].Version != 2 || page.NextCursor == nil {
		t.Fatalf("first page = %+v", page)
	}
	rest := decode[versionListJSON](t, e.do("Ed", "GET", "/"+created.Dashboard.ID+"/versions?limit=2&cursor="+*page.NextCursor, ""), http.StatusOK)
	if len(rest.Versions) != 1 || rest.Versions[0].Version != 1 || rest.NextCursor != nil || rest.Versions[0].Actor.Label != "Ed" {
		t.Errorf("second page = %+v", rest)
	}
	if page.TotalCount != 3 || rest.TotalCount != 3 {
		t.Errorf("total_count = %d and %d, want 3", page.TotalCount, rest.TotalCount)
	}
	jumped := decode[versionListJSON](t, e.do("Ed", "GET", "/"+created.Dashboard.ID+"/versions?limit=2&offset=2", ""), http.StatusOK)
	if len(jumped.Versions) != 1 || jumped.Versions[0].Version != 1 || jumped.NextCursor != nil || jumped.TotalCount != 3 {
		t.Errorf("offset page = %+v", jumped)
	}
	past := decode[versionListJSON](t, e.do("Ed", "GET", "/"+created.Dashboard.ID+"/versions?limit=2&offset=6", ""), http.StatusOK)
	if len(past.Versions) != 0 || past.TotalCount != 3 {
		t.Errorf("page past the end = %+v", past)
	}
	if got := decode[DashboardVersionJSON](t, e.do("Ed", "GET", "/"+created.Dashboard.ID+"/versions/2", ""), http.StatusOK); got.Version.Spec.Title != "Shop v2" || got.Dashboard.LatestVersion != 3 {
		t.Errorf("version 2 = %+v", got)
	}
	diff := decode[diffJSON](t, e.do("Ed", "GET", "/"+created.Dashboard.ID+"/diff", ""), http.StatusOK)
	if diff.From != 2 || diff.To != 3 || len(diff.Changes) != 1 || diff.Changes[0].Path != "/title" {
		t.Errorf("diff = %+v", diff)
	}
	first := decode[diffJSON](t, e.do("Ed", "GET", "/"+created.Dashboard.ID+"/diff?from=0&to=1", ""), http.StatusOK)
	if len(first.Changes) != 1 || first.Changes[0].Op != spec.OpAdd || first.Changes[0].Path != "" {
		t.Errorf("first diff = %+v", first)
	}
	if got := e.activity(id); got != "dashboard.created@General dashboard.version_created@General dashboard.restored@General" {
		t.Errorf("activity = %s", got)
	}
	if got := e.scalar(`SELECT string_agg(data->>'version' || ':' || coalesce(data->>'parent_version', '-') || ':' || coalesce(data->>'restored_from', '-') || ':' || (data->>'title'), ' ' ORDER BY seq) FROM activity WHERE dashboard_id = $1`, id); got != "1:-:-:Shop 2:1:-:Shop v2 3:2:1:Shop" {
		t.Errorf("activity data = %s", got)
	}

	ctx := e.ctx(e.users["Ed"])
	if n, err := e.svc.LatestVersion(ctx, id); err != nil || n != 3 {
		t.Errorf("latest = %d %v", n, err)
	}
	same, err := e.svc.HasContent(ctx, id, 3, []byte(board("Shop", "up")))
	if err != nil || !same {
		t.Errorf("version 3 holds the restored spec: %v %v", same, err)
	}
	if other, err := e.svc.HasContent(ctx, id, 3, []byte(board("Shop", "down"))); err != nil || other {
		t.Errorf("a different spec matched: %v %v", other, err)
	}
	if bad, err := e.svc.HasContent(ctx, id, 3, []byte(`{}`)); err != nil || bad {
		t.Errorf("an invalid spec matched: %v %v", bad, err)
	}
	if _, err := e.svc.HasContent(ctx, id, 9, []byte(board("Shop", "up"))); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing version = %v", err)
	}
	if has, err := e.svc.HasPanel(ctx, id, 1, "p1"); err != nil || !has {
		t.Errorf("HasPanel p1 = %v %v", has, err)
	}
	if has, err := e.svc.HasPanel(ctx, id, 1, "p9"); err != nil || has {
		t.Errorf("HasPanel p9 = %v %v", has, err)
	}
	if _, err := e.svc.HasPanel(ctx, id, 9, "p1"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("HasPanel of a missing version = %v", err)
	}
}

func TestThePanelPatchRouteChecksOnlyChangedItemsUnlessTheTimeChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	e.users["Key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: ed.ID, Name: "ci", Role: auth.RoleEditor}
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate", "sum"))
	path := "/" + id.String() + "/panels"
	e.up.take()
	patch := func(as string, parent int, body string) *httptest.ResponseRecorder {
		return e.do(as, "POST", path, fmt.Sprintf(`{"summary":"patch","parent_version":%d,%s}`, parent, body))
	}
	steps := []struct {
		body string
		ran  []string
	}{
		{`"upsert":[` + titledPanel(2, "Renamed", "rate") + `]`, []string{}},
		{`"layout":[{"id":"p3","gridPos":{"x":0,"y":8,"w":24,"h":4}}]`, []string{}},
		{`"upsert":[` + titledPanel(2, "Renamed", "rate2") + `]`, []string{"rate2"}},
		{`"dashboard":{"title":"Shop v2"}`, []string{}},
		{`"dashboard":{"time":{"from":"now-6h","to":"now"}}`, []string{"rate2", "sum", "up"}},
		{`"delete":["p3"]`, []string{}},
	}
	for i, s := range steps {
		saved := decode[versionSavedJSON](t, patch("Ed", i+1, s.body), http.StatusCreated)
		if got := e.up.take(); saved.Version.Version != i+2 || !reflect.DeepEqual(append([]string{}, got...), s.ran) {
			t.Errorf("patch %s ran %v, want %v (version %d)", s.body, got, s.ran, saved.Version.Version)
		}
	}
	final := decode[DashboardVersionJSON](t, e.do("Ed", "GET", "/"+id.String(), ""), http.StatusOK).Version.Spec
	if final.Title != "Shop v2" || len(final.Panels) != 2 || final.Panels[1].Title != "Renamed" || final.Time.From != "now-6h" || final.Panels[1].Responsive != nil {
		t.Errorf("final spec = %+v", final)
	}

	e.up.fail("up")
	decode[versionSavedJSON](t, patch("Ed", 7, `"upsert":[`+titledPanel(2, "Again", "rate2")+`]`), http.StatusCreated)
	if got := e.up.take(); len(got) != 0 {
		t.Errorf("an unchanged panel that started failing was checked: %v", got)
	}
	if got := issuesOf(t, e.do("Ed", "POST", "/"+id.String()+"/versions", saveBody(boardAt("Shop v2", "now-6h", "up", "rate2"), 8, ""))); len(got) == 0 || !strings.HasPrefix(got[0], "/panels/0/") {
		t.Errorf("a full save checks every panel: %v", got)
	}
	if got := issuesOf(t, patch("Ed", 8, `"upsert":[`+titledPanel(2, "Again", "fail")+`]`)); len(got) != 1 || !strings.HasPrefix(got[0], "/panels/1/queries") {
		t.Errorf("a failing changed panel = %v", got)
	}
	accepted := decode[versionSavedJSON](t, patch("Ed", 8, `"upsert":[`+titledPanel(2, "Again", "empty")+`],"accept_empty":true`), http.StatusCreated)
	if got := unverifiedOf(accepted.Version.Unverified); !reflect.DeepEqual(got, []string{"p2 empty"}) {
		t.Errorf("accepted empty = %v", got)
	}
	wantBody(t, patch("Key", 9, `"upsert":[`+titledPanel(2, "Again", "empty")+`],"accept_empty":true`), http.StatusForbidden,
		`{"error":"accept_empty is for signed-in users; MCP clients and scripts fix the query instead","code":"user_session_required"}`)
	if got := issuesOf(t, patch("Ed", 9, `"upsert":[{"id":"p9","type":"stat","title":"Nine","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":"prom","queries":[{"query":"sum"}]}]`)); len(got) == 0 {
		t.Error("an upsert that overlaps another panel is refused")
	}
	if got := issuesOf(t, patch("Ed", 9, `"delete":[]`)); len(got) != 1 || got[0] != " schema" {
		t.Errorf("an empty patch = %v", got)
	}
	big := `"delete":[` + strings.TrimSuffix(strings.Repeat(`"p1",`, MaxDeletePanels+1), ",") + `]`
	wantBody(t, patch("Ed", 9, big), http.StatusBadRequest, fmt.Sprintf(`{"error":"delete holds %d items; send at most %d per call","code":"invalid_request"}`, MaxDeletePanels+1, MaxDeletePanels))
	stale := decode[versionSavedJSON](t, patch("Ed", 8, `"upsert":[`+titledPanel(1, "Stale but merged", "up")+`]`), http.StatusCreated)
	if stale.Outcome != OutcomeMerged || stale.MergedFrom == nil || stale.MergedFrom.BaseVersion != 8 || stale.MergedFrom.OntoVersion != 9 {
		t.Errorf("a stale patch merges: %+v", stale)
	}

	_, err := e.svc.SavePatch(e.ctx(ed), ed, PatchInput{DashboardID: id, Parent: 10, Patch: spec.PanelPatch{Delete: []string{"p1"}}, Summary: "x",
		Check: func(next, parent *spec.Dashboard) []spec.Issue {
			return []spec.Issue{{Path: "/panels", Code: spec.CodeSchema, Message: "kept by the caller"}}
		}})
	var patchErr *spec.PatchError
	if !errors.As(err, &patchErr) || patchErr.Issues[0].Message != "kept by the caller" || patchErr.PanelIDs["/panels/0"] != "p2" {
		t.Errorf("a caller check refuses the patch: %v", err)
	}
	if _, err := e.svc.SavePatch(e.ctx(ed), ed, PatchInput{DashboardID: id, Parent: 99, Patch: spec.PanelPatch{Delete: []string{"p1"}}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("patching a missing version = %v", err)
	}
}

func TestAnImportIsTheOneTolerantFirstSaveAndItsOriginalIsNeverReturned(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	raw := board("Imported", "up", "fail")
	if _, _, err := e.svc.Create(e.ctx(ed), ed, e.general, []byte(raw), ""); !errors.As(err, new(*InvalidSpecError)) {
		t.Fatalf("a direct create with a failing panel = %v", err)
	}
	const original = "SECRET-GRAFANA-ORIGINAL"
	hooked := 0
	dash, ver, issues, replayed, err := e.svc.CreateImported(e.ctx(ed), ed, e.general, []byte(raw), "Imported from Grafana", pgtype.UUID{},
		func(ctx context.Context, q *dbsqlc.Queries, dash Dashboard, ver Version, issues []spec.Issue) error {
			hooked = len(issues)
			return nil
		})
	if err != nil || replayed || len(issues) != 1 || hooked != 1 || ver.Summary != "Imported from Grafana" {
		t.Fatalf("import = %v %v %v %v", issues, replayed, err, ver.Summary)
	}
	if got := unverifiedOf(ver.Unverified); !reflect.DeepEqual(got, []string{"p2 imported"}) {
		t.Errorf("import unverified = %v", got)
	}
	e.d.Exec(t, `UPDATE dashboards SET import = jsonb_build_object('version', 1, 'source', 'grafana', 'importer_version', 1) WHERE id = $1`, dash.ID)

	path := "/" + dash.ID
	kept := decode[versionSavedJSON](t, e.do("Ed", "POST", path+"/versions", saveBody(board("Imported, renamed", "up", "fail"), 1, "")), http.StatusCreated)
	if got := unverifiedOf(kept.Version.Unverified); !reflect.DeepEqual(got, []string{"p2 carried"}) {
		t.Errorf("an unchanged failing panel is carried: %v", got)
	}
	if got := issuesOf(t, e.do("Ed", "POST", path+"/versions", saveBody(board("Imported, renamed", "up", "fail harder"), 2, ""))); len(got) != 1 || !strings.HasPrefix(got[0], "/panels/1/queries") {
		t.Errorf("a changed failing panel is refused: %v", got)
	}
	restored := decode[versionSavedJSON](t, e.do("Ed", "POST", path+"/versions/1/restore", `{"parent_version":2,"summary":"back"}`), http.StatusCreated)
	if got := unverifiedOf(restored.Version.Unverified); !reflect.DeepEqual(got, []string{"p2 restored"}) || restored.Version.Summary != "back" {
		t.Errorf("restore copies the list: %v", got)
	}
	copied := decode[DashboardVersionJSON](t, e.do("Ed", "POST", path+"/duplicate", `{"title":"Copy"}`), http.StatusCreated)
	if got := unverifiedOf(copied.Version.Unverified); !reflect.DeepEqual(got, []string{"p2 restored"}) || copied.Version.Summary != `Duplicated from "Imported" version 3` || copied.Dashboard.Folder.Title != "General" {
		t.Errorf("duplicate copies the list: %v %+v", got, copied.Version.versionMetaJSON)
	}

	encoded := base64.StdEncoding.EncodeToString([]byte(original))
	for _, target := range []string{path, path + "/versions", path + "/versions/1", path + "/diff?from=0&to=1", "?q=Imported"} {
		rec := e.do("Ed", "GET", target, "")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), original) || strings.Contains(rec.Body.String(), encoded) {
			t.Errorf("GET %s = %d and returns the import's original", target, rec.Code)
		}
	}
	if _, _, _, _, err := e.svc.CreateImported(e.ctx(ed), ed, e.general, []byte(`{}`), "", pgtype.UUID{}, nil); !errors.As(err, new(*InvalidSpecError)) {
		t.Errorf("an invalid import = %v", err)
	}
	if _, _, _, _, err := e.svc.CreateImported(e.ctx(ed), ed, uid(t, "0190a0b0-0000-7000-8000-000000000001"), []byte(raw), "", pgtype.UUID{}, nil); !errors.Is(err, ErrFolderNotFound) {
		t.Errorf("an import into a missing folder = %v", err)
	}
}

func TestFolderAccessDecidesWhoSeesAndChangesADashboard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	e.user("Ed", auth.RoleEditor)
	e.user("Vic", auth.RoleViewer)
	e.user("Gus", auth.RoleViewer, "ops")
	owen := e.user("Owen", auth.RoleViewer)
	ops := foldertest.Restricted(t, e.d, "Ops", "ops")
	audit := foldertest.AdminsOnly(t, e.d, "Audit")
	dashboards := map[string]pgtype.UUID{}
	dashboards["open"], _ = e.create(ada, e.general, board("Open", "up"))
	dashboards["restricted"], _ = e.create(ada, ops, board("Restricted", "up"))
	dashboards["admins"], _ = e.create(ada, audit, board("Admins", "up"))
	dashboards["personal"], _ = e.create(owen, pgtype.UUID{}, board("Mine", "up"))
	unknown := e.do("Ada", "GET", "/0190a0b0-0000-7000-8000-000000000001", "")
	wantBody(t, unknown, http.StatusNotFound, `{"error":"dashboard not found","code":"not_found"}`)

	for _, c := range []struct {
		dashboard string
		readers   []string
	}{
		{"open", []string{"Ada", "Ed", "Vic", "Gus", "Owen"}},
		{"restricted", []string{"Ada", "Gus"}},
		{"admins", []string{"Ada"}},
		{"personal", []string{"Owen"}},
	} {
		for _, who := range []string{"Ada", "Ed", "Vic", "Gus", "Owen"} {
			rec := e.do(who, "GET", "/"+dashboards[c.dashboard].String(), "")
			switch reads := slices.Contains(c.readers, who); {
			case reads && rec.Code != http.StatusOK:
				t.Errorf("%s reads the %s dashboard: %d %s", who, c.dashboard, rec.Code, rec.Body)
			case !reads && (rec.Code != http.StatusNotFound || rec.Body.String() != unknown.Body.String()):
				t.Errorf("%s is told about the %s dashboard: %d %s", who, c.dashboard, rec.Code, rec.Body)
			}
		}
	}
	got := decode[DashboardVersionJSON](t, e.do("Owen", "GET", "/"+dashboards["personal"].String(), ""), http.StatusOK)
	if !got.Dashboard.Folder.Personal || !got.Dashboard.Permissions.Edit || !got.Dashboard.CanDelete {
		t.Errorf("the owner edits their personal folder: %+v", got.Dashboard)
	}
	viewer := decode[DashboardVersionJSON](t, e.do("Vic", "GET", "/"+dashboards["open"].String(), ""), http.StatusOK)
	if viewer.Dashboard.Permissions.Edit || viewer.Dashboard.CanDelete || viewer.Dashboard.CanAnnotate {
		t.Errorf("a viewer only views: %+v", viewer.Dashboard)
	}

	wantBody(t, e.do("Gus", "DELETE", "/"+dashboards["restricted"].String(), ""), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"edit","folder_title":"Ops"}`)
	wantBody(t, e.do("Vic", "POST", "/"+dashboards["open"].String()+"/versions", saveBody(board("Open", "up"), 1, "")), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"comment","folder_title":"General"}`)
	wantBody(t, e.do("Vic", "POST", "/"+dashboards["open"].String()+"/panels", `{"summary":"x","parent_version":1,"delete":["p1"]}`), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"comment","folder_title":"General"}`)
	wantBody(t, e.do("Ed", "DELETE", "/"+dashboards["admins"].String(), ""), http.StatusNotFound, unknown.Body.String())
	if rec := e.do("Owen", "DELETE", "/"+dashboards["personal"].String(), ""); rec.Code != http.StatusNoContent {
		t.Errorf("the owner deletes their own: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("Ada", "DELETE", "/"+dashboards["admins"].String(), ""); rec.Code != http.StatusNoContent {
		t.Errorf("an admin deletes in an admins-only folder: %d %s", rec.Code, rec.Body)
	}
	if got := e.scalar(`SELECT string_agg(type || ':' || (data->>'title'), ' ' ORDER BY seq) FROM activity WHERE type = 'dashboard.deleted'`); got != "dashboard.deleted:Mine dashboard.deleted:Admins" {
		t.Errorf("deletes are logged: %s", got)
	}
	wantBody(t, e.do("Ada", "DELETE", "/"+dashboards["admins"].String(), ""), http.StatusNotFound, unknown.Body.String())
	if err := e.svc.Delete(e.ctx(ada), ada, dashboards["admins"]); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice = %v", err)
	}
}

func TestAMoveCarriesTheDashboardAndItsActivityToTheNewFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	e.user("Vic", auth.RoleViewer)
	e.user("Gus", auth.RoleEditor, "ops")
	e.user("Val", auth.RoleViewer, "ops")
	ops := foldertest.Restricted(t, e.d, "Ops", "ops")
	audit := foldertest.AdminsOnly(t, e.d, "Audit")
	id, _ := e.create(ada, e.general, board("Shop", "up"))
	path := "/" + id.String()

	moved := decode[DashboardVersionJSON](t, e.do("Ada", "PATCH", path, fmt.Sprintf(`{"folder_id":%q}`, ops)), http.StatusOK)
	if moved.Dashboard.Folder.Title != "Ops" || moved.Version.Version != 1 {
		t.Errorf("moved = %+v", moved.Dashboard)
	}
	if got := e.activity(id); got != "dashboard.created@Ops dashboard.moved@Ops" {
		t.Errorf("activity = %s", got)
	}
	if got := e.scalar(`SELECT (data->>'from_folder_id') || ' ' || (data->>'to_folder_id') || ' ' || (data->>'title') FROM activity WHERE type = 'dashboard.moved'`); got != e.general.String()+" "+ops.String()+" Shop" {
		t.Errorf("moved data = %s", got)
	}
	for _, c := range []struct {
		as, body string
		status   int
		want     string
	}{
		{"Ada", `{}`, 400, `{"error":"folder_id is required","code":"invalid_request"}`},
		{"Ada", `{"folder_id":"ops"}`, 400, `{"error":"folder_id must be a UUID","code":"invalid_request"}`},
		{"Ada", `{"folder_id":"0190a0b0-0000-7000-8000-000000000001"}`, 404, `{"error":"folder not found","code":"not_found"}`},
		{"Ada", fmt.Sprintf(`{"folder_id":%q}`, e.personal(ada)), 409, ""},
		{"Gus", fmt.Sprintf(`{"folder_id":%q}`, audit), 404, `{"error":"folder not found","code":"not_found"}`},
		{"Vic", fmt.Sprintf(`{"folder_id":%q}`, e.general), 404, `{"error":"dashboard not found","code":"not_found"}`},
	} {
		rec := e.do(c.as, "PATCH", path, c.body)
		if c.want == "" {
			if rec.Code != c.status || !strings.Contains(rec.Body.String(), `"personal_folder"`) {
				t.Errorf("%s %s = %d %s", c.as, c.body, rec.Code, rec.Body)
			}
			continue
		}
		wantBody(t, rec, c.status, c.want)
	}
	wantBody(t, e.do("Val", "PATCH", path, fmt.Sprintf(`{"folder_id":%q}`, e.general)), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"edit","folder_title":"Ops"}`)
	if got := e.activity(id); got != "dashboard.created@Ops dashboard.moved@Ops" {
		t.Errorf("refused moves wrote activity: %s", got)
	}
}

func TestAConcurrentAppendFollowsAMove(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	ops := foldertest.Open(t, e.d, "Ops")
	ctx := workspace.With(e.ctx(ada), workspace.Default())
	waiting := func() {
		t.Helper()
		conn := e.conn()
		defer func() { _ = conn.Close(context.Background()) }()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			var n int
			if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_locks l JOIN pg_database d ON d.oid = l.database WHERE d.datname = current_database() AND l.locktype = 'advisory' AND NOT l.granted`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				return
			}
		}
		t.Fatal("nothing waited on the activity lock")
	}
	entry := func(id pgtype.UUID) activity.Entry {
		return activity.Entry{Type: activity.TypeDashboardVersionCreated, TargetID: id, Owner: activity.OnDashboard(id), Actor: actor.In(ctx, ada, ""), Data: map[string]any{"title": "Shop"}}
	}
	begin := func() pgx.Tx {
		conn := e.conn()
		t.Cleanup(func() { _ = conn.Close(context.Background()) })
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		return tx
	}

	t.Run("the move waits for an append in flight and then carries its row", func(t *testing.T) {
		id, _ := e.create(ada, e.general, board("First", "up"))
		appender := begin()
		if _, err := activity.Append(ctx, dbsqlc.New(appender), entry(id), nil); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, _, err := e.svc.Move(ctx, ada, id, ops)
			done <- err
		}()
		waiting()
		if err := appender.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := e.activity(id); got != "dashboard.created@Ops dashboard.version_created@Ops dashboard.moved@Ops" {
			t.Errorf("activity = %s", got)
		}
	})

	t.Run("an append that waits for a move in flight lands under the new folder", func(t *testing.T) {
		id, _ := e.create(ada, e.general, board("Second", "up"))
		mover := begin()
		if err := e.svc.store.moveIn(ctx, dbsqlc.New(mover), id, e.general, ops, actor.In(ctx, ada, "")); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			done <- e.d.InTx(ctx, func(q *dbsqlc.Queries) error {
				_, err := activity.Append(ctx, q, entry(id), nil)
				return err
			})
		}()
		waiting()
		if err := mover.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := e.activity(id); got != "dashboard.created@Ops dashboard.moved@Ops dashboard.version_created@Ops" {
			t.Errorf("activity = %s", got)
		}
	})
}

func TestAStaleSaveConflictsMergesOrReplays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))
	path := "/" + id.String() + "/versions"
	decode[versionSavedJSON](t, e.do("Ed", "POST", path, saveBody(strings.Replace(board("Shop", "up", "rate"), "Panel 1", "First", 1), 1, "")), http.StatusCreated)

	theirs := board("Shop", "up", "rate2")
	wantBody(t, e.do("Ed", "POST", path, saveBody(theirs, 1, "")), http.StatusConflict, `{"error":"dashboard has a newer version","code":"version_conflict","latest_version":2}`)
	wantBody(t, e.do("Ed", "POST", path, saveBody(theirs, 1, `,"merge":"manual"`)), http.StatusBadRequest, `{"error":"merge must be \"auto\"","code":"invalid_request"}`)
	merged := decode[versionSavedJSON](t, e.do("Ed", "POST", path, saveBody(theirs, 1, `,"merge":"auto"`)), http.StatusCreated)
	if merged.Outcome != OutcomeMerged || *merged.MergedFrom != (MergedFrom{BaseVersion: 1, OntoVersion: 2}) || merged.Version.Spec.Panels[0].Title != "First" || merged.Version.Spec.Panels[1].Queries[0].Query != "rate2" {
		t.Errorf("merged = %+v", merged)
	}
	again, err := json.Marshal(merged.Version.Spec)
	if err != nil {
		t.Fatal(err)
	}
	replay := e.do("Ed", "POST", path, saveBody(string(again), 2, ""))
	if body := decode[versionSavedJSON](t, replay, http.StatusOK); body.Outcome != OutcomeReplayed || body.Version.Version != 3 || replay.Header().Get("Idempotent-Replay") != "true" {
		t.Errorf("replay = %+v %v", body, replay.Header())
	}
	conflicting := decode[conflictJSON](t, e.do("Ed", "POST", path, saveBody(board("Shop", "up", "rate3"), 1, `,"merge":"auto"`)), http.StatusConflict)
	if conflicting.LatestVersion != 3 || len(conflicting.Conflicts) != 1 || conflicting.Conflicts[0].ID != "p2" {
		t.Errorf("conflicting merge = %+v", conflicting)
	}
	if _, err := e.svc.Save(e.ctx(ed), ed, SaveInput{DashboardID: id, Parent: 1, Spec: []byte(board("Shop", "up", "rate3")), Summary: "x", Merge: true, Choices: []spec.Choice{{Kind: spec.UnitPanel, ID: "p9", Take: spec.SideTheirs}}}); !errors.As(err, new(*InvalidInputError)) {
		t.Errorf("an unknown choice = %v", err)
	}
	res, err := e.svc.Save(e.ctx(ed), ed, SaveInput{DashboardID: id, Parent: 1, Spec: []byte(board("Shop", "up", "rate3")), Summary: "x", Merge: true, Choices: []spec.Choice{{Kind: spec.UnitPanel, ID: "p2", Take: spec.SideTheirs}}})
	if err != nil || res.Version.Number != 4 || res.Version.Spec.Panels[1].Queries[0].Query != "rate3" {
		t.Errorf("a chosen side merges: %v %+v", err, res.MergedFrom)
	}
	noop, err := e.svc.Save(e.ctx(ed), ed, SaveInput{DashboardID: id, Parent: 1, Spec: []byte(board("Shop", "up", "rate")), Summary: "x", Merge: true})
	if err != nil || !noop.Replayed || noop.Version.Number != 4 || noop.Outcome() != OutcomeReplayed {
		t.Errorf("a merge that changes nothing replays the latest: %v %+v", err, noop)
	}

	run := e.scalar(`INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'revise', 'apply', '{"prompt": "edit"}', 'user', $2, 'Ed', 'user') RETURNING id::text`, id, ed.ID)
	first, err := e.svc.Save(e.ctx(ed), ed, SaveInput{DashboardID: id, Parent: 4, Spec: []byte(board("Shop by run", "up", "rate3")), Summary: "x", RequestID: uid(t, run)})
	if err != nil || first.Version.AgentRequestID != run {
		t.Fatalf("a run's save = %v %+v", err, first.Version.VersionMeta)
	}
	second, err := e.svc.Save(e.ctx(ed), ed, SaveInput{DashboardID: id, Parent: 4, Spec: []byte(board("Shop by run", "up", "rate3")), Summary: "x", RequestID: uid(t, run)})
	if err != nil || !second.Replayed || second.Version.Number != first.Version.Number {
		t.Errorf("a run's save repeats: %v %+v", err, second)
	}
	dash, ver, replayed, err := e.svc.AddVersion(e.ctx(ed), ed, id, 5, []byte(board("Shop by hand", "up", "rate3")), "by hand")
	if err != nil || replayed || ver.Number != 6 || dash.Title != "Shop by hand" {
		t.Errorf("AddVersion = %v %v %v", ver.Number, replayed, err)
	}
	if _, _, _, err := e.svc.AddVersion(e.ctx(ed), ed, id, 5, []byte(board("Shop", "up", "rate9")), "stale"); !errors.As(err, new(*ConflictError)) {
		t.Errorf("a stale AddVersion = %v", err)
	}
}

type proposals struct {
	e   *env
	got []ProposeInput
}

func (p *proposals) propose(ctx context.Context, by auth.Principal, in ProposeInput) (ProposalRef, error) {
	p.got = append(p.got, in)
	var id string
	err := p.e.d.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.InsertProposal(ctx, dbsqlc.InsertProposalParams{
			DashboardID: in.DashboardID, Title: in.Spec.Title, AuthorKind: "user", AuthorID: uid(p.e.t, by.ID), AuthorName: by.Name,
			RunID: in.RequestID, Awaits: string(cmpAwaits(in.Awaits)),
		})
		if err != nil {
			return err
		}
		id = row.ID.String()
		if in.InTx != nil {
			return in.InTx(q)
		}
		return nil
	})
	if err != nil {
		return ProposalRef{}, err
	}
	return ProposalRef{ID: id, Revision: 1, Opened: true, Awaits: in.Awaits}, nil
}

func cmpAwaits(a Awaits) Awaits {
	if a == "" {
		return AwaitsEditors
	}
	return a
}

func TestACallerWhoMayNotSaveProposesInstead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	e.user("Cora", auth.RoleCommenter)
	e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ada, e.general, board("Shop", "up", "rate"))
	path := "/" + id.String() + "/versions"
	edit := saveBody(board("Shop", "up", "rate2"), 1, "")
	needsEdit := `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"edit","folder_title":"General"}`
	wantBody(t, e.do("Cora", "POST", path, edit), http.StatusForbidden, needsEdit)
	wantBody(t, e.do("Cora", "POST", path, saveBody(board("Shop", "up", "rate2"), 1, `,"propose_if_needed":true`)), http.StatusForbidden, needsEdit)

	p := &proposals{e: e}
	e.svc.SetProposer(p.propose)
	rec := e.do("Cora", "POST", path, saveBody(board("Shop", "up", "rate2"), 1, `,"propose_if_needed":true`))
	body := decode[proposalCreatedJSON](t, rec, http.StatusAccepted)
	if body.Outcome != OutcomeProposed || !body.Opened || body.Revision != 1 || rec.Header().Get("Location") != "/api/v1/proposals/"+body.ProposalID {
		t.Errorf("proposal = %+v", body)
	}
	if len(p.got) != 1 || p.got[0].BaseVersion != 1 || p.got[0].Awaits != AwaitsEditors || p.got[0].Summary != "edit" {
		t.Errorf("proposed = %+v", p.got)
	}
	if n := e.scalar(`SELECT latest_version::text FROM dashboards WHERE id = $1`, id); n != "1" {
		t.Errorf("a proposal saved version %s", n)
	}
	if got := issuesOf(t, e.do("Cora", "POST", path, saveBody(`{"title":""}`, 1, `,"propose_if_needed":true`))); len(got) == 0 {
		t.Error("a proposal is validated")
	}

	moded := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/dashboards/"+id.String()+"/versions", strings.NewReader(body))
		req.Header.Set("X-As", "Ed")
		req.Header.Set("X-Mode", "propose")
		rec := httptest.NewRecorder()
		e.engine.ServeHTTP(rec, req)
		return rec
	}
	wantBody(t, moded(saveBody(board("Shop", "up", "rate4"), 1, "")), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role"}`)
	if rec := moded(saveBody(board("Shop", "up", "rate4"), 1, `,"propose_if_needed":true`)); rec.Code != http.StatusAccepted || len(p.got) != 2 {
		t.Errorf("an editor in propose mode proposes: %d %s", rec.Code, rec.Body)
	}
	wantBody(t, moded(saveBody(board("Shop", "up"), 1, `,"propose_if_needed":true`)), http.StatusConflict,
		`{"error":"This connection is in propose mode, and a proposal cannot remove panels or variables; ask your user to remove panel \"p2\"","code":"proposal_required","removed":[{"kind":"panel","id":"p2","change":"removed"}]}`)
	if rec := e.do("Ed", "POST", path, saveBody(board("Shop", "up", "rate3"), 1, `,"propose_if_needed":true`)); rec.Code != http.StatusCreated {
		t.Errorf("an editor saves even when asked to propose if needed: %d", rec.Code)
	}
	if err := e.svc.Delete(e.ctx(ada), ada, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Save(e.ctx(ada), ada, SaveInput{DashboardID: id, Parent: 1, Spec: []byte(board("x", "up"))}); !errors.Is(err, ErrNotFound) {
		t.Errorf("saving a deleted dashboard = %v", err)
	}
}

func TestTheDashboardListFiltersOrdersAndPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	ed := e.user("Ed", auth.RoleEditor)
	e.user("Vic", auth.RoleViewer)
	ops := foldertest.Open(t, e.d, "Ops")
	tagged := func(title string, tags string, queries ...string) string {
		return strings.Replace(board(title, queries...), `"time"`, `"tags":`+tags+`,"time"`, 1)
	}
	alpha, _ := e.create(ed, e.general, tagged("Alpha", `["shop","web"]`, "up"))
	beta, _ := e.create(ada, ops, tagged("Beta", `["shop"]`, "up"))
	gamma, _ := e.create(ed, ops, board("Gamma", "up"))
	mine, _ := e.create(ed, pgtype.UUID{}, board("Delta", "up"))
	e.d.Exec(t, `UPDATE dashboards SET created_origin = 'mcp', created_origin_client = 'cursor' WHERE id = $1`, gamma)
	e.d.Exec(t, `INSERT INTO dashboard_views (workspace_id, dashboard_id, user_id, day) VALUES ('00000000-0000-0000-0000-000000000001', $1, $3, current_date), ('00000000-0000-0000-0000-000000000001', $1, $4, current_date), ('00000000-0000-0000-0000-000000000001', $2, $3, current_date)`, beta, gamma, ed.ID, ada.ID)

	titles := func(query string) []string {
		t.Helper()
		page := decode[dashboardListJSON](t, e.do("Ed", "GET", "?"+query, ""), http.StatusOK)
		out := []string{}
		for _, d := range page.Dashboards {
			out = append(out, d.Title)
		}
		return out
	}
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", []string{"Delta", "Gamma", "Beta", "Alpha"}},
		{"made_by=me", []string{"Delta", "Gamma", "Alpha"}},
		{"made_by=user:" + ada.ID, []string{"Beta"}},
		{"made_by=mcp", []string{"Gamma"}},
		{"made_by=mcp:cursor", []string{"Gamma"}},
		{"made_by=agent", []string{}},
		{"tag=shop&tag=web", []string{"Alpha"}},
		{"q=alp", []string{"Alpha"}},
		{"datasource=prom&folder=" + ops.String(), []string{"Gamma", "Beta"}},
		{"order=name", []string{"Alpha", "Beta", "Delta", "Gamma"}},
		{"order=views", []string{"Beta", "Gamma", "Delta", "Alpha"}},
		{"order=folder", []string{"Delta", "Gamma", "Beta", "Alpha"}},
		{"exclude_audit=true&problem=any", []string{}},
	} {
		if got := titles(c.query); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q = %v, want %v", c.query, got, c.want)
		}
	}
	for _, order := range []string{"updated", "name", "views", "folder"} {
		var seen []string
		target := "?limit=1&order=" + order
		for range 5 {
			page := decode[dashboardListJSON](t, e.do("Ed", "GET", target, ""), http.StatusOK)
			if page.TotalCount != 4 {
				t.Errorf("total = %d", page.TotalCount)
			}
			for _, d := range page.Dashboards {
				seen = append(seen, d.Title)
			}
			if page.NextCursor == nil {
				break
			}
			target = "?limit=1&order=" + order + "&cursor=" + *page.NextCursor
		}
		if want := titles("order=" + order); !reflect.DeepEqual(seen, want) {
			t.Errorf("paging by %s = %v, want %v", order, seen, want)
		}
	}
	if got := titles("offset=2&limit=1"); !reflect.DeepEqual(got, []string{"Beta"}) {
		t.Errorf("offset = %v", got)
	}
	if got := decode[dashboardListJSON](t, e.do("Vic", "GET", "", ""), http.StatusOK); got.TotalCount != 3 {
		t.Errorf("a viewer counts %d dashboards, not another user's personal one", got.TotalCount)
	}
	item := decode[dashboardListJSON](t, e.do("Ed", "GET", "?q=Delta", ""), http.StatusOK).Dashboards[0]
	if item.ID != mine.String() || !item.Folder.Personal || !reflect.DeepEqual(item.DatasourceUIDs, []string{"prom"}) || !item.CanDelete {
		t.Errorf("list item = %+v", item)
	}
	_ = alpha

	tags := e.do("Ed", "GET", "/tags", "")
	wantBody(t, tags, http.StatusOK, `{"tags":[{"tag":"shop","dashboards":2},{"tag":"web","dashboards":1}]}`)
	usage, err := e.svc.DatasourceUsage(e.ctx(ed), ed)
	if err != nil || !reflect.DeepEqual(usage, map[string]int{"prom": 4}) {
		t.Errorf("usage = %v %v", usage, err)
	}

	bad := func(msg string) string { return fmt.Sprintf(`{"error":%q,"code":"invalid_request"}`, msg) }
	for _, c := range []struct{ query, want string }{
		{"limit=0", bad("limit must be an integer from 1 to 250")},
		{"cursor=x&offset=1", bad("use cursor or offset, not both")},
		{"made_by=", bad("made_by must not be empty")},
		{"made_by=everyone", bad(madeByMessage)},
		{"datasource=" + strings.Repeat("d", 65), bad("datasource must be 1 to 64 characters")},
		{"tag=Bad", bad("tag must match the dashboard tag pattern, at most 10")},
		{"q=%20%20", bad("q must be 1 to 200 characters")},
		{"problem=sad", bad("problem must be any, no_data, query_failed, variable_failed, duplicate_title or unopened")},
		{"exclude_audit=maybe", bad("exclude_audit must be true or false")},
		{"folder=ops", bad("folder must be a UUID")},
		{"order=random", bad("order must be updated, folder, views or name")},
		{"cursor=!!", bad("invalid cursor")},
		{"order=name&cursor=!!", bad("invalid cursor")},
		{"order=views&cursor=!!", bad("invalid cursor")},
		{"order=folder&cursor=!!", bad("invalid cursor")},
	} {
		wantBody(t, e.do("Ed", "GET", "?"+c.query, ""), http.StatusBadRequest, c.want)
	}
	wantBody(t, e.do("Ed", "GET", "/tags?exclude_audit=1", ""), http.StatusBadRequest, bad("exclude_audit must be true or false"))
}

func TestMalformedRequestsAreRefusedBeforeAnyWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, board("Shop", "up"))
	path := "/" + id.String()
	bad := func(msg string) string { return fmt.Sprintf(`{"error":%q,"code":"invalid_request"}`, msg) }
	for _, c := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"POST", "", `{}`, 400, bad("spec is required")},
		{"POST", "", `{"spec":null}`, 400, bad("spec is required")},
		{"POST", "", `{"spec":{},"folder_id":"x"}`, 400, bad("folder_id must be a UUID")},
		{"GET", "/x", "", 400, bad("id must be a UUID")},
		{"POST", path + "/versions", `{"spec":{}}`, 400, bad("spec, summary and parent_version are required")},
		{"POST", path + "/versions", `{"spec":{},"summary":"","parent_version":0}`, 400, bad("parent_version must be a positive 32-bit integer")},
		{"POST", path + "/panels", `{}`, 400, bad("summary and parent_version are required")},
		{"POST", path + "/panels", `{"summary":"","parent_version":-1}`, 400, bad("parent_version must be a positive 32-bit integer")},
		{"POST", path + "/versions/x/restore", `{}`, 400, bad("version must be a positive 32-bit integer")},
		{"POST", path + "/versions/1/restore", `{}`, 400, bad("parent_version is required and must be a positive 32-bit integer")},
		{"POST", path + "/versions/9/restore", `{"parent_version":1}`, 404, `{"error":"dashboard not found","code":"not_found"}`},
		{"POST", path + "/versions/1/restore", `{"parent_version":7}`, 409, `{"error":"dashboard has a newer version","code":"version_conflict","latest_version":1}`},
		{"GET", path + "/versions/01", "", 400, bad("version must be a positive 32-bit integer")},
		{"GET", path + "/versions/5", "", 404, `{"error":"dashboard not found","code":"not_found"}`},
		{"GET", path + "/versions?cursor=!!", "", 400, bad("invalid cursor")},
		{"GET", path + "/versions?cursor=" + base64.RawURLEncoding.EncodeToString([]byte("0")), "", 400, bad("invalid cursor")},
		{"GET", path + "/versions?limit=251", "", 400, bad("limit must be an integer from 1 to 250")},
		{"GET", path + "/versions?cursor=Mg&offset=1", "", 400, bad("use cursor or offset, not both")},
		{"GET", path + "/diff?from=-1", "", 400, bad("from must be an integer of at least 0")},
		{"GET", path + "/diff?to=0", "", 400, bad("to must be an integer of at least 1")},
		{"GET", path + "/diff?from=1&to=1", "", 400, bad("from must be less than to")},
		{"GET", path + "/diff?from=0&to=4", "", 404, `{"error":"dashboard not found","code":"not_found"}`},
		{"POST", path + "/duplicate", `{}`, 400, bad("title is required")},
		{"POST", path + "/duplicate", `{"title":"Copy","folder_id":"x"}`, 400, bad("folder_id must be a UUID")},
		{"POST", path + "/duplicate", `{"title":"Copy","folder_id":"0190a0b0-0000-7000-8000-000000000001"}`, 404, `{"error":"folder not found","code":"not_found"}`},
	} {
		wantBody(t, e.do("Ed", c.method, c.path, c.body), c.status, c.want)
	}
	for _, c := range []struct {
		method, path, body string
		want               []string
	}{
		{"POST", "", `{"spec":{"specVersion":"0","title":"x","time":{"from":"now-1h","to":"now"},"panels":[]},"summary":"` + strings.Repeat("s", maxSummaryLength+1) + `"}`, []string{"/summary schema", "/panels schema"}},
		{"POST", "", `{"spec":` + strings.Replace(board("Shop", "up"), `"Shop"`, `"bad\u0007title"`, 1) + `}`, []string{"/title text_control_characters"}},
		{"POST", path + "/versions", saveBody(board("Shop", "up"), 1, "")[:0] + `{"spec":{"title":1},"summary":"x","parent_version":1}`, nil},
		{"POST", path + "/duplicate", `{"title":""}`, []string{"/title schema"}},
		{"POST", "", `{"spec":` + strings.Replace(board("Shop", "up"), `"prom"`, `"secret"`, 1) + `}`, nil},
	} {
		got := issuesOf(t, e.do("Ed", c.method, c.path, c.body))
		if c.want != nil && !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s = %v, want %v", c.method, c.path, got, c.want)
		}
	}
	if n := e.scalar(`SELECT count(*)::text FROM dashboard_versions`); n != "1" {
		t.Errorf("%s versions after refused requests", n)
	}
}

func TestEveryCreatePathSavesAFirstVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ada := e.user("Ada", auth.RoleAdmin)
	ctx := e.ctx(ed)
	run := e.scalar(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ('00000000-0000-0000-0000-000000000001', 'build', 'ask', '{"prompt": "build"}', 'user', $1, 'Ed', 'user') RETURNING id::text`, ed.ID)

	plain, _, replayed, err := e.svc.CreateRequestDashboard(ctx, ed, e.general, []byte(board("Plain", "up")), "", pgtype.UUID{})
	if err != nil || replayed || plain.Creator.Via != viaDirect {
		t.Errorf("without a request = %+v %v %v", plain.Creator, replayed, err)
	}
	byRun, ver, replayed, err := e.svc.CreateRequestDashboard(ctx, ed, e.general, []byte(board("By run", "up")), "", uid(t, run))
	if err != nil || replayed || byRun.Creator.Via != viaAgent || byRun.Creator.RunID != run || ver.AgentRequestID != run {
		t.Fatalf("by a run = %+v %v %v", byRun.Creator, replayed, err)
	}
	again, _, replayed, err := e.svc.CreateRequestDashboard(ctx, ed, e.general, []byte(board("By run", "up")), "", uid(t, run))
	if err != nil || !replayed || again.ID != byRun.ID {
		t.Errorf("a repeated run create = %v %v", replayed, err)
	}
	if _, _, _, replayed, err := e.svc.CreateImported(ctx, ed, e.general, []byte(board("By run", "up")), "", uid(t, run), nil); err != nil || !replayed {
		t.Errorf("an import repeating a run = %v %v", replayed, err)
	}
	if found, _, ok, err := e.svc.CreatedByRequest(ctx, uid(t, run)); err != nil || !ok || found.ID != byRun.ID {
		t.Errorf("the run's dashboard = %v %v", ok, err)
	}
	if _, _, ok, err := e.svc.CreatedByRequest(ctx, uid(t, e.scalar(`SELECT gen_random_uuid()::text`))); err != nil || ok {
		t.Errorf("an unknown run = %v %v", ok, err)
	}

	answer := e.scalar(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', '{"prompt": "why"}', 'user', $1, 'Ed', 'user') RETURNING id::text`, ed.ID)
	fromAnswer, _, err := e.svc.CreateFromAnswer(ctx, ed, []byte(board("From answer", "up")), "", uid(t, answer))
	if err != nil || !fromAnswer.Folder.Personal || fromAnswer.Creator.RunID != answer {
		t.Errorf("from an answer = %+v %v", fromAnswer, err)
	}
	copied, _, err := e.svc.CreateCopy(ctx, ed, []byte(board("Copy", "up")), "", placement.Copied{Kind: folders.ContentDashboard, ID: uid(t, plain.ID)})
	if err != nil || copied.Title != "Copy" {
		t.Errorf("a copy = %v", err)
	}
	var inTx int
	saved, savedVer, err := e.svc.CreateSaved(ctx, ed, e.general, []byte(board("Saved", "up")), "kept", func(ctx context.Context, q *dbsqlc.Queries, dash Dashboard, ver Version) error {
		inTx = ver.Number
		return nil
	})
	if err != nil || inTx != 1 || savedVer.Summary != "kept" || saved.Title != "Saved" {
		t.Errorf("CreateSaved = %v %d", err, inTx)
	}
	if _, _, err := e.svc.CreateSaved(ctx, ed, e.general, []byte(board("Rolled back", "up")), "", func(context.Context, *dbsqlc.Queries, Dashboard, Version) error {
		return errors.New("caller refused")
	}); err == nil || err.Error() != "caller refused" {
		t.Errorf("a refusing hook = %v", err)
	}
	starter, err := e.svc.CreateStarter(e.ctx(ada), ada, e.general, []byte(board("Starter", "up", "empty")), "", func(q *dbsqlc.Queries, dash Dashboard) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if via := e.scalar(`SELECT created_via FROM dashboards WHERE id = '` + starter.ID + `'`); via != viaStarter || starter.Creator.Via != viaDirect {
		t.Errorf("a starter is stored as %s and shown as %s, want starter and direct", via, starter.Creator.Via)
	}
	_, starterVer, err := e.svc.Get(ctx, uid(t, starter.ID))
	if err != nil || !reflect.DeepEqual(unverifiedOf(starterVer.Unverified), []string{"p2 empty"}) {
		t.Errorf("a starter accepts an empty panel: %v %v", unverifiedOf(starterVer.Unverified), err)
	}
	if _, err := e.svc.CreateStarter(e.ctx(ada), ada, e.general, []byte(board("Starter", "fail")), "", nil); !errors.As(err, new(*InvalidSpecError)) {
		t.Errorf("a failing starter = %v", err)
	}
	if n := e.scalar(`SELECT count(*)::text FROM dashboards WHERE title = 'Rolled back'`); n != "0" {
		t.Errorf("a refused create left %s dashboards", n)
	}
	if _, _, err := e.svc.Create(ctx, ed, foldertest.AdminsOnly(t, e.d, "Audit"), []byte(board("x", "up")), ""); err == nil {
		t.Error("an editor creates in an admins-only folder")
	}
	if _, _, err := e.svc.Create(ctx, ed, e.general, []byte(`{`), ""); err == nil {
		t.Error("a spec that is not JSON was saved")
	}
	if _, _, err := e.svc.Create(e.ctx(ed), ed, e.general, []byte(board("Secret", "up")), strings.Repeat("x", maxSummaryLength+1)); !errors.As(err, new(*InvalidSpecError)) {
		t.Errorf("a long summary = %v", err)
	}
}

func TestAReleaseUpdatesAStarterAndKeepsAnEditedCopy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	ops := foldertest.Open(t, e.d, "Ops")
	id, _ := e.create(ada, ops, board("Starter", "up"))
	ctx := e.ctx(ada)
	versions := 0
	res, err := e.svc.UpdateProvisioned(ctx, ada, ReleaseUpdate{DashboardID: id, Parent: 1, Spec: []byte(board("Starter", "up", "empty")), Summary: "Release 2", Home: e.general, EditedCopySuffix: " (edited)",
		InTx: func(q *dbsqlc.Queries, version int) error { versions = version; return nil }})
	if err != nil || res.Version.Number != 2 || versions != 2 || res.Dashboard.Folder.ID != e.general {
		t.Fatalf("release = %v %+v", err, res.Dashboard.Folder)
	}
	if got := e.scalar(`SELECT string_agg(d.title || '@' || f.title, ', ' ORDER BY d.title) FROM dashboards d JOIN folders f ON f.id = d.folder_id`); got != "Starter@General, Starter (edited)@Ops" {
		t.Errorf("dashboards = %s", got)
	}
	if got := e.activity(id); got != "dashboard.created@General dashboard.moved@General dashboard.version_created@General" {
		t.Errorf("activity = %s", got)
	}
	again, err := e.svc.UpdateProvisioned(ctx, ada, ReleaseUpdate{DashboardID: id, Parent: 2, Spec: []byte(board("Starter", "up")), Summary: "Release 3", Home: e.general})
	if err != nil || again.Version.Number != 3 {
		t.Errorf("a release already home = %v", err)
	}
	if _, err := e.svc.UpdateProvisioned(ctx, ada, ReleaseUpdate{DashboardID: uid(t, "0190a0b0-0000-7000-8000-000000000001"), Parent: 1, Home: e.general}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing starter = %v", err)
	}
}

func TestStoreFailuresAnswerInternalErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, board("Shop", "up"))
	path := "/" + id.String()
	internal := `{"error":"internal error","code":"internal"}`
	e.d.Exec(t, `ALTER TABLE dashboard_views RENAME TO gone_views`)
	wantBody(t, e.do("Ed", "GET", "", ""), http.StatusInternalServerError, internal)
	e.d.Exec(t, `ALTER TABLE dashboard_versions RENAME TO gone_versions`)
	for _, c := range []struct{ method, path, body string }{
		{"GET", path, ""},
		{"GET", path + "/versions", ""},
		{"GET", path + "/versions/1", ""},
		{"GET", path + "/diff", ""},
		{"POST", path + "/versions", saveBody(board("Shop", "up"), 1, "")},
		{"POST", path + "/panels", `{"summary":"x","parent_version":1,"delete":["p1"]}`},
		{"POST", path + "/versions/1/restore", `{"parent_version":1}`},
		{"POST", path + "/duplicate", `{"title":"Copy"}`},
		{"POST", "", fmt.Sprintf(`{"spec":%s,"folder_id":%q}`, board("New", "up"), e.general)},
	} {
		wantBody(t, e.do("Ed", c.method, c.path, c.body), http.StatusInternalServerError, internal)
	}
	e.d.Exec(t, `ALTER TABLE dashboards RENAME TO gone_dashboards`)
	e.d.Exec(t, `ALTER VIEW live_dashboards RENAME TO gone_live_dashboards`)
	wantBody(t, e.do("Ed", "GET", "/tags", ""), http.StatusInternalServerError, internal)
	if _, err := e.svc.DatasourceUsage(e.ctx(ed), ed); err == nil {
		t.Error("usage without a table succeeded")
	}
}
