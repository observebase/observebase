package tailhttp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/gin-gonic/gin"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/api/apitest"
	"github.com/observebase/observebase/internal/audit/audittest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/loki"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/tctest"
)

const (
	lokiImage  = "grafana/loki:3.7.9@sha256:0db216b630ae1f348a1584c67f3cead8b4c1fc839169a39501db664744158e28"
	lokiTenant = "shop"
	waitFor    = time.Minute
)

var (
	lokiOnce sync.Once
	lokiURL  string
	lokiErr  error
	lokiStop = func() {}
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	code := dbtest.Main(m)
	lokiStop()
	os.Exit(code)
}

func startLoki(t *testing.T) string {
	t.Helper()
	lokiOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
			return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
				Started: true,
				ContainerRequest: testcontainers.ContainerRequest{
					Image:        lokiImage,
					Cmd:          []string{"-config.file=/etc/loki/loki.yaml"},
					ExposedPorts: []string{"3100/tcp"},
					Files:        []testcontainers.ContainerFile{{HostFilePath: "testdata/loki.yaml", ContainerFilePath: "/etc/loki/loki.yaml", FileMode: 0o644}},
					WaitingFor:   wait.ForHTTP("/ready").WithPort("3100/tcp").WithStartupTimeout(3 * time.Minute),
				},
			})
		})
		lokiStop = func() { _ = testcontainers.TerminateContainer(c) }
		if lokiErr = err; err == nil {
			lokiURL, lokiErr = c.PortEndpoint(ctx, "3100/tcp", "http")
		}
	})
	if lokiErr != nil {
		t.Fatal(lokiErr)
	}
	return lokiURL
}

