package provision_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/provision"
	"github.com/observebase/observebase/internal/queryproxy"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

var (
	admin  = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000001", Name: "Ada", Email: "ada@example.com", Role: auth.RoleAdmin}
	editor = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000002", Name: "Ed", Email: "ed@example.com", Role: auth.RoleEditor}
	viewer = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000003", Name: "Vi", Email: "vi@example.com", Role: auth.RoleViewer}
)

type fakeProm struct{}

func (fakeProm) Type() string                                                  { return "prometheus" }
func (fakeProm) CheckHealth(context.Context) error                             { return nil }
func (fakeProm) Lint(context.Context, string) ([]datasource.Diagnostic, error) { return nil, nil }
func (fakeProm) Close() error                                                  { return nil }
func (fakeProm) Discover(context.Context, datasource.DiscoverRequest) (*datasource.Catalog, error) {
	return &datasource.Catalog{}, nil
}

func (fakeProm) VariableValues(context.Context, datasource.Query, datasource.TimeRange) ([]string, error) {
	return []string{"a"}, nil
}

func (f fakeProm) QueryRange(_ context.Context, q datasource.Query, r datasource.TimeRange, _ time.Duration) ([]datasource.Frame, error) {
	return f.answer(q, r)
}

func (f fakeProm) QueryInstant(_ context.Context, q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	return f.answer(q, r)
}

func (fakeProm) answer(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	if strings.Contains(q.Text, "broken") {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "parse error")
	}
	return []datasource.Frame{{Fields: []datasource.Field{
		{Name: "time", Type: datasource.FieldTime, Values: []any{r.From}},
		{Name: "value", Type: datasource.FieldNumber, Values: []any{1.0}},
	}}}, nil
}

type env struct {
	db      *dbtest.Database
	dir     string
	prov    *provision.Provisioner
	applier *provision.Applier
	dash    *dashboards.Service
	router  *gin.Engine
	logger  *slog.Logger
	logs    *logtest.Capture
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	for _, p := range []auth.Principal{admin, editor, viewer} {
		d.Exec(t, `WITH u AS (INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1::uuid, 'iss', $1::text, $2, $3) RETURNING id) INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $4 FROM u`, p.ID, p.Email, p.Name, string(p.Role))
	}
	reg, err := datasource.NewRegistry(nil, datasource.Instance{UID: "prom", Datasource: fakeProm{}})
	if err != nil {
		t.Fatal(err)
	}
	logger, logs := logtest.New()
	access := folders.NewAccess(d.DB)
	dash := dashboards.New(d.DB, queryproxy.NewRunner(reg, logger), access, logger)
	dir := t.TempDir()
	prov := provision.New(logger, dash, knowledge.New(d.DB, access), access, d.DB, dir)
	applier := provision.NewApplier(d.DB, dash, access)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		var p auth.Principal
		if err := json.Unmarshal([]byte(c.GetHeader("X-Principal")), &p); err == nil {
			ctx := datasource.WithAccess(auth.WithPrincipal(c.Request.Context(), p), datasource.Access{By: p})
			c.Request = c.Request.WithContext(ctx)
		}
	})
	provision.NewHandler(prov, logger).Register(auth.NewRoutes(g))
	provision.NewApplyHandler(applier, logger).Register(auth.NewRoutes(g))
	return &env{db: d, dir: dir, prov: prov, applier: applier, dash: dash, router: r, logger: logger, logs: logs}
}

