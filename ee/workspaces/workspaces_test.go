package workspaces

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

func TestMain(m *testing.M) {
	os.Exit(extensiontest.Main(m))
}

type core struct {
	setUp     []uuid.UUID
	setUpErr  error
	destroyed []uuid.UUID
	recorded  []string
}

func (c *core) SetUp(_ context.Context, id uuid.UUID) error {
	c.setUp = append(c.setUp, id)
	return c.setUpErr
}

func (c *core) DestroyKeys(_ context.Context, id uuid.UUID) error {
	c.destroyed = append(c.destroyed, id)
	return nil
}

func (c *core) Record(_ context.Context, by extension.Principal, action string, _ uuid.UUID, slug string, _ map[string]any) {
	c.recorded = append(c.recorded, action+":"+slug+":"+by.Name)
}

type env struct {
	t    *testing.T
	d    *extensiontest.Database
	raw  *sql.DB
	core *core
	svc  *Service
	logs *extensiontest.Logs
}

var admin = extensiontest.Superuser(uuid.NewString(), "root")

func newEnv(t *testing.T) env {
	t.Helper()
	d := extensiontest.NewDatabase(t)
	c := &core{}
	logger, logs := extensiontest.NewLogger()
	return env{t: t, d: d, raw: d.SQLDB(t), core: c, svc: New(d.DB, c, admitAll, logger), logs: logs}
}

func (e env) add(slug string) uuid.UUID {
	e.t.Helper()
	id, err := e.svc.Create(e.t.Context(), admin, slug, slug)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.raw.QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (e env) counts(w uuid.UUID) map[string]string {
	e.t.Helper()
	tables, err := e.d.WorkspaceTables(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]string{}
	for _, table := range tables {
		out[table] = e.one(`SELECT count(*)::text FROM `+table+` WHERE workspace_id = $1`, w)
	}
	return out
}

func TestANewWorkspaceStartsWithWhatAFreshFirstWorkspaceHasAndItsSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fresh := e.counts(workspaces.First)
	e.d.Exec(t, `INSERT INTO workspace_settings (workspace_id, key, value, source) VALUES ('00000000-0000-0000-0000-000000000001', 'run_limit', '5', 'environment'), ('00000000-0000-0000-0000-000000000001', 'theme', 'dark', 'workspace')`)
	w, err := e.svc.Create(t.Context(), admin, "payments", "  Payments  ")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT slug || ':' || name || ':' || state FROM workspaces WHERE id = $1`, w); got != "payments:Payments:active" {
		t.Errorf("workspace = %s", got)
	}
	if got := e.one(`SELECT string_agg(key || '=' || value || ':' || source, ' ' ORDER BY key) FROM workspace_settings WHERE workspace_id = $1`, w); got != "run_limit=5:environment theme=dark:workspace" {
		t.Errorf("settings = %s, want the first workspace's rows with their sources", got)
	}
	created := e.counts(w)
	for table, n := range fresh {
		want := n
		if table == "workspace_settings" {
			want = e.one(`SELECT ($1::int + 2)::text`, n)
		}
		if created[table] != want {
			t.Errorf("%s holds %s rows of the new workspace, want %s as a freshly migrated first workspace has", table, created[table], want)
		}
	}
	if got := e.one(`SELECT title || ':' || general::text FROM folders WHERE workspace_id = $1`, w); got != "General:true" {
		t.Errorf("folder = %s", got)
	}
	if got := e.one(`SELECT count(*)::text FROM agents WHERE workspace_id = $1 AND builtin AND owner_id IS NULL AND name = 'Observer'`, w); got != "1" {
		t.Errorf("%s Observer rows in the new workspace, want 1", got)
	}
}

func TestANewWorkspaceDoesNotInheritTheFirstWorkspacesInternalKeys(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.d.Exec(t, `INSERT INTO workspace_settings (workspace_id, key, value, source) VALUES ('00000000-0000-0000-0000-000000000001', 'model_list.environment', '{"hidden": ["m"]}', 'workspace'), ('00000000-0000-0000-0000-000000000001', 'starter_import', '{"folder_id": "x"}', 'workspace'), ('00000000-0000-0000-0000-000000000001', 'theme', 'dark', 'workspace')`)
	w, err := e.svc.Create(t.Context(), admin, "payments", "Payments")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT string_agg(key, ' ' ORDER BY key) FROM workspace_settings WHERE workspace_id = $1`, w); got != "theme" {
		t.Errorf("the new workspace holds %s, want only the setting", got)
	}
}

