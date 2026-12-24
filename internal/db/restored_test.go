package db_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	logPositionBody = `SELECT prosrc FROM pg_proc WHERE proname = 'log_position'`
	nextPosition    = `SELECT log_position(pg_snapshot_xmax(pg_current_snapshot()))::text::bigint`
	insertActivity  = `INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name)
		VALUES ('` + workspace.DefaultID + `', 'dashboard.created', 'dashboard', gen_random_uuid(), 'user', gen_random_uuid(), 'Ada')`
	newestActivity    = `SELECT xid::text::bigint FROM activity ORDER BY seq DESC LIMIT 1`
	fromBusierCluster = 1_000_000
)

func migrate(t *testing.T, d *dbtest.Database) {
	t.Helper()
	if _, err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestAnOrdinaryDatabaseKeepsItsLogPositionsWhileAnOlderTransactionIsOpen(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	older, err := d.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = older.Rollback() }()
	if _, err := older.ExecContext(t.Context(), `SELECT pg_current_xact_id()`); err != nil {
		t.Fatal(err)
	}
	d.Exec(t, insertActivity)
	body := rawScalar[string](t, d, logPositionBody)

	migrate(t, d)

	if got := rawScalar[string](t, d, logPositionBody); got != body {
		t.Errorf("a start changed log_position to %q, want it left as %q", got, body)
	}
	if !rawScalar[bool](t, d, `SELECT xid = xmin::text::xid8 FROM activity`) {
		t.Error("an ordinary row's position is not the id of its transaction")
	}
}

func TestAStoredPositionFromAnotherClusterMovesTheLogsPastItOnce(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	t.Parallel()
	d := dbtest.New(t)
	w := uuid.New()
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'acme', 'Acme')`, w)
	d.Exec(t, `SELECT audit_events_add_partition((now() AT TIME ZONE 'UTC')::date + n) FROM generate_series(-1, 1) n`)
	dbtest.SeedEveryTable(t, d, w)

	restore := map[string]string{
		"activity.xid": `UPDATE activity SET xid = %d::text::xid8`,
		"audit_events.xid": `INSERT INTO audit_events (workspace_id, xid, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
			VALUES ('` + w.String() + `', %d::text::xid8, gen_random_uuid(), now(), 'auth', 'seed.done', 'success', 'system', 'system', 'api', 'seed', 'seed')`,
		"jobs.state": `INSERT INTO jobs (name, every_seconds, next_run_at, state) VALUES ('audit_export', 60, now(), jsonb_build_object('xid', %d::text, 'seq', 1))`,
	}
	columns := rawScalar[string](t, d, `SELECT string_agg(c.relname || '.' || a.attname, ' ' ORDER BY c.relname)
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		WHERE a.atttypid = 'xid8'::regtype AND c.relkind IN ('r', 'p') AND NOT c.relispartition AND c.relnamespace = current_schema()::regnamespace`)
	for _, column := range strings.Fields(columns) {
		if _, special := restore[column]; !special {
			table, name, _ := strings.Cut(column, ".")
			seq := strings.Replace(name, "xid", "seq", 1)
			restore[column] = `UPDATE ` + table + ` SET ` + name + ` = %d::text::xid8, ` + seq + ` = coalesce(` + seq + `, 1)`
		}
	}

	for column, statement := range restore {
		stored := rawScalar[int64](t, d, nextPosition) + fromBusierCluster
		d.Exec(t, fmt.Sprintf(statement, stored))

		var starts errgroup.Group
		for range 3 {
			starts.Go(func() error {
				_, err := d.Migrate(t.Context())
				return err
			})
		}
		if err := starts.Wait(); err != nil {
			t.Fatal(err)
		}
		body := rawScalar[string](t, d, logPositionBody)
		if !strings.Contains(body, fmt.Sprintf(" %d::bigint", stored+1<<40)) {
			t.Errorf("%s at %d: three servers starting together left log_position as %q", column, stored, body)
		}
		if !rawScalar[bool](t, d, `SELECT log_position(pg_snapshot_xmin(pg_current_snapshot())) > $1::text::xid8`, fmt.Sprint(stored)) {
			t.Errorf("%s at %d is still above the horizon", column, stored)
		}
		d.Exec(t, insertActivity)
		if got := rawScalar[int64](t, d, newestActivity); got <= stored {
			t.Errorf("%s at %d: a new event is placed before it, at %d", column, stored, got)
		}
		migrate(t, d)
		if got := rawScalar[string](t, d, logPositionBody); got != body {
			t.Errorf("%s: another start changed log_position from %q to %q", column, body, got)
		}
	}
}

func TestTheLogsMoveOnlyAfterEveryOpenWriterEnds(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, insertActivity)
	d.Exec(t, `UPDATE activity SET xid = (pg_current_xact_id()::text::bigint + $1::bigint)::text::xid8`, fromBusierCluster)
	writer, err := d.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Rollback() }()
	if _, err := writer.ExecContext(t.Context(), insertActivity); err != nil {
		t.Fatal(err)
	}
	body := rawScalar[string](t, d, logPositionBody)
	started := make(chan error, 1)
	go func() {
		_, err := d.Migrate(t.Context())
		started <- err
	}()

	waiting := `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE relation = 'activity'::regclass AND mode = 'ShareLock' AND NOT granted)`
	for deadline := time.Now().Add(time.Minute); !rawScalar[bool](t, d, waiting); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the start never waited for the open writer")
		}
	}
	if got := rawScalar[string](t, d, logPositionBody); got != body {
		t.Errorf("log_position changed to %q while a writer was open", got)
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, d, logPositionBody); got == body {
		t.Error("log_position did not move after the writer ended")
	}
}
