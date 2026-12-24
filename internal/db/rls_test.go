package db_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

const insufficientPrivilege = "42501"

type twoWorkspaces struct {
	raw      *dbtest.Database
	d        *db.DB
	a, b     context.Context
	aID, bID string
	user     pgtype.UUID
	promptA  pgtype.UUID
	promptB  pgtype.UUID
}

func rawScalar[T any](t *testing.T, raw *dbtest.Database, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := raw.SQLDB(t).QueryRowContext(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func pgUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func seedTwoWorkspaces(t *testing.T, raw *dbtest.Database, d *db.DB) twoWorkspaces {
	t.Helper()
	b := workspace.Workspace{ID: uuid.New()}
	raw.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, b.ID, "b-"+b.ID.String()[:8])
	w := twoWorkspaces{
		raw: raw, d: d,
		a: workspace.With(t.Context(), workspace.Default()), aID: workspace.DefaultID,
		b: workspace.With(t.Context(), b), bID: b.ID.String(),
		user: pgUUID(t, rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups) VALUES ('test', 'ada', 'ada@example.com', 'Ada', '{}') RETURNING id::text`)),
	}
	raw.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, w.aID, w.user)
	insert := func(ctx context.Context, name string) pgtype.UUID {
		row, err := d.Queries().InsertSavedPrompt(ctx, dbsqlc.InsertSavedPromptParams{OwnerID: w.user, Name: name, Body: "body", Shared: true})
		if err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
		return row.ID
	}
	w.promptA = insert(w.a, "same name")
	w.promptB = insert(w.b, "same name")
	return w
}

func (w twoWorkspaces) countIn(ctx context.Context, t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := db.ScopedPool(w.d).QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func checkWorkspacesAreSeparate(t *testing.T, w twoWorkspaces) {
	t.Helper()
	if got := rawScalar[string](t, w.raw, `SELECT workspace_id::text FROM saved_prompts WHERE id = $1`, w.promptA); got != w.aID {
		t.Errorf("an insert from workspace A landed in %s", got)
	}
	if got := rawScalar[string](t, w.raw, `SELECT workspace_id::text FROM saved_prompts WHERE id = $1`, w.promptB); got != w.bID {
		t.Errorf("an insert from workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM saved_prompts`); n != 1 {
		t.Errorf("workspace A sees %d prompts, want its own one", n)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM saved_prompts WHERE id = $1`, w.promptB); n != 0 {
		t.Error("workspace A sees workspace B's prompt")
	}
	scoped := db.ScopedPool(w.d)
	tag, err := scoped.Exec(w.a, `UPDATE saved_prompts SET body = 'changed' WHERE id = $1`, w.promptB)
	if err != nil || tag.RowsAffected() != 0 {
		t.Errorf("workspace A updated workspace B's prompt: %v, %v", tag, err)
	}
	tag, err = scoped.Exec(w.a, `DELETE FROM saved_prompts WHERE id = $1`, w.promptB)
	if err != nil || tag.RowsAffected() != 0 {
		t.Errorf("workspace A deleted workspace B's prompt: %v, %v", tag, err)
	}
	var pgErr *pgconn.PgError
	_, err = scoped.Exec(w.a, `INSERT INTO saved_prompts (owner_id, name, body, workspace_id) VALUES ($1, 'smuggled', 'x', $2)`, w.user, w.bID)
	if !errors.As(err, &pgErr) || pgErr.Code != insufficientPrivilege {
		t.Errorf("workspace A inserting into workspace B = %v, want a row-level security refusal", err)
	}
	if got := rawScalar[string](t, w.raw, `SELECT body FROM saved_prompts WHERE id = $1`, w.promptB); got != "body" {
		t.Errorf("workspace B's prompt reads %q", got)
	}
	if !enforced(t, w.d) {
		t.Error("row security reads as not enforced")
	}
}

func enforced(t *testing.T, d *db.DB) bool {
	t.Helper()
	active, err := d.RowSecurityEnforced(workspace.With(t.Context(), workspace.Default()))
	if err != nil {
		t.Fatal(err)
	}
	return active
}

func checkNothingLeaks(t *testing.T, w twoWorkspaces) {
	t.Helper()
	var user, setting string
	if err := db.BarePool(w.d).QueryRow(t.Context(), `SELECT current_user, `+currentWorkspace[len("SELECT "):]).Scan(&user, &setting); err != nil {
		t.Fatal(err)
	}
	if user == w.raw.AppRole() || setting != "" {
		t.Errorf("the next statement on the connection ran as %s in %q", user, setting)
	}
}

func TestEveryExecModeKeepsAWorkspaceToItsOwnRows(t *testing.T) {
	t.Parallel()
	for _, mode := range execModes {
		t.Run("mode="+mode, func(t *testing.T) {
			t.Parallel()
			raw, d := oneConnection(t, mode)
			bare := db.BarePool(d)
			const countAll = `SELECT count(*) FROM saved_prompts`
			var before int
			if err := bare.QueryRow(t.Context(), countAll).Scan(&before); err != nil {
				t.Fatal(err)
			}
			w := seedTwoWorkspaces(t, raw, d)
			checkWorkspacesAreSeparate(t, w)
			if n := w.countIn(w.b, t, countAll); n != 1 {
				t.Errorf("a statement prepared before the role switch sees %d prompts from workspace B, want 1", n)
			}
			var after int
			if err := bare.QueryRow(t.Context(), countAll).Scan(&after); err != nil || after != before+2 {
				t.Errorf("the login sees %d prompts after the scoped statements, %v, want %d", after, err, before+2)
			}
			checkNothingLeaks(t, w)
		})
	}
}

func TestAStatementAsTheAppRoleWithoutAWorkspaceFails(t *testing.T) {
	t.Parallel()
	raw, d := oneConnection(t, "")
	seedTwoWorkspaces(t, raw, d)
	for _, sql := range []string{`SELECT count(*) FROM saved_prompts`, `INSERT INTO dashboard_views (user_id, dashboard_id) VALUES (gen_random_uuid(), gen_random_uuid())`} {
		b := &pgx.Batch{}
		b.Queue(`SELECT set_config('role', $1, true)`, raw.AppRole())
		b.Queue(sql)
		results := db.BarePool(d).SendBatch(t.Context(), b)
		_, err := results.Exec()
		if err == nil {
			_, err = results.Exec()
		}
		_ = results.Close()
		if err == nil {
			t.Errorf("%s ran as the app role with no workspace", sql)
		}
	}
}

func TestATransactionAndAReadRunAsTheAppRole(t *testing.T) {
	t.Parallel()
	raw, d := oneConnection(t, "simple_protocol")
	w := seedTwoWorkspaces(t, raw, d)
	q := raw.Queries()
	opsA, opsB := folderIn(w.a, t, q, "Ops").ID, folderIn(w.b, t, q, "Ops").ID
	firstB, secondB := dashboardIn(w.b, t, q, opsB, w.user, "First"), dashboardIn(w.b, t, q, opsB, w.user, "Second")
	boardA := dashboardIn(w.a, t, q, opsA, w.user, "Board")
	err := d.InTx(w.b, func(q *dbsqlc.Queries) error {
		if err := q.SetHomeDashboard(w.b, dbsqlc.SetHomeDashboardParams{UserID: w.user, DashboardID: firstB.ID}); err != nil {
			return err
		}
		return q.SetHomeDashboard(w.b, dbsqlc.SetHomeDashboardParams{UserID: w.user, DashboardID: secondB.ID})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Queries().SetHomeDashboard(w.a, dbsqlc.SetHomeDashboardParams{UserID: w.user, DashboardID: boardA.ID}); err != nil {
		t.Fatal(err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_bookmarks WHERE kind = 'home' AND user_id = $1`, w.user); n != 2 {
		t.Errorf("one user has %d home dashboards, want one in each workspace", n)
	}
	var seen int
	if err := d.ReadWithin(w.b, time.Minute, func(r db.Rows) error {
		rows, err := r.Query(w.b, `SELECT count(*)::int FROM saved_prompts`)
		if err != nil {
			return err
		}
		seen, err = pgx.CollectExactlyOneRow(rows, pgx.RowTo[int])
		return err
	}); err != nil || seen != 1 {
		t.Errorf("ReadWithin in workspace B saw %d prompts, %v, want 1", seen, err)
	}
	checkNothingLeaks(t, w)
}

func TestALoginThatOwnsTheTablesIsHeldToItsWorkspaceToo(t *testing.T) {
	t.Parallel()
	owned := dbtest.NewOwnedByLogin(t, slog.New(slog.DiscardHandler), "observebase_owner", dbtest.AdminGrantsTheAppRole)
	w := seedTwoWorkspaces(t, owned, owned.DB)
	checkWorkspacesAreSeparate(t, w)
	var all int64
	if err := owned.InOwnerTx(t.Context(), func(q *dbsqlc.Queries) error {
		var err error
		all, err = q.CountSavedPromptsByOwner(t.Context(), w.user)
		return err
	}); err != nil || all != 2 {
		t.Errorf("the owner path sees %d prompts, %v, want both workspaces' 2", all, err)
	}
}

func TestALoginWithoutTheAppRoleStartsWithOneWarningAndNoEnforcement(t *testing.T) {
	t.Parallel()
	logger, logs := logtest.New()
	owned := dbtest.NewOwnedByLogin(t, logger, "observebase_ungranted", dbtest.NoAppRole)
	record := logs.Find(t, "row security is not enforced: the app role is unavailable")
	logs.AssertSafeFailure(t, record, "app_role_unavailable", "observebase_ungranted")
	if record["step"] != "create" || record["role"] != owned.AppRole() {
		t.Errorf("the warning names step %v and role %v, want create and %s", record["step"], record["role"], owned.AppRole())
	}
	if enforced(t, owned.DB) {
		t.Error("row security reads as enforced")
	}
	ctx := workspace.With(t.Context(), workspace.Default())
	user := pgUUID(t, rawScalar[string](t, owned, `INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups) VALUES ('test', 'bo', 'bo@example.com', 'Bo', '{}') RETURNING id::text`))
	if _, err := owned.Queries().InsertSavedPrompt(ctx, dbsqlc.InsertSavedPromptParams{OwnerID: user, Name: "kept", Body: "body"}); err != nil {
		t.Fatalf("a server without the app role cannot write: %v", err)
	}
}

func TestEnsuringTheAppRoleIsIdempotentAndSafeTwiceAtOnce(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `REVOKE ALL ON ALL TABLES IN SCHEMA public FROM `+d.AppRole())
	d.Exec(t, `REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM `+d.AppRole())
	if len(d.UngrantedRelations(t)) == 0 {
		t.Fatal("nothing was revoked")
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			other := open(t, db.Config{URL: d.URL()})
			errs[i] = other.EnsureAppRole(t.Context())
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("two servers ensuring the app role at once: %v", err)
	}
	if err := d.EnsureAppRole(t.Context()); err != nil {
		t.Fatalf("ensuring it again: %v", err)
	}
	if missing := d.UngrantedRelations(t); len(missing) != 0 {
		t.Errorf("the app role still lacks %v", missing)
	}
}