func push(t *testing.T, stream string, at time.Time, lines ...string) {
	t.Helper()
	values := make([]string, len(lines))
	for i, line := range lines {
		values[i] = `["` + strconv.FormatInt(at.Add(time.Duration(i)*time.Millisecond).UnixNano(), 10) + `",` + strconv.Quote(line) + `]`
	}
	body := `{"streams":[{"stream":{"test":` + strconv.Quote(stream) + `},"values":[` + strings.Join(values, ",") + `]}]}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, startLoki(t)+"/loki/api/v1/push", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Scope-OrgID", lokiTenant)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("push answered %d", resp.StatusCode)
	}
}

type step struct {
	frames []datasource.Frame
	err    error
}

type script struct {
	mu       sync.Mutex
	steps    map[string][]step
	ranges   map[string][]datasource.TimeRange
	inflight map[string]int
	most     map[string]int
}

func newScript() *script {
	return &script{steps: map[string][]step{}, ranges: map[string][]datasource.TimeRange{}, inflight: map[string]int{}, most: map[string]int{}}
}

func (s *script) plan(query string, steps ...step) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps[query] = steps
}

func (s *script) seen(query string) []datasource.TimeRange {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]datasource.TimeRange(nil), s.ranges[query]...)
}

func (s *script) Lines(_ context.Context, req datasource.LinesRequest) ([]datasource.Frame, error) {
	q := req.Query.Text
	s.mu.Lock()
	s.ranges[q] = append(s.ranges[q], req.Range)
	s.inflight[q]++
	s.most[q] = max(s.most[q], s.inflight[q])
	var next step
	if steps := s.steps[q]; len(steps) > 0 {
		next, s.steps[q] = steps[0], steps[1:]
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inflight[q]--
		s.mu.Unlock()
	}()
	return next.frames, next.err
}

func (*script) Type() string                      { return "elasticsearch" }
func (*script) CheckHealth(context.Context) error { return nil }
func (*script) Close() error                      { return nil }
func (*script) Discover(context.Context, datasource.DiscoverRequest) (*datasource.Catalog, error) {
	return nil, nil
}
func (*script) Lint(context.Context, string) ([]datasource.Diagnostic, error) { return nil, nil }
func (*script) VariableValues(context.Context, datasource.Query, datasource.TimeRange) ([]string, error) {
	return nil, nil
}
func (*script) QueryRange(context.Context, datasource.Query, datasource.TimeRange, time.Duration) ([]datasource.Frame, error) {
	return nil, nil
}
func (*script) QueryInstant(context.Context, datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
	return nil, nil
}

type metricsOnly struct{ datasource.Datasource }

func (metricsOnly) Type() string { return "prometheus" }

var _ datasource.Datasource = metricsOnly{}

func linesAt(at time.Time, texts ...string) datasource.Frame {
	times := make([]any, len(texts))
	bodies := make([]any, len(texts))
	for i, text := range texts {
		times[i], bodies[i] = at.Add(time.Duration(i)*time.Millisecond), text
	}
	return datasource.Frame{Fields: []datasource.Field{
		{Name: "Time", Type: datasource.FieldTime, Values: times},
		datasource.TimeNsField(times),
		{Name: "Body", Type: datasource.FieldString, Values: bodies},
	}}
}

type flakySessions struct {
	auth  *auth.Service
	fails atomic.Int32
}

var errSessionStore = errors.New("session store unreachable at db.internal")

func (f *flakySessions) RequestPrincipal(r *http.Request) (auth.Principal, bool, error) {
	if f.fails.Add(-1) >= 0 {
		return auth.Principal{}, false, errSessionStore
	}
	f.fails.Store(0)
	return f.auth.RequestPrincipal(r)
}

type env struct {
	t        *testing.T
	d        *dbtest.Database
	h        *Handler
	srv      *httptest.Server
	runner   *queryproxy.Runner
	script   *script
	sessions *flakySessions
	logs     *logtest.Capture
	flush    func()
}

func newEnv(t *testing.T, withLoki bool, more ...datasource.Instance) *env {
	t.Helper()
	d := dbtest.New(t)
	quiet := slog.New(slog.DiscardHandler)
	s := newScript()
	instances := []datasource.Instance{
		{UID: "script", Datasource: s},
		{UID: "metrics", Datasource: metricsOnly{s}},
		{UID: "vault", Datasource: s, Audience: datasource.AudienceAdmins},
	}
	if withLoki {
		lk, err := loki.New(loki.Options{URL: startLoki(t), TenantID: lokiTenant})
		if err != nil {
			t.Fatal(err)
		}
		instances = append(instances, datasource.Instance{UID: "loki", Datasource: lk})
	}
	instances = append(instances, more...)
	reg, err := datasource.NewRegistry(quiet, instances...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	authService, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "http", Host: "observebase.test"}, IssuerURL: "http://idp.invalid", Version: "test"}, d.Queries(), quiet)
	if err != nil {
		t.Fatal(err)
	}
	sessions := &flakySessions{auth: authService}
	logger, logs := logtest.New()
	runner := queryproxy.NewRunner(reg, quiet, queryproxy.WithSlots(queryproxy.NewSlots(map[string]int{"script": 1}, nil)))
	h := NewHandler(reg, runner, sessions, logger)
	h.pollInterval, h.pingInterval = 20*time.Millisecond, 150*time.Millisecond
	mw, flush := audittest.Middleware(t, d)
	engine := gin.New()
	routes := authService.Mount(engine.Group("/api/v1", mw))
	routes.Use(func(c *gin.Context) {
		p, _ := auth.FromContext(c.Request.Context())
		c.Request = c.Request.WithContext(datasource.WithAccess(c.Request.Context(), datasource.Access{By: p}))
		c.Next()
	})
	h.Register(routes)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return &env{t: t, d: d, h: h, srv: srv, runner: runner, script: s, sessions: sessions, logs: logs, flush: flush}
}

type caller struct {
	id     string
	cookie string
	bearer string
}

func (e *env) user(name, role string) caller {
	e.t.Helper()
	token, hash, err := opaquetoken.New("obs_")
	if err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, lower($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u)
		INSERT INTO sessions (token_hash, user_id, expires_at) SELECT $3, id, now() + interval '1 hour' FROM u RETURNING user_id::text`, name, role, hash).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return caller{id: id, cookie: token}
}

func (e *env) key(name, role string) caller {
	e.t.Helper()
	token, hash, err := opaquetoken.New("obk_")
	if err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `WITH a AS (INSERT INTO service_accounts (name, role, workspace_id) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001') RETURNING id)
		INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) SELECT id, 'k', 'obk_', $3, '00000000-0000-0000-0000-000000000001' FROM a RETURNING service_account_id::text`, name, role, hash).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return caller{id: id, bearer: token}
}

var contractRouter = sync.OnceValues(func() (routers.Router, error) {
	doc, err := apitest.Document(context.Background())
	if err != nil {
		return nil, err
	}
	return legacy.NewRouter(doc)
})

func checkContract(t *testing.T, req *http.Request, status int, header http.Header, body []byte) {
	t.Helper()
	router, err := contractRouter()
	if err != nil {
		t.Fatal(err)
	}
	req = req.Clone(req.Context())
	req.URL = &url.URL{Path: req.URL.Path, RawQuery: req.URL.RawQuery}
	route, params, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("%s: no documented operation: %v", req.URL, err)
	}
	options := &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, IncludeResponseStatus: true}
	in := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route, Options: options},
		Status:                 status, Header: header, Options: options,
	}
	in.SetBodyBytes(body)
	if err := openapi3filter.ValidateResponse(req.Context(), in); err != nil {
		t.Errorf("%s answered %d %s, which breaks the document: %v", req.URL, status, body, err)
	}
}