func (e *env) do(t *testing.T, p auth.Principal, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(b)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/provision"+target, strings.NewReader(string(raw)))
	who, _ := json.Marshal(p)
	req.Header.Set("X-Principal", string(who))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *env) write(t *testing.T, rel, content string) {
	t.Helper()
	path := filepath.Join(e.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func board(title, query string) string {
	return `{"specVersion":"0","title":"` + title + `","time":{"from":"now-1h","to":"now"},"panels":[{"id":"p1","type":"stat","title":"Up","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":"prom","queries":[{"query":"` + query + `"}]}]}`
}

type statusBody struct {
	Dir        *string `json:"dir"`
	Dashboards []struct {
		Path        string  `json:"path"`
		DashboardID string  `json:"dashboard_id"`
		Folder      string  `json:"folder"`
		UpdatedAt   string  `json:"updated_at"`
		LastError   *string `json:"last_error"`
	} `json:"dashboards"`
	Errors []struct {
		Path    string `json:"path"`
		Message string `json:"message"`
		SeenAt  string `json:"seen_at"`
	} `json:"errors"`
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %d %q: %v", rec.Code, rec.Body, err)
	}
	return v
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	got := decode[map[string]any](t, rec)
	if rec.Code != status || got["code"] != code || (message != "" && got["error"] != message) {
		t.Errorf("got %d %v, want %d %s %q", rec.Code, got, status, code, message)
	}
}

func (e *env) status(t *testing.T) statusBody {
	t.Helper()
	rec := e.do(t, admin, http.MethodGet, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	return decode[statusBody](t, rec)
}

func (e *env) latest(t *testing.T, id string) dashboards.Version {
	t.Helper()
	uid, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	_, v, err := e.dash.Get(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (e *env) applyAudits(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, ev := range e.db.AuditEvents(t, "provision.apply") {
		out = append(out, ev.Outcome+"/"+ev.Reason+"/"+ev.ActorKind)
	}
	return out
}

func TestProvisioningIsOffWithoutADirectory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	off := provision.New(e.logger, e.dash, knowledge.New(e.db.DB, folders.NewAccess(e.db.DB)), folders.NewAccess(e.db.DB), e.db.DB, "")
	if err := off.Run(t.Context()); !errors.Is(err, provision.ErrOff) {
		t.Errorf("run = %v", err)
	}
	off.Watch(t.Context())
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), admin))
	})
	provision.NewHandler(off, e.logger).Register(auth.NewRoutes(g))
	for _, c := range []struct {
		method string
		status int
		body   string
	}{
		{http.MethodPost, http.StatusConflict, `{"code":"provisioning_off","error":"provisioning is off; set OBSERVEBASE_PROVISION_DIR to turn it on"}`},
		{http.MethodGet, http.StatusOK, `{"dir":null,"dashboards":[],"errors":[]}`},
	} {
		req := httptest.NewRequestWithContext(t.Context(), c.method, "/api/v1/provision"+map[string]string{http.MethodPost: "/run", http.MethodGet: ""}[c.method], nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != c.status || rec.Body.String() != c.body {
			t.Errorf("%s = %d %s", c.method, rec.Code, rec.Body)
		}
	}
}

func TestOnlyAnAdminReadsOrRunsProvisioning(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wantError(t, e.do(t, editor, http.MethodGet, "", nil), http.StatusForbidden, "forbidden_role", "")
	wantError(t, e.do(t, editor, http.MethodPost, "/run", nil), http.StatusForbidden, "forbidden_role", "")
	wantError(t, e.do(t, viewer, http.MethodPost, "/apply", `{"path":"a.json","spec":{}}`), http.StatusForbidden, "forbidden_role", "")
}