func TestEachDatabaseHasItsOwnAppRole(t *testing.T) {
	t.Parallel()
	for _, rights := range []dbtest.LoginRights{dbtest.AdminGrantsTheAppRole, dbtest.LoginCreatesRoles} {
		suffix := map[dbtest.LoginRights]string{dbtest.AdminGrantsTheAppRole: "granted", dbtest.LoginCreatesRoles: "creator"}[rights]
		t.Run(suffix, func(t *testing.T) {
			t.Parallel()
			one := dbtest.NewOwnedByLogin(t, slog.New(slog.DiscardHandler), "observebase_one_"+suffix, rights)
			two := dbtest.NewOwnedByLogin(t, slog.New(slog.DiscardHandler), "observebase_two_"+suffix, rights)
			if one.AppRole() == two.AppRole() {
				t.Fatalf("two databases share the app role %s", one.AppRole())
			}
			for _, d := range []*dbtest.Database{one, two} {
				if !enforced(t, d.DB) {
					t.Errorf("row security is not enforced in the database of %s", d.AppRole())
				}
			}
			if rawScalar[bool](t, one, `SELECT pg_has_role('observebase_one_`+suffix+`', $1, 'MEMBER')`, two.AppRole()) {
				t.Errorf("the login of one database is a member of %s", two.AppRole())
			}
			if _, err := db.BarePool(one.DB).Exec(t.Context(), `SELECT set_config('role', $1, true)`, two.AppRole()); err == nil {
				t.Errorf("the login of one database can assume %s", two.AppRole())
			}
		})
	}
}

