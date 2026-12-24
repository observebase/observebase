package auditfolder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/auditsource"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/provision"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	seed   *Seeder
	served *workspace.Served
	logs   *logtest.Capture
}

func newEnv(t *testing.T) env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	reg, err := datasource.NewRegistry(logger)
	if err != nil {
		t.Fatal(err)
	}
	in, err := auditsource.Instance(trail.NewReader(d.DB, logger), logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.AddBuiltIn(in); err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(d.DB)
	dash := dashboards.New(d.DB, queryproxy.NewRunner(reg, logger), access, logger)
	served := workspace.NewServed(workspace.Default())
	return env{t: t, d: d, seed: New(d.DB, dash, access, served, provision.Principal, logger), served: served, logs: logs}
}

func (e env) strings(query string, args ...any) []string {
	e.t.Helper()
	rows, err := e.d.SQLDB(e.t).QueryContext(e.t.Context(), query, args...)
	if err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func (e env) mustSeed() {
	e.t.Helper()
	if err := e.seed.Seed(e.t.Context()); err != nil {
		e.t.Fatalf("Seed: %v", err)
	}
}

const auditDashboards = `SELECT d.title || ' v' || d.latest_version FROM dashboards d JOIN folders f ON f.id = d.folder_id WHERE f.title = 'Audit' ORDER BY d.title`

func TestTheShippedStartersAreKeyedByFileAndTitledFromTheirSpec(t *testing.T) {
	t.Parallel()
	starters, err := Starters()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, s := range starters {
		keys = append(keys, s.Key)
		if s.Title == "" || len(s.Spec) == 0 {
			t.Errorf("starter %s has no title or spec", s.Key)
		}
	}
	want := []string{"audit/dashboards/agents", "audit/dashboards/data-access", "audit/dashboards/overview", "audit/dashboards/sign-ins"}
	if !slices.Equal(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
}

func TestSeedingMakesAnAdminsOnlyAuditFolderWithEveryStarterOnceAcrossRestarts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustSeed()
	e.mustSeed()
	if got := e.strings(`SELECT admins_only::text FROM folders WHERE title = 'Audit'`); !slices.Equal(got, []string{"true"}) {
		t.Fatalf("Audit folders = %v, want one Admins-only folder", got)
	}
	got := e.strings(auditDashboards)
	want := []string{"Agent and MCP activity v1", "Audit overview v1", "Data access v1", "Sign-ins and access v1"}
	if !slices.Equal(got, want) {
		t.Fatalf("Audit dashboards = %v, want %v", got, want)
	}
	if n := len(e.strings(`SELECT id::text FROM dashboards WHERE created_via = 'starter'`)); n != 4 {
		t.Errorf("%d starter dashboards, want the four", n)
	}
	recorded := e.strings(`SELECT value::jsonb->>'folder_id' FROM workspace_settings WHERE key = 'starter_import'`)
	folder := e.strings(`SELECT id::text FROM folders WHERE title = 'Audit'`)
	if !slices.Equal(recorded, folder) {
		t.Errorf("the import records the folder %v, want %v", recorded, folder)
	}
	if n := len(e.d.AuditEvents(t, "provision.apply")); n != 4 {
		t.Errorf("%d provision.apply events, want one per starter added", n)
	}
}

func TestANewReleaseUpdatesTheStartersNobodyEditedAndLeavesTheEditedOneAlone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustSeed()
	starters, err := Starters()
	if err != nil {
		t.Fatal(err)
	}
	overview := e.strings(`SELECT id::text FROM dashboards WHERE title = 'Audit overview'`)[0]
	e.d.Exec(t, `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, parent_version, spec, summary, author_kind, author_id, author_name)
		SELECT '00000000-0000-0000-0000-000000000001', dashboard_id, 2, 1, spec, 'my edit', 'user', gen_random_uuid(), 'Ada' FROM dashboard_versions WHERE dashboard_id = $1 AND version = 1`, overview)
	e.d.Exec(t, `UPDATE dashboards SET latest_version = 2 WHERE id = $1`, overview)
	e.d.Exec(t, `UPDATE dashboards SET folder_id = (SELECT id FROM folders WHERE general) WHERE title = 'Data access'`)

	e.seed.shipped = newRelease(starters)
	e.mustSeed()
	got := e.strings(auditDashboards)
	if !slices.Contains(got, "Audit overview v2") || !slices.Contains(got, "Data access v2") || !slices.Contains(got, "Agent and MCP activity v2") {
		t.Fatalf("after a release = %v, want the edited overview untouched, the others updated and the moved one back in the folder", got)
	}
	if n := len(e.strings(`SELECT id::text FROM dashboards WHERE title LIKE '%your copy%'`)); n != 0 {
		t.Errorf("%d copies of an edited starter were made", n)
	}
	e.mustSeed()
	if again := e.strings(auditDashboards); !slices.Equal(again, got) {
		t.Errorf("a start with nothing new changed %v to %v", got, again)
	}
	e.logs.AssertAbsent(t, "could not")
}