func TestARunSavesEachFileIntoItsFolderAndRecordsFailures(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.write(t, "home.json", board("Home", "up"))
	e.write(t, "Team A/latency.json", board("Latency", "up"))
	e.write(t, "Team A/bad.json", `{"specVersion":"0","title":"Bad","panels":[{"id":"x"}]}`)
	e.write(t, "Team A/fails.json", board("Fails", "broken"))
	e.write(t, "notes.txt", "ignored")
	e.write(t, "README.md", "ignored")

	rec := e.do(t, admin, http.MethodPost, "/run", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("run = %d %s", rec.Code, rec.Body)
	}
	got := decode[statusBody](t, rec)
	if got.Dir == nil || *got.Dir != e.dir {
		t.Errorf("dir = %v", got.Dir)
	}
	if len(got.Dashboards) != 2 || got.Dashboards[0].Path != "Team A/latency.json" || got.Dashboards[0].Folder != "Team A" || got.Dashboards[1].Path != "home.json" || got.Dashboards[1].Folder != "General" || got.Dashboards[0].LastError != nil {
		t.Errorf("dashboards = %+v", got.Dashboards)
	}
	if len(got.Errors) != 2 || got.Errors[0].Path != "Team A/bad.json" || !strings.HasPrefix(got.Errors[0].Message, "the spec is invalid: ") || got.Errors[1].Path != "Team A/fails.json" {
		t.Errorf("errors = %+v", got.Errors)
	}
	v := e.latest(t, got.Dashboards[1].DashboardID)
	if v.Number != 1 || v.Summary != "Provisioned from home.json" || v.Author.ID != provision.Principal.ID {
		t.Errorf("version = %+v", v.VersionMeta)
	}
	if audits := e.applyAudits(t); len(audits) != 2 {
		t.Errorf("audits = %q", audits)
	}
	warn := e.logs.Records(t)
	failures := 0
	for _, r := range warn {
		if r["msg"] == "provisioning a file failed" {
			failures++
		}
	}
	if failures != 2 {
		t.Errorf("logged %d failures", failures)
	}

	if err := e.prov.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(e.logs.Records(t)); n != len(warn) {
		t.Errorf("a repeated failure was logged again: %d records, had %d", n, len(warn))
	}
}

func TestAnUnchangedRunIsAuditedOnceAsUnchanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.write(t, "home.json", board("Home", "up"))
	for range 2 {
		if err := e.prov.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"success//system", "success/unchanged/system"}
	if got := e.applyAudits(t); !reflect.DeepEqual(got, want) {
		t.Errorf("audits = %q", got)
	}
}

func TestAChangedFileSavesANewVersionAndAFailureKeepsTheDashboard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	e.write(t, "home.json", board("Home", "up"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	id := e.status(t).Dashboards[0].DashboardID

	e.write(t, "home.json", board("Home", "up + 1"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if v := e.latest(t, id); v.Number != 2 || v.Spec.Panels[0].Queries[0].Query != "up + 1" {
		t.Errorf("version = %d", v.Number)
	}

	e.write(t, "home.json", board("Home", "broken"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	st := e.status(t)
	if len(st.Dashboards) != 1 || st.Dashboards[0].LastError == nil || !strings.HasPrefix(*st.Dashboards[0].LastError, "the spec is invalid") || len(st.Errors) != 0 {
		t.Errorf("status = %+v", st)
	}
	if v := e.latest(t, id); v.Number != 2 {
		t.Errorf("a failing file changed the dashboard to version %d", v.Number)
	}

	e.write(t, "home.json", board("Home", "up + 1"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); st.Dashboards[0].LastError != nil {
		t.Errorf("restoring the saved content keeps the error: %+v", st.Dashboards[0])
	}

	e.write(t, "home.json", board("Home", "broken"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.dir, "home.json")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.prov.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	st = e.status(t)
	if len(st.Dashboards) != 1 || st.Dashboards[0].LastError != nil {
		t.Errorf("a gone file keeps its dashboard without an error: %+v", st)
	}
	e.logs.Find(t, "a provisioned file is gone; its dashboard stays")
}

func TestAnEditByAUserIsReplacedByTheFileAndNoted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	e.write(t, "home.json", board("Home", "up"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	id := e.status(t).Dashboards[0].DashboardID
	uid, _ := db.ParseUUID(id)
	if _, err := e.dash.Save(as(ctx, admin), admin, dashboards.SaveInput{DashboardID: uid, Parent: 1, Spec: json.RawMessage(board("Home", "up * 2")), Summary: "by hand"}); err != nil {
		t.Fatalf("a user's save: %v", err)
	}
	e.write(t, "home.json", board("Home", "up * 3"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if v := e.latest(t, id); v.Number != 3 || v.Author.ID != provision.Principal.ID {
		t.Errorf("latest = %+v", v.VersionMeta)
	}
}

func TestAnErrorOfAFileThatIsGoneIsCleared(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.write(t, "bad.json", "{")
	if err := e.prov.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); len(st.Errors) != 1 {
		t.Fatalf("errors = %+v", st.Errors)
	}
	if err := os.Remove(filepath.Join(e.dir, "bad.json")); err != nil {
		t.Fatal(err)
	}
	if err := e.prov.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); len(st.Errors) != 0 {
		t.Errorf("errors = %+v", st.Errors)
	}
}

func TestAnUnreadableDirectoryFailsTheRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	missing := provision.New(e.logger, e.dash, knowledge.New(e.db.DB, folders.NewAccess(e.db.DB)), folders.NewAccess(e.db.DB), e.db.DB, filepath.Join(e.dir, "missing"))
	if err := missing.Run(t.Context()); !errors.Is(err, provision.ErrDirUnreadable) {
		t.Errorf("run = %v", err)
	}
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), admin))
	})
	provision.NewHandler(missing, e.logger).Register(auth.NewRoutes(g))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/provision/run", nil))
	wantError(t, rec, http.StatusInternalServerError, "provision_dir_unreadable", "the provisioning directory cannot be read")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	missing.Watch(ctx)
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "the provisioning directory cannot be read"), "provision_dir_unreadable")
}

func TestWatchProvisionsTheDirectoryAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.write(t, "home.json", board("Home", "up"))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.prov.Watch(ctx)
	}()
	deadline := time.Now().Add(20 * time.Second)
	for len(e.status(t).Dashboards) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("watch saved nothing")
		}
		runtimeYield()
	}
	if err := e.prov.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
	e.logs.Find(t, "dashboard provisioning configured")
	if got, want := e.applyAudits(t), []string{"success//system", "success/unchanged/system"}; !slices.Equal(got, want) {
		t.Errorf("audits = %q, want the watch's save and then only the requested run as unchanged: %q", got, want)
	}
}

func TestWatchLogsARunThatFailsAndKeepsWatching(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.write(t, "home.json", board("Home", "up"))
	e.db.Exec(t, `DROP TABLE provisioned_files CASCADE`)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.prov.Watch(ctx)
	}()
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(e.logs.String(), "provisioning run failed") {
		if time.Now().After(deadline) {
			t.Fatal("watch never logged the failed run")
		}
		runtimeYield()
	}
	cancel()
	<-done
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "provisioning run failed"), "provision_failed")
}

func runtimeYield() { <-time.After(10 * time.Millisecond) }

func TestADatabaseFailureAnswersInternal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.db.Close()
	for _, c := range []struct{ method, target, msg string }{
		{http.MethodGet, "", "read provisioning status"},
		{http.MethodPost, "/run", "run provisioning"},
	} {
		wantError(t, e.do(t, admin, c.method, c.target, nil), http.StatusInternalServerError, "internal", "internal error")
		e.logs.AssertSafeFailure(t, e.logs.Find(t, c.msg), "internal")
	}
	wantError(t, e.do(t, editor, http.MethodPost, "/apply", map[string]any{"path": "a.json", "spec": json.RawMessage(board("A", "up"))}), http.StatusInternalServerError, "internal", "internal error")
	wantError(t, e.do(t, editor, http.MethodGet, "/applied?folder_id=0190a0a0-0000-7000-8000-0000000000ff", nil), http.StatusInternalServerError, "internal", "internal error")
}

type applied struct {
	Path        string `json:"path"`
	Outcome     string `json:"outcome"`
	DashboardID string `json:"dashboard_id"`
	Version     int    `json:"version"`
}

func (e *env) apply(t *testing.T, p auth.Principal, path, spec string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, p, http.MethodPost, "/apply", map[string]any{"path": path, "spec": json.RawMessage(spec)})
}