func TestARelationTheLoginCannotGrantLeavesTheRestEnforced(t *testing.T) {
	t.Parallel()
	d := dbtest.NewOwnedByLogin(t, slog.New(slog.DiscardHandler), "observebase_not_all_owner", dbtest.AdminGrantsTheAppRole)
	d.Exec(t, `DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'observebase_someone_else') THEN CREATE ROLE observebase_someone_else NOLOGIN; END IF; END $$`)
	d.Exec(t, `CREATE TABLE someone_elses (id int)`)
	d.Exec(t, `ALTER TABLE someone_elses OWNER TO observebase_someone_else`)
	if err := d.EnsureAppRole(t.Context()); err != nil {
		t.Fatalf("a relation the login cannot grant stopped the app role step: %v", err)
	}
	if !enforced(t, d.DB) {
		t.Error("row security is not enforced")
	}
	if missing := d.UngrantedRelations(t); len(missing) != 1 || missing[0] != "someone_elses" {
		t.Errorf("the app role lacks %v, want only someone_elses", missing)
	}
}

func TestAViewOverAnInvokerViewKeepsToItsWorkspace(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	w := seedTwoWorkspaces(t, d, d.DB)
	d.Exec(t, `CREATE VIEW inner_prompts WITH (security_invoker = true) AS SELECT id FROM saved_prompts`)
	d.Exec(t, `CREATE VIEW outer_prompts AS SELECT id FROM inner_prompts`)
	if err := d.EnsureAppRole(t.Context()); err != nil {
		t.Fatal(err)
	}
	if problems := dbtest.IsolationProblems(t, d); len(problems) != 0 {
		t.Errorf("the isolation check flags %q", problems)
	}
	if n := w.countIn(w.b, t, `SELECT count(*)::int FROM outer_prompts`); n != 1 {
		t.Errorf("an owner's view over an invoker view shows workspace B %d prompts, want its 1", n)
	}
}

func TestTheAppRoleIsNamedAsTheDocsComputeIt(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	const docs = `SELECT CASE WHEN $1 ~ '^[a-z0-9_]{1,47}$' THEN 'observebase_app_' || $1 ELSE 'observebase_app_' || left(md5($1), 16) END`
	for _, name := range []string{"observebase", "observebase_prod_2", "Observebase", "observebase-prod", strings.Repeat("a", 47), strings.Repeat("a", 48), "ünïcode"} {
		got := db.AppRole(name)
		if want := rawScalar[string](t, raw, docs, name); got != want {
			t.Errorf("AppRole(%q) = %s, the docs compute %s", name, got, want)
		}
		if len(got) > 63 {
			t.Errorf("AppRole(%q) = %s is longer than a Postgres name", name, got)
		}
	}
}

func TestTheAppRoleMayUseEveryRelation(t *testing.T) {
	t.Parallel()
	if missing := dbtest.New(t).UngrantedRelations(t); len(missing) != 0 {
		t.Errorf("the app role lacks %v", missing)
	}
}
