package loki_test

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
	"github.com/observebase/observebase/internal/datasource/loki"
)

var (
	t0 = time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC)
	r1 = datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
)

const (
	queryPath  = "/loki/api/v1/query"
	rangePath  = "/loki/api/v1/query_range"
	labelsPath = "/loki/api/v1/labels"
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

type fakeLoki struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []call
	routes map[string]route
}

func newFake(t *testing.T) *fakeLoki {
	t.Helper()
	f := &fakeLoki{routes: map[string]route{
		queryPath: fixed(200, ok(`{"resultType":"scalar","result":[1793962800,"2"]}`)),
	}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func fixed(status int, body string) route {
	return func(url.Values) reply { return reply{status, body} }
}

func (f *fakeLoki) serve(w http.ResponseWriter, r *http.Request) {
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

func (f *fakeLoki) on(path string, handler route) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = handler
}

func (f *fakeLoki) answer(path string, status int, body string) {
	f.on(path, fixed(status, body))
}

func (f *fakeLoki) recorded() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeLoki) all(path string) []call {
	var out []call
	for _, c := range f.recorded() {
		if c.Path == path {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeLoki) last(t *testing.T, path string) call {
	t.Helper()
	calls := f.all(path)
	if len(calls) == 0 {
		t.Fatalf("no call to %s in %+v", path, f.recorded())
	}
	return calls[len(calls)-1]
}

func open(t *testing.T, f *fakeLoki, mutate ...func(*loki.Options)) *loki.Datasource {
	t.Helper()
	opts := loki.Options{URL: f.URL + "/"}
	for _, m := range mutate {
		m(&opts)
	}
	d, err := loki.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func ok(data string) string {
	return `{"status":"success","data":` + data + `}`
}

func strs(values ...string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	return ok(`[` + strings.Join(quoted, ",") + `]`)
}

type entry struct {
	at   time.Time
	line string
}

func streamJSON(labels string, entries ...entry) string {
	values := make([]string, len(entries))
	for i, e := range entries {
		values[i] = `["` + strconv.FormatInt(e.at.UnixNano(), 10) + `",` + strconv.Quote(e.line) + `]`
	}
	return `{"stream":` + labels + `,"values":[` + strings.Join(values, ",") + `]}`
}

func streams(items ...string) string {
	return ok(`{"resultType":"streams","result":[` + strings.Join(items, ",") + `]}`)
}

func matrix(items ...string) string {
	return ok(`{"resultType":"matrix","result":[` + strings.Join(items, ",") + `]}`)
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