func TestApplyCreatesUpdatesAndKeepsAFileUnchanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.apply(t, editor, "Team B/svc.json", board("Svc", "up"))
	first := decode[applied](t, rec)
	if rec.Code != http.StatusOK || first.Outcome != provision.OutcomeCreated || first.Version != 1 || first.Path != "Team B/svc.json" {
		t.Fatalf("create = %d %+v", rec.Code, first)
	}
	if v := e.latest(t, first.DashboardID); v.Summary != "Applied from Team B/svc.json" {
		t.Errorf("summary = %q", v.Summary)
	}
	same := decode[applied](t, e.apply(t, editor, "Team B/svc.json", board("Svc", "up")))
	if same.Outcome != provision.OutcomeUnchanged || same.Version != 1 || same.DashboardID != first.DashboardID {
		t.Errorf("same = %+v", same)
	}
	spaced := decode[applied](t, e.apply(t, editor, "Team B/svc.json", strings.ReplaceAll(board("Svc", "up"), ",", ", ")))
	if spaced.Outcome != provision.OutcomeUnchanged {
		t.Errorf("whitespace = %+v", spaced)
	}
	changed := decode[applied](t, e.apply(t, editor, "Team B/svc.json", board("Svc", "up + 1")))
	if changed.Outcome != provision.OutcomeUpdated || changed.Version != 2 {
		t.Errorf("changed = %+v", changed)
	}
	uid, _ := db.ParseUUID(first.DashboardID)
	if _, err := e.dash.Save(as(t.Context(), admin), admin, dashboards.SaveInput{DashboardID: uid, Parent: 2, Spec: json.RawMessage(board("Svc", "up * 2")), Summary: "by hand"}); err != nil {
		t.Fatal(err)
	}
	if again := decode[applied](t, e.apply(t, editor, "Team B/svc.json", board("Svc", "up * 3"))); again.Version != 4 {
		t.Errorf("again = %+v", again)
	}
	sameContent := decode[applied](t, e.apply(t, editor, "Team B/svc.json", board("Svc", "up * 3")+" "))
	if sameContent.Outcome != provision.OutcomeUnchanged {
		t.Errorf("same content = %+v", sameContent)
	}

	list := e.do(t, viewer, http.MethodGet, "/applied?folder_id="+e.folderOf(t, first.DashboardID), nil)
	if list.Code != http.StatusOK || list.Body.String() != `{"applied":[{"path":"Team B/svc.json","dashboard_id":"`+first.DashboardID+`"}]}` {
		t.Errorf("applied = %d %s", list.Code, list.Body)
	}
	audits := e.db.AuditEvents(t, "provision.apply")
	if len(audits) != 6 || audits[0].ActorID != editor.ID || audits[1].Reason != "unchanged" {
		t.Errorf("audits = %+v", audits)
	}
}

