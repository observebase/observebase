package db_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

const (
	workspaceCompare = `workspace_id = current_setting('observebase.workspace_id')::uuid`
	probeSeed        = `INSERT INTO %s (workspace_id, note) VALUES ($1::uuid, 'seed')`
)

func probeTable(t *testing.T, d *dbtest.Database, name, policy string) {
	t.Helper()
	d.Exec(t, fmt.Sprintf(`CREATE TABLE %s (id uuid NOT NULL DEFAULT gen_random_uuid(), note text NOT NULL, workspace_id uuid NOT NULL REFERENCES workspaces (id))`, name))
	d.Exec(t, fmt.Sprintf(`ALTER TABLE %s ENABLE ROW LEVEL SECURITY`, name))
	d.Exec(t, fmt.Sprintf(`CREATE POLICY %s_workspace ON %s %s`, name, name, policy))
}

func seededProbe(name string) dbtest.Tables {
	return dbtest.Tables{Seeds: []dbtest.Seed{{Table: name, SQL: fmt.Sprintf(probeSeed, name)}}}
}

func TestEveryTableKeepsAWorkspaceToItsOwnRows(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	for _, problem := range dbtest.IsolationRowProblems(t, d) {
		t.Error(problem)
	}
}

func TestAnEditionsTableWithASeedPassesTheRowCheck(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	probeTable(t, d, "ee_notes", `USING (`+workspaceCompare+`) WITH CHECK (`+workspaceCompare+`)`)
	if got := dbtest.IsolationRowProblems(t, d, seededProbe("ee_notes")); len(got) != 0 {
		t.Errorf("problems = %q", got)
	}
}

func TestATableWithoutASeedFailsTheRowCheck(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	probeTable(t, d, "unseeded_probe", `USING (`+workspaceCompare+`) WITH CHECK (`+workspaceCompare+`)`)
	got := dbtest.IsolationRowProblems(t, d)
	if len(got) != 1 || !strings.Contains(got[0], "add a seed for unseeded_probe") {
		t.Errorf("problems = %q, want one asking for a seed for unseeded_probe", got)
	}
}

func TestAPolicyThatLetsAnotherWorkspaceThroughFailsEveryRowCheck(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	probeTable(t, d, "leaky_probe", `USING (true) WITH CHECK (true)`)
	got := strings.Join(dbtest.IsolationRowProblems(t, d, seededProbe("leaky_probe")), "\n")
	for _, want := range []string{"a read as workspace", "an update of another workspace's row", "a delete of another workspace's row", "an insert naming workspace", "a read with no workspace set did not fail"} {
		if !strings.Contains(got, want) {
			t.Errorf("problems lack %q:\n%s", want, got)
		}
	}
}

func TestATableWithRowLevelSecurityTurnedOffFailsTheRowCheck(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `ALTER TABLE saved_prompts DISABLE ROW LEVEL SECURITY`)
	got := dbtest.IsolationRowProblems(t, d)
	if len(got) == 0 {
		t.Fatal("no problems with row-level security off on saved_prompts")
	}
	for _, problem := range got {
		if !strings.HasPrefix(problem, "saved_prompts: ") {
			t.Errorf("problem %q is about another table", problem)
		}
	}
}

func TestASeedNamingATableThatDoesNotExistIsReported(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	probeTable(t, d, "named_probe", `USING (`+workspaceCompare+`) WITH CHECK (`+workspaceCompare+`)`)
	wrongName := dbtest.Tables{Seeds: []dbtest.Seed{{Table: "no_such_probe", SQL: fmt.Sprintf(probeSeed, "named_probe")}}}
	got := dbtest.IsolationRowProblems(t, d, wrongName)
	want := []string{"no_such_probe has a seed but no such table exists; fix the Table of the seed", "named_probe: add a seed for named_probe"}
	if !slices.Equal(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
}
