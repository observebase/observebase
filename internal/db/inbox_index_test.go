package db_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestTheInboxReadsItsIndexAfterAnInterruptedBuild(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	usesTheIndex := func(when string) {
		t.Helper()
		var names string
		if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(c.relname || ' ' || i.indisvalid, ', ') FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname LIKE 'activity_inbox%'`).Scan(&names); err != nil {
			t.Fatal(err)
		}
		if names != "activity_inbox_idx true" {
			t.Errorf("%s: inbox indexes = %s", when, names)
		}
		for _, types := range inboxTypeLists(t) {
			if plan := planWithoutSeqScan(t, d, `SELECT seq FROM activity a WHERE a.workspace_id = '`+workspace.DefaultID+`' AND `+types+` ORDER BY a.xid DESC, a.seq DESC LIMIT 1`); !strings.Contains(plan, "activity_inbox_idx") {
				t.Errorf("%s: the inbox does not read its index:\n%s", when, plan)
			}
		}
	}
	usesTheIndex("on a new database")

	d.Exec(t, `DROP INDEX activity_inbox_idx`)
	d.Exec(t, `CREATE INDEX activity_inbox_idx ON activity (workspace_id, xid, seq) WHERE type = 'proposal.opened'`)
	d.Exec(t, `CREATE INDEX activity_inbox_next_idx ON activity (workspace_id, xid, seq) WHERE type = 'proposal.opened'`)
	d.Exec(t, `UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'activity_inbox_next_idx'::regclass`)
	body, err := os.ReadFile("migrations/00043_activity_inbox_index.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, up, _ := strings.Cut(string(body), "-- +goose Up")
	for _, when := range []string{"after an interrupted build", "after a second run"} {
		for _, statement := range strings.Split(up, ";") {
			if strings.TrimSpace(statement) != "" {
				d.Exec(t, statement)
			}
		}
		usesTheIndex(when)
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
