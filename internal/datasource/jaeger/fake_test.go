package jaeger_test

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/jaeger"
)

var (
	t0 = time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC)
	r1 = datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
)

const traceID = "0af7651916cd43dd8448eb211c80319c"

type call struct {
	Path   string
	Params url.Values
	Header http.Header
}

type reply struct {
	status int
	body   string
}

type fakeJaeger struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []call
	routes map[string]reply
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func newFake(t *testing.T) *fakeJaeger {
	t.Helper()
	f := &fakeJaeger{routes: map[string]reply{
		"/api/v3/services":          {200, `{"services":["payments","checkout","frontend","checkout"]}`},
		"/api/v3/operations":        {200, `{"operations":[{"name":"POST /checkout"},{"name":"charge"}]}`},
		"/api/v3/trace-summaries":   {200, fixture(t, "summaries.json")},
		"/api/v3/traces/" + traceID: {200, fixture(t, "trace.json")},
		"/api/dependencies":         {200, fixture(t, "dependencies.json")},
	}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeJaeger) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, call{Path: r.URL.Path, Params: r.URL.Query(), Header: r.Header.Clone()})
	out, found := f.routes[r.URL.Path]
	f.mu.Unlock()
	if !found {
		out = reply{404, `404 page not found`}
	}
	w.WriteHeader(out.status)
	_, _ = w.Write([]byte(out.body))
}

func (f *fakeJaeger) answer(path string, status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = reply{status, body}
}

func (f *fakeJaeger) recorded() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeJaeger) last(t *testing.T, path string) call {
	t.Helper()
	calls := f.recorded()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Path == path {
			return calls[i]
		}
	}
	t.Fatalf("no call to %s", path)
	return call{}
}

func open(t *testing.T, f *fakeJaeger, mutate ...func(*jaeger.Options)) *jaeger.Datasource {
	t.Helper()
	opts := jaeger.Options{URL: f.URL + "/"}
	for _, m := range mutate {
		m(&opts)
	}
	d, err := jaeger.New(opts)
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

func hasPrefix(err error, prefix string) bool {
	return err != nil && strings.HasPrefix(err.Error(), prefix)
}

func isKind(err, want error) bool {
	if errors.Is(want, errUnreadable) {
		return unreadable(err)
	}
	return errors.Is(err, want)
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