func TestACreatedWorkspaceIsSetUpAndASetupFailureDoesNotUndoIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.core.setUpErr = errors.New("secret detail")
	w, err := e.svc.Create(t.Context(), admin, "payments", "Payments")
	if err != nil {
		t.Fatalf("a failing setup failed the creation: %v", err)
	}
	if !slices.Equal(e.core.setUp, []uuid.UUID{w}) {
		t.Errorf("setup ran for %v, want the new workspace %v", e.core.setUp, w)
	}
	if got := e.one(`SELECT count(*)::text FROM workspaces WHERE id = $1`, w); got != "1" {
		t.Errorf("the workspace was undone: %s rows", got)
	}
	r := e.logs.Find(t, "could not set up the new workspace's starter content; the next start tries again")
	e.logs.AssertSafeFailure(t, r, "workspace_setup_failed", "secret detail")
}

func TestCreatingRefusesABadSlugABadNameAndATakenSlug(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, c := range []struct {
		slug, name string
		want       error
	}{
		{"Pay", "Payments", ErrInvalidSlug},
		{"pay--ments", "Payments", ErrInvalidSlug},
		{"payments", " ", workspaces.ErrInvalidName},
		{"payments", "a\nb", workspaces.ErrInvalidName},
		{"default", "Again", ErrSlugTaken},
	} {
		if _, err := e.svc.Create(t.Context(), admin, c.slug, c.name); !errors.Is(err, c.want) {
			t.Errorf("Create(%q, %q) = %v, want %v", c.slug, c.name, err, c.want)
		}
	}
	if got := e.one(`SELECT count(*)::text FROM workspaces`); got != "1" {
		t.Errorf("%s workspaces after refusals, want only the first", got)
	}
}

func TestAWorkspaceIsSuspendedResumedAndDeletedOnlyFromTheRightState(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.add("payments")
	state := func() string { return e.one(`SELECT state FROM workspaces WHERE id = $1`, w) }
	move := func(id uuid.UUID, to workspaces.State) error {
		return e.svc.Update(t.Context(), admin, id, Change{State: &to})
	}
	for _, to := range []workspaces.State{workspaces.Active, workspaces.Suspended, workspaces.Active, workspaces.Suspended} {
		if err := move(w, to); err != nil || state() != string(to) {
			t.Fatalf("move to %s = %v, state %s", to, err, state())
		}
	}
	if err := e.svc.Delete(t.Context(), admin, w); err != nil || state() != "deleting" {
		t.Fatalf("delete = %v, state %s", err, state())
	}
	var refused *workspaces.Refusal
	if err := e.svc.Delete(t.Context(), admin, w); !errors.As(err, &refused) || refused.State != "deleting" {
		t.Errorf("deleting twice = %v", err)
	}
	if err := move(w, workspaces.Active); !errors.As(err, &refused) {
		t.Errorf("resuming a deleting workspace = %v", err)
	}
	if want := []string{"workspace.create:payments:root", "workspace.suspend:payments:root", "workspace.resume:payments:root", "workspace.suspend:payments:root", "workspace.delete:payments:root"}; !slices.Equal(e.core.recorded, want) {
		t.Errorf("recorded %v, want %v", e.core.recorded, want)
	}
	if err := move(workspaces.First, workspaces.Suspended); !errors.Is(err, ErrFirstWorkspace) {
		t.Errorf("suspending the first workspace = %v", err)
	}
	if err := e.svc.Delete(t.Context(), admin, workspaces.First); !errors.Is(err, ErrFirstWorkspace) {
		t.Errorf("deleting the first workspace = %v", err)
	}
	if err := move(uuid.New(), workspaces.Suspended); !errors.Is(err, workspaces.ErrNotFound) {
		t.Errorf("an unknown workspace = %v", err)
	}
	if err := move(w, "purged"); !errors.Is(err, ErrInvalidState) {
		t.Errorf("an unknown state = %v", err)
	}
}

