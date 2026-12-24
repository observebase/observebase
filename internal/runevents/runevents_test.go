package runevents

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

func partitionNames(t *testing.T, d *dbtest.Database) []string {
	t.Helper()
	rows, err := d.Queries().ListRunEventsPartitions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Name
	}
	return names
}

func name(month time.Time) string { return "run_events_" + month.Format("200601") }

func holdRunsRowExclusive(t *testing.T, d *dbtest.Database) {
	t.Helper()
	tx, err := d.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(t.Context(), "UPDATE runs SET state = state"); err != nil {
		t.Fatal(err)
	}
}

func TestThePartitionJobKeepsMonthsAheadAndIsIdempotent(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	p := New(d.DB, 0)
	p.now = func() time.Time { return time.Date(2031, 1, 20, 0, 0, 0, 0, time.UTC) }
	for range 2 {
		if err := p.Job()(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	got := partitionNames(t, d)
	for _, month := range []string{"203101", "203102", "203103", "203104"} {
		if !slices.Contains(got, "run_events_"+month) {
			t.Errorf("run_events_%s is missing: %v", month, got)
		}
	}
	if slices.Contains(got, "run_events_203105") {
		t.Errorf("a month past the months ahead was created: %v", got)
	}
}

func TestTheJobCreatesAMonthThatIsMissing(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	next := monthStart(time.Now()).AddDate(0, 1, 0)
	d.Exec(t, "DROP TABLE "+name(next))
	if slices.Contains(partitionNames(t, d), name(next)) {
		t.Fatal("the month is still attached after it was dropped")
	}
	if err := New(d.DB, 0).Job()(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(partitionNames(t, d), name(next)) {
		t.Errorf("%s was not created", name(next))
	}
}

func TestABusyRunsTableFailsTheJobAfterTheLockTimeout(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	holdRunsRowExclusive(t, d)

	began := time.Now()
	err := New(d.DB, 0).Job()(t.Context())
	took := time.Since(began)

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("err = %v, want a lock timeout (55P03)", err)
	}
	if took < time.Second || took > 10*time.Second {
		t.Errorf("the job gave up after %v, want about %s", took, attachLockTimeout)
	}
}

func TestMonthStartIsTheFirstOfTheMonthInUTC(t *testing.T) {
	t.Parallel()
	in := time.Date(2026, 12, 31, 23, 30, 0, 0, time.FixedZone("x", -5*3600))
	if got := monthStart(in); !got.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("monthStart = %v", got)
	}
}

func TestPartitionSpanIsTheMonthOfAWellFormedName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{"run_events_203101": true, "run_events_2031": false, "run_events_20310101": false, "run_events_20319": false, "run_events_203113": false, "run_events_default": false, "other_203101": false} {
		starts, ends, ok := partitionSpan(name)
		if ok != want {
			t.Errorf("partitionSpan(%s) ok = %v", name, ok)
		}
		if ok && (!starts.Equal(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)) || !ends.Equal(time.Date(2031, 2, 1, 0, 0, 0, 0, time.UTC))) {
			t.Errorf("partitionSpan(%s) = %v to %v", name, starts, ends)
		}
	}
}

func seedRunEvent(t *testing.T, d *dbtest.Database, workspace uuid.UUID, run string, at string) {
	t.Helper()
	d.Exec(t, `INSERT INTO run_events (workspace_id, run_id, seq, kind, at) VALUES ($1, $2, 1, 'step', $3::timestamptz)`, workspace, run, at)
}

