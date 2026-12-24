package runsession

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

const minimalSpec = `{"specVersion":"0","title":"Shop","time":{"from":"now-15m","to":"now"},"panels":[
{"id":"p1","type":"stat","title":"Rows","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":"ch","queries":[{"query":"SELECT 1"}]}]}`

type fakeDashboards struct {
	mu     sync.Mutex
	latest map[pgtype.UUID]int
}

func (f *fakeDashboards) LatestVersion(_ context.Context, id pgtype.UUID) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.latest[id]
	if !ok {
		return 0, dashboards.ErrNotFound
	}
	return n, nil
}

func (f *fakeDashboards) set(id pgtype.UUID, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.latest[id] = n
}

func (f *fakeDashboards) Get(ctx context.Context, id pgtype.UUID) (dashboards.Dashboard, dashboards.Version, error) {
	n, err := f.LatestVersion(ctx, id)
	if err != nil {
		return dashboards.Dashboard{}, dashboards.Version{}, err
	}
	return f.GetVersion(ctx, id, n)
}

func (f *fakeDashboards) GetVersion(ctx context.Context, id pgtype.UUID, version int) (dashboards.Dashboard, dashboards.Version, error) {
	latest, err := f.LatestVersion(ctx, id)
	if err != nil {
		return dashboards.Dashboard{}, dashboards.Version{}, err
	}
	d, err := f.VersionSpec(ctx, id, version)
	return dashboards.Dashboard{ID: id.String(), LatestVersion: latest}, dashboards.Version{VersionMeta: dashboards.VersionMeta{Number: version}, Spec: d}, err
}

func (f *fakeDashboards) VersionSpec(context.Context, pgtype.UUID, int) (*spec.Dashboard, error) {
	return spec.Parse([]byte(minimalSpec))
}

type rebaseOut struct {
	onto    int
	rebased bool
	err     error
}

type commitOut struct {
	commit dashboards.Commit
	err    error
}

type fakeBuilds struct {
	mu       sync.Mutex
	build    *dashboards.Build
	buildErr error
	rebases  []rebaseOut
	commits  []commitOut
	discards int
	rebased  int
}

func (f *fakeBuilds) Build(context.Context, pgtype.UUID) (dashboards.Build, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.buildErr != nil || f.build == nil {
		return dashboards.Build{}, false, f.buildErr
	}
	return *f.build, true, nil
}

func (f *fakeBuilds) CommitBuild(context.Context, auth.Principal, pgtype.UUID, int) (dashboards.Commit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.commits) == 0 {
		return dashboards.Commit{}, dashboards.ErrBuildNotFound
	}
	out := f.commits[0]
	f.commits = f.commits[1:]
	return out.commit, out.err
}

func (f *fakeBuilds) DiscardBuild(context.Context, pgtype.UUID, int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.discards++
	f.build = nil
	return nil
}

func (f *fakeBuilds) RebaseBuildOutsideTransactions(context.Context, auth.Principal, pgtype.UUID, int) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebased++
	if len(f.rebases) == 0 {
		return 0, false, nil
	}
	out := f.rebases[0]
	f.rebases = f.rebases[1:]
	if out.rebased && out.err == nil && f.build != nil && out.onto > 0 {
		f.build.BaseVersion = out.onto
	}
	return out.onto, out.rebased, out.err
}

func (f *fakeBuilds) holds(base int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.build = &dashboards.Build{BaseVersion: base, Saves: 2, PlannedPanels: 3, Spec: mustSpec()}
}

func (f *fakeBuilds) queue(c ...commitOut) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commits = append(f.commits, c...)
}

func (f *fakeBuilds) rebaseWith(r ...rebaseOut) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebases = append(f.rebases, r...)
}

type fakeStatuses struct{}

func (fakeStatuses) Health(context.Context) []datasource.Status { return nil }

type fakeDatasources struct{}

func (fakeDatasources) Visible(context.Context) []datasource.Instance {
	return []datasource.Instance{{UID: "ch"}, {UID: "secret", Audience: datasource.AudienceAdmins}}
}

func mustSpec() *spec.Dashboard {
	d, err := spec.Parse([]byte(minimalSpec))
	if err != nil {
		panic(err)
	}
	return d
}

type world struct {
	t      *testing.T
	d      *dbtest.Database
	runs   *revisions.Service
	svc    *Service
	builds *fakeBuilds
	dashes *fakeDashboards
	logs   *logtest.Capture
}