func TestPurgingADeletedWorkspaceLeavesNoRowOfItButItsAuditEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, bystander := uuid.New(), uuid.New()
	for slug, ws := range map[string]uuid.UUID{"payments": w, "bystander": bystander} {
		e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, $2)`, ws, slug)
		extensiontest.SeedEveryTable(t, e.d, ws)
	}
	first, beside := e.counts(workspaces.First), e.counts(bystander)
	if err := e.svc.Delete(t.Context(), admin, w); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT count(*)::text FROM workspaces WHERE id = $1`, w); got != "1" || len(e.core.destroyed) != 0 {
		t.Fatalf("a workspace deleted just now was purged before every server could stop serving it")
	}
	e.d.Exec(t, `UPDATE workspaces SET state_changed_at = now() - interval '1 hour' WHERE id = $1`, w)
	if err := e.svc.Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	for table, n := range e.counts(w) {
		if table == "audit_events" {
			if n == "0" {
				t.Errorf("the purge removed the workspace's audit events, which stay until retention")
			}
			continue
		}
		if n != "0" {
			t.Errorf("%s still holds %s rows of the purged workspace", table, n)
		}
	}
	for name, before := range map[uuid.UUID]map[string]string{workspaces.First: first, bystander: beside} {
		for table, n := range e.counts(name) {
			if before[table] != n {
				t.Errorf("%s of workspace %s went from %s to %s rows", table, name, before[table], n)
			}
		}
	}
	if got := e.one(`SELECT count(*)::text FROM workspaces WHERE id = $1`, w); got != "0" {
		t.Errorf("the workspace row is still there")
	}
	if !slices.Equal(e.core.destroyed, []uuid.UUID{w}) {
		t.Errorf("keys destroyed for %v", e.core.destroyed)
	}
	if want := []string{"workspace.delete:payments:root", "workspace.purge:payments:"}; !slices.Equal(e.core.recorded, want) {
		t.Errorf("recorded %v, want %v", e.core.recorded, want)
	}
}

func TestOneOrderedPassDeletesEveryTableOfASeededWorkspaceWithoutAFailedDelete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := uuid.New()
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'payments', 'payments')`, w)
	extensiontest.SeedEveryTable(t, e.d, w)
	tables, err := e.d.WorkspaceTables(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tables = slices.DeleteFunc(tables, func(table string) bool { return slices.Contains(keptAfterPurge, table) })

	deleted, stuck, cause := e.svc.purgePass(t.Context(), tables, w)

	if stuck != "" || cause != nil || deleted == 0 {
		t.Fatalf("pass deleted %d rows and stuck on %q: %v", deleted, stuck, cause)
	}
	for table, n := range e.counts(w) {
		if n != "0" && table != "audit_events" {
			t.Errorf("%s still holds %s rows after one pass", table, n)
		}
	}
}

func TestAWorkspaceThatCannotBePurgedDoesNotHoldUpTheOthers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	stuck, next := uuid.New(), uuid.New()
	for slug, ws := range map[string]uuid.UUID{"stuck": stuck, "next": next} {
		e.d.Exec(t, `INSERT INTO workspaces (id, slug, name, state, state_changed_at) VALUES ($1, $2, $2, 'deleting', now() - interval '1 hour')`, ws, slug)
		e.d.Exec(t, `INSERT INTO folders (workspace_id, title) VALUES ($1, 'Kept')`, ws)
	}
	e.d.Exec(t, `CREATE FUNCTION keep_stuck() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF OLD.workspace_id = '`+stuck.String()+`' THEN RAISE EXCEPTION 'held'; END IF; RETURN OLD; END $$`)
	e.d.Exec(t, `CREATE TRIGGER keep_stuck BEFORE DELETE ON folders FOR EACH ROW EXECUTE FUNCTION keep_stuck()`)
	if err := e.svc.Purge(t.Context()); err == nil {
		t.Error("the job succeeded though a workspace was not purged")
	}
	if got := e.one(`SELECT string_agg(slug, ' ' ORDER BY slug) FROM workspaces WHERE state = 'deleting'`); got != "stuck" {
		t.Errorf("left deleting: %s, want only the stuck workspace", got)
	}
	record := e.logs.Find(t, "workspace not purged")
	e.logs.AssertSafeFailure(t, record, "workspace_purge_failed")
	if record["workspace_slug"] != "stuck" {
		t.Errorf("logged %v", record)
	}
}

func admitAll(context.Context, pgx.Tx) error { return nil }