func newRelease(starters []Starter) func() ([]Starter, error) {
	return func() ([]Starter, error) {
		out := slices.Clone(starters)
		for i := range out {
			out[i].Spec = []byte(strings.Replace(string(out[i].Spec), `"now-24h"`, `"now-7d"`, 1))
		}
		return out, nil
	}
}

func TestADeletedStarterAndADeletedFolderStayDeleted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustSeed()
	e.d.Exec(t, `DELETE FROM dashboards WHERE title = 'Agent and MCP activity'`)
	e.mustSeed()
	if n := len(e.strings(auditDashboards)); n != 3 {
		t.Fatalf("%d Audit dashboards after deleting one, want the other three", n)
	}

	e.d.Exec(t, `DELETE FROM dashboards WHERE folder_id = (SELECT id FROM folders WHERE title = 'Audit')`)
	e.d.Exec(t, `DELETE FROM folders WHERE title = 'Audit'`)
	e.mustSeed()
	if n := len(e.strings(`SELECT id::text FROM folders WHERE title = 'Audit'`)); n != 0 {
		t.Fatal("a deleted Audit folder was made again")
	}
}

func TestAStarterWhoseAuditFolderIsGoneIsUpdatedInTheFolderItNowLivesIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustSeed()
	starters, err := Starters()
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `INSERT INTO folders SELECT (jsonb_populate_record(NULL::folders, to_jsonb(f) || '{"id": "f0000000-0000-0000-0000-000000000001", "title": "Security"}'::jsonb)).* FROM folders f WHERE f.title = 'Audit'`)
	e.d.Exec(t, `UPDATE dashboards SET folder_id = 'f0000000-0000-0000-0000-000000000001' WHERE created_via = 'starter'`)
	e.d.Exec(t, `DELETE FROM folders WHERE title = 'Audit'`)

	e.seed.shipped = newRelease(starters)
	e.mustSeed()

	got := e.strings(`SELECT d.title || ' v' || d.latest_version FROM dashboards d JOIN folders f ON f.id = d.folder_id WHERE f.title = 'Security' AND d.created_via = 'starter' ORDER BY d.title`)
	want := []string{"Agent and MCP activity v2", "Audit overview v2", "Data access v2", "Sign-ins and access v1"}
	if !slices.Equal(got, want) {
		t.Errorf("starters in Security = %v, want %v", got, want)
	}
	if n := len(e.strings(`SELECT id::text FROM folders WHERE title = 'Audit'`)); n != 0 {
		t.Error("an Audit folder came back")
	}
}

func TestAUsersDashboardWithAStartersTitleIsNeverTakenOver(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustSeed()
	e.d.Exec(t, `INSERT INTO dashboards SELECT (jsonb_populate_record(NULL::dashboards, to_jsonb(d) || jsonb_build_object('id', 'f0000000-0000-0000-0000-000000000002', 'created_via', 'direct', 'folder_id', (SELECT id FROM folders WHERE general)))).* FROM dashboards d WHERE d.title = 'Audit overview'`)
	starters, err := Starters()
	if err != nil {
		t.Fatal(err)
	}
	e.seed.shipped = newRelease(starters)
	e.mustSeed()
	if got := e.strings(`SELECT 'Audit overview v' || latest_version FROM dashboards WHERE id = 'f0000000-0000-0000-0000-000000000002'`); !slices.Equal(got, []string{"Audit overview v1"}) {
		t.Errorf("a user's dashboard became %v", got)
	}
	if got := e.strings(`SELECT 'Audit overview v' || latest_version FROM dashboards WHERE title = 'Audit overview' AND created_via = 'starter'`); !slices.Equal(got, []string{"Audit overview v2"}) {
		t.Errorf("the starter is %v, want it updated beside the user's", got)
	}
}

