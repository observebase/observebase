package contract

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func loadedFixture(t *testing.T) *dbtest.Database {
	t.Helper()
	raw, err := os.ReadFile(fixturePath())
	if err != nil {
		t.Fatal(err)
	}
	d := dbtest.New(t)
	loadFixture(t, d, string(raw))
	return d
}

func fixturePath() string {
	_, here, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(here), "..", "..", "db", "dbtest", "conversations_fixture.sql")
}

func loadFixture(t *testing.T, d *dbtest.Database, fixture string) {
	t.Helper()
	ctx := t.Context()
	conn := d.SQLDB(t)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SET LOCAL session_replication_role = replica"); err != nil {
		t.Fatal(err)
	}
	recordedAt, rows, _ := strings.Cut(strings.TrimSpace(fixture), ";\n")
	if _, err := tx.ExecContext(ctx, recordedAt); err != nil {
		t.Fatalf("read when the fixture was recorded: %v", err)
	}
	if _, err := tx.ExecContext(ctx, addMonthsSinceRecording); err != nil {
		t.Fatalf("add the months since the recording: %v", err)
	}
	for stmt := range strings.SplitSeq(rows, ";\n") {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("load the fixture: %v in %.200s", err, stmt)
		}
	}
	if _, err := tx.ExecContext(ctx, rebaseFixture); err != nil {
		t.Fatalf("rebase the fixture: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

const addMonthsSinceRecording = `SELECT run_events_add_partition(month::date)
FROM generate_series(
  date_trunc('month', current_setting('observebase.fixture_at')::timestamptz AT TIME ZONE 'UTC') - interval '1 month',
  now() AT TIME ZONE 'UTC',
  interval '1 month') AS month`

const rebaseFixture = `DO $rebase$
DECLARE
  shift interval := now() - current_setting('observebase.fixture_at')::timestamptz;
  tab record;
  seq record;
BEGIN
  FOR tab IN
    SELECT c.relname AS name, string_agg(
      CASE format_type(a.atttypid, a.atttypmod)
        WHEN 'xid8' THEN format('%1$I = CASE WHEN %1$I IS NULL THEN NULL ELSE pg_current_xact_id() END', a.attname)
        ELSE format('%1$I = CASE WHEN %1$I < now() + interval ''1000 years'' THEN %1$I + $1 ELSE %1$I END', a.attname)
      END, ', ') AS assignments
    FROM pg_class c
    JOIN pg_namespace ns ON ns.oid = c.relnamespace
    JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped AND a.attgenerated = ''
    WHERE ns.nspname = 'public' AND c.relkind IN ('r', 'p') AND NOT c.relispartition
      AND format_type(a.atttypid, a.atttypmod) IN ('timestamp with time zone', 'xid8')
    GROUP BY c.relname
  LOOP
    EXECUTE format('UPDATE %I SET %s', tab.name, tab.assignments) USING shift;
  END LOOP;
  FOR seq IN
    SELECT s.relname AS seq, t.relname AS tab, a.attname AS name
    FROM pg_depend dep
    JOIN pg_class s ON s.oid = dep.objid AND s.relkind = 'S'
    JOIN pg_class t ON t.oid = dep.refobjid
    JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = dep.refobjsubid
  LOOP
    EXECUTE format('SELECT setval(%L, greatest((SELECT max(%I) FROM %I), 1))', seq.seq, seq.name, seq.tab);
  END LOOP;
END
$rebase$`
