package db_test

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestEveryTableIsInAWorkspaceOrListed(t *testing.T) {
	t.Parallel()
	for _, problem := range dbtest.IsolationProblems(t, dbtest.New(t)) {
		t.Error(problem)
	}
}

const (
	notConverted      = " needs a workspace_id uuid NOT NULL column with a foreign key to workspaces, row-level security and only policies comparing workspace_id with current_setting('observebase.workspace_id'), or a place on the Shared list with a reason"
	sharedButIn       = " is on the Shared list but has a workspace_id column or a policy; take it off the list or drop them"
	stillInAWorkspace = " still has a workspace_id column, a policy or row-level security after the way back"
	noKeyStale        = " is listed as having no foreign key to workspaces, but has one or no reason is given; take it off the list or give the reason"
	onBothLists       = " is on both the Shared list and the NoWorkspaceKey list; it cannot be both"
	sharedNoReason    = " is on the Shared list without a reason"
	appRoleBroad      = " is the app role and must not be a superuser, bypass row-level security or own a table"
	viewNotIsolated   = " reads a table in a workspace, so it needs security_invoker or a workspace_id filter on every such table it reads"
	ownerRights       = " is SECURITY DEFINER, so it runs with its owner's rights and bypasses row-level security wherever it is called"
)

func isolationProblemsExcept(t *testing.T, d *dbtest.Database, notYet []string) []string {
	t.Helper()
	var kept []string
	for _, problem := range dbtest.IsolationProblems(t, d) {
		if strings.HasSuffix(problem, dbtest.ListedButMissing) {
			continue
		}
		if !slices.ContainsFunc(notYet, func(table string) bool { return strings.HasPrefix(problem, table+" ") }) {
			kept = append(kept, problem)
		}
	}
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `
		SELECT c.relname FROM pg_class c
		WHERE c.relnamespace = 'public'::regnamespace AND c.relname = ANY($1)
		  AND (c.relrowsecurity
		       OR EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'workspace_id' AND a.attnum > 0 AND NOT a.attisdropped)
		       OR EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = c.oid))
		ORDER BY c.relname`, notYet)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, table+stillInAWorkspace)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return kept
}

