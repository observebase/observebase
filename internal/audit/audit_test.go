package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type metrics struct {
	mu      sync.Mutex
	dropped map[string]int
	ahead   int
	batches int
}

func (m *metrics) EventsDropped(reason string, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropped[reason] += n
}

func (m *metrics) BatchWritten(time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.batches++
}

func (m *metrics) BufferedEvents(int) {}

func (m *metrics) PartitionsAhead(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ahead = n
}

func (m *metrics) droppedFor(reason string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dropped[reason]
}

type env struct {
	t       *testing.T
	d       *dbtest.Database
	rec     *Recorder
	metrics *metrics
	logs    *logtest.Capture
}

func newEnv(t *testing.T, limits writerLimits) *env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	m := &metrics{dropped: map[string]int{}}
	rec := New(Config{DB: d.DB, Server: "s1", Version: "v1", Metrics: m, Logger: logger, Retention: 7 * 24 * time.Hour})
	rec.writer = newWriter(rec, limits)
	return &env{t: t, d: d, rec: rec, metrics: m, logs: logs}
}

func (e *env) run() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.rec.Run(ctx)
	}()
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			cancel()
			<-done
		}
	}
	e.t.Cleanup(stop)
	return stop
}

func (e *env) events(where string, args ...any) []map[string]any {
	e.t.Helper()
	rows, err := e.d.SQLDB(e.t).QueryContext(e.t.Context(), `SELECT to_jsonb(a)::text FROM audit_events a WHERE `+where+` ORDER BY occurred_at, seq`, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []map[string]any
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			e.t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func (e *env) one(where string, args ...any) map[string]any {
	e.t.Helper()
	got := e.events(where, args...)
	if len(got) != 1 {
		e.t.Fatalf("%s: %d events %v, want one", where, len(got), got)
	}
	return got[0]
}

var (
	ada      = uuid.MustParse("00000000-0000-0000-0000-0000000000ad")
	bot      = uuid.MustParse("00000000-0000-0000-0000-0000000000b0")
	run      = uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	request  = uuid.MustParse("00000000-0000-0000-0000-0000000000e1")
	folderID = uuid.MustParse("00000000-0000-0000-0000-0000000000f0")
)

func userScope() Scope {
	return Scope{
		RequestID: request, TraceID: "4bf92f3577b34da6a3ce929d0e0e4736",
		Actor:     Actor{Kind: ActorUser, ID: uuid.NullUUID{UUID: ada, Valid: true}, Name: "Ada", Role: "editor"},
		Initiator: InitiatorUser, Auth: Auth{Method: AuthSession, CredentialID: "sess-1"},
		Origin: Origin{Kind: OriginWeb}, IP: netip.MustParseAddr("10.1.2.3"), UserAgent: "curl/8", Method: "POST", Route: "/api/v1/dashboards",
	}
}

func TestRecordWritesTheEventInTheCallersTransactionWithItsScope(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{})
	ctx := Open(t.Context(), userScope())
	err := e.rec.Record(ctx, e.d.Queries(), Event{
		Action: "dashboard.create", Status: 201, Duration: 1500 * time.Millisecond, Activity: 7,
		Target: Target{Kind: "dashboard", ID: "d1", Name: "Checkout", FolderID: uuid.NullUUID{UUID: folderID, Valid: true}},
		Thread: uuid.NullUUID{UUID: run, Valid: true}, Datasource: "prom",
		Data: map[string]any{"title": "Checkout", "version": 1, "password": "hunter2", "needed_role": "admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := e.one(`action = 'dashboard.create'`)
	want := map[string]any{
		"category": "content", "outcome": "success", "status": 201.0, "duration_ms": 1500.0, "activity_seq": 7.0,
		"actor_kind": "user", "actor_id": ada.String(), "actor_name": "Ada", "actor_role": "editor", "initiator": "user",
		"auth_method": "session", "credential_id": "sess-1", "origin": "web", "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
		"http_method": "POST", "route": "/api/v1/dashboards", "user_agent": "curl/8", "client_ip": "10.1.2.3", "request_id": request.String(),
		"target_kind": "dashboard", "target_id": "d1", "target_name": "Checkout", "folder_id": folderID.String(), "thread_id": run.String(),
		"datasource_uid": "prom", "server_id": "s1", "server_version": "v1", "reason": nil, "agent_id": nil,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if data := got["data"].(map[string]any); len(data) != 2 || data["title"] != "Checkout" || data["version"] != 1.0 {
		t.Errorf("data = %v, want only the declared keys", data)
	}
	if n := e.metrics.droppedFor(DroppedUndeclaredKey); n != 2 {
		t.Errorf("undeclared keys dropped = %d", n)
	}

	if err := e.rec.Record(ctx, e.d.Queries(), Event{Action: "dashboard.view", Outcome: OutcomeDenied, Data: map[string]any{"needed_role": "editor", "needed_access": "edit"}}); err != nil {
		t.Fatal(err)
	}
	if data := e.one(`action = 'dashboard.view'`)["data"].(map[string]any); data["needed_role"] != "editor" || data["needed_access"] != "edit" {
		t.Errorf("denied data = %v, want the refusal kept", data)
	}
	if err := e.rec.Record(ctx, e.d.Queries(), Event{Action: "dashboard.explode"}); !errors.Is(err, ErrUnknownAction) {
		t.Errorf("unknown action = %v", err)
	}
	if err := e.rec.Record(ctx, e.d.Queries(), Event{Action: "dashboard.update", Data: map[string]any{"title": func() {}}}); err == nil {
		t.Errorf("unencodable data was accepted")
	}
	if err := e.rec.Record(t.Context(), e.d.Queries(), Event{Action: "job.run", Duration: 1 << 62}); err != nil {
		t.Fatal(err)
	}
	if job := e.one(`action = 'job.run'`); job["actor_kind"] != "system" || job["initiator"] != "system" || job["origin"] != "job" ||
		job["request_id"] != nil || job["client_ip"] != nil || job["duration_ms"] != 2147483647.0 {
		t.Errorf("unscoped event = %v", job)
	}
}

func TestAttributionNamesWhoActedOnWhoseBehalf(t *testing.T) {
	t.Parallel()
	user := userScope()
	other := Actor{Kind: ActorServiceAccount, ID: uuid.NullUUID{UUID: bot, Valid: true}, Name: "ci"}
	for _, tc := range []struct {
		name     string
		scope    Scope
		scoped   bool
		by       *By
		actor    Actor
		init     Initiator
		origin   string
		credID   string
		runValid bool
	}{
		{"scope only", user, true, nil, user.Actor, InitiatorUser, OriginWeb, "sess-1", false},
		{"unscoped", Scope{}, false, nil, Actor{Kind: ActorSystem}, InitiatorSystem, OriginJob, "", false},
		{"same actor keeps role and credential", user, true, &By{Actor: Actor{Kind: ActorUser, ID: user.Actor.ID, Name: "Ada"}}, Actor{Kind: ActorUser, ID: user.Actor.ID, Name: "Ada", Role: "editor"}, InitiatorUser, OriginWeb, "sess-1", false},
		{"another actor drops the credential", user, true, &By{Actor: other, Origin: Origin{Kind: OriginAPI}}, other, InitiatorUser, OriginAPI, "", false},
		{"a run is the agent", user, true, &By{Actor: other, RunID: uuid.NullUUID{UUID: run, Valid: true}, Agent: Agent{Name: "builtin"}}, other, InitiatorAgent, OriginWeb, "", true},
		{"a system actor", user, true, &By{Actor: Actor{Kind: ActorSystem}}, Actor{Kind: ActorSystem}, InitiatorSystem, OriginWeb, "", false},
		{"a user acting from a job", Scope{}, false, &By{Actor: other}, other, InitiatorUser, OriginJob, "", false},
		{"an agent origin is kept", Scope{Origin: Origin{Kind: OriginAgent}, Actor: user.Actor}, true, &By{Actor: user.Actor, Origin: Origin{Kind: OriginWeb}}, user.Actor, "", OriginAgent, "", false},
	} {
		got := attribution(tc.scope, tc.scoped, tc.by)
		if got.Actor != tc.actor || got.Initiator != tc.init || got.Origin.Kind != tc.origin || got.Auth.CredentialID != tc.credID || got.RunID.Valid != tc.runValid {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}

func TestAttributionKeepsTheToolOfTheSameOrigin(t *testing.T) {
	t.Parallel()
	scope := Scope{Origin: Origin{Kind: "mcp", Client: "Cursor", Tool: "create_folder"}}
	for by, want := range map[Origin]string{{Kind: "mcp", Client: "Cursor"}: "create_folder", {Kind: "mcp", Tool: "other"}: "other", {Kind: OriginWeb}: ""} {
		if got := attribution(scope, true, &By{Origin: by}).Origin.Tool; got != want {
			t.Errorf("the tool of an event from %+v = %q, want %q", by, got, want)
		}
	}
}

func TestRecordNowWritesChangesAtOnceAndBatchesReads(t *testing.T) {
	t.Parallel()
	if err := New(Config{}).RecordNow(t.Context(), Event{Action: "dashboard.view"}); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("without a database = %v", err)
	}
	e := newEnv(t, writerLimits{every: time.Hour})
	ctx := Open(t.Context(), userScope())
	if err := e.rec.RecordNow(ctx, Event{Action: "dashboard.update", Data: map[string]any{"title": "a"}}); err != nil {
		t.Fatal(err)
	}
	if got := e.events(`action = 'dashboard.update'`); len(got) != 1 {
		t.Errorf("a change was not written at once: %v", got)
	}
	if committed, _, _ := stateOf(ctx).unsettled(); !committed {
		t.Errorf("RecordNow did not settle the request")
	}
	for _, ev := range []Event{{Action: "dashboard.view"}, {Action: "dashboard.update", Outcome: OutcomeDenied}} {
		if err := e.rec.RecordNow(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.events(`action = 'dashboard.view' OR outcome = 'denied'`); len(got) != 0 {
		t.Errorf("reads and refusals were written before a flush: %v", got)
	}
	if err := e.rec.RecordNow(ctx, Event{Action: "nope.nope"}); !errors.Is(err, ErrUnknownAction) {
		t.Errorf("unknown action = %v", err)
	}
	e.run()()
	if got := e.events(`action = 'dashboard.view' OR outcome = 'denied'`); len(got) != 2 {
		t.Errorf("after stopping = %v", got)
	}
}

func TestTheInstalledRecorderServesThePackageFunctions(t *testing.T) {
	e := newEnv(t, writerLimits{})
	if err := RecordNow(t.Context(), Event{Action: "server.start"}); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("before Install = %v", err)
	}
	Install(e.rec)
	defer Install(nil)
	if err := RecordNow(t.Context(), Event{Action: "server.start"}); err != nil {
		t.Fatal(err)
	}
	if err := Record(t.Context(), e.d.Queries(), Event{Action: "server.stop"}); err != nil {
		t.Fatal(err)
	}
	Dropped(DroppedRecordFailed)
	if got := len(e.events(`action IN ('server.start', 'server.stop')`)); got != 2 || e.metrics.droppedFor(DroppedRecordFailed) != 1 {
		t.Errorf("events %d, dropped %v", got, e.metrics.dropped)
	}
}

func row(e *env, action string, data map[string]any) dbsqlc.InsertAuditEventParams {
	e.t.Helper()
	r, err := e.rec.row(context.Background(), Event{Action: Action(action), Reason: "bad_password", Data: data})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func TestRepeatedFailuresFoldIntoOneEventWithACount(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour, folded: 2})
	for range 3 {
		e.rec.writer.enqueue(row(e, "auth.login_failed", map[string]any{"provider_error": "access_denied"}))
	}
	e.rec.writer.enqueue(row(e, "auth.login_failed", map[string]any{"provider_error": "other"}))
	e.rec.writer.enqueue(row(e, "auth.csrf_rejected", nil))
	e.rec.writer.enqueue(row(e, "auth.csrf_rejected", nil))
	e.rec.writer.enqueue(row(e, "dashboard.view", nil))
	e.run()()

	var counts []string
	for _, ev := range e.events(`category = 'auth'`) {
		b, _ := json.Marshal(ev["data"])
		counts = append(counts, ev["action"].(string)+" "+ev["actor_kind"].(string)+" "+string(b))
	}
	want := []string{
		`auth.login_failed system {"count":1,"provider_error":"access_denied"}`,
		`auth.login_failed system {"count":1,"provider_error":"other"}`,
		`auth.csrf_rejected anonymous {"count":1,"overflow":true}`,
		`auth.login_failed system {"count":2,"provider_error":"access_denied"}`,
		`auth.csrf_rejected anonymous {"count":1,"overflow":true}`,
	}
	if len(counts) != len(want) {
		t.Fatalf("auth events = %v", counts)
	}
	for _, w := range want {
		found := false
		for _, c := range counts {
			found = found || c == w
		}
		if !found {
			t.Errorf("missing %s in %v", w, counts)
		}
	}
	if got := len(e.events(`action = 'dashboard.view'`)); got != 1 {
		t.Errorf("unfolded events = %d", got)
	}
}

func TestFoldsAreWrittenWhenTheirWindowCloses(t *testing.T) {
	t.Parallel()
	f := newFolds(time.Minute, 10)
	start := time.Now()
	first, ok := f.absorb(dbsqlc.InsertAuditEventParams{Action: "auth.credential_rejected", Data: []byte(`{}`)}, start)
	if !ok || weightOf(first) != 1 {
		t.Fatalf("first = %s %v", first.Data, ok)
	}
	if _, ok := f.absorb(dbsqlc.InsertAuditEventParams{Action: "auth.credential_rejected", Data: []byte(`{}`)}, start); ok {
		t.Errorf("a repeat was enqueued")
	}
	if rows := f.due(start.Add(59 * time.Second)); len(rows) != 0 {
		t.Errorf("due early = %d", len(rows))
	}
	rows := f.due(start.Add(time.Minute))
	if len(rows) != 1 || weightOf(rows[0]) != 1 || len(f.open) != 0 {
		t.Errorf("due = %v", rows)
	}
	if weightOf(dbsqlc.InsertAuditEventParams{Action: "auth.credential_rejected", Data: []byte(`nope`)}) != 1 || weightOf(dbsqlc.InsertAuditEventParams{Action: "dashboard.view"}) != 1 {
		t.Errorf("weightOf without a count")
	}
	if got := withCount(dbsqlc.InsertAuditEventParams{Data: []byte(`nope`)}, 3); string(got.Data) != `{"count":3}` {
		t.Errorf("withCount on bad data = %s", got.Data)
	}
	events, lost := tally([]dbsqlc.InsertAuditEventParams{
		{Action: string(ActionGap), Data: []byte(`{"lost": 4}`)},
		{Action: "auth.login_failed", Data: []byte(`{"count": 3}`)},
		{Action: "dashboard.view"},
	})
	if events != 4 || lost != 8 {
		t.Errorf("tally = %d events, %d lost", events, lost)
	}
}

func TestAFullBufferDropsEventsAndTheNextBatchRecordsTheGap(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{buffer: 1, wait: time.Millisecond, every: time.Hour})
	for range 3 {
		e.rec.writer.enqueue(row(e, "dashboard.view", nil))
	}
	if n := e.metrics.droppedFor(DroppedBufferFull); n != 2 {
		t.Errorf("dropped = %d", n)
	}
	e.run()()
	if gap := e.one(`action = 'audit.gap'`); gap["actor_kind"] != "system" || gap["data"].(map[string]any)["lost"] != 2.0 {
		t.Errorf("gap = %v", gap)
	}
	if got := len(e.events(`action = 'dashboard.view'`)); got != 1 {
		t.Errorf("kept = %d", got)
	}
}

func TestAnAgentsWriteKeepsItsRecordWhileTheBufferIsFull(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{buffer: 1, wait: time.Millisecond, every: time.Hour})
	call := func() context.Context {
		ctx := Open(t.Context(), userScope())
		BeginCall(ctx, "pin_dashboard")
		return ctx
	}
	for range 3 {
		if err := e.rec.RecordNow(call(), Event{Action: ActionToolCall}); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.metrics.droppedFor(DroppedBufferFull); n != 2 {
		t.Fatalf("dropped = %d, want a full buffer", n)
	}

	refused := errors.New("the write failed")
	for _, fails := range []error{nil, nil, refused} {
		ctx := call()
		err := e.d.InTx(ctx, func(q *dbsqlc.Queries) error {
			if err := RecordCall(ctx, q, Event{Target: Target{DashboardID: uuid.NullUUID{UUID: folderID, Valid: true}}}); err != nil {
				return err
			}
			return fails
		})
		if !errors.Is(err, fails) || !CallRecorded(ctx) {
			t.Errorf("err = %v, recorded = %v", err, CallRecorded(ctx))
		}
	}
	kept := e.events(`action = 'agent.tool_call'`)
	if len(kept) != 2 {
		t.Fatalf("%d records of two writes and one that failed: %v", len(kept), kept)
	}
	if got := kept[0]; got["target_kind"] != "tool" || got["target_id"] != "pin_dashboard" || got["dashboard_id"] != folderID.String() || got["outcome"] != "success" {
		t.Errorf("record = %v", got)
	}

	for name, ctx := range map[string]context.Context{"a person's own request": Open(t.Context(), userScope()), "no request": t.Context()} {
		BeginCall(ctx, "")
		if err := e.d.InTx(ctx, func(q *dbsqlc.Queries) error { return RecordCall(ctx, q, Event{}) }); err != nil || InCall(ctx) || CallRecorded(ctx) {
			t.Errorf("%s: %v, in a call %v", name, err, InCall(ctx))
		}
	}
	if n := len(e.events(`action = 'agent.tool_call'`)); n != 2 {
		t.Errorf("%d records after writes outside a call", n)
	}
}

func (e *env) lockAuditEvents() (release func()) {
	e.t.Helper()
	tx, err := e.d.SQLDB(e.t).BeginTx(e.t.Context(), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := tx.ExecContext(e.t.Context(), `LOCK TABLE audit_events IN ACCESS EXCLUSIVE MODE`); err != nil {
		e.t.Fatal(err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			_ = tx.Rollback()
		}
	}
	e.t.Cleanup(release)
	return release
}

func TestABatchThatTimesOutIsHeldSplitAndWrittenOnceTheTableIsFree(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{timeout: 20 * time.Millisecond, every: time.Hour})
	release := e.lockAuditEvents()
	w := e.rec.writer
	batch := []dbsqlc.InsertAuditEventParams{row(e, "dashboard.view", nil), row(e, "dashboard.view", nil)}
	if rest := w.flush(t.Context(), batch); len(rest) != 0 || len(w.held) != 1 {
		t.Fatalf("held = %d statements", len(w.held))
	}
	for range splitAfterTimeouts {
		w.flush(t.Context(), nil)
	}
	if len(w.held) != 2 || len(w.held[0].rows) != 1 {
		t.Errorf("after %d timeouts held = %d statements", splitAfterTimeouts, len(w.held))
	}
	if err := e.rec.RecordNow(Open(t.Context(), userScope()), Event{Action: "dashboard.update"}); err != nil {
		t.Fatalf("a timed out change = %v, want it handed to the writer", err)
	}
	e.logs.Find(t, "audit event queued to be written again")
	if rest := w.flush(t.Context(), batch[:1]); len(rest) != 1 || len(w.held) != 3 || !w.held[2].handed {
		t.Errorf("while held, a new batch waits: %d, held %d", len(rest), len(w.held))
	}
	release()
	w.limits.timeout = 10 * time.Second
	w.flush(t.Context(), nil)
	if len(w.held) != 0 || w.handedRows != 0 {
		t.Errorf("held after the lock = %d, handed %d", len(w.held), w.handedRows)
	}
	if got := len(e.events(`action IN ('dashboard.view', 'dashboard.update')`)); got != 3 {
		t.Errorf("written = %d", got)
	}
	if again := w.write(t.Context(), batch); !alreadyStored(again) {
		t.Errorf("writing the batch again = %v", again)
	}
	w.held = []*statement{{rows: batch}}
	w.flush(t.Context(), nil)
	if len(w.held) != 0 {
		t.Errorf("an already stored batch stayed held")
	}
	e.logs.Find(t, "audit batch was already stored by an earlier attempt")
}

func TestStoppingGivesUpOnWhatCannotBeWrittenAndCountsIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{timeout: 20 * time.Millisecond, settle: 10 * time.Millisecond, every: time.Hour})
	e.lockAuditEvents()
	e.rec.inflight.Add(1)
	defer e.rec.inflight.Add(-1)
	ctx := Open(t.Context(), userScope())
	if err := e.rec.RecordNow(ctx, Event{Action: "dashboard.update"}); err != nil {
		t.Fatal(err)
	}
	e.rec.writer.enqueue(row(e, "dashboard.view", nil))
	e.rec.writer.enqueue(row(e, "auth.login_failed", nil))
	e.rec.writer.enqueue(row(e, "auth.login_failed", nil))
	e.run()()
	e.logs.Find(t, "audit writer stopped with requests still running")
	if n := e.metrics.droppedFor(DroppedWriteFailed); n != 4 {
		t.Errorf("dropped on stop = %d, want every event including the folded repeat", n)
	}
	if e.rec.writer.lost.Load() != 4 || !e.rec.writer.stopped || e.rec.writer.handOff(row(e, "dashboard.view", nil)) {
		t.Errorf("lost %d, stopped %v", e.rec.writer.lost.Load(), e.rec.writer.stopped)
	}
}

func TestAnEventOutsideEveryPartitionIsAbandonedAndCountedAsLost(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	w := e.rec.writer
	stray := row(e, "dashboard.view", nil)
	stray.OccurredAt.Time = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if rest := w.flush(t.Context(), []dbsqlc.InsertAuditEventParams{stray}); len(rest) != 0 || len(w.held) != 0 {
		t.Errorf("a permanent failure was held")
	}
	if n := e.metrics.droppedFor(DroppedWriteFailed); n != 1 || w.lost.Load() != 1 {
		t.Errorf("dropped %d, lost %d", n, w.lost.Load())
	}
	w.flush(t.Context(), nil)
	if gap := e.one(`action = 'audit.gap'`); gap["data"].(map[string]any)["lost"] != 1.0 {
		t.Errorf("gap = %v", gap)
	}
	w.held = []*statement{{rows: []dbsqlc.InsertAuditEventParams{stray}}}
	w.flush(t.Context(), nil)
	if len(w.held) != 0 || w.lost.Load() != 0 {
		t.Errorf("a held permanent failure: held %d, lost %d", len(w.held), w.lost.Load())
	}
}

func TestWriteErrorsAreClassified(t *testing.T) {
	t.Parallel()
	pg := func(code string) error { return &pgconn.PgError{Code: code} }
	for _, tc := range []struct {
		err                        error
		retry, stored, slow, timed bool
	}{
		{context.DeadlineExceeded, true, false, false, true},
		{pg("23505"), false, true, false, false},
		{pg("57014"), true, false, true, false},
		{pg("55P03"), true, false, false, false},
		{pg("25006"), true, false, false, false},
		{pg("08006"), true, false, false, false},
		{pg("53300"), true, false, false, false},
		{pg("08P01"), false, false, false, false},
		{pg("53400"), false, false, false, false},
		{pg("57P04"), false, false, false, false},
		{pg("23514"), false, false, false, false},
		{errors.New("boom"), false, false, false, false},
	} {
		if retryable(tc.err) != tc.retry || alreadyStored(tc.err) != tc.stored || tooSlow(tc.err) != tc.slow || timedOut(tc.err) != tc.timed {
			t.Errorf("%v: retry %v stored %v slow %v timed %v", tc.err, retryable(tc.err), alreadyStored(tc.err), tooSlow(tc.err), timedOut(tc.err))
		}
	}
	w := &Writer{}
	two := []dbsqlc.InsertAuditEventParams{{}, {}}
	if w.tooBig(&statement{rows: two[:1]}, pg("57014")) || !w.tooBig(&statement{rows: two}, pg("57014")) {
		t.Errorf("a slow statement of two rows is split, one of one is not")
	}
	st := &statement{rows: two, timeouts: 2}
	if w.tooBig(st, pg("55P03")) || st.timeouts != 0 {
		t.Errorf("another failure resets the timeouts: %d", st.timeouts)
	}
}

type mw struct {
	*env
	router *gin.Engine
	stop   func()
}

func newMiddleware(t *testing.T) *mw {
	t.Helper()
	e := newEnv(t, writerLimits{every: time.Hour})
	handler, err := e.rec.Middleware()
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		defer func() {
			if recover() != nil {
				c.AbortWithStatus(http.StatusInternalServerError)
			}
		}()
		c.Next()
	}, handler)
	return &mw{env: e, router: r, stop: e.run()}
}

func (m *mw) do(method, path string, header ...string) *httptest.ResponseRecorder {
	m.t.Helper()
	req := httptest.NewRequestWithContext(m.t.Context(), method, path, nil)
	req.RemoteAddr = "[::ffff:10.0.0.7]:5000"
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	m.router.ServeHTTP(w, req)
	return w
}

func answer(status int, body string) gin.HandlerFunc {
	return func(c *gin.Context) { c.Data(status, "application/json", []byte(body)) }
}

func TestTheMiddlewareRecordsEachDeclaredRequestOnce(t *testing.T) {
	t.Parallel()
	m := newMiddleware(t)
	dash := "00000000-0000-0000-0000-0000000000d5"
	r := m.router
	view := func(c *gin.Context) {
		switch c.Query("as") {
		case "missing":
			answer(http.StatusNotFound, `{"code":"not_found"}`)(c)
		case "redirect":
			c.Redirect(http.StatusFound, "/elsewhere")
		default:
			answer(http.StatusOK, `{}`)(c)
		}
	}
	r.GET("/api/v1/dashboards/:id", view)
	r.HEAD("/api/v1/dashboards/:id", view)
	r.PATCH("/api/v1/dashboards/:id", answer(http.StatusForbidden, `{"code":"forbidden_role","needed_role":"editor","needed_access":"edit"}`))
	r.DELETE("/api/v1/dashboards/:id", answer(http.StatusInternalServerError, `{"code":"internal"}`))
	r.GET("/api/v1/dashboards/:id/versions", answer(http.StatusNotFound, `{"code":"not_found"}`))
	r.GET("/api/v1/dashboards", answer(http.StatusOK, `[]`))
	r.GET("/api/v1/undeclared", answer(http.StatusUnauthorized, `{"code":"unauthenticated"}`))
	r.POST("/api/v1/dashboards", func(c *gin.Context) {
		Update(c.Request.Context(), func(s *Scope) { s.Actor = userScope().Actor })
		Conclude(c.Request.Context(), Result{Outcome: OutcomeSuccess, Target: Target{Kind: "dashboard", ID: "new", Name: "Made"}, Data: map[string]any{"title": "Made"}})
		answer(http.StatusCreated, `{}`)(c)
	})
	r.POST("/api/v1/dashboards/:id/versions", func(c *gin.Context) { panic("boom") })

	w := m.do(http.MethodGet, "/api/v1/dashboards/"+dash, "traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", "User-Agent", "ua/1")
	if _, err := uuid.Parse(w.Header().Get(RequestIDHeader)); err != nil {
		t.Errorf("request id header = %q", w.Header().Get(RequestIDHeader))
	}
	m.do(http.MethodHead, "/api/v1/dashboards/"+dash+"?as=missing")
	m.do(http.MethodGet, "/api/v1/dashboards/"+dash+"?as=redirect")
	m.do(http.MethodPatch, "/api/v1/dashboards/"+dash, "Authorization", "Bearer x")
	m.do(http.MethodDelete, "/api/v1/dashboards/"+dash)
	m.do(http.MethodGet, "/api/v1/dashboards/"+dash+"/versions")
	m.do(http.MethodGet, "/api/v1/dashboards")
	m.do(http.MethodGet, "/api/v1/undeclared")
	m.do(http.MethodPost, "/api/v1/dashboards")
	if w := m.do(http.MethodPost, "/api/v1/dashboards/"+dash+"/versions"); w.Code != http.StatusInternalServerError {
		t.Errorf("panic = %d, want it re-raised to the outer recovery", w.Code)
	}
	m.stop()

	var got []string
	for _, ev := range m.events(`true`) {
		data, _ := json.Marshal(ev["data"])
		got = append(got, strings.Join([]string{
			ev["action"].(string), ev["outcome"].(string), fmt.Sprint(ev["reason"]), fmt.Sprint(ev["status"]), fmt.Sprint(ev["http_method"]),
			fmt.Sprint(ev["route"]), fmt.Sprint(ev["target_kind"]), fmt.Sprint(ev["target_id"]), ev["origin"].(string), string(data),
		}, " "))
	}
	want := []string{
		"dashboard.update failed panic 500 POST /api/v1/dashboards/{id}/versions dashboard " + dash + " web {}",
		"dashboard.delete failed internal 500 DELETE /api/v1/dashboards/{id} dashboard " + dash + " web {}",
		"dashboard.view unknown <nil> 302 GET /api/v1/dashboards/{id} dashboard " + dash + " web {}",
		"dashboard.create success <nil> 201 POST /api/v1/dashboards dashboard new web {\"title\":\"Made\"}",
		"dashboard.view success <nil> 200 GET /api/v1/dashboards/{id} dashboard " + dash + " web {}",
		"dashboard.view denied not_found 404 GET /api/v1/dashboards/{id} dashboard " + dash + " web {}",
		"dashboard.move denied forbidden_role 403 PATCH /api/v1/dashboards/{id} dashboard " + dash + " api {\"needed_access\":\"edit\",\"needed_role\":\"editor\"}",
		"request.refuse denied not_found 404 GET /api/v1/dashboards/{id}/versions dashboard " + dash + " web {}",
		"request.refuse denied unauthenticated 401 GET /api/v1/undeclared <nil> <nil> web {}",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	seen := m.one(`action = 'dashboard.view' AND status = 200`)
	if seen["trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" || seen["user_agent"] != "ua/1" || seen["client_ip"] != "10.0.0.7" ||
		seen["actor_kind"] != "anonymous" || seen["auth_method"] != "none" || seen["request_id"] == nil || seen["duration_ms"] == nil {
		t.Errorf("view = %v", seen)
	}
	if made := m.one(`action = 'dashboard.create'`); made["actor_name"] != "Ada" || made["target_name"] != "Made" {
		t.Errorf("concluded = %v", made)
	}
}

func TestAChangeWrittenInARolledBackTransactionIsRecordedAsFailed(t *testing.T) {
	t.Parallel()
	m := newMiddleware(t)
	dash := "00000000-0000-0000-0000-0000000000d1"
	write := func(c *gin.Context, commit bool, target Target) {
		err := m.d.InTx(c.Request.Context(), func(q *dbsqlc.Queries) error {
			if err := m.rec.Record(c.Request.Context(), q, Event{Action: "dashboard.update", Target: target}); err != nil {
				return err
			}
			if !commit {
				return errors.New("conflict")
			}
			return nil
		})
		if err != nil {
			answer(http.StatusConflict, `{"code":"version_conflict"}`)(c)
			return
		}
		answer(http.StatusCreated, `{}`)(c)
	}
	m.router.POST("/api/v1/dashboards/:id/versions", func(c *gin.Context) {
		write(c, c.Query("commit") == "yes", Target{Kind: "dashboard", ID: c.Param("id"), Name: "Checkout"})
	})
	m.router.POST("/api/v1/dashboards/:id/versions/:version/restore", func(c *gin.Context) {
		write(c, false, Target{})
	})
	m.router.GET("/api/v1/dashboards/:id", func(c *gin.Context) {
		Skip(c.Request.Context())
		answer(http.StatusOK, `{}`)(c)
	})
	m.router.DELETE("/api/v1/dashboards/:id", func(c *gin.Context) {
		if err := m.rec.RecordNow(c.Request.Context(), Event{Action: "dashboard.delete", Target: Target{Kind: "dashboard", ID: "by-hand"}}); err != nil {
			t.Error(err)
		}
		answer(http.StatusNoContent, ``)(c)
	})

	m.do(http.MethodPost, "/api/v1/dashboards/"+dash+"/versions?commit=yes")
	m.do(http.MethodPost, "/api/v1/dashboards/"+dash+"/versions")
	m.do(http.MethodPost, "/api/v1/dashboards/"+dash+"/versions/3/restore")
	m.do(http.MethodGet, "/api/v1/dashboards/"+dash)
	m.do(http.MethodDelete, "/api/v1/dashboards/"+dash)
	m.stop()

	var got []string
	for _, ev := range m.events(`true`) {
		got = append(got, fmt.Sprint(ev["action"], " ", ev["outcome"], " ", ev["reason"], " ", ev["target_id"], " ", ev["target_name"]))
	}
	want := []string{
		"dashboard.update success <nil> " + dash + " Checkout",
		"dashboard.update failed version_conflict " + dash + " Checkout",
		"dashboard.restore failed version_conflict " + dash + " <nil>",
		"dashboard.delete success <nil> by-hand <nil>",
	}
	if !slices.Equal(got, want) {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestQueriesRunInARequestAreRecordedOncePerDatasourceAndWindow(t *testing.T) {
	t.Parallel()
	m := newMiddleware(t)
	from := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	m.router.POST("/api/v1/datasources/:uid/query", func(c *gin.Context) {
		ctx := c.Request.Context()
		NoteQuery(ctx, Query{Datasource: c.Param("uid"), Text: "SELECT 1 FROM s3('https://b/x', 'AKID', 'secret-key')", From: from, To: from.Add(time.Hour), Rows: 2})
		NoteQuery(ctx, Query{Datasource: c.Param("uid"), Text: "SELECT 1 FROM s3('https://b/x', 'AKID', 'secret-key')", From: from.Add(-time.Minute), To: from.Add(30 * time.Minute), Rows: 3})
		NoteQuery(ctx, Query{Datasource: "logs", Text: `{app="x"}`, Rows: 1})
		if len(Noted(ctx)) != 3 {
			t.Errorf("noted = %v", Noted(ctx))
		}
		answer(http.StatusOK, `{}`)(c)
	})

	m.do(http.MethodPost, "/api/v1/datasources/prom/query")
	m.do(http.MethodPost, "/api/v1/datasources/prom/query")
	m.stop()
	got := m.events(`action = 'query.run'`)
	if len(got) != 2 {
		t.Fatalf("query events = %v, want one per datasource and the repeat folded away", got)
	}
	prom, logs := got[0]["data"].(map[string]any), got[1]["data"].(map[string]any)
	if got[0]["datasource_uid"] != "prom" || got[0]["target_id"] != "prom" || prom["row_count"] != 5.0 ||
		prom["query"] != "SELECT 1 FROM s3('https://b/x', '***', '***')" || prom["from"] != "2026-05-01T09:59:00Z" || prom["to"] != "2026-05-01T11:00:00Z" {
		t.Errorf("prom event = %v %v", got[0], prom)
	}
	if got[1]["datasource_uid"] != "logs" || logs["from"] != nil || logs["query"] != `{app="x"}` {
		t.Errorf("logs event = %v", logs)
	}
}

func TestNotedQueriesOutsideARequestAreRecordedOnRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{every: time.Hour})
	if err := e.rec.recordNotedQueries(t.Context(), Event{}); err != nil {
		t.Errorf("no scope = %v", err)
	}
	ctx := Open(t.Context(), userScope())
	NoteQuery(ctx, Query{Datasource: "prom", Text: "up"})
	if err := New(Config{}).recordNotedQueries(ctx, Event{}); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("without a database = %v", err)
	}
	if err := e.rec.recordNotedQueries(ctx, Event{Data: map[string]any{"stream": "tail"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.rec.recordNotedQueries(Open(t.Context(), userScope()), Event{}); err != nil {
		t.Fatal(err)
	}
	if err := RecordNotedQueries(t.Context(), Event{}); err != nil {
		t.Errorf("package RecordNotedQueries without a scope = %v", err)
	}
	e.run()()
	if got := e.events(`action = 'query.run'`); len(got) != 1 || got[0]["data"].(map[string]any)["stream"] != "tail" {
		t.Errorf("query events = %v", got)
	}
}

func TestSecretsAreMaskedInRecordedQueries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"SELECT 1", "SELECT 1"},
		{"postgres://admin:hunter2@db:5432/x", "postgres://***@db:5432/x"},
		{`password = 'hunter2' AND x`, `password = '***' AND x`},
		{`{"api_key": "abc123"}`, `{"api_key": "***"}`},
		{`token=abc&y=1`, `token=***&y=1`},
		{`secret: "unterminated`, `secret: "***`},
		{`Authorization: Bearer abcdefghijklmnopqrstuvwxyz`, `Authorization: Bearer ***`},
		{`curl -H "authorization: Basic dXNlcjpwYXNz"`, `curl -H "authorization: Basic ***"`},
		{`bearer abcdefghijklmnop0123`, `bearer ***`},
		{`AKIAABCDEFGHIJKLMNOP`, `***`},
		{`eyJhbGciOi.eyJzdWIiOi.c2lnbmF0dXJl`, `***`},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----", "***"},
		{`SELECT * FROM s3('https://b/k', 'AKID', 'SKEY', 'CSVWithNames')`, `SELECT * FROM s3('https://b/k', '***', '***', 'CSVWithNames')`},
		{`SELECT * FROM s3('https://b/k', 'ab', 'c')`, `SELECT * FROM s3('https://b/k', '**', '*')`},
		{`SELECT * FROM s3('https://b/k', NOSIGN)`, `SELECT * FROM s3('https://b/k', NOSIGN)`},
		{`SELECT * FROM s3('https://b/k', 'parquet')`, `SELECT * FROM s3('https://b/k', 'parquet')`},
		{`SELECT * FROM gcs('https://g/k', "hmac", "sec")`, `SELECT * FROM gcs('https://g/k', "***", "***")`},
		{`SELECT * FROM s3Cluster('c', 'u', 'akey', 'skey')`, `SELECT * FROM s3Cluster('c', 'u', '***', '***')`},
		{`SELECT * FROM mysql('h:3306', 'db', 't', 'u', 'pass')`, `SELECT * FROM mysql('h:3306', 'db', 't', 'u', '***')`},
		{`SELECT * FROM postgresql('h', 'db', 't', 'pass')`, `SELECT * FROM postgresql('h', 'db', 't', '***')`},
		{`SELECT * FROM remote('h', db.t, 'user', 'pass')`, `SELECT * FROM remote('h', db.t, 'user', '***')`},
		{`SELECT * FROM jdbc('jdbc:mysql://h/?user=u&password=pw', 't')`, `SELECT * FROM jdbc('***', 't')`},
		{`SELECT * FROM azureBlobStorage('DefaultEndpointsProtocol=https;AccountKey=k', 'c', 'b', 'a', 'key')`, `SELECT * FROM azureBlobStorage('***', 'c', 'b', 'a', '***')`},
		{`SELECT * FROM icebergS3('u', $$akey$$, $$skey`, `SELECT * FROM icebergS3('u', $$***$$, $$***`},
		{`SELECT * FROM url('https://x', headers('X-Key'='val1', "Other"="val2"))`, `SELECT * FROM url('https://x', headers('X-Key'='***', "Other"="***"))`},
		{`SELECT * FROM s3(named, access_key_id = 'AKID', format = 'CSV')`, `SELECT * FROM s3(named, access_key_id = '***', format = 'CSV')`},
		{"SELECT * FROM s3('u', /* c, */ 'a\\'b', -- x,\n 'skey' # y\n)", "SELECT * FROM s3('u', /* c, */ '***', -- x,\n '***' # y\n)"},
		{`SELECT * FROM mongodb('h', 'db', 'c', 'u', 'pass', [1, 2], {a: 1})`, `SELECT * FROM mongodb('h', 'db', 'c', 'u', '***', [1, 2], {a: 1})`},
		{`SELECT * FROM s3('u', 'it''s', `, `SELECT * FROM s3('u', '***', `},
	} {
		if got := MaskSecrets(tc.in); got != tc.want {
			t.Errorf("MaskSecrets(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
	if !SecretName("AWS_SECRET_ACCESS_KEY") || SecretName("region") {
		t.Errorf("SecretName")
	}
}

func TestRecordedQueriesAreCappedOnARuneBoundary(t *testing.T) {
	t.Parallel()
	if got := RecordedQuery("up"); got != "up" {
		t.Errorf("short = %q", got)
	}
	long := strings.Repeat("é", MaxQueryBytes)
	got := RecordedQuery(long)
	if !strings.HasSuffix(got, truncatedMark) || len(got) > MaxQueryBytes+len(truncatedMark) || !utf8.ValidString(got) {
		t.Errorf("long = %d bytes", len(got))
	}
	huge := strings.Repeat("x", MaxQueryBytes+maskSlackBytes+10)
	if got := RecordedQuery(huge); len(got) != MaxQueryBytes+len(truncatedMark) {
		t.Errorf("huge = %d bytes", len(got))
	}
	reads := groupQueries([]Query{{Datasource: "a", Text: "x", To: time.Unix(10, 0)}, {Datasource: "a", Text: "y", To: time.Unix(5, 0)}})
	if len(reads) != 1 || reads[0].text() != "x\ny" || !reads[0].to.Equal(time.Unix(10, 0)) {
		t.Errorf("grouped = %+v", reads)
	}
}

func TestARepeatIsSeenOnlyFromAnotherRequestWithinTheWindow(t *testing.T) {
	t.Parallel()
	m := NewRepeats()
	now := time.Now()
	first := Open(t.Context(), Scope{RequestID: uuid.New(), Actor: Actor{Kind: ActorUser}})
	second := Open(t.Context(), Scope{RequestID: uuid.New(), Actor: Actor{Kind: ActorUser}})
	if m.SeenRecently(t.Context(), "q", now) {
		t.Errorf("a read with no scope is never a repeat")
	}
	for range 2 {
		if m.SeenRecently(first, "q", now) {
			t.Errorf("the same request is not a repeat of itself")
		}
	}
	if !m.SeenRecently(second, "q", now.Add(time.Minute)) || m.SeenRecently(second, "q", now.Add(RepeatWindow+time.Second)) {
		t.Errorf("repeats within and after the window")
	}
	for i := range repeatsRemembered {
		m.SeenRecently(first, fmt.Sprint(i), now)
	}
	if len(m.seen) != repeatsRemembered || m.sweeps != 1 {
		t.Fatalf("remembered = %d, sweeps %d", len(m.seen), m.sweeps)
	}
	m.SeenRecently(second, "late", now.Add(30*time.Second))
	if m.sweeps != 1 {
		t.Errorf("swept again within a minute")
	}
	m.SeenRecently(second, "later", now.Add(RepeatWindow/2))
	if m.sweeps != 2 || len(m.seen) != repeatsRemembered {
		t.Errorf("a full map with nothing expired: sweeps %d, seen %d", m.sweeps, len(m.seen))
	}
	m.SeenRecently(second, "much later", now.Add(2*RepeatWindow))
	if m.sweeps != 3 || len(m.seen) != 2 {
		t.Errorf("after expiry: sweeps %d, seen %d", m.sweeps, len(m.seen))
	}
}

func TestRequestHelpers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", "4bf92f3577b34da6a3ce929d0e0e4736"},
		{"00-00000000000000000000000000000000-00f067aa0ba902b7-01", ""},
		{"00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01", ""},
		{"00-4bf92f3577b34da6a3ce929d0e0e473-600f067aa0ba902b7-01", ""},
		{"nope", ""},
	} {
		if got := traceID(tc.in); got != tc.want {
			t.Errorf("traceID(%q) = %q", tc.in, got)
		}
	}
	if got := ginToTemplate("/api/v1/dashboards/:id/versions/:version"); got != "/api/v1/dashboards/{id}/versions/{version}" {
		t.Errorf("template = %s", got)
	}
	for status, want := range map[int]Outcome{200: OutcomeSuccess, 204: OutcomeSuccess, 301: OutcomeUnknown, 308: OutcomeUnknown, 304: OutcomeSuccess, 401: OutcomeDenied, 403: OutcomeDenied, 429: OutcomeDenied, 404: OutcomeFailed, 500: OutcomeFailed} {
		if got := OutcomeForStatus(status); got != want {
			t.Errorf("OutcomeForStatus(%d) = %s", status, got)
		}
	}
	if clientAddr("not-an-ip").IsValid() || clientAddr("fe80::1%eth0").String() != "fe80::1" {
		t.Errorf("clientAddr")
	}
	ctx := Open(t.Context(), Scope{Actor: Actor{Name: "a"}})
	Update(ctx, func(s *Scope) { s.Actor.Name = "b" })
	if s, ok := ScopeOf(ctx); !ok || s.Actor.Name != "b" {
		t.Errorf("scope = %+v", s)
	}
	if _, ok := Concluded(ctx); ok {
		t.Errorf("concluded before Conclude")
	}
	Conclude(ctx, Result{Reason: "x"})
	if r, ok := Concluded(ctx); !ok || r.Reason != "x" {
		t.Errorf("concluded = %+v", r)
	}
	bare := t.Context()
	Update(bare, func(*Scope) { t.Error("updated without a scope") })
	Conclude(bare, Result{})
	Skip(bare)
	NoteQuery(bare, Query{})
	if _, ok := ScopeOf(bare); ok || Noted(bare) != nil {
		t.Errorf("a context without a scope has one")
	}
	if _, ok := Concluded(bare); ok {
		t.Errorf("concluded without a scope")
	}
	if got := MessageData("héllo", "panel"); got["body_length"] != 5 || got["anchor_kind"] != "panel" {
		t.Errorf("MessageData = %v", got)
	}
	if _, ok := MessageData("x", "")["anchor_kind"]; ok {
		t.Errorf("MessageData without an anchor")
	}
	if actions := Actions(); !slices.IsSorted(actions) || len(actions) != len(catalog) {
		t.Errorf("Actions not sorted")
	}
	for _, a := range Actions() {
		if spec, _ := Lookup(a); spec.Class != ClassChange && spec.Class != ClassAccess {
			t.Errorf("%s has no class", a)
		}
	}
	if r := ParseRefusal([]byte(`nope`)); r != (Refusal{}) || len(ParseRefusal(nil).Needs()) != 0 {
		t.Errorf("a bad refusal body")
	}
	if got := withNeeds(nil, map[string]any{"needed_role": "admin"}); got["needed_role"] != "admin" {
		t.Errorf("withNeeds = %v", got)
	}
	w := &errorCapture{ResponseWriter: newTestWriter(http.StatusBadRequest)}
	_, _ = w.WriteString(strings.Repeat("a", maxErrorBody))
	_, _ = w.Write([]byte("more"))
	if w.body.Len() != maxErrorBody {
		t.Errorf("kept %d bytes of an error body", w.body.Len())
	}
}

func newTestWriter(status int) gin.ResponseWriter {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Status(status)
	return c.Writer
}

func TestADeclaredTargetNamesTheRequestWorkspaceOnlyWhenItAsksTo(t *testing.T) {
	t.Parallel()
	w := workspace.Workspace{ID: uuid.New()}
	ctx := workspace.With(t.Context(), w)
	params := gin.Params{{Key: "id", Value: "u1"}}
	for _, tc := range []struct {
		rule *TargetRule
		ctx  context.Context
		want Target
	}{
		{&TargetRule{Kind: "workspace", ID: "request.workspace"}, ctx, Target{Kind: "workspace", ID: w.ID.String()}},
		{&TargetRule{Kind: "workspace", ID: "request.workspace"}, t.Context(), Target{Kind: "workspace"}},
		{&TargetRule{Kind: "workspace"}, ctx, Target{Kind: "workspace"}},
		{&TargetRule{Kind: "user", ID: "path.id"}, ctx, Target{Kind: "user", ID: "u1"}},
		{nil, ctx, Target{}},
	} {
		if got := (Declaration{Action: "member.remove", Target: tc.rule}).target(tc.ctx, params); got != tc.want {
			t.Errorf("%+v = %+v, want %+v", tc.rule, got, tc.want)
		}
	}
}

func TestDeclarationsNameAnActionOrAReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ext  any
		want string
	}{
		{map[string]any{"action": "dashboard.view", "target": map[string]any{"kind": "dashboard", "id": "path.id"}}, ""},
		{map[string]any{"none": "list read", "target": map[string]any{"kind": "dashboard", "id": "path.id"}}, ""},
		{map[string]any{}, "neither"},
		{map[string]any{"action": "a.b", "none": "x"}, "both"},
		{map[string]any{"none": "x", "target": map[string]any{"kind": "dashboard"}}, "path parameter of the id"},
		{map[string]any{"action": "a.b", "target": map[string]any{"id": "path.id"}}, "no kind"},
		{map[string]any{"action": "a.b", "target": map[string]any{"kind": "k", "id": "query.id"}}, "must name a path parameter"},
		{map[string]any{"action": "member.remove", "target": map[string]any{"kind": "workspace", "id": "request.workspace"}}, ""},
		{map[string]any{"action": 3}, "{action, target}"},
		{func() {}, "unsupported type"},
	} {
		op := &openapi3.Operation{Extensions: map[string]any{Extension: tc.ext}}
		_, ok, err := ReadDeclaration(op)
		if !ok || (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%v: %v %v", tc.ext, ok, err)
		}
	}
	if _, ok, err := ReadDeclaration(&openapi3.Operation{}); ok || err != nil {
		t.Errorf("an operation without the extension = %v %v", ok, err)
	}
	if _, ok := (*TargetRule)(nil).PathParam(); ok {
		t.Errorf("a nil target names a path parameter")
	}
	routes, err := declaredRoutes()
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := routes.lookup("get", "/api/v1/dashboards/{id}"); !ok || d.Action != "dashboard.view" {
		t.Errorf("GET dashboard = %+v %v", d, ok)
	}
	for route, d := range routes {
		if d.Action != "" {
			if _, ok := Lookup(d.Action); !ok {
				t.Errorf("%s declares %q, which is not in the catalog", route, d.Action)
			}
		}
	}
}

func TestOnlyASetRetentionDropsAPartitionOfTenYearsAgo(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{})
	old := utcDay(time.Now()).AddDate(-10, 0, 0)
	if err := e.rec.addPartition(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		retention time.Duration
		kept      bool
	}{{0, true}, {24 * time.Hour, false}} {
		e.rec.retention = tc.retention
		if err := e.rec.PartitionJob()(t.Context()); err != nil {
			t.Fatal(err)
		}
		var kept bool
		if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT to_regclass($1) IS NOT NULL`, partitionPrefix+old.Format(partitionDayLayout)).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		if pruned := len(e.events(`action = 'audit.prune'`)) == 1; kept != tc.kept || pruned == tc.kept {
			t.Errorf("retention %s: the partition is kept %v and a prune is recorded %v", tc.retention, kept, pruned)
		}
	}
}

func TestPartitionsAreKeptAheadAndOldOnesPruned(t *testing.T) {
	t.Parallel()
	e := newEnv(t, writerLimits{})
	today := utcDay(time.Now())
	old := today.AddDate(0, 0, -30)
	for _, day := range []time.Time{old, old.AddDate(0, 0, 1), today.AddDate(0, 0, -3)} {
		if err := e.rec.addPartition(t.Context(), day); err != nil {
			t.Fatal(err)
		}
	}
	e.d.Exec(t, `SELECT audit_events_attach('audit_events_200001', '2000-01-01', '2000-02-01')`)
	e.d.Exec(t, `SELECT audit_events_attach('audit_events_1999', '1999-01-01', '2000-01-01')`)
	e.d.Exec(t, `CREATE TABLE audit_events_19980101 (LIKE audit_events)`)
	e.d.Exec(t, `CREATE TABLE audit_events_notaday (LIKE audit_events)`)

	if err := e.rec.PartitionJob()(t.Context()); err != nil {
		t.Fatal(err)
	}
	var names []string
	rows, err := e.d.SQLDB(t).QueryContext(t.Context(), `SELECT relname FROM pg_class WHERE relkind IN ('r', 'p') AND relname ~ '^audit_events_[0-9]' ORDER BY relname`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		names = append(names, n)
	}
	_ = rows.Close()
	want := 16
	if utcDay(time.Now().Add(-time.Hour)).Before(today) {
		want++
	}
	if len(names) != want || names[0] != "audit_events_"+today.AddDate(0, 0, -3).Format("20060102") || names[len(names)-1] != "audit_events_"+today.AddDate(0, 0, DaysAhead).Format("20060102") {
		t.Errorf("partitions = %v", names)
	}
	prune := e.one(`action = 'audit.prune'`)
	if data := prune["data"].(map[string]any); data["partitions"] != 5.0 || data["before"] != today.AddDate(0, 0, -7).Format(time.DateOnly) {
		t.Errorf("prune = %v", data)
	}
	if e.metrics.ahead != DaysAhead {
		t.Errorf("partitions ahead = %d", e.metrics.ahead)
	}
	if err := e.rec.PartitionJob()(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := len(e.events(`action = 'audit.prune'`)); got != 1 {
		t.Errorf("a second run with nothing to prune recorded %d prunes", got)
	}
	for name, want := range map[string]bool{"audit_events_20240101": true, "audit_events_202401": true, "audit_events_2024": true, "audit_events_2024010": false, "other_20240101": false} {
		if _, _, ok := partitionSpan(name); ok != want {
			t.Errorf("partitionSpan(%s) = %v", name, ok)
		}
	}
}