func TestAnExistingAuditFolderIsAdoptedOnlyWhenAdminsOnly(t *testing.T) {
	t.Parallel()
	open := newEnv(t)
	open.d.Exec(t, `INSERT INTO folders (workspace_id, title) VALUES ('00000000-0000-0000-0000-000000000001', 'Audit')`)
	open.mustSeed()
	if n := len(open.strings(auditDashboards)); n != 0 {
		t.Fatalf("%d starters added to a folder everyone can see", n)
	}
	if r := open.logs.Find(t, "the folder named Audit is not Admins only, so the starter audit dashboards are not added; make it Admins only to get them on the next start"); r["folder_id"] == "" {
		t.Errorf("warning = %v", r)
	}
	if n := len(open.strings(`SELECT key FROM workspace_settings WHERE key = 'starter_import'`)); n != 0 {
		t.Errorf("an import that added nothing was recorded")
	}
	open.d.Exec(t, `UPDATE folders SET admins_only = true WHERE title = 'Audit'`)
	open.mustSeed()
	if n := len(open.strings(auditDashboards)); n != 4 {
		t.Fatalf("%d starters added after the folder became Admins only, want 4", n)
	}

	closed := newEnv(t)
	closed.d.Exec(t, `INSERT INTO folders (workspace_id, title, admins_only) VALUES ('00000000-0000-0000-0000-000000000001', 'Audit', true)`)
	closed.mustSeed()
	if n := len(closed.strings(auditDashboards)); n != 4 {
		t.Fatalf("%d starters added to an existing Admins-only folder, want 4", n)
	}
	got := closed.strings(`SELECT value::jsonb->>'folder_id' FROM workspace_settings WHERE key = 'starter_import'`)
	if want := closed.strings(`SELECT id::text FROM folders WHERE title = 'Audit'`); !slices.Equal(got, want) {
		t.Errorf("the import records %v, want the adopted folder %v", got, want)
	}
}