func newWorld(t *testing.T, edit func(*Config)) *world {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	principals, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.example"}, IssuerURL: "https://idp.example"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	dashes := &fakeDashboards{latest: map[pgtype.UUID]int{}}
	runs := revisions.NewService(d.DB, logger, revisions.WithPrincipals(principals), revisions.WithAccess(folders.NewAccess(d.DB)), revisions.WithConversations(conversations.NewRuns()), revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true }), revisions.WithClaimSweepEvery(0), revisions.WithSpecs(dashes))
	cl := claims.New(claims.Config{DB: d.DB, Runs: runs, Listen: d.Listen, Served: workspace.NewServed(workspace.Default()), Links: links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example"}, nil, false), InstanceID: "server-1", Logger: logger})
	builds := &fakeBuilds{}
	c := Config{DB: d.DB, Runs: runs, Claims: cl, Builds: builds, Dashboards: dashes, Statuses: fakeStatuses{}, Datasources: fakeDatasources{}, Steps: revisions.NewSteps(d.DB, logger), Logger: logger}
	if edit != nil {
		edit(&c)
	}
	return &world{t: t, d: d, runs: runs, svc: New(c), builds: builds, dashes: dashes, logs: logs}
}

func (w *world) user(name string) auth.Principal {
	w.t.Helper()
	row, err := w.d.Queries().UpsertUser(w.t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example", OidcSubject: name, Email: strings.ToLower(name) + "@example.com", Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'editor') ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID)
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Name: name, Email: row.Email, Role: auth.RoleEditor}
}

func (w *world) dashboard() pgtype.UUID {
	w.t.Helper()
	q := w.d.Queries()
	seed := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	row, err := q.CreateDashboard(w.t.Context(), dbsqlc.CreateDashboardParams{Title: "Shop", Tags: []string{}, CreatedByKind: "user", CreatedByID: seed, CreatedByName: "seed", CreatedVia: "direct", FolderID: w.general()})
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := q.InsertDashboardVersion(w.t.Context(), dbsqlc.InsertDashboardVersionParams{DashboardID: row.ID, Version: 1, Spec: []byte(minimalSpec), Summary: "Created", AuthorKind: "user", AuthorID: seed, AuthorName: "seed"}); err != nil {
		w.t.Fatal(err)
	}
	w.dashes.set(row.ID, 1)
	return row.ID
}

func (w *world) general() pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT general_folder_id()`).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) claimed(by auth.Principal, req revisions.StartRequest) revisions.Request {
	w.t.Helper()
	if _, err := w.runs.Start(w.t.Context(), by, req); err != nil {
		w.t.Fatal(err)
	}
	return w.claim()
}

func (w *world) claim() revisions.Request {
	w.t.Helper()
	c, found, err := w.runs.Claim(w.t.Context(), revisions.Claimant{Kind: revisions.AssignBuiltin})
	if err != nil || !found {
		w.t.Fatalf("claim = %v, %v", found, err)
	}
	return c.Request
}

func (w *world) row(req revisions.Request) revisions.Run {
	w.t.Helper()
	row, err := w.runs.GetByID(w.t.Context(), w.id(req))
	if err != nil {
		w.t.Fatal(err)
	}
	return row
}

func (w *world) id(req revisions.Request) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	if err := id.Scan(req.ID); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) steps(req revisions.Request) []revisions.Step {
	w.t.Helper()
	steps, err := w.row(req).Steps(w.t.Context(), w.d.Queries())
	if err != nil {
		w.t.Fatal(err)
	}
	return steps
}

func (w *world) messages(req revisions.Request) string {
	w.t.Helper()
	var out []string
	for _, s := range w.steps(req) {
		out = append(out, s.Tool+":"+s.Status+":"+s.Message)
	}
	return strings.Join(out, "\n")
}

func (w *world) session(req revisions.Request) (State, bool) {
	w.t.Helper()
	var raw []byte
	err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT session - 'attempt' FROM runs WHERE id = $1 AND (session ->> 'attempt')::integer = $2`, w.id(req), req.Attempt).Scan(&raw)
	if err != nil {
		return State{}, false
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		w.t.Fatal(err)
	}
	return s, true
}

func (w *world) call(req revisions.Request, name string, res tools.Result) Answer {
	w.t.Helper()
	a, err := w.svc.Call(w.t.Context(), req, Call{Name: name}, func(context.Context) (tools.Result, error) { return res, nil })
	if err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	return a
}

func (w *world) finish(req revisions.Request, in tools.RunFinish) tools.RunFinished {
	w.t.Helper()
	out, err := w.svc.Finish(w.t.Context(), req, in)
	if err != nil {
		w.t.Fatalf("finish %+v: %v", in, err)
	}
	return out
}

func str(s string) *string { return &s }

func ask(prompt string) revisions.StartRequest { return revisions.StartRequest{Prompt: &prompt} }

func revise(dash pgtype.UUID) revisions.StartRequest {
	return revisions.StartRequest{Prompt: str("Add a latency panel"), Kind: str("revise"), DashboardID: str(dash.String())}
}

func investigate(prompt string) revisions.StartRequest {
	return revisions.StartRequest{Prompt: &prompt, Kind: str("investigate")}
}

func settledOf(a Answer) SettledKind {
	if a.Meta.Settled == nil {
		return ""
	}
	return *a.Meta.Settled
}

func sameJSON(got []byte, want string) bool {
	var a, b any
	return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
}