func (e *env) folderOf(t *testing.T, dashboardID string) string {
	t.Helper()
	var folder string
	if err := e.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT folder_id::text FROM dashboards WHERE id = $1`, dashboardID).Scan(&folder); err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestApplyAdoptsTheOneDashboardWithTheTitleInTheFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	folder := foldertest.Open(t, e.db, "Ops")
	dash, _, err := e.dash.Create(as(ctx, editor), editor, folder, []byte(board("Checkout", "up")), "by hand")
	if err != nil {
		t.Fatal(err)
	}
	got := decode[applied](t, e.apply(t, editor, "Ops/checkout.json", board("Checkout", "up + 1")))
	if got.DashboardID != dash.ID || got.Outcome != provision.OutcomeUpdated || got.Version != 2 {
		t.Errorf("adopt = %+v", got)
	}
	moved := decode[applied](t, e.apply(t, editor, "Ops/renamed.json", board("Checkout", "up + 1")))
	if moved.DashboardID != dash.ID || moved.Outcome != provision.OutcomeUnchanged {
		t.Errorf("a renamed file takes over the binding: %+v", moved)
	}
	list := e.do(t, editor, http.MethodGet, "/applied?folder_id="+folder.String(), nil)
	if list.Body.String() != `{"applied":[{"path":"Ops/renamed.json","dashboard_id":"`+dash.ID+`"}]}` {
		t.Errorf("applied = %s", list.Body)
	}
	if _, _, err := e.dash.Create(as(ctx, editor), editor, folder, []byte(board("Twin", "up")), "a"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.dash.Create(as(ctx, editor), editor, folder, []byte(board("Twin", "up")), "b"); err != nil {
		t.Fatal(err)
	}
	wantError(t, e.apply(t, editor, "Ops/twin.json", board("Twin", "up")), http.StatusConflict, provision.CodeAmbiguous, "more than one dashboard in the folder has this title; rename one or apply the file under the path it was applied from")
}

func TestApplyRefusesWhatTheCallerCannotChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	foldertest.Restricted(t, e.db, "Secret", "nobody")
	foldertest.Open(t, e.db, "Open")
	wantError(t, e.apply(t, editor, "Secret/a.json", board("A", "up")), http.StatusConflict, provision.CodeFolderExists, "a folder with that name already exists; apply the file under a folder you can edit")

	e.write(t, "Open/file.json", board("FromFile", "up"))
	if err := e.prov.Run(ctx); err != nil {
		t.Fatal(err)
	}
	wantError(t, e.apply(t, editor, "Open/fromfile.json", board("FromFile", "up + 1")), http.StatusConflict, provision.CodeProvisioned, "the dashboard comes from a file in the server's provisioning directory; change that file instead")

	res, err := e.applier.Apply(as(ctx, editor), editor, "Open/mine.json", json.RawMessage("{"))
	if err != nil || res.Outcome != provision.OutcomeFailed || res.Code != provision.CodeInvalidSpec || res.Message != "the file is not JSON" {
		t.Errorf("not JSON = %+v, %v", res, err)
	}
	rec := e.apply(t, editor, "Open/invalid.json", `{"specVersion":"0","title":"X","panels":[{"id":"p"}]}`)
	body := decode[map[string]any](t, rec)
	if rec.Code != http.StatusUnprocessableEntity || body["code"] != "invalid_spec" || len(body["issues"].([]any)) == 0 {
		t.Errorf("invalid = %d %v", rec.Code, body)
	}

	got := decode[applied](t, e.apply(t, admin, "Open/mine.json", board("Mine", "up")))
	e.db.Exec(t, `UPDATE folders SET admins_only = true WHERE id = (SELECT folder_id FROM dashboards WHERE id = $1)`, got.DashboardID)
	wantError(t, e.apply(t, editor, "Open/mine.json", board("Mine", "up + 1")), http.StatusNotFound, provision.CodeNotFound, "the dashboard or its folder no longer exists")
	if v := e.latest(t, got.DashboardID); v.Number != 1 {
		t.Errorf("hidden dashboard version = %d", v.Number)
	}
}

func TestApplyChecksTheRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	msg := provision.ErrInvalidPath.Error()
	for _, path := range []string{"", "a.txt", "a/b/c.json", ".json", "a/.json", "../a.json", "./a.json", "a//b.json", "a\\b.json", ".hidden/a.json", strings.Repeat("a", 510) + ".json"} {
		wantError(t, e.apply(t, editor, path, board("A", "up")), http.StatusBadRequest, "invalid_request", msg)
	}
	wantError(t, e.do(t, editor, http.MethodPost, "/apply", `{"path":"a.json"}`), http.StatusBadRequest, "invalid_request", "spec is required")
	wantError(t, e.do(t, editor, http.MethodPost, "/apply", `{"path":"a.json","spec":null}`), http.StatusBadRequest, "invalid_request", "spec is required")
	wantError(t, e.do(t, editor, http.MethodGet, "/applied?folder_id=nope", nil), http.StatusBadRequest, "invalid_request", "folder_id must be a UUID")
	hidden := foldertest.Restricted(t, e.db, "Hidden", "nobody")
	wantError(t, e.do(t, editor, http.MethodGet, "/applied?folder_id="+uuidText(hidden), nil), http.StatusNotFound, "not_found", "folder not found")
	for _, ok := range []string{"a.json", "Folder/a.json"} {
		if err := provision.CheckPath(ok); err != nil {
			t.Errorf("CheckPath(%q) = %v", ok, err)
		}
	}
}

func as(ctx context.Context, p auth.Principal) context.Context {
	return datasource.WithAccess(ctx, datasource.Access{By: p})
}

func uuidText(id pgtype.UUID) string { return id.String() }
