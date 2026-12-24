package fleet

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(15 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func run(m *Membership) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func TestShareDividesATotalAmongLiveServersRoundingUp(t *testing.T) {
	t.Parallel()
	cases := []struct{ live, total, want int }{
		{0, 10, 10},
		{1, 10, 10},
		{3, 10, 4},
		{4, 2, 1},
		{2, 0, 1},
		{2, -5, 1},
	}
	for _, tc := range cases {
		m := New(nil, "a", "v", nil)
		m.live.Store(int64(tc.live))
		if got := m.Share(tc.total); got != tc.want {
			t.Errorf("live %d: Share(%d) = %d, want %d", tc.live, tc.total, got, tc.want)
		}
	}
}

func TestAServerCountsLivePeersDropsStaleOnesAndLeavesOnStop(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO presence (id, kind, version) VALUES ('peer', 'server', 'v1')`)
	d.Exec(t, `INSERT INTO presence (id, kind, version, seen_at) VALUES ('gone', 'server', 'v0', now() - interval '1 hour')`)
	d.Exec(t, `INSERT INTO presence (id, kind, principal_kind, seen_at) VALUES ('worker', 'worker', 'mcp', now() - interval '1 hour'), ('busy', 'worker', 'mcp', now())`)
	m := New(d.DB, "self", "v2", slog.New(slog.DiscardHandler))
	stop := run(m)
	eventually(t, "two live servers", func() bool { return m.Live() == 2 })
	if got := m.Share(9); got != 5 {
		t.Errorf("Share(9) = %d, want 5", got)
	}
	stop()
	rows, err := d.SQLDB(t).Query(`SELECT id, kind, version FROM presence ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var left []string
	for rows.Next() {
		var id, kind, version string
		if err := rows.Scan(&id, &kind, &version); err != nil {
			t.Fatal(err)
		}
		left = append(left, kind+":"+id+"@"+version)
	}
	if want := []string{"worker:busy@", "server:peer@v1", "worker:worker@"}; !slices.Equal(left, want) {
		t.Errorf("presence after leaving = %v, want %v, the live peer and both workers", left, want)
	}
}

func TestAFailingHeartbeatWarnsOncePerOutage(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	m := New(d.DB, "self", "v", logger)
	m.beat = 5 * time.Millisecond
	warnings := func() int {
		n := 0
		for _, r := range logs.Records(t) {
			if r["msg"] == "server heartbeat failed" {
				logs.AssertSafeFailure(t, r, "fleet_heartbeat_failed")
				n++
			}
		}
		return n
	}
	d.Exec(t, `ALTER TABLE presence RENAME TO presence_away`)
	stop := run(m)
	defer stop()
	eventually(t, "the first warning", func() bool { return warnings() == 1 })
	d.Exec(t, `ALTER TABLE presence_away RENAME TO presence`)
	var seen int
	eventually(t, "a heartbeat", func() bool {
		_ = d.SQLDB(t).QueryRow(`SELECT count(*) FROM presence WHERE id = 'self'`).Scan(&seen)
		return seen == 1
	})
	if n := warnings(); n != 1 {
		t.Fatalf("warnings during one outage = %d, want 1", n)
	}
	d.Exec(t, `ALTER TABLE presence RENAME TO presence_away`)
	eventually(t, "a warning for the second outage", func() bool { return warnings() == 2 })
}

func TestAServerThatCannotReachTheDatabaseWarnsThatItCouldNotLeave(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	m := New(d.DB, "self", "v", logger)
	d.Close()
	stop := run(m)
	eventually(t, "a heartbeat warning", func() bool {
		for _, r := range logs.Records(t) {
			if r["msg"] == "server heartbeat failed" {
				return true
			}
		}
		return false
	})
	stop()
	logs.AssertSafeFailure(t, logs.Find(t, "server leave failed"), "fleet_leave_failed")
	if m.Live() != 1 {
		t.Errorf("Live() = %d, want the floor of 1", m.Live())
	}
}

func TestAServerStoppedBeforeItsFirstHeartbeatStopsWithoutAWarning(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	m := New(d.DB, "self", "v", logger)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.Run(ctx)
	for _, r := range logs.Records(t) {
		if r["msg"] == "server heartbeat failed" {
			t.Errorf("a stopped server warned: %v", r)
		}
	}
	var seen int
	if err := d.SQLDB(t).QueryRow(`SELECT count(*) FROM presence WHERE id = 'self'`).Scan(&seen); err != nil || seen != 0 {
		t.Errorf("instances for self = %d, %v; want none", seen, err)
	}
}
