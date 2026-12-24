package export

import (
	"testing"
	"time"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func scalar[T any](t *testing.T, d *dbtest.Database, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := d.SQLDB(t).QueryRowContext(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func TestTheFirstAdvanceCreatesTheJobRowAndLoadReadsItBack(t *testing.T) {
	d := dbtest.New(t)
	c := NewCursor(d.DB)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := c.Advance(t.Context(), filter.Position{Xid: 1234567890123, Seq: 77}, at); err != nil {
		t.Fatal(err)
	}
	if got := scalar[int](t, d, `SELECT every_seconds FROM jobs WHERE name = $1`, JobName); time.Duration(got)*time.Second != JobEvery {
		t.Errorf("the created job runs every %d seconds, want %s", got, JobEvery)
	}
	stored, err := c.Load(t.Context())
	if err != nil || !stored.Exists || stored.At != (filter.Position{Xid: 1234567890123, Seq: 77}) || !stored.OccurredAt.Equal(at) {
		t.Errorf("Load = %+v, %v", stored, err)
	}
}

func TestALaterAdvanceMovesTheCursorAndAnEarlierOneNeverMovesItBack(t *testing.T) {
	d := dbtest.New(t)
	c := NewCursor(d.DB)
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		at         filter.Position
		occurredAt time.Time
		want       filter.Position
		wantTime   time.Time
	}{
		{filter.Position{Xid: 10, Seq: 5}, day, filter.Position{Xid: 10, Seq: 5}, day},
		{filter.Position{Xid: 10, Seq: 4}, day.Add(time.Hour), filter.Position{Xid: 10, Seq: 5}, day},
		{filter.Position{Xid: 9, Seq: 99}, day.Add(time.Hour), filter.Position{Xid: 10, Seq: 5}, day},
		{filter.Position{Xid: 10, Seq: 6}, day.Add(-time.Hour), filter.Position{Xid: 10, Seq: 6}, day},
		{filter.Position{Xid: 11, Seq: 7}, day.Add(time.Minute), filter.Position{Xid: 11, Seq: 7}, day.Add(time.Minute)},
	} {
		if err := c.Advance(t.Context(), step.at, step.occurredAt); err != nil {
			t.Fatal(err)
		}
		stored, err := c.Load(t.Context())
		if err != nil || stored.At != step.want || !stored.OccurredAt.Equal(step.wantTime) {
			t.Errorf("after %+v the cursor is %+v, %v; want %+v at %s", step.at, stored, err, step.want, step.wantTime)
		}
	}
}

func TestAdvancingTheCursorLeavesTheLeaseAndTheRestOfTheStateAlone(t *testing.T) {
	d := dbtest.New(t)
	c := NewCursor(d.DB)
	d.Exec(t, `INSERT INTO jobs (name, every_seconds, next_run_at, leased_by, lease_until, state) VALUES ($1, 600, now(), 'server-1', now() + interval '1 minute', '{"note": "kept"}')`, JobName)
	if stored, err := c.Load(t.Context()); err != nil || stored.Exists {
		t.Fatalf("a job with no position reads %+v, %v", stored, err)
	}
	if err := c.Advance(t.Context(), filter.Position{Xid: 3, Seq: 2}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := scalar[string](t, d, `SELECT leased_by FROM jobs WHERE name = $1`, JobName); got != "server-1" {
		t.Errorf("the lease holder reads %q after an advance, want server-1", got)
	}
	if got := scalar[string](t, d, `SELECT state->>'note' FROM jobs WHERE name = $1`, JobName); got != "kept" {
		t.Errorf("the state key reads %q after an advance, want kept", got)
	}
}

func TestTheLagIsTheGapBetweenTheNewestEventAndTheCursorTime(t *testing.T) {
	e := newEnv(t)
	e.insert("e1", "e2")
	newest := scalar[time.Time](t, e.d, `SELECT max(occurred_at) FROM audit_events`)
	if err := e.cursor.Advance(t.Context(), filter.Position{Xid: 1, Seq: 1}, newest.Add(-90*time.Second)); err != nil {
		t.Fatal(err)
	}
	if lag, err := e.cursor.Lag(t.Context()); err != nil || lag != 90*time.Second {
		t.Errorf("Lag = %v, %v, want 1m30s", lag, err)
	}
}
