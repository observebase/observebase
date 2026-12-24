package tempo_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/tempo"
)

var (
	t0 = time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC)
	r1 = datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
)

const (
	traceA = "0af7651916cd43dd8448eb211c80319c"
	traceB = "1b2c3d4e5f60718293a4b5c6d7e8f901"
)

type call struct {
	Path   string
	Params url.Values
	Header http.Header
}

type reply struct {
	status int
	body   string
}

type route func(params url.Values) reply

type fakeTempo struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []call
	routes map[string]route
}

func newFake(t *testing.T) *fakeTempo {
	t.Helper()
	f := &fakeTempo{routes: map[string]route{
		"/ready":      fixed(200, "ready"),
		"/api/search": fixed(200, searchJSON(``, searchTrace(traceA, "checkout", "POST /checkout", t0.Add(30*time.Minute), 80, 3, 1), searchTrace(traceB, "frontend", "GET /", t0.Add(40*time.Minute), 5, -1, 0))),
	}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func fixed(status int, body string) route {
	return func(url.Values) reply { return reply{status, body} }
}

func (f *fakeTempo) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, call{Path: r.URL.Path, Params: r.URL.Query(), Header: r.Header.Clone()})
	handler := f.routes[r.URL.Path]
	f.mu.Unlock()
	out := reply{404, "404 page not found"}
	if handler != nil {
		out = handler(r.URL.Query())
	}
	w.WriteHeader(out.status)
	_, _ = w.Write([]byte(out.body))
}

func (f *fakeTempo) on(path string, handler route) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = handler
}

func (f *fakeTempo) answer(path string, status int, body string) {
	f.on(path, fixed(status, body))
}

func (f *fakeTempo) recorded() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeTempo) all(path string) []call {
	var out []call
	for _, c := range f.recorded() {
		if c.Path == path {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeTempo) last(t *testing.T, path string) call {
	t.Helper()
	calls := f.all(path)
	if len(calls) == 0 {
		t.Fatalf("no call to %s", path)
	}
	return calls[len(calls)-1]
}

func open(t *testing.T, f *fakeTempo, mutate ...func(*tempo.Options)) *tempo.Datasource {
	t.Helper()
	opts := tempo.Options{URL: f.URL + "/"}
	for _, m := range mutate {
		m(&opts)
	}
	d, err := tempo.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func searchTrace(id, service, name string, start time.Time, ms int64, spans, errs int) string {
	stats := ""
	if spans >= 0 {
		stats = `,"serviceStats":{"` + service + `":{"spanCount":` + strconv.Itoa(spans) + `,"errorCount":` + strconv.Itoa(errs) + `}}`
	}
	return `{"traceID":"` + id + `","rootServiceName":"` + service + `","rootTraceName":"` + name + `","startTimeUnixNano":"` + strconv.FormatInt(start.UnixNano(), 10) + `","durationMs":` + strconv.FormatInt(ms, 10) + stats + `}`
}

func searchJSON(metrics string, traces ...string) string {
	if metrics == "" {
		metrics = `{"inspectedBytes":"100","completedJobs":1,"totalJobs":1}`
	}
	return `{"traces":[` + strings.Join(traces, ",") + `],"metrics":` + metrics + `}`
}

func traceJSON(spans ...string) string {
	return `{"batches":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"replicas","value":{"intValue":"2"}},{"key":"tags","value":{"arrayValue":{"values":[]}}}]},"scopeSpans":[{"scope":{"name":"shop"},"spans":[` + strings.Join(spans, ",") + `]}]}]}`
}

func otlpSpan(trace, id, parent, name string, start time.Time, status int) string {
	return `{"traceId":"` + trace + `","spanId":"` + id + `","parentSpanId":"` + parent + `","name":"` + name + `","kind":2,` +
		`"startTimeUnixNano":"` + strconv.FormatInt(start.UnixNano(), 10) + `","endTimeUnixNano":"` + strconv.FormatInt(start.Add(20*time.Millisecond).UnixNano(), 10) + `",` +
		`"attributes":[{"key":"http.method","value":{"stringValue":"POST"}},{"key":"retry","value":{"boolValue":true}},{"key":"ratio","value":{"doubleValue":0.5}},{"key":"nested","value":{"kvlistValue":{"values":[]}}}],"status":{"code":` + strconv.Itoa(status) + `}}`
}

var errUnreadable = datasource.Unreadable()

func unreadable(err error) bool {
	return err != nil && err.Error() == errUnreadable.Error()
}

func isKind(err, want error) bool {
	if errors.Is(want, errUnreadable) {
		return unreadable(err)
	}
	return errors.Is(err, want)
}

func hasPrefix(err error, prefix string) bool {
	return err != nil && strings.HasPrefix(err.Error(), prefix)
}

func column(t *testing.T, f datasource.Frame, name string) []any {
	t.Helper()
	for _, field := range f.Fields {
		if field.Name == name {
			return field.Values
		}
	}
	t.Fatalf("no %s field in %+v", name, f.Fields)
	return nil
}

func hasColumn(f datasource.Frame, name string) bool {
	for _, field := range f.Fields {
		if field.Name == name {
			return true
		}
	}
	return false
}
