package datasource

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

type fakeDS struct {
	unavailable
	checks   atomic.Int32
	closed   atomic.Int32
	closeErr error
	check    func(ctx context.Context) error
}

func (f *fakeDS) CheckHealth(ctx context.Context) error {
	f.checks.Add(1)
	if f.check == nil {
		return nil
	}
	return f.check(ctx)
}

func (f *fakeDS) Close() error {
	f.closed.Add(1)
	return f.closeErr
}

type indexed struct{ *fakeDS }

func (indexed) Index() (string, string) { return "logs-*", "@timestamp" }
func (indexed) QueryLanguage() string   { return "lucene" }
func (indexed) SpanFormat() string      { return "jaeger" }
func (indexed) Trace(context.Context, string, TimeRange, int) (Frame, error) {
	return Frame{}, nil
}

type traced struct{ *fakeDS }

func (traced) Trace(context.Context, string, TimeRange, int) (Frame, error) { return Frame{}, nil }

type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(d)
	c.mu.Unlock()
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newTestRegistry(t *testing.T, instances ...Instance) (*Registry, *clock, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	r, err := NewRegistry(slog.New(slog.NewTextHandler(logs, nil)), instances...)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	r.now = c.now
	return r, c, logs
}

func fake(typ string) *fakeDS { return &fakeDS{unavailable: unavailable{kind: typ}} }

var system = Access{System: true}

func sys(t *testing.T) context.Context { return WithAccess(t.Context(), system) }