func TestTheWayBackMustLeaveEachListedTableOutOfItsWorkspace(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	got := isolationProblemsExcept(t, d, []string{"saved_prompts", "teams"})
	want := []string{"saved_prompts" + stillInAWorkspace, "teams" + stillInAWorkspace}
	if !slices.Equal(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
}

func TestATableOnlyPartlyInAWorkspaceFailsTheIsolationCheck(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	inWorkspace := func(table, policy string) {
		d.Exec(t, `CREATE TABLE `+table+` (id int, workspace_id uuid NOT NULL REFERENCES workspaces (id))`)
		d.Exec(t, `ALTER TABLE `+table+` ENABLE ROW LEVEL SECURITY`)
		d.Exec(t, `CREATE POLICY `+table+`_workspace ON `+table+` `+policy)
	}
	const scoped = `USING (workspace_id = current_setting('observebase.workspace_id')::uuid)`
	inWorkspace("converted_probe", scoped)
	inWorkspace("missing_ok_probe", `USING (workspace_id = current_setting('observebase.workspace_id', true)::uuid)`)
	inWorkspace("weak_probe", `USING (workspace_id IS NOT NULL)`)
	inWorkspace("widened_probe", `USING (workspace_id = current_setting('observebase.workspace_id')::uuid OR true)`)
	inWorkspace("weak_check_probe", `USING (workspace_id = current_setting('observebase.workspace_id')::uuid) WITH CHECK (true)`)
	inWorkspace("second_policy_probe", scoped)
	d.Exec(t, `CREATE POLICY second_policy_probe_open ON second_policy_probe FOR SELECT USING (true)`)
	inWorkspace("forced_probe", scoped)
	d.Exec(t, `ALTER TABLE forced_probe FORCE ROW LEVEL SECURITY`)
	d.Exec(t, `CREATE TABLE disabled_probe (id int, workspace_id uuid NOT NULL REFERENCES workspaces (id))`)
	inWorkspace("no_key_probe", scoped)
	d.Exec(t, `ALTER TABLE no_key_probe DROP CONSTRAINT no_key_probe_workspace_id_fkey`)
	inWorkspace("nullable_probe", scoped)
	d.Exec(t, `ALTER TABLE nullable_probe ALTER COLUMN workspace_id DROP NOT NULL`)
	inWorkspace("other_key_probe", scoped)
	d.Exec(t, `ALTER TABLE other_key_probe DROP CONSTRAINT other_key_probe_workspace_id_fkey, ADD COLUMN parent uuid REFERENCES workspaces (id)`)
	d.Exec(t, `CREATE POLICY disabled_probe_workspace ON disabled_probe `+scoped)
	d.Exec(t, `CREATE TABLE unlisted_probe (id int)`)
	d.Exec(t, `CREATE TABLE decoy_migrations (id int)`)
	d.Exec(t, `CREATE TABLE audit_events_probe PARTITION OF audit_events FOR VALUES FROM ('2001-01-01') TO ('2001-01-02')`)
	d.Exec(t, `ALTER TABLE jobs ADD COLUMN workspace_id uuid`)
	d.Exec(t, `ALTER TABLE jobs ENABLE ROW LEVEL SECURITY`)
	d.Exec(t, `CREATE POLICY jobs_workspace ON jobs `+scoped)
	d.Exec(t, `DROP TABLE instance`)
	d.Exec(t, `CREATE VIEW owner_rights_probe AS SELECT c.id FROM converted_probe c JOIN unlisted_probe u ON u.id = c.id`)
	d.Exec(t, `CREATE VIEW invoker_probe WITH (security_invoker = true) AS SELECT c.id FROM converted_probe c`)
	d.Exec(t, `CREATE VIEW filtered_probe AS SELECT c.id FROM converted_probe c
		JOIN unlisted_probe u ON u.id = c.id
		WHERE c.workspace_id = current_setting('observebase.workspace_id')::uuid AND EXISTS (
			SELECT 1 FROM converted_probe WHERE converted_probe.workspace_id = current_setting('observebase.workspace_id')::uuid)`)
	d.Exec(t, `CREATE VIEW half_filtered_probe AS SELECT c.id FROM converted_probe c
		WHERE c.workspace_id = current_setting('observebase.workspace_id')::uuid AND EXISTS (SELECT 1 FROM converted_probe o WHERE o.id = c.id)`)
	d.Exec(t, `CREATE VIEW unconverted_probe AS SELECT u.id FROM unlisted_probe u`)
	const filter = `workspace_id = current_setting('observebase.workspace_id')::uuid`
	d.Exec(t, `CREATE VIEW alias_suffix_probe AS SELECT src.id FROM converted_probe src JOIN converted_probe rc ON rc.id = src.id WHERE src.`+filter)
	d.Exec(t, `CREATE VIEW or_probe AS SELECT c.id FROM converted_probe c WHERE c.`+filter+` OR c.id = 1`)
	d.Exec(t, `CREATE VIEW nested_or_probe AS SELECT c.id FROM converted_probe c WHERE c.id > 0 AND (c.`+filter+` OR c.id = 1)`)
	d.Exec(t, `CREATE VIEW not_probe AS SELECT c.id FROM converted_probe c WHERE NOT (c.`+filter+`)`)
	d.Exec(t, `CREATE VIEW left_join_probe AS SELECT u.id FROM unlisted_probe u LEFT JOIN converted_probe c ON c.id = u.id AND c.`+filter)
	d.Exec(t, `CREATE VIEW right_join_probe AS SELECT u.id FROM unlisted_probe u RIGHT JOIN converted_probe c ON c.id = u.id AND c.`+filter)
	d.Exec(t, `CREATE VIEW sampled_probe AS SELECT id FROM converted_probe TABLESAMPLE system (100) WHERE converted_probe.`+filter)
	d.Exec(t, `CREATE VIEW union_probe AS SELECT c.id FROM converted_probe c WHERE c.`+filter+` UNION SELECT o.id FROM converted_probe o`)
	d.Exec(t, `CREATE VIEW outer_over_invoker_probe AS SELECT id FROM invoker_probe`)
	d.Exec(t, `CREATE FUNCTION definer_probe() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'`)
	want := []string{
		"instance is listed but no such table exists",
		"decoy_migrations" + notConverted,
		"disabled_probe" + notConverted,
		"jobs" + sharedButIn,
		"missing_ok_probe" + notConverted,
		"no_key_probe" + notConverted,
		"nullable_probe" + notConverted,
		"other_key_probe" + notConverted,
		"second_policy_probe" + notConverted,
		"unlisted_probe" + notConverted,
		"weak_check_probe" + notConverted,
		"weak_probe" + notConverted,
		"widened_probe" + notConverted,
		"alias_suffix_probe" + viewNotIsolated,
		"half_filtered_probe" + viewNotIsolated,
		"nested_or_probe" + viewNotIsolated,
		"not_probe" + viewNotIsolated,
		"or_probe" + viewNotIsolated,
		"owner_rights_probe" + viewNotIsolated,
		"right_join_probe" + viewNotIsolated,
		"union_probe" + viewNotIsolated,
		"definer_probe()" + ownerRights,
	}
	if got := dbtest.IsolationProblems(t, d); !slices.Equal(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
}

func TestAnEditionsTablesPassTheIsolationCheckFromTheirOwnLists(t *testing.T) {
	t.Parallel()
	empty := dbtest.NewUnmigrated(t)
	d := openWithSets(t, empty, slog.New(slog.DiscardHandler), db.MigrationSet{Prefix: "ee_", Files: setFiles("CREATE TABLE ee_widgets (id int);")})
	if _, err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := dbtest.IsolationProblems(t, empty), []string{"ee_widgets" + notConverted}; !slices.Equal(got, want) {
		t.Errorf("problems without the edition's list = %q, want %q", got, want)
	}
	shared := dbtest.Tables{Shared: map[string]string{"ee_widgets": "A catalogue of the edition's widgets, the same for every workspace."}}
	if got := dbtest.IsolationProblems(t, empty, shared); len(got) != 0 {
		t.Errorf("problems with the edition's list = %q", got)
	}
	noReason := dbtest.Tables{Shared: map[string]string{"ee_widgets": ""}}
	if got, want := dbtest.IsolationProblems(t, empty, noReason), []string{"ee_widgets" + sharedNoReason}; !slices.Equal(got, want) {
		t.Errorf("problems with no reason = %q, want %q", got, want)
	}
	if got, want := dbtest.IsolationProblems(t, empty, dbtest.Tables{Shared: map[string]string{"ee_widgets": "x", "ee_gone": "x"}}), []string{"ee_gone is listed but no such table exists"}; !slices.Equal(got, want) {
		t.Errorf("problems with a table that does not exist = %q, want %q", got, want)
	}
}

func TestATableWithoutAForeignKeyToWorkspacesNeedsAReasonOnItsList(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `CREATE TABLE trail_probe (id int, workspace_id uuid NOT NULL)`)
	d.Exec(t, `ALTER TABLE trail_probe ENABLE ROW LEVEL SECURITY`)
	d.Exec(t, `CREATE POLICY trail_probe_workspace ON trail_probe USING (workspace_id = current_setting('observebase.workspace_id')::uuid)`)
	if got, want := dbtest.IsolationProblems(t, d), []string{"trail_probe" + notConverted}; !slices.Equal(got, want) {
		t.Errorf("problems without a list = %q, want %q", got, want)
	}
	listed := dbtest.Tables{NoWorkspaceKey: map[string]string{"trail_probe": "It outlives its workspace."}}
	if got := dbtest.IsolationProblems(t, d, listed); len(got) != 0 {
		t.Errorf("problems with the list = %q", got)
	}
	d.Exec(t, `ALTER TABLE trail_probe ADD FOREIGN KEY (workspace_id) REFERENCES workspaces (id)`)
	if got, want := dbtest.IsolationProblems(t, d, listed), []string{"trail_probe" + noKeyStale}; !slices.Equal(got, want) {
		t.Errorf("problems with a stale list = %q, want %q", got, want)
	}
}

func TestATableOnTheSharedAndTheNoWorkspaceKeyListsIsReported(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	got := dbtest.IsolationProblems(t, d, dbtest.Tables{Shared: map[string]string{"audit_events": "A reason."}})
	if !slices.Contains(got, "audit_events"+onBothLists) {
		t.Errorf("problems = %q, want one for audit_events being on both lists", got)
	}
}

func TestTheAppRoleMustNotBypassRowLevelSecurityOrOwnATable(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, change string }{
		{"a superuser", `ALTER ROLE %s SUPERUSER`},
		{"BYPASSRLS", `ALTER ROLE %s BYPASSRLS`},
		{"a table owner", `ALTER TABLE saved_prompts OWNER TO %s`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := dbtest.New(t)
			if err := d.EnsureAppRole(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := dbtest.IsolationProblems(t, d); len(got) != 0 {
				t.Fatalf("problems before the change = %q", got)
			}
			d.Exec(t, fmt.Sprintf(c.change, d.AppRole()))
			if got, want := dbtest.IsolationProblems(t, d), []string{d.AppRole() + appRoleBroad}; !slices.Equal(got, want) {
				t.Errorf("problems = %q, want %q", got, want)
			}
		})
	}
}
