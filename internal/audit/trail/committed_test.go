package trail

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail/trailtest"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func readCommitted(t *testing.T, c *Committed, after filter.Position, want int) []CommittedEvent {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		events, err := c.Since(t.Context(), after, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) >= want || time.Now().After(deadline) {
			if len(events) != want {
				t.Fatalf("read %d events, want %d", len(events), want)
			}
			return events
		}
		<-time.After(20 * time.Millisecond)
	}
}

func TestEventsAreReadInCommitOrderAcrossWorkspacesWithoutSkippingALateOne(t *testing.T) {
	d := dbtest.New(t)
	c := NewCommitted(d.DB, 48*time.Hour)
	if c.Retention() != 48*time.Hour {
		t.Errorf("retention = %s", c.Retention())
	}
	now := time.Now()
	first := trailtest.Insert(t, d, trailtest.Event{At: now})

	late, err := d.SQLDB(t).BeginTx(t.Context(), &sql.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	const install = `INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
VALUES (NULL, 'install', $1, $2, 'admin', 'user.create', 'success', 'system', 'system', 'system', 'test', 'test')`
	lateID := trailtest.IDAt(now)
	if _, err := late.ExecContext(context.WithoutCancel(t.Context()), install, lateID.String(), now); err != nil {
		t.Fatal(err)
	}
	trailtest.Insert(t, d, trailtest.Event{At: now})
	if events, err := c.Since(t.Context(), filter.Position{}, 100); err != nil || len(events) > 1 {
		t.Fatalf("while an earlier transaction is open the read has %d events, %v, want none past it", len(events), err)
	}
	if err := late.Commit(); err != nil {
		t.Fatal(err)
	}

	events := readCommitted(t, c, filter.Position{}, 3)
	if events[0].ID.String() != first[0] || events[1].ID != lateID {
		t.Errorf("order = %s %s, want the late event second", events[0].ID, events[1].ID)
	}
	if rest := readCommitted(t, c, events[1].At, 1); rest[0].ID != events[2].ID {
		t.Errorf("after the second event comes %s", rest[0].ID)
	}
	if between, err := c.Between(t.Context(), events[0].At, events[1].At, 100); err != nil || len(between) != 1 || between[0].ID != lateID {
		t.Errorf("between the first two positions = %v, %v", between, err)
	}
	if _, err := c.Since(t.Context(), filter.Position{}, MaxCommitted+1); err == nil {
		t.Error("a read with no bound was accepted")
	}
}

func TestTheCanonicalFormOfAnEventHoldsEveryStoredValueAndOutlivesNewColumns(t *testing.T) {
	d := dbtest.New(t)
	c := NewCommitted(d.DB, 0)
	at := time.Date(2026, 1, 2, 3, 4, 5, 678900000, time.UTC)
	d.Exec(t, `SELECT audit_events_add_partition('2026-01-02')`)
	trailtest.Insert(t, d, trailtest.Event{At: at, TargetName: "Payments"})
	before := readCommitted(t, c, filter.Position{}, 1)[0]

	var fields map[string]any
	if err := json.Unmarshal(before.Canonical, &fields); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(slices.Sorted(maps.Keys(fields)), " "); got != "action actor_kind actor_name category data id initiator occurred_at origin outcome scope seq server_id server_version status target_name workspace_id xid" {
		t.Errorf("fields = %s", got)
	}
	if fields["occurred_at"] != "2026-01-02T03:04:05.678900Z" || fields["target_name"] != "Payments" {
		t.Errorf("fields = %v", fields)
	}

	d.Exec(t, `ALTER TABLE audit_events ADD COLUMN added_later text`)
	d.Exec(t, `ALTER DATABASE `+databaseName(t, d)+` SET timezone = 'Asia/Kolkata'`)
	d.SQLDB(t).SetMaxIdleConns(0)
	if after := readCommitted(t, c, filter.Position{}, 1)[0]; string(after.Canonical) != string(before.Canonical) {
		t.Errorf("the canonical form changed:\n%s\n%s", before.Canonical, after.Canonical)
	}
}

func databaseName(t *testing.T, d *dbtest.Database) string {
	t.Helper()
	var name string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT quote_ident(current_database())`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}