func TestNewRegistryRefusesABadInstance(t *testing.T) {
	t.Parallel()
	ds := fake("prometheus")
	for _, tc := range []struct {
		in   []Instance
		want string
	}{
		{[]Instance{{Datasource: ds}}, "datasource uid is required"},
		{[]Instance{{UID: "-a", Datasource: ds}}, `datasource uid "-a" must match ` + UIDPattern},
		{[]Instance{{UID: strings.Repeat("a", 41), Datasource: ds}}, `datasource uid "` + strings.Repeat("a", 41) + `" must match ` + UIDPattern},
		{[]Instance{{UID: "a"}}, `datasource "a" has no implementation`},
		{[]Instance{{UID: "a", Datasource: ds, Audience: "team"}}, `datasource "a" audience must be everyone or admins`},
		{[]Instance{{UID: "a", Datasource: ds}, {UID: "a", Datasource: ds}}, `duplicate datasource uid "a"`},
	} {
		if _, err := NewRegistry(nil, tc.in...); err == nil || err.Error() != tc.want {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}

func TestInstancesAreNormalizedAndShownOnlyToTheirAudience(t *testing.T) {
	t.Parallel()
	uids := []string{"g1"}
	r, _, _ := newTestRegistry(t,
		Instance{UID: "b", Name: " ", Datasource: fake("loki"), GrafanaUIDs: uids},
		Instance{UID: "a", Name: "Secret", Datasource: fake("prometheus"), Audience: AudienceAdmins},
	)
	uids[0] = "changed"
	if err := r.AddBuiltIn(Instance{UID: "audit", Datasource: fake("clickhouse")}); err != nil {
		t.Fatal(err)
	}
	if err := r.AddBuiltIn(Instance{UID: "a", Datasource: fake("clickhouse")}); err == nil || err.Error() != `duplicate datasource uid "a"` {
		t.Fatalf("got %v", err)
	}
	if err := r.AddBuiltIn(Instance{UID: "", Datasource: fake("clickhouse")}); err == nil {
		t.Fatal("a built-in without a uid was added")
	}
	in, err := r.Describe(sys(t), "b")
	if err != nil || in.Name != "b" || in.Source != SourceFile || in.Audience != AudienceEveryone || !reflect.DeepEqual(in.GrafanaUIDs, []string{"g1"}) {
		t.Fatalf("got %+v %v", in, err)
	}
	builtin, _ := r.Describe(sys(t), "audit")
	if builtin.Source != SourceBuiltin || builtin.Audience != AudienceAdmins {
		t.Fatalf("got %+v", builtin)
	}
	if !r.AdminsOnly(sys(t), "a") || r.AdminsOnly(sys(t), "b") || r.AdminsOnly(sys(t), "missing") || !reflect.DeepEqual(r.AdminsOnlyUIDs(sys(t)), []string{"a", "audit"}) {
		t.Fatal("admins-only lookups")
	}
	names := func(list []Instance) string {
		var out []string
		for _, in := range list {
			out = append(out, in.UID)
		}
		return strings.Join(out, ",")
	}
	viewer := WithAccess(t.Context(), Access{By: auth.Principal{Role: auth.RoleViewer}})
	admin := WithAccess(t.Context(), Access{By: auth.Principal{Role: auth.RoleAdmin}})
	if names(r.Visible(viewer)) != "b" || names(r.Visible(admin)) != "a,audit,b" || names(r.VisibleToEveryone(admin)) != "b" || r.Visible(t.Context()) != nil {
		t.Fatal("Visible")
	}
	if _, err := r.For(viewer, "a"); !errors.Is(err, ErrNotVisible) {
		t.Fatalf("got %v", err)
	}
	if _, err := r.For(viewer, "missing"); !errors.Is(err, ErrNotVisible) {
		t.Fatalf("got %v", err)
	}
	if _, err := r.For(t.Context(), "b"); !errors.Is(err, ErrNoAccess) {
		t.Fatalf("got %v", err)
	}
	noted, read := NotingRestrictedReads(admin)
	if _, err := r.For(noted, "a"); err != nil || !read() {
		t.Fatalf("an admin read of an admins-only datasource was not noted: %v", err)
	}
}

func TestAppDatasourcesAreReplacedAndRemovedButFileOnesAreNot(t *testing.T) {
	t.Parallel()
	file := fake("prometheus")
	r, _, _ := newTestRegistry(t, Instance{UID: "file", Datasource: file})
	gen := r.Generation(sys(t))
	if err := r.Put(sys(t), Instance{UID: "file", Datasource: fake("loki")}); !errors.Is(err, ErrServerOwned) {
		t.Fatalf("got %v", err)
	}
	if err := r.Put(sys(t), Instance{UID: "bad uid", Datasource: fake("loki")}); err == nil {
		t.Fatal("an invalid app datasource was put")
	}
	first, second := fake("loki"), fake("loki")
	if err := r.Put(sys(t), Instance{UID: "app", Datasource: first}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Recheck(sys(t), "app"); !ok {
		t.Fatal("recheck of an app datasource failed")
	}
	if err := r.Put(sys(t), Instance{UID: "app", Datasource: second}); err != nil {
		t.Fatal(err)
	}
	if r.Generation(sys(t)) != gen+2 {
		t.Fatalf("generation %d, want %d", r.Generation(sys(t)), gen+2)
	}
	if _, cached := r.sp().entry("app"); cached {
		t.Fatal("a replaced datasource kept its health")
	}
	in, _ := r.Describe(sys(t), "app")
	if in.Datasource != second || in.Source != SourceApp || first.closed.Load() != 0 {
		t.Fatal("the replacement is not current, or the old one closed before its grace")
	}
	if r.Remove(sys(t), "file") || r.Remove(sys(t), "missing") || !r.Remove(sys(t), "app") {
		t.Fatal("Remove")
	}
	if _, err := r.Describe(sys(t), "app"); !errors.Is(err, ErrNotVisible) {
		t.Fatalf("got %v", err)
	}
	file.closeErr = errors.New("busy")
	err := r.Close()
	if err == nil || err.Error() != `close datasource "file": busy` {
		t.Fatalf("got %v", err)
	}
	if first.closed.Load() != 1 || second.closed.Load() != 1 || file.closed.Load() != 1 {
		t.Fatalf("closed %d %d %d", first.closed.Load(), second.closed.Load(), file.closed.Load())
	}
}

func TestAReplacedOrRemovedDatasourceIsClosedAfterItsGraceAndNotAgainOnClose(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r, _, _ := newTestRegistry(t)
		first, second := fake("loki"), fake("loki")
		for _, ds := range []*fakeDS{first, second} {
			if err := r.Put(sys(t), Instance{UID: "app", Datasource: ds}); err != nil {
				t.Fatal(err)
			}
		}
		r.Remove(sys(t), "app")
		time.Sleep(closeGrace - time.Nanosecond)
		synctest.Wait()
		if first.closed.Load() != 0 || second.closed.Load() != 0 {
			t.Fatalf("closed before the grace: %d %d", first.closed.Load(), second.closed.Load())
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if first.closed.Load() != 1 || second.closed.Load() != 1 {
			t.Fatalf("closed after the grace: %d %d", first.closed.Load(), second.closed.Load())
		}
		if err := r.Close(); err != nil || first.closed.Load() != 1 || second.closed.Load() != 1 {
			t.Fatalf("close: %v, closed %d %d", err, first.closed.Load(), second.closed.Load())
		}
	})
}

func TestHealthIsCachedAndAFailureIsRecheckedInTheBackground(t *testing.T) {
	t.Parallel()
	var failing atomic.Bool
	ds := fake("prometheus")
	ds.check = func(context.Context) error {
		if failing.Load() {
			return ErrorfStatus(ErrAuthFailed, 401, "user ada")
		}
		return nil
	}
	r, c, logs := newTestRegistry(t, Instance{UID: "p", Datasource: ds})
	ctx := sys(t)
	first := r.Health(ctx)
	if len(first) != 1 || !first[0].Healthy || first[0].HealthState != HealthHealthy || first[0].Type != "prometheus" || first[0].LatencyMs == nil {
		t.Fatalf("got %+v", first)
	}
	r.Health(ctx)
	if ds.checks.Load() != 1 {
		t.Fatalf("a fresh status was checked again: %d", ds.checks.Load())
	}
	failing.Store(true)
	c.advance(healthTTL)
	failed := r.Health(ctx)[0]
	want := Status{UID: "p", Type: "prometheus", Name: "p", Source: SourceFile, Message: "The datasource refused the credentials",
		Detail: "The datasource answered HTTP 401", CheckedAt: c.now(), LatencyMs: failed.LatencyMs, HealthState: HealthFailing, FailureKind: FailureCredentials}
	if !reflect.DeepEqual(failed, want) {
		t.Fatalf("got %+v", failed)
	}
	if !strings.Contains(logs.String(), "datasource unhealthy") || strings.Contains(logs.String(), "ada") {
		t.Fatalf("logs %q", logs)
	}
	if got := r.Health(ctx)[0]; got.HealthState != HealthFailing || ds.checks.Load() != 2 {
		t.Fatalf("a recent failure was rechecked: %+v", got)
	}
	failing.Store(false)
	c.advance(recheckInterval)
	if got := r.Health(ctx)[0]; got.HealthState != HealthRechecking || got.Message != want.Message {
		t.Fatalf("got %+v", got)
	}
	<-r.sp().group.DoChan("p#1", func() (any, error) { return nil, nil })
	if s := r.Health(ctx)[0]; !s.Healthy || ds.checks.Load() != 3 {
		t.Fatalf("the background recheck did not land: %+v", s)
	}
	if n := strings.Count(logs.String(), "datasource unhealthy"); n != 1 {
		t.Fatalf("logged %d times", n)
	}
}

func TestABackgroundRecheckRunsInTheWorkspaceOfTheReadThatStartedIt(t *testing.T) {
	t.Parallel()
	ws := workspace.Workspace{ID: uuid.MustParse(workspace.DefaultID)}
	var mu sync.Mutex
	var seen []workspace.Workspace
	ds := fake("prometheus")
	ds.check = func(ctx context.Context) error {
		got, _ := workspace.From(ctx)
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, got)
		if len(seen) == 1 {
			return Errorf(ErrUnavailable, "connection failed")
		}
		return nil
	}
	r, c, logs := newTestRegistry(t, Instance{UID: "p", Datasource: ds})
	r.logger = slog.New(workspace.LogHandler(r.logger.Handler()))
	ctx := workspace.With(sys(t), ws)
	r.Health(ctx)
	c.advance(recheckInterval)
	if got := r.Health(ctx)[0]; got.HealthState != HealthRechecking {
		t.Fatalf("got %+v", got)
	}
	<-r.spaces.For(ctx).group.DoChan("p#1", func() (any, error) { return nil, nil })
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != ws || seen[1] != ws {
		t.Errorf("checks ran in %v, want twice in %v", seen, ws)
	}
	if !strings.Contains(logs.String(), "workspace_id="+workspace.DefaultID) {
		t.Errorf("the unhealthy line has no workspace: %s", logs)
	}
}

func TestAConfigurationFailureIsLoggedOnceAndKeptUntilItChanges(t *testing.T) {
	t.Parallel()
	ds := fake("clickhouse")
	ds.check = func(context.Context) error { return ErrNotReadOnly }
	r, c, logs := newTestRegistry(t, Instance{UID: "c", Datasource: ds})
	s, ok := r.Recheck(sys(t), "c")
	if !ok || s.FailureKind != FailureConfiguration || s.Message != "The ClickHouse user must be readonly = 2" {
		t.Fatalf("got %+v", s)
	}
	r.Answered(sys(t), "c")
	if got, _ := r.sp().fresh("c", time.Hour); got.Healthy {
		t.Fatal("an answered query cleared a configuration failure")
	}
	c.advance(recheckInterval)
	if _, ok := r.Recheck(sys(t), "c"); !ok {
		t.Fatal("recheck")
	}
	if n := strings.Count(logs.String(), "datasource unhealthy"); n != 1 {
		t.Fatalf("a repeated failure was logged %d times", n)
	}
	if _, ok := r.Recheck(sys(t), "missing"); ok {
		t.Fatal("an unknown uid was rechecked")
	}
}

func TestAnAnsweredQueryClearsATransientFailure(t *testing.T) {
	t.Parallel()
	ds := fake("loki")
	ds.check = func(context.Context) error { return Errorf(ErrUnavailable, "connection failed") }
	r, _, _ := newTestRegistry(t, Instance{UID: "l", Datasource: ds})
	r.Answered(sys(t), "l")
	r.Answered(sys(t), "missing")
	if _, cached := r.sp().entry("l"); cached {
		t.Fatal("an answer without a cached failure cached a status")
	}
	s, _ := r.Recheck(sys(t), "l")
	if s.Detail != "The server could not connect to the datasource's address" || s.FailureKind != FailureTransient {
		t.Fatalf("got %+v", s)
	}
	r.Answered(sys(t), "l")
	got, _ := r.sp().fresh("l", time.Hour)
	if !got.Healthy || got.HealthState != HealthHealthy {
		t.Fatalf("got %+v", got)
	}
}

func TestAQueryAnsweredDuringAFailingCheckWins(t *testing.T) {
	t.Parallel()
	var r *Registry
	var c *clock
	ds := fake("loki")
	ds.check = func(context.Context) error {
		c.advance(time.Second)
		r.sp().mu.Lock()
		r.sp().cached["l"] = cacheEntry{status: healthyStatus(Instance{UID: "l", Datasource: ds}, c.now()), at: c.now()}
		r.sp().mu.Unlock()
		return Errorf(ErrUnavailable, "x")
	}
	r, c, _ = newTestRegistry(t, Instance{UID: "l", Datasource: ds})
	if s, _ := r.Recheck(sys(t), "l"); !s.Healthy {
		t.Fatalf("got %+v", s)
	}
}

func TestACancelledOrPanickingCheck(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	started := make(chan struct{})
	blocked := fake("tempo")
	var once sync.Once
	blocked.check = func(context.Context) error {
		once.Do(func() { close(started) })
		<-release
		return context.Canceled
	}
	panics := fake("jaeger")
	panics.check = func(context.Context) error { panic("boom") }
	r, _, logs := newTestRegistry(t, Instance{UID: "t", Datasource: blocked}, Instance{UID: "j", Datasource: panics})
	ctx, cancel := context.WithCancel(sys(t))
	go func() {
		<-started
		cancel()
	}()
	s, _ := r.Recheck(ctx, "t")
	if s.HealthState != HealthUnchecked || s.Message != "The health check was cancelled" || s.Healthy {
		t.Fatalf("got %+v", s)
	}
	close(release)
	if s, _ := r.Recheck(sys(t), "t"); s.HealthState != HealthUnchecked || s.LatencyMs != nil {
		t.Fatalf("a cancelled check: %+v", s)
	}
	if _, cached := r.sp().entry("t"); cached {
		t.Fatal("a cancelled check was cached")
	}
	s, _ = r.Recheck(sys(t), "j")
	if s.Message != "The health check failed" || s.FailureKind != FailureUnknown {
		t.Fatalf("got %+v", s)
	}
	if !strings.Contains(logs.String(), "panic_type=string") || strings.Contains(logs.String(), "boom") {
		t.Fatalf("logs %q", logs)
	}
	if strings.Contains(logs.String(), "uid=t") {
		t.Fatal("a cancelled check was logged as unhealthy")
	}
}

func TestASlowCheckIsMarkedAndAStaleOneIsNotCached(t *testing.T) {
	t.Parallel()
	var c *clock
	var r *Registry
	slow := fake("prometheus")
	slow.check = func(context.Context) error {
		c.advance(SlowCheck)
		return nil
	}
	stale := fake("loki")
	stale.check = func(context.Context) error {
		if err := r.Put(sys(t), Instance{UID: "app", Datasource: fake("loki")}); err != nil {
			t.Error(err)
		}
		return nil
	}
	r, c, _ = newTestRegistry(t, Instance{UID: "s", Datasource: slow})
	s, _ := r.Recheck(sys(t), "s")
	if !s.Slow || *s.LatencyMs != SlowCheck.Milliseconds() {
		t.Fatalf("got %+v", s)
	}
	if err := r.Put(sys(t), Instance{UID: "app", Datasource: stale}); err != nil {
		t.Fatal(err)
	}
	if s, _ := r.Recheck(sys(t), "app"); !s.Healthy {
		t.Fatalf("got %+v", s)
	}
	if _, cached := r.sp().entry("app"); cached {
		t.Fatal("the status of a replaced datasource was cached")
	}
	_ = r.Close()
}

func TestTheStatusNamesWhatTheDatasourceCanRead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ds   Datasource
		want Status
	}{
		{indexed{fake("elasticsearch")}, Status{UID: "x", Type: "elasticsearch", Index: "logs-*", TimeField: "@timestamp", QueryLanguage: "lucene", Spans: "jaeger", HealthState: HealthUnchecked}},
		{traced{fake("tempo")}, Status{UID: "x", Type: "tempo", TraceSearch: true, HealthState: HealthUnchecked}},
		{fake("loki"), Status{UID: "x", Type: "loki", HealthState: HealthUnchecked}},
	} {
		if got := statusFor(Instance{UID: "x", Datasource: tc.ds}); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("got %+v", got)
		}
	}
}