type event struct {
	name string
	data string
}

type stream struct {
	t      *testing.T
	header http.Header
	events chan event
	cancel context.CancelFunc
}

func (e *env) request(ctx context.Context, who caller, uid string, query url.Values) *http.Request {
	e.t.Helper()
	path := "/api/v1/datasources/" + uid + "/tail"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if who.cookie != "" {
		req.Header.Set("Cookie", "observebase_session="+who.cookie)
	}
	if who.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+who.bearer)
	}
	return req
}

func (e *env) refused(who caller, uid string, query url.Values) (int, map[string]any) {
	e.t.Helper()
	req := e.request(e.t.Context(), who, uid, query)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	checkContract(e.t, req, resp.StatusCode, resp.Header, body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		e.t.Fatalf("%s %s = %d %q", uid, query.Encode(), resp.StatusCode, body)
	}
	return resp.StatusCode, out
}

func (e *env) open(who caller, uid string, query url.Values) *stream {
	e.t.Helper()
	ctx, cancel := context.WithCancel(e.t.Context())
	resp, err := http.DefaultClient.Do(e.request(ctx, who, uid, query))
	if err != nil {
		cancel()
		e.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		e.t.Fatalf("tail %s %s = %d %s", uid, query.Encode(), resp.StatusCode, body)
	}
	s := &stream{t: e.t, header: resp.Header, events: make(chan event, 64), cancel: cancel}
	e.t.Cleanup(cancel)
	go s.read(resp.Body)
	return s
}

func (s *stream) read(body io.ReadCloser) {
	defer close(s.events)
	defer func() { _ = body.Close() }()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var current event
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if current.name != "" {
				s.events <- current
			}
			current = event{}
		case strings.HasPrefix(line, ": "):
			current.name = strings.TrimPrefix(line, ": ")
		case strings.HasPrefix(line, "retry: "):
			current = event{name: "retry", data: strings.TrimPrefix(line, "retry: ")}
		case strings.HasPrefix(line, "event: "):
			current.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			current.data = strings.TrimPrefix(line, "data: ")
		}
	}
}

func (s *stream) next() (event, bool) {
	s.t.Helper()
	select {
	case ev, ok := <-s.events:
		return ev, ok
	case <-time.After(waitFor):
		s.t.Fatal("no event arrived")
		return event{}, false
	}
}

func (s *stream) nextNamed(names ...string) event {
	s.t.Helper()
	for {
		ev, ok := s.next()
		if !ok {
			s.t.Fatalf("the stream ended while waiting for %v", names)
		}
		for _, name := range names {
			if ev.name == name {
				return ev
			}
		}
	}
}

func (s *stream) ended() []event {
	s.t.Helper()
	var rest []event
	for {
		ev, ok := s.next()
		if !ok {
			return rest
		}
		rest = append(rest, ev)
	}
}

type linesJSON struct {
	Frames []struct {
		Ref    string `json:"ref"`
		Fields []struct {
			Name   string `json:"name"`
			Values []any  `json:"values"`
		} `json:"fields"`
	} `json:"frames"`
	Newest    string `json:"newest"`
	Truncated bool   `json:"truncated"`
	Partial   bool   `json:"partial"`
	Warning   string `json:"warning"`
}

func decodeLines(t *testing.T, ev event) (linesJSON, []string) {
	t.Helper()
	if ev.name != "lines" {
		t.Fatalf("event %s %s, want lines", ev.name, ev.data)
	}
	var out linesJSON
	if err := json.Unmarshal([]byte(ev.data), &out); err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, f := range out.Frames {
		if f.Ref != frameRef {
			t.Errorf("frame ref = %q", f.Ref)
		}
		for _, field := range f.Fields {
			if field.Name == "Body" {
				for _, v := range field.Values {
					bodies = append(bodies, v.(string))
				}
			}
		}
	}
	return out, bodies
}

func (s *stream) bodiesUntil(want int) []string {
	s.t.Helper()
	var got []string
	for len(got) < want {
		_, bodies := decodeLines(s.t, s.nextNamed("lines", "error"))
		got = append(got, bodies...)
	}
	return got
}

func (s *stream) quietFor(pings int) {
	s.t.Helper()
	for pings > 0 {
		ev, ok := s.next()
		switch {
		case !ok:
			s.t.Fatal("the stream ended")
		case ev.name == "ping":
			pings--
		case ev.name == "lines" || ev.name == "error":
			s.t.Fatalf("unexpected %s %s", ev.name, ev.data)
		}
	}
}

func (e *env) openStreams() int {
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	return e.h.total
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(waitFor)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

func params(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	return v
}
