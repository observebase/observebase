package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/audit/trail/trailtest"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

type receiver struct {
	mu      sync.Mutex
	batches [][]string
	headers http.Header
	answer  func(names []string) (int, string, http.Header)
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	raw, _ := io.ReadAll(req.Body)
	var body struct {
		ResourceLogs []struct {
			ScopeLogs []struct {
				LogRecords []struct {
					Attributes []struct {
						Key   string `json:"key"`
						Value struct {
							String string `json:"stringValue"`
						} `json:"value"`
					} `json:"attributes"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	_ = json.Unmarshal(raw, &body)
	var names []string
	for _, rec := range body.ResourceLogs[0].ScopeLogs[0].LogRecords {
		for _, a := range rec.Attributes {
			if a.Key == prefix+"target_name" {
				names = append(names, a.Value.String)
			}
		}
	}
	r.mu.Lock()
	r.headers = req.Header.Clone()
	answer := r.answer
	r.mu.Unlock()
	status, reply, header := http.StatusOK, `{}`, http.Header{}
	if answer != nil {
		status, reply, header = answer(names)
	}
	if status == http.StatusOK {
		r.mu.Lock()
		r.batches = append(r.batches, names)
		r.mu.Unlock()
	}
	for k, v := range header {
		w.Header()[k] = v
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(reply))
}

func (r *receiver) sent() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, b := range r.batches {
		out = append(out, strings.Join(b, ","))
	}
	return out
}

type counts struct {
	mu       sync.Mutex
	rejected int
	dropped  map[string]int
	lag      []time.Duration
}

func (c *counts) ExportRejected(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejected += n
}

func (c *counts) ExportDropped(reason string, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropped[reason] += n
}

func (c *counts) ExportLag(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lag = append(c.lag, d)
}

type env struct {
	t        *testing.T
	d        *dbtest.Database
	recv     *receiver
	cursor   *Cursor
	exporter *Exporter
	counts   *counts
	logs     *logtest.Capture
	waits    []time.Duration
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	recv := &receiver{}
	srv := httptest.NewServer(recv)
	t.Cleanup(srv.Close)
	endpoint, _ := url.Parse(srv.URL + "/otlp")
	sender := NewSender(endpoint, map[string]datasource.Secret{"X-Api-Key": datasource.NewSecret("export-key")}, nil)
	c := &counts{dropped: map[string]int{}}
	cursor := NewCursor(d.DB)
	x := New(trail.NewReader(d.DB, logger), cursor, sender.Send, 7*24*time.Hour, c, logger)
	x.BatchSize = 4
	return &env{t: t, d: d, recv: recv, cursor: cursor, exporter: x, counts: c, logs: logs}
}

func (e *env) runUntil(idle func(waits []time.Duration) bool) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(e.t.Context())
	defer cancel()
	e.waits = nil
	e.exporter.Wait = func(_ context.Context, d time.Duration) error {
		e.waits = append(e.waits, d)
		if idle(e.waits) || len(e.waits) > 50 {
			cancel()
			return context.Canceled
		}
		return nil
	}
	if err := e.exporter.Run(ctx); err != nil {
		e.t.Fatal(err)
	}
}

func untilIdle(waits []time.Duration) bool { return waits[len(waits)-1] == PollEvery }

func (e *env) insert(names ...string) {
	e.t.Helper()
	var events []trailtest.Event
	for _, n := range names {
		events = append(events, trailtest.Event{At: time.Now(), TargetName: n, Outcome: "success"})
	}
	trailtest.Insert(e.t, e.d, events...)
}

func TestEventsOfEveryWorkspaceAreExportedAndMeasuredTogether(t *testing.T) {
	e := newEnv(t)
	e.insert("in-default")
	other := uuid.New()
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other)
	e.d.Exec(t, `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, target_name, server_id, server_version)
		VALUES ($1, gen_random_uuid(), now(), 'content', 'dashboard.update', 'success', 'user', 'user', 'web', 'in-b', 'test', 'test')`, other)
	got, err := e.exporter.Source.Since(context.Background(), filter.Position{}, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("Since = %d events, %v, want the events of both workspaces", len(got), err)
	}
	workspaces := map[string]bool{}
	for _, p := range got {
		workspaces[p.Event.WorkspaceID] = true
	}
	if !workspaces[workspace.DefaultID] || !workspaces[other.String()] {
		t.Errorf("the events name the workspaces %v, want the default one and %s", workspaces, other)
	}
	if oldest, err := e.cursor.Oldest(context.Background()); err != nil || oldest.IsZero() {
		t.Errorf("Oldest = %v, %v", oldest, err)
	}
}

func TestEveryEventIsExportedOnceInOrderAndTheCursorRemembersTheLast(t *testing.T) {
	e := newEnv(t)
	e.insert("e1", "e2", "e3", "e4", "e5", "e6")
	e.runUntil(untilIdle)
	if got := e.recv.sent(); !slices.Equal(got, []string{"e1,e2,e3,e4", "e5,e6"}) {
		t.Errorf("batches = %v", got)
	}
	if h := e.recv.headers; h.Get("X-Api-Key") != "export-key" || h.Get("Content-Type") != "application/json" || h.Get("User-Agent") != "Observebase audit export" {
		t.Errorf("headers = %v", h)
	}
	stored, err := e.cursor.Load(t.Context())
	if err != nil || !stored.Exists || stored.At.Seq != 6 || time.Since(stored.OccurredAt) > time.Minute {
		t.Errorf("cursor = %+v %v", stored, err)
	}
	if lag, err := e.cursor.Lag(t.Context()); err != nil || lag != 0 {
		t.Errorf("lag = %v %v", lag, err)
	}

	e.runUntil(untilIdle)
	if got := len(e.recv.sent()); got != 2 {
		t.Errorf("a second run sent again: %d batches", got)
	}
	e.insert("e7")
	e.runUntil(untilIdle)
	if got := e.recv.sent(); got[len(got)-1] != "e7" {
		t.Errorf("batches = %v", got)
	}
}

func TestARefusedEventIsSkippedAloneAndARefusingReceiverStopsTheSkips(t *testing.T) {
	e := newEnv(t)
	e.recv.answer = func(names []string) (int, string, http.Header) {
		if slices.Contains(names, "poison") {
			return http.StatusBadRequest, `{"message":"bad record"}`, nil
		}
		return http.StatusOK, `{"partialSuccess":{"rejectedLogRecords":"1"}}`, nil
	}
	e.insert("a", "b", "poison", "c", "d")
	e.runUntil(untilIdle)
	if got := e.recv.sent(); !slices.Equal(got, []string{"a,b", "c,d"}) {
		t.Errorf("batches = %v, want the poison event alone skipped", got)
	}
	if e.counts.dropped[DroppedRefused] != 1 || e.counts.rejected != 2 {
		t.Errorf("dropped %v, rejected %d", e.counts.dropped, e.counts.rejected)
	}
	if rec := e.logs.Find(t, "audit export skipped an event the receiver refuses"); rec["seq"] != 3.0 || rec["status"] != 400.0 {
		t.Errorf("skip log = %v", rec)
	}

	e.recv.answer = func([]string) (int, string, http.Header) { return http.StatusRequestEntityTooLarge, ``, nil }
	e.insert("x1", "x2", "x3", "x4", "x5")
	e.runUntil(func(waits []time.Duration) bool { return len(waits) == 3 })
	if e.counts.dropped[DroppedRefused] != 4 {
		t.Errorf("skipped = %d, want three more before giving up", e.counts.dropped[DroppedRefused])
	}
	e.logs.Find(t, "audit export receiver refuses every event, so none is skipped any more")
	if stored, _ := e.cursor.Load(t.Context()); stored.At.Seq != 8 {
		t.Errorf("cursor seq = %d, want it held after three skips", stored.At.Seq)
	}
}

func TestFailuresBackOffAndHonourRetryAfter(t *testing.T) {
	e := newEnv(t)
	e.exporter.MinBackoff, e.exporter.MaxBackoff = time.Second, 4*time.Second
	calls := 0
	e.recv.answer = func([]string) (int, string, http.Header) {
		calls++
		switch calls {
		case 1:
			return http.StatusServiceUnavailable, ``, http.Header{"Retry-After": {"3"}}
		case 2, 3, 4:
			return http.StatusBadGateway, ``, nil
		}
		return http.StatusOK, `{}`, nil
	}
	e.insert("a")
	e.runUntil(untilIdle)
	if want := []time.Duration{3 * time.Second, 4 * time.Second, 4 * time.Second, 4 * time.Second, PollEvery}; !slices.Equal(e.waits, want) {
		t.Errorf("waits = %v, want %v", e.waits, want)
	}
	var statuses []any
	for _, r := range e.logs.Records(t) {
		if r["msg"] == "audit export failed" {
			statuses = append(statuses, r["status"])
			if r["error_code"] != "audit_export_send_failed" {
				t.Errorf("failure log = %v", r)
			}
		}
	}
	if fmt.Sprint(statuses) != "[503 502 502 502]" {
		t.Errorf("statuses = %v", statuses)
	}
	if rec := e.logs.Find(t, "audit export resumed"); rec["failures"] != 4.0 {
		t.Errorf("resumed = %v", rec)
	}
}

func TestAGapLeftByRetentionIsCountedOnce(t *testing.T) {
	e := newEnv(t)
	e.insert("kept")
	if err := e.cursor.Advance(t.Context(), filter.Position{Xid: 1, Seq: -10}, time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	e.recv.answer = func([]string) (int, string, http.Header) { return http.StatusBadGateway, ``, nil }
	e.runUntil(func(waits []time.Duration) bool { return len(waits) == 2 })
	if e.counts.dropped[DroppedRetention] != 1 {
		t.Errorf("retention drops = %d, want one however often the step is retried", e.counts.dropped[DroppedRetention])
	}
	if rec := e.logs.Find(t, "audit export lost events that retention deleted before they were exported"); rec["gap"] == nil {
		t.Errorf("gap log = %v", rec)
	}
}

func TestAnExportWithNoRetentionNeverLooksForAGap(t *testing.T) {
	e := newEnv(t)
	e.insert("kept")
	if err := e.cursor.Advance(t.Context(), filter.Position{Xid: 1, Seq: -10}, time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	e.exporter.Retention = 0
	e.exporter.Cursor = failing{Position: e.cursor, oldest: errors.New("the oldest event was read")}
	if p, err := e.exporter.step(t.Context(), 1, true); err != nil || !p.moved {
		t.Errorf("step = %+v, %v", p, err)
	}
}

type failing struct {
	Position
	Source
	load, since, oldest, advance error
}

func (f failing) Load(ctx context.Context) (Stored, error) {
	if f.load != nil {
		return Stored{}, f.load
	}
	return f.Position.Load(ctx)
}

func (f failing) Since(ctx context.Context, after filter.Position, limit int) ([]trail.Positioned, error) {
	if f.since != nil {
		return nil, f.since
	}
	return f.Source.Since(ctx, after, limit)
}

func (f failing) Oldest(ctx context.Context) (time.Time, error) {
	if f.oldest != nil {
		return time.Time{}, f.oldest
	}
	return f.Position.Oldest(ctx)
}

func (f failing) Advance(ctx context.Context, at filter.Position, occurredAt time.Time) error {
	if f.advance != nil {
		return f.advance
	}
	return f.Position.Advance(ctx, at, occurredAt)
}

func TestEachStageNamesItsFailureWithoutItsText(t *testing.T) {
	e := newEnv(t)
	e.insert("a")
	if err := e.cursor.Advance(t.Context(), filter.Position{Xid: 1, Seq: -10}, time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	source := e.exporter.Source
	secret := errors.New("password=hunter2")
	for _, tc := range []struct {
		f    failing
		post Post
		code string
	}{
		{failing{load: secret}, nil, "audit_export_cursor_read_failed"},
		{failing{since: secret}, nil, "audit_export_read_failed"},
		{failing{oldest: secret}, nil, "audit_export_retention_check_failed"},
		{failing{advance: secret}, nil, "audit_export_cursor_write_failed"},
		{failing{advance: secret}, func(context.Context, []byte) (Receipt, error) { return Receipt{}, &StatusError{Status: 400} }, "audit_export_cursor_write_failed"},
		{failing{}, func(context.Context, []byte) (Receipt, error) { return Receipt{}, secret }, "audit_export_send_failed"},
	} {
		tc.f.Position, tc.f.Source = e.cursor, source
		x := New(tc.f, tc.f, cmpPost(tc.post, e.exporter.Post), 7*24*time.Hour, e.counts, e.exporter.Logger)
		x.BatchSize = 1
		_, err := x.step(t.Context(), 1, true)
		var s stage
		if !errors.As(err, &s) || s.code != tc.code || err.Error() != tc.code || !errors.Is(err, secret) && tc.post == nil {
			t.Errorf("%s: %v", tc.code, err)
		}
		x.logFailure(t.Context(), err, 1, time.Second)
	}
	for _, r := range e.logs.Records(t) {
		if r["msg"] == "audit export failed" {
			e.logs.AssertSafeFailure(t, r, r["error_code"].(string), "hunter2")
		}
	}
	x := New(e.exporter.Source, e.cursor, e.exporter.Post, 0, e.counts, e.exporter.Logger)
	x.logFailure(t.Context(), errors.New("plain"), 1, time.Second)
	if recs := e.logs.Records(t); recs[len(recs)-1]["error_code"] != "audit_export_failed" {
		t.Errorf("an unstaged failure = %v", recs[len(recs)-1])
	}
	if err := wait(t.Context(), time.Millisecond); err != nil {
		t.Errorf("wait = %v", err)
	}
	done, cancel := context.WithCancel(t.Context())
	cancel()
	if err := wait(done, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled wait = %v", err)
	}
}

func cmpPost(p, fallback Post) Post {
	if p != nil {
		return p
	}
	return fallback
}

func TestTheSenderReportsStatusRetryAfterAndPartialSuccess(t *testing.T) {
	t.Parallel()
	var status int
	var reply string
	header := http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/base/v1/logs" {
			t.Errorf("path = %s", r.URL.Path)
		}
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	endpoint, _ := url.Parse(srv.URL + "/base")
	s := NewSender(endpoint, nil, nil)
	for _, tc := range []struct {
		status     int
		reply      string
		retry      string
		rejected   int64
		err        string
		retryAfter time.Duration
	}{
		{200, `{"partialSuccess":{"rejectedLogRecords":7}}`, "", 7, "", 0},
		{200, `{"partialSuccess":{"rejectedLogRecords":"-2"}}`, "", 0, "", 0},
		{200, `{"partialSuccess":{"rejectedLogRecords":"x"}}`, "", 0, "", 0},
		{200, `{"partialSuccess":{"rejectedLogRecords":3}}` + strings.Repeat(" ", maxResponseBody), "", 0, "", 0},
		{429, ``, "12", 0, "unexpected status 429", 12 * time.Second},
		{503, ``, "soon", 0, "unexpected status 503", 0},
		{302, ``, "", 0, "unexpected status 302", 0},
	} {
		status, reply = tc.status, tc.reply
		header = http.Header{"Retry-After": {tc.retry}, "Location": {"http://elsewhere.invalid/"}}
		receipt, err := s.Send(t.Context(), []byte(`{}`))
		var se *StatusError
		switch {
		case tc.err == "" && (err != nil || receipt.Rejected != tc.rejected || receipt.Status != tc.status):
			t.Errorf("%d %s: %+v %v", tc.status, tc.reply[:min(len(tc.reply), 40)], receipt, err)
		case tc.err != "" && (!errors.As(err, &se) || err.Error() != tc.err || se.RetryAfter != tc.retryAfter):
			t.Errorf("%d: %v", tc.status, err)
		}
	}
	srv.Close()
	if _, err := s.Send(t.Context(), []byte(`{}`)); err == nil {
		t.Errorf("a closed server answered")
	}
}

func TestEventsBecomeOTLPLogRecords(t *testing.T) {
	t.Parallel()
	str := func(s string) *string { return &s }
	status, dur := int32(403), int32(12)
	events := []trail.Event{
		{ID: "id1", Seq: 4, OccurredAt: "2026-05-01T10:00:00.5Z", Category: "access", Action: "dashboard.view", Outcome: "denied",
			Status: &status, DurationMs: &dur, ActorKind: "user", ActorName: str("Ada"), Initiator: "user", Origin: "web",
			TraceID: str("4bf92f3577b34da6a3ce929d0e0e4736"), Data: json.RawMessage(`{"needed_role":"editor"}`), ServerID: "s1", ServerVersion: "v1", WorkspaceID: "0190a0a0-0000-7000-8000-0000000000b1"},
		{ID: "id2", OccurredAt: "nope", Action: "job.run", Outcome: "failed", TraceID: str("00000000000000000000000000000000"), Data: json.RawMessage(`{}`)},
		{ID: "id3", Action: "auth.login", Outcome: "success", TraceID: str("XYZ")},
	}
	raw, err := Encode(events)
	if err != nil {
		t.Fatal(err)
	}
	var body request
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	rl := body.ResourceLogs[0]
	if *rl.Resource.Attributes[0].Value.String != "observebase" || rl.ScopeLogs[0].Scope.Name != "observebase.audit" {
		t.Errorf("resource = %s", raw)
	}
	recs := rl.ScopeLogs[0].LogRecords
	if recs[0].TimeUnixNano != "1777629600500000000" || recs[0].SeverityText != "WARN" || recs[0].SeverityNumber != 13 ||
		recs[0].TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || recs[0].EventName != "dashboard.view" || *recs[0].Body.String == "" {
		t.Errorf("first = %+v", recs[0])
	}
	attrs := map[string]string{}
	for _, a := range recs[0].Attributes {
		if a.Value.Int != nil {
			attrs[a.Key] = "int:" + *a.Value.Int
		} else {
			attrs[a.Key] = *a.Value.String
		}
	}
	for k, v := range map[string]string{
		"http.response.status_code": "int:403", prefix + "seq": "int:4", prefix + "duration_ms": "int:12", prefix + "actor_name": "Ada",
		prefix + "data": `{"needed_role":"editor"}`, prefix + "server_id": "s1", prefix + "workspace_id": "0190a0a0-0000-7000-8000-0000000000b1", "event.name": "dashboard.view",
	} {
		if attrs[k] != v {
			t.Errorf("%s = %q, want %q", k, attrs[k], v)
		}
	}
	if _, ok := attrs["user.id"]; ok {
		t.Errorf("an absent actor id was sent")
	}
	if recs[1].TimeUnixNano != "0" || recs[1].SeverityText != "ERROR" || recs[1].TraceID != "" || recs[2].TraceID != "" || recs[2].SeverityText != "INFO" {
		t.Errorf("records = %+v", recs[1:])
	}
	for _, a := range recs[1].Attributes {
		if a.Key == prefix+"data" {
			t.Errorf("empty data was sent")
		}
	}
}

type lagSource struct {
	lags []time.Duration
	errs []error
}

func (l *lagSource) Lag(context.Context) (time.Duration, error) {
	lag, err := l.lags[0], l.errs[0]
	l.lags, l.errs = l.lags[1:], l.errs[1:]
	return lag, err
}

func TestTheLagWatcherReportsUntilStopped(t *testing.T) {
	t.Parallel()
	logger, logs := logtest.New()
	c := &counts{dropped: map[string]int{}}
	src := &lagSource{lags: []time.Duration{time.Second, 0, 0}, errs: []error{nil, errors.New("lag secret"), nil}}
	w := NewLagWatcher(src, c, logger)
	ctx, cancel := context.WithCancel(t.Context())
	waits := 0
	w.Wait = func(_ context.Context, d time.Duration) error {
		if d != LagEvery {
			t.Errorf("wait = %v", d)
		}
		if waits++; waits == 3 {
			return context.Canceled
		}
		return nil
	}
	w.Run(ctx)
	if !slices.Equal(c.lag, []time.Duration{time.Second, 0}) {
		t.Errorf("lags = %v", c.lag)
	}
	logs.AssertSafeFailure(t, logs.Find(t, "audit export lag unavailable"), "audit_export_lag_failed", "lag secret")
	cancel()
	src = &lagSource{lags: []time.Duration{0}, errs: []error{context.Canceled}}
	NewLagWatcher(src, c, logger).Run(ctx)
	if len(c.lag) != 2 {
		t.Errorf("a cancelled watcher reported")
	}
}

func TestTheCursorReportsNothingBeforeTheFirstExport(t *testing.T) {
	d := dbtest.New(t)
	c := NewCursor(d.DB)
	if stored, err := c.Load(t.Context()); err != nil || stored.Exists {
		t.Errorf("Load = %+v %v", stored, err)
	}
	if oldest, err := c.Oldest(t.Context()); err != nil || !oldest.IsZero() {
		t.Errorf("Oldest = %v %v", oldest, err)
	}
	if lag, err := c.Lag(t.Context()); err != nil || lag != 0 {
		t.Errorf("Lag = %v %v", lag, err)
	}
}

func TestTheExportGoesThroughTheProxyButNeverToAMetadataAddress(t *testing.T) {
	t.Parallel()
	for host, want := range map[string][]string{"203.0.113.10": {"CONNECT 203.0.113.10:4318"}, "169.254.169.254": nil} {
		proxy := egresstest.ServeProxy(t, "", func(string) int { return http.StatusForbidden })
		endpoint, _ := url.Parse("http://" + host + ":4318")
		_, err := NewSender(endpoint, nil, egress.NewDialer(proxy.Parse(t, "", ""), egress.PrivateTargets{}, slog.New(slog.DiscardHandler))).Send(t.Context(), []byte("{}"))
		if err == nil || errors.Is(err, egress.ErrBlockedAddress) != (want == nil) || !slices.Equal(proxy.Targets(), want) {
			t.Errorf("%s: got %v, the proxy was asked for %v", host, err, proxy.Targets())
		}
	}
}