func TestSeedingANewWorkspaceFillsOnlyThatWorkspaceAndOnlyOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := uuid.New()
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'second', 'Second')`, other)
	ctx := workspace.With(t.Context(), workspace.Workspace{ID: other})
	for range 2 {
		if err := e.seed.Seed(ctx); err != nil {
			t.Fatalf("Seed: %v", err)
		}
	}
	count := func(query string) string {
		return e.strings(query, other)[0]
	}
	if got := count(`SELECT count(*)::text FROM dashboards WHERE workspace_id = $1 AND created_via = 'starter'`); got != "4" {
		t.Errorf("%s starters in the new workspace, want 4", got)
	}
	if got := count(`SELECT count(*)::text FROM folders WHERE workspace_id = $1 AND title = 'Audit' AND admins_only`); got != "1" {
		t.Errorf("%s Audit folders in the new workspace, want 1", got)
	}
	if n := len(e.strings(`SELECT id::text FROM dashboards WHERE workspace_id = '00000000-0000-0000-0000-000000000001'`)); n != 0 {
		t.Errorf("%d starters appeared in the first workspace", n)
	}
}

func TestStartLogsAFailureWithoutItsText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed.shipped = func() ([]Starter, error) { return nil, errors.New("secret detail") }
	e.seed.Start(t.Context())
	r := e.logs.Find(t, "could not add the Audit folder's starter dashboards; the next start tries again")
	e.logs.AssertSafeFailure(t, r, "audit_folder_failed", "secret detail")

	quiet := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	quiet.seed.Start(ctx)
	if len(quiet.logs.Records(t)) != 0 {
		t.Errorf("a cancelled start logged: %s", quiet.logs.String())
	}
}

func brokenStarter() Starter {
	return Starter{Key: "audit/dashboards/extra", Title: "Broken", Spec: []byte(`{"title":"Broken"}`)}
}

func fixedStarter(t *testing.T, starters []Starter) Starter {
	t.Helper()
	var spec map[string]any
	if err := json.Unmarshal(starters[0].Spec, &spec); err != nil {
		t.Fatal(err)
	}
	spec["title"] = "Extra starter"
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	return Starter{Key: "audit/dashboards/extra", Title: "Extra starter", Spec: raw}
}

func TestABrokenStarterFailsAloneTheOthersAreAddedAndTheNextStartAddsOnlyWhatIsMissing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	starters, err := Starters()
	if err != nil {
		t.Fatal(err)
	}
	e.seed.shipped = func() ([]Starter, error) { return append(slices.Clone(starters), brokenStarter()), nil }
	err = e.seed.Seed(t.Context())
	if err == nil || !strings.Contains(err.Error(), `starter dashboard "Broken"`) {
		t.Fatalf("Seed = %v, want the broken starter named", err)
	}
	if n := len(e.strings(auditDashboards)); n != 4 {
		t.Fatalf("%d Audit dashboards, want the four good ones", n)
	}
	e.seed.shipped = func() ([]Starter, error) { return append(slices.Clone(starters), fixedStarter(t, starters)), nil }
	e.mustSeed()
	if got := e.strings(auditDashboards); len(got) != 5 {
		t.Fatalf("after a retry the Audit dashboards are %v, want the four and the fixed one, none twice", got)
	}
}

func TestAStarterShippedInALaterReleaseIsAddedADeletedOneStaysDeletedAndARenamedOneIsStillUpdated(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustSeed()
	starters, err := Starters()
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `DELETE FROM dashboards WHERE title = 'Data access'`)

	release := newRelease(starters)
	e.seed.shipped = func() ([]Starter, error) {
		out, err := release()
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(out, func(st Starter) bool { return st.Key == "audit/dashboards/overview" })
		var spec map[string]any
		if err := json.Unmarshal(out[i].Spec, &spec); err != nil {
			return nil, err
		}
		spec["title"] = "Audit summary"
		if out[i].Spec, err = json.Marshal(spec); err != nil {
			return nil, err
		}
		return append(out, fixedStarter(t, starters)), nil
	}
	e.mustSeed()

	got := e.strings(auditDashboards)
	want := []string{"Agent and MCP activity v2", "Audit summary v2", "Extra starter v1", "Sign-ins and access v1"}
	if !slices.Equal(got, want) {
		t.Errorf("Audit dashboards = %v, want %v", got, want)
	}
	e.mustSeed()
	if again := e.strings(auditDashboards); !slices.Equal(again, got) {
		t.Errorf("a start with nothing new changed %v to %v", got, again)
	}
}

func TestStartCompletesABrokenImportInASecondWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	starters, err := Starters()
	if err != nil {
		t.Fatal(err)
	}
	other := uuid.New()
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'second', 'Second')`, other)
	e.served.Serve(workspace.Workspace{ID: other}, "second")
	e.seed.shipped = func() ([]Starter, error) { return append(slices.Clone(starters), brokenStarter()), nil }
	if err := e.seed.Seed(workspace.With(t.Context(), workspace.Workspace{ID: other})); err == nil {
		t.Fatal("a broken starter did not fail the import")
	}
	count := func(w any) string {
		return e.strings(`SELECT count(*)::text FROM dashboards WHERE workspace_id = $1 AND created_via = 'starter'`, w)[0]
	}
	if got := count(other); got != "4" {
		t.Fatalf("%s starters in the second workspace after the broken import, want 4", got)
	}

	e.seed.shipped = func() ([]Starter, error) { return append(slices.Clone(starters), fixedStarter(t, starters)), nil }
	e.seed.Start(t.Context())

	if got := count(other); got != "5" {
		t.Errorf("%s starters in the second workspace after the next start, want 5", got)
	}
	if got := count(workspace.DefaultID); got != "5" {
		t.Errorf("%s starters in the first workspace, want 5", got)
	}
	e.logs.AssertAbsent(t, "could not")
}