func seedRun(t *testing.T, d *dbtest.Database, workspace uuid.UUID, state string) string {
	t.Helper()
	var id string
	err := d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO runs (workspace_id, conversation_id, message_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, finished_at)
		SELECT workspace_id, conversation_id, message_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, $2, CASE WHEN $2 IN ('succeeded', 'failed', 'canceled') THEN now() END
		FROM runs WHERE workspace_id = $1 LIMIT 1 RETURNING id`, workspace, state).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTheJobDropsMonthsOlderThanTheRetentionExceptWhereARunHasNotEnded(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	workspace := dbtest.SeedWorkspace(t, d)
	for _, month := range []string{"2000-01-01", "2000-02-01", "2000-03-01"} {
		d.Exec(t, `SELECT run_events_add_partition($1::date)`, month)
	}
	finished := seedRun(t, d, workspace, "failed")
	running := seedRun(t, d, workspace, "running")
	seedRunEvent(t, d, workspace, finished, "2000-01-15")
	seedRunEvent(t, d, workspace, running, "2000-02-15")
	seedRunEvent(t, d, workspace, finished, "2000-03-15")
	p := New(d.DB, 10*24*time.Hour)
	p.now = func() time.Time { return time.Date(2000, 3, 20, 0, 0, 0, 0, time.UTC) }

	if err := p.Job()(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := partitionNames(t, d)
	if slices.Contains(got, "run_events_200001") {
		t.Errorf("a month of finished runs past the retention was kept: %v", got)
	}
	for _, kept := range []string{"run_events_200002", "run_events_200003"} {
		if !slices.Contains(got, kept) {
			t.Errorf("%s was dropped: %v", kept, got)
		}
	}

	d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, running)
	p.now = func() time.Time { return time.Date(2000, 4, 5, 0, 0, 0, 0, time.UTC) }
	if err := p.Job()(t.Context()); err != nil {
		t.Fatal(err)
	}
	got = partitionNames(t, d)
	if slices.Contains(got, "run_events_200002") {
		t.Errorf("a month was kept after its run ended: %v", got)
	}
	if !slices.Contains(got, "run_events_200003") {
		t.Errorf("a month inside the retention was dropped: %v", got)
	}
}

func TestAZeroRetentionDropsNothing(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `SELECT run_events_add_partition('2000-01-01'::date)`)
	if err := New(d.DB, 0).Job()(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(partitionNames(t, d), "run_events_200001") {
		t.Error("a partition was dropped with no retention")
	}
}

func TestAPartitionLeftDetachedByAnInterruptedDropIsDroppedAndAnotherTableIsNot(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `SELECT run_events_add_partition('2000-01-01'::date)`)
	d.Exec(t, `ALTER TABLE run_events DETACH PARTITION run_events_200001`)
	d.Exec(t, `CREATE TABLE run_events_1999 (LIKE run_events)`)
	if err := New(d.DB, 24*time.Hour).Job()(t.Context()); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `SELECT relname FROM pg_class WHERE relkind = 'r' AND relname LIKE 'run_events_%' ORDER BY relname`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		left = append(left, n)
	}
	_ = rows.Close()
	if slices.Contains(left, "run_events_200001") || !slices.Contains(left, "run_events_1999") {
		t.Errorf("tables = %v", left)
	}
}

func expiredPartition(t *testing.T, d *dbtest.Database) *Partitions {
	t.Helper()
	d.Exec(t, `SELECT run_events_add_partition('2000-01-01'::date)`)
	return New(d.DB, time.Hour)
}

func TestListingThePartitionsFailsWithACanceledContext(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := New(d.DB, time.Hour).removePartitionsBefore(ctx, time.Now())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want a canceled context", err)
	}
}

func TestAFailedHeldCheckStopsTheJobBeforeAnythingIsDropped(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	p := expiredPartition(t, d)
	d.Exec(t, `ALTER TABLE runs RENAME TO runs_renamed`)
	err := p.removePartitionsBefore(t.Context(), time.Now())
	if err == nil || !strings.Contains(err.Error(), "check run event partition run_events_200001") {
		t.Fatalf("err = %v", err)
	}
	if !slices.Contains(partitionNames(t, d), "run_events_200001") {
		t.Error("the partition was dropped though the check failed")
	}
}

func TestADefaultPartitionStopsTheConcurrentDetach(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	p := expiredPartition(t, d)
	d.Exec(t, `CREATE TABLE run_events_default PARTITION OF run_events DEFAULT`)
	err := p.removePartitionsBefore(t.Context(), time.Now())
	if err == nil || !strings.Contains(err.Error(), "detach run event partition run_events_200001") {
		t.Fatalf("err = %v", err)
	}
	if !slices.Contains(partitionNames(t, d), "run_events_200001") {
		t.Error("the partition was dropped though the detach failed")
	}
}

func TestAViewOnAPartitionStopsItsDropAfterTheDetach(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	p := expiredPartition(t, d)
	d.Exec(t, `CREATE VIEW expired_events AS SELECT * FROM run_events_200001`)
	err := p.removePartitionsBefore(t.Context(), time.Now())
	if err == nil || !strings.Contains(err.Error(), "drop run event partition run_events_200001") {
		t.Fatalf("err = %v", err)
	}
}

func TestAViewOnADetachedPartitionStopsItsDrop(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	p := expiredPartition(t, d)
	d.Exec(t, `ALTER TABLE run_events DETACH PARTITION run_events_200001`)
	d.Exec(t, `CREATE VIEW expired_events AS SELECT * FROM run_events_200001`)
	err := p.removePartitionsBefore(t.Context(), time.Now())
	if err == nil || !strings.Contains(err.Error(), "drop run event partition run_events_200001") {
		t.Fatalf("err = %v", err)
	}
}
