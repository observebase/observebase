package elasticsearch_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
)

var (
	t0 = time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC)
	r1 = datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
)

type call struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   map[string]any
}

type reply struct {
	status int
	body   string
}

type fakeES struct {
	*httptest.Server
	mu        sync.Mutex
	calls     []call
	root      string
	fieldCaps []string
	settings  reply
	resolve   string
	search    func(body map[string]any) reply
	validate  func(body map[string]any) reply
}

const esRoot = `{"version":{"number":"8.19.2","distribution":""}}`

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func newFake(t *testing.T) *fakeES {
	t.Helper()
	f := &fakeES{
		root:      esRoot,
		fieldCaps: []string{fixture(t, "field_caps.json")},
		settings:  reply{200, `{"logs-a":{"settings":{"index":{"max_result_window":"500"}}},"logs-b":{"settings":{"index":{"max_result_window":"800"}}}}`},
		resolve:   `{"indices":[{"name":"logs-shop"},{"name":"logs-legacy"}],"aliases":[{"name":"logs"}],"data_streams":[{"name":"logs-ds"}]}`,
		search:    func(map[string]any) reply { return reply{200, hitsJSON(0, "eq")} },
		validate:  func(map[string]any) reply { return reply{200, `{"valid":true}`} },
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeES) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.calls = append(f.calls, call{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body})
	f.mu.Unlock()
	var out reply
	switch {
	case r.URL.Path == "/":
		out = reply{200, f.root}
	case strings.HasPrefix(r.URL.Path, "/_resolve/index/"):
		out = reply{200, f.resolve}
	case strings.HasSuffix(r.URL.Path, "/_settings"):
		out = f.settings
	case strings.HasSuffix(r.URL.Path, "/_field_caps"):
		f.mu.Lock()
		caps := f.fieldCaps[0]
		if len(f.fieldCaps) > 1 {
			f.fieldCaps = f.fieldCaps[1:]
		}
		f.mu.Unlock()
		out = reply{200, caps}
	case strings.HasSuffix(r.URL.Path, "/_validate/query"):
		out = f.validate(body)
	case strings.HasSuffix(r.URL.Path, "/_search"):
		out = f.search(body)
	default:
		out = reply{404, `{"error":"no route"}`}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(out.status)
	_, _ = w.Write([]byte(out.body))
}

func (f *fakeES) recorded() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeES) searches() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, c := range f.calls {
		if strings.HasSuffix(c.Path, "/_search") {
			out = append(out, c.Body)
		}
	}
	return out
}

func (f *fakeES) lastSearch(t *testing.T) map[string]any {
	t.Helper()
	all := f.searches()
	if len(all) == 0 {
		t.Fatal("no search was sent")
	}
	return all[len(all)-1]
}

func (f *fakeES) answer(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.search = func(map[string]any) reply { return reply{status, body} }
}

func hitsJSON(total int, relation string, hits ...string) string {
	return `{"timed_out":false,"_shards":{"failed":0},"hits":{"total":{"value":` + itoa(total) + `,"relation":"` + relation + `"},"hits":[` + strings.Join(hits, ",") + `]}}`
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func open(t *testing.T, f *fakeES, mutate ...func(*elasticsearch.Options)) *elasticsearch.Datasource {
	t.Helper()
	opts := elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: f.URL + "/", Index: "logs-*"}
	for _, m := range mutate {
		m(&opts)
	}
	d, err := elasticsearch.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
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

func contextCancelled(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx, cancel
}
