package db_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestTheInboxReadsItsIndex(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	for _, types := range inboxTypeLists(t) {
		if plan := planWithoutSeqScan(t, d, `SELECT seq FROM activity a WHERE a.workspace_id = '`+workspace.DefaultID+`' AND `+types+` ORDER BY a.xid DESC, a.seq DESC LIMIT 1`); !strings.Contains(plan, "activity_inbox_idx") {
			t.Errorf("the inbox does not read its index:\n%s", plan)
		}
	}
}

func inboxTypeLists(t *testing.T) []string {
	t.Helper()
	queries, err := os.ReadFile("queries/inbox.sql")
	if err != nil {
		t.Fatal(err)
	}
	lists := regexp.MustCompile(`a\.type IN \('proposal\.opened'[^)]*\)`).FindAllString(string(queries), -1)
	if len(lists) != 2 {
		t.Fatalf("the inbox queries name %d lists of types, want 2", len(lists))
	}
	return lists
}

func planWithoutSeqScan(t *testing.T, d *dbtest.Database, query string) string {
	t.Helper()
	tx, err := d.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(t.Context(), `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.QueryContext(t.Context(), `EXPLAIN `+query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return plan.String()
}
