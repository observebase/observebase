package audit

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func (e *env) secondWorkspace() workspace.Workspace {
	e.t.Helper()
	w := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(e.t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, w.ID, "b-"+w.ID.String()[:8])
	return w
}

func (e *env) rowIn(ctx context.Context, ev Event) dbsqlc.InsertAuditEventParams {
	e.t.Helper()
	r, err := e.rec.row(Open(ctx, userScope()), ev)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func TestABatchOfTwoWorkspacesIsWrittenOnceEachInItsOwn(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	b := e.secondWorkspace()
	ctxA := workspace.With(t.Context(), workspace.Default())
	ctxB := workspace.With(t.Context(), b)
	batch := []dbsqlc.InsertAuditEventParams{
		e.rowIn(ctxA, Event{Action: "dashboard.view"}),
		e.rowIn(ctxB, Event{Action: "dashboard.update"}),
		e.rowIn(ctxB, Event{Action: "dashboard.view"}),
	}
	if rest := e.rec.writer.flush(t.Context(), batch); len(rest) != 0 || len(e.rec.writer.held) != 0 {
		t.Fatalf("flush left %d rows and %d held", len(rest), len(e.rec.writer.held))
	}
	if got := len(e.events(`workspace_id = $1`, workspace.DefaultID)); got != 1 {
		t.Errorf("the default workspace has %d events, want 1", got)
	}
	var actions []string
	for _, ev := range e.events(`workspace_id = $1`, b.ID) {
		actions = append(actions, ev["action"].(string))
	}
	slices.Sort(actions)
	if !slices.Equal(actions, []string{"dashboard.update", "dashboard.view"}) {
		t.Errorf("workspace B has %v", actions)
	}
}

func TestABatchRowStoresTheSameAsTheRowWrittenInATransaction(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	ctx := Open(t.Context(), userScope())
	full := Event{
		Action: "dashboard.create", Status: 201, Duration: 1500 * time.Millisecond, Activity: 7, Reason: "why",
		Target: Target{Kind: "dashboard", ID: "d1", Name: "Checkout", FolderID: uuid.NullUUID{UUID: folderID, Valid: true}},
		Thread: uuid.NullUUID{UUID: run, Valid: true}, Datasource: "prom",
		Data: map[string]any{"title": "Checkout", "version": 1},
	}
	if err := e.rec.Record(ctx, e.d.Queries(), full); err != nil {
		t.Fatal(err)
	}
	batched, err := e.rec.row(ctx, full)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.rec.writer.write(t.Context(), []dbsqlc.InsertAuditEventParams{batched}); err != nil {
		t.Fatal(err)
	}
	stored := e.events(`action = 'dashboard.create'`)
	if len(stored) != 2 {
		t.Fatalf("%d events, want 2", len(stored))
	}
	for _, ev := range stored {
		for _, volatile := range []string{"id", "seq", "xid", "occurred_at", "activity_seq"} {
			delete(ev, volatile)
		}
	}
	if !equalEvents(stored[0], stored[1]) {
		t.Errorf("the transaction stored %v, the batch %v", stored[0], stored[1])
	}
}

func TestABatchKeepsAZeroDurationAndLeavesAbsentValuesNull(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	ctx := Open(t.Context(), userScope())
	instant := e.rowIn(ctx, Event{Action: "dashboard.view", Status: 200})
	instant.DurationMs.Int32, instant.DurationMs.Valid = 0, true
	bare, err := e.rec.row(context.Background(), Event{Action: "server.start"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.rec.writer.write(t.Context(), []dbsqlc.InsertAuditEventParams{instant, bare}); err != nil {
		t.Fatal(err)
	}
	if got := e.one(`action = 'dashboard.view'`); got["duration_ms"] != float64(0) {
		t.Errorf("duration_ms = %v, want 0", got["duration_ms"])
	}
	start := e.one(`action = 'server.start'`)
	for _, column := range []string{"duration_ms", "status", "reason", "actor_id", "client_ip", "activity_seq", "request_id", "target_id"} {
		if start[column] != nil {
			t.Errorf("%s = %v, want NULL", column, start[column])
		}
	}
}

func TestAnEventWithoutAWorkspaceIsRecordedInTheDefaultOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	if err := e.rec.RecordNow(context.Background(), Event{Action: "server.start"}); err != nil {
		t.Fatal(err)
	}
	if got := e.one(`action = 'server.start'`); got["workspace_id"] != workspace.DefaultID {
		t.Errorf("workspace_id = %v, want the default workspace", got["workspace_id"])
	}
}

func TestAnImmediateEventOfAContextWithoutAWorkspaceIsRecordedInTheDefaultOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	production, err := db.Open(t.Context(), db.Config{URL: e.d.URL()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(production.Close)
	rec := New(Config{DB: production, Server: "s1", Version: "v1", Metrics: nopMetrics{}, Retention: 7 * 24 * time.Hour})
	rec.writer = newWriter(rec, writerLimits{every: time.Hour})
	if err := rec.RecordNow(context.Background(), Event{Action: "server.start"}); err != nil {
		t.Fatalf("RecordNow without a workspace = %v", err)
	}
	if got := e.one(`action = 'server.start'`); got["workspace_id"] != workspace.DefaultID {
		t.Errorf("workspace_id = %v, want the default workspace", got["workspace_id"])
	}
}

func TestRepeatedFailuresOfTwoWorkspacesFoldApart(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	b := e.secondWorkspace()
	for _, w := range []workspace.Workspace{workspace.Default(), workspace.Default(), b, b, b} {
		e.rec.writer.enqueue(e.rowIn(workspace.With(t.Context(), w), Event{Action: "auth.csrf_rejected"}))
	}
	e.run()()
	counts := map[string]float64{}
	for _, ev := range e.events(`action = 'auth.csrf_rejected'`) {
		counts[ev["workspace_id"].(string)] += ev["data"].(map[string]any)["count"].(float64)
	}
	if counts[workspace.DefaultID] != 2 || counts[b.ID.String()] != 3 {
		t.Errorf("counts = %v, want 2 in the default workspace and 3 in B", counts)
	}
}

func equalEvents(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !sameJSON(v, w) {
			return false
		}
	}
	return true
}

func sameJSON(a, b any) bool {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok || bok {
		return aok && bok && equalEvents(am, bm)
	}
	return a == b
}

func (e *env) count(scope, action string) int {
	e.t.Helper()
	var n int
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `SELECT count(*) FROM audit_events WHERE scope = $1 AND action = $2`, scope, action).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestInMultiModeSignInEventsGoToTheInstallAuditAndTheRestStayInTheirWorkspace(t *testing.T) {
	t.Parallel()
	for _, multi := range []bool{false, true} {
		e := newEnv(t, writerLimits{every: time.Hour})
		e.rec.multi = multi
		b := e.secondWorkspace()
		ctx := Open(workspace.With(t.Context(), b), userScope())
		if err := e.rec.RecordNow(ctx, Event{Action: "auth.login"}); err != nil {
			t.Fatal(err)
		}
		if err := e.d.InTx(workspace.With(t.Context(), b), func(q *dbsqlc.Queries) error {
			return e.rec.Record(ctx, q, Event{Action: "auth.login"})
		}); err != nil {
			t.Fatal(err)
		}
		if err := e.rec.RecordNow(ctx, Event{Action: "dashboard.update", Data: map[string]any{"title": "a"}}); err != nil {
			t.Fatal(err)
		}
		batch := []dbsqlc.InsertAuditEventParams{e.rowIn(workspace.With(t.Context(), b), Event{Action: "auth.csrf_rejected"}), e.rowIn(workspace.With(t.Context(), b), Event{Action: "dashboard.view"})}
		if rest := e.rec.writer.flush(t.Context(), batch); len(rest) != 0 || len(e.rec.writer.held) != 0 {
			t.Fatalf("multi=%v flush left %d rows and %d held", multi, len(rest), len(e.rec.writer.held))
		}
		installed, scoped := 0, 2
		if multi {
			installed, scoped = 2, 0
		}
		for _, c := range []struct {
			scope, action string
			want          int
		}{
			{"install", "auth.login", installed},
			{"workspace", "auth.login", scoped},
			{"install", "auth.csrf_rejected", installed / 2},
			{"workspace", "auth.csrf_rejected", scoped / 2},
			{"workspace", "dashboard.update", 1},
			{"workspace", "dashboard.view", 1},
			{"install", "dashboard.view", 0},
		} {
			if got := e.count(c.scope, c.action); got != c.want {
				t.Errorf("multi=%v the %s scope holds %d %s events, want %d", multi, c.scope, got, c.action, c.want)
			}
		}
	}
}

func TestTheRetentionJobDropsOldInstallEventsWithTheirPartition(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{})
	e.rec.multi = true
	old := e.rowIn(t.Context(), Event{Action: "auth.login"})
	old.OccurredAt.Time = time.Now().AddDate(0, 0, -30)
	recent := e.rowIn(t.Context(), Event{Action: "auth.login"})
	e.d.Exec(t, `SELECT audit_events_add_partition(($1::timestamptz AT TIME ZONE 'UTC')::date)`, old.OccurredAt.Time)
	if err := e.d.InOwnerTx(t.Context(), func(q *dbsqlc.Queries) error {
		return q.InsertAuditEvents(t.Context(), columnsOf([]dbsqlc.InsertAuditEventParams{old, recent}))
	}); err != nil {
		t.Fatal(err)
	}
	if got := e.count("install", "auth.login"); got != 2 {
		t.Fatalf("%d install events stored, want 2", got)
	}
	if err := e.rec.PartitionJob()(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.count("install", "auth.login"); got != 1 {
		t.Errorf("%d install events left, want the recent one", got)
	}
	if data := e.one(`action = 'audit.prune'`)["data"].(map[string]any); data["partitions"].(float64) < 1 || data["install_events"] != nil {
		t.Errorf("prune = %v", data)
	}
}