func TestAPacerRefusesAWindowItCannotFinish(t *testing.T) {
	t.Parallel()
	var p Pacer
	w, ok := p.Start(t.Context(), time.Hour)
	if !ok || w.Ctx != t.Context() || w.End(nil) {
		t.Fatal("an unbounded window")
	}
	if p.span != time.Hour {
		t.Fatalf("the pacer did not learn: %+v", p)
	}
	short, cancel := context.WithTimeout(t.Context(), windowReserve/2)
	defer cancel()
	if _, ok := p.Start(short, time.Minute); ok {
		t.Fatal("a window inside the reserve started")
	}
	long, cancel2 := context.WithTimeout(t.Context(), time.Hour)
	defer cancel2()
	slow := Pacer{took: time.Hour, span: time.Minute}
	if _, ok := slow.Start(long, time.Minute); ok {
		t.Fatal("a window projected past the deadline started")
	}
	w, ok = slow.Start(long, time.Second)
	if !ok {
		t.Fatal("a window that fits was refused")
	}
	if w.End(errors.New("upstream")) {
		t.Fatal("an error before the window ran out read as running out")
	}
	tight, cancel3 := context.WithTimeout(t.Context(), windowReserve+20*time.Millisecond)
	defer cancel3()
	w, ok = (&Pacer{}).Start(tight, time.Second)
	if !ok {
		t.Fatal("a window was refused")
	}
	<-w.Ctx.Done()
	if !w.End(w.Ctx.Err()) {
		t.Fatal("a window that ran out before its parent did not say so")
	}
}

func TestNewestFirstDoublesEachWindowBackwards(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := func(n int) time.Time { return at.Add(time.Duration(n) * time.Minute) }
	got := NewestFirst(TimeRange{From: m(0), To: m(10)}, time.Minute)
	want := []TimeRange{{m(9), m(10)}, {m(7), m(9)}, {m(3), m(7)}, {m(0), m(3)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func (r *Registry) sp() *space { return r.spaces.For(context.Background()) }
