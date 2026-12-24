package prometheus_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/prometheus"
)

var (
	t0 = time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC)
	r1 = datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
)

const t0Seconds = "1793962800.000"

type call struct {
	Method string
	Path   string
	Form   url.Values
	Query  string
	Header http.Header
}

type reply struct {
	status int
	body   string
}

type fakeProm struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []call
	routes map[string]func(url.Values) reply
}

func newFake(t *testing.T) *fakeProm {
	t.Helper()
	f := &fakeProm{routes: map[string]func(url.Values) reply{
		"/api/v1/query": func(url.Values) reply { return ok(`{"resultType":"vector","result":[]}`) },
	}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeProm) serve(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	f.calls = append(f.calls, call{Method: r.Method, Path: r.URL.Path, Form: r.Form, Query: r.URL.RawQuery, Header: r.Header.Clone()})
	route := f.routes[r.URL.Path]
	f.mu.Unlock()
	out := reply{404, `{"status":"error","errorType":"not_found","error":"no route"}`}
	if route != nil {
		out = route(r.Form)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(out.status)
	_, _ = w.Write([]byte(out.body))
}

func (f *fakeProm) on(path string, route func(url.Values) reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = route
}

func (f *fakeProm) answer(path string, status int, body string) {
	f.on(path, func(url.Values) reply { return reply{status, body} })
}

func (f *fakeProm) recorded() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeProm) last(t *testing.T, path string) call {
	t.Helper()
	calls := f.recorded()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Path == path {
			return calls[i]
		}
	}
	t.Fatalf("no call to %s in %v", path, calls)
	return call{}
}

func (f *fakeProm) count(path string) int {
	n := 0
	for _, c := range f.recorded() {
		if c.Path == path {
			n++
		}
	}
	return n
}

func ok(data string) reply {
	return reply{200, `{"status":"success","data":` + data + `}`}
}

func strs(values ...string) string {
	raw, _ := json.Marshal(values)
	return string(raw)
}

func open(t *testing.T, f *fakeProm, mutate ...func(*prometheus.Options)) *prometheus.Datasource {
	t.Helper()
	opts := prometheus.Options{URL: f.URL + "/"}
	for _, m := range mutate {
		m(&opts)
	}
	d, err := prometheus.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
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

func values(f datasource.Frame, field int) []any {
	if field >= len(f.Fields) {
		return nil
	}
	return f.Fields[field].Values
}

func hasPrefix(err error, prefix string) bool {
	return err != nil && strings.HasPrefix(err.Error(), prefix)
}
