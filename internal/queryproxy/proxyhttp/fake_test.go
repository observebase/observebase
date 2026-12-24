package proxyhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/logvolume"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.MainOnDemand(m))
}

var t0 = time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)

const (
	dashID  = "0190a000-0000-7000-8000-000000000001"
	otherID = "0190a000-0000-7000-8000-000000000002"
)

func uuid(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type seenQuery struct {
	Text      string
	Range     datasource.TimeRange
	Step      time.Duration
	Instant   bool
	Limits    datasource.Limits
	User      datasource.QueryUser
	Variables []datasource.Variable
	Bounded   bool
	Values    bool
}

type fakeDS struct {
	typ    string
	frames func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error)
	values func(q datasource.Query) ([]string, error)
	lint   func(text string) ([]datasource.Diagnostic, error)

	mu      sync.Mutex
	queries []seenQuery
}

func (f *fakeDS) Type() string                      { return f.typ }
func (f *fakeDS) CheckHealth(context.Context) error { return nil }
func (f *fakeDS) Close() error                      { return nil }

func (f *fakeDS) Discover(_ context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	if req.Search == "fail" {
		return nil, datasource.Errorf(datasource.ErrUnavailable, "secret upstream text")
	}
	return &datasource.Catalog{Metrics: []datasource.Metric{{Name: "up"}}, Labels: []string{"job"}, Values: []string{"api"}}, nil
}

func (f *fakeDS) Lint(_ context.Context, text string) ([]datasource.Diagnostic, error) {
	if f.lint == nil {
		return nil, nil
	}
	return f.lint(text)
}

func (f *fakeDS) VariableValues(ctx context.Context, q datasource.Query, r datasource.TimeRange) ([]string, error) {
	f.note(ctx, q, r, 0, true, true)
	if f.values == nil {
		return []string{"api", "db"}, nil
	}
	return f.values(q)
}

func (f *fakeDS) QueryRange(ctx context.Context, q datasource.Query, r datasource.TimeRange, step time.Duration) ([]datasource.Frame, error) {
	f.note(ctx, q, r, step, false, false)
	return f.answer(q, r)
}

func (f *fakeDS) QueryInstant(ctx context.Context, q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	f.note(ctx, q, r, 0, true, false)
	return f.answer(q, r)
}

func (f *fakeDS) answer(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	q.Text = expand(q)
	q.Expanded(q.Text)
	if f.frames != nil {
		return f.frames(q, r)
	}
	return standardFrames(q, r)
}

func standardFrames(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	switch {
	case strings.Contains(q.Text, "bad"):
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "secret parse error near bad")
	case strings.Contains(q.Text, "slow"):
		return nil, datasource.Errorf(datasource.ErrTimeout, "secret upstream timeout")
	case strings.Contains(q.Text, "down"):
		return nil, datasource.Errorf(datasource.ErrUnavailable, "secret host 10.0.0.1 refused")
	case strings.Contains(q.Text, "panic"):
		panic("boom")
	case strings.Contains(q.Text, "wide"):
		frames := make([]datasource.Frame, 60)
		for i := range frames {
			frames[i] = series(map[string]string{"i": fmt.Sprint(i)}, r.From, float64(i))
		}
		return frames, nil
	case strings.Contains(q.Text, "huge"):
		values := make([]any, 200_000)
		for i := range values {
			values[i] = strings.Repeat("x", 16)
		}
		return []datasource.Frame{{Fields: []datasource.Field{{Name: "s", Type: datasource.FieldString, Values: values}}}}, nil
	case strings.Contains(q.Text, "mistyped"):
		return []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{"x"}}}}}, nil
	case strings.Contains(q.Text, "enormous"):
		return []datasource.Frame{enormousFrame()}, nil
	}
	return []datasource.Frame{series(map[string]string{"q": q.Text}, r.From, 1.0, 2.0)}, nil
}

func enormousFrame() datasource.Frame {
	return datasource.Frame{Fields: []datasource.Field{{Name: "s", Type: datasource.FieldString, Values: []any{strings.Repeat("x", maxResponseBytes)}}}}
}

func expand(q datasource.Query) string {
	text := strings.ReplaceAll(q.Text, "${__user.id}", q.User.ID)
	for _, v := range q.Variables {
		joined := strings.Join(v.Values, "|")
		text = strings.ReplaceAll(strings.ReplaceAll(text, "${"+v.Name+"}", joined), "$"+v.Name, joined)
	}
	return text
}

func (f *fakeDS) note(ctx context.Context, q datasource.Query, r datasource.TimeRange, step time.Duration, instant, values bool) {
	_, bounded := ctx.Deadline()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, seenQuery{Text: q.Text, Range: r, Step: step, Instant: instant, Limits: q.Limits, User: q.User, Variables: q.Variables, Bounded: bounded, Values: values})
}

func (f *fakeDS) ran() []seenQuery {
	var out []seenQuery
	for _, s := range f.seen() {
		if !s.Values {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeDS) seen() []seenQuery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seenQuery(nil), f.queries...)
}

type richDS struct {
	*fakeDS
	lines     func(datasource.LinesRequest) ([]datasource.Frame, error)
	facets    func(datasource.FacetRequest) (datasource.Facets, error)
	trace     func(id string, r datasource.TimeRange, maxSpans int) (datasource.Frame, error)
	attrs     func(datasource.TraceAttributesRequest) ([]datasource.TraceAttributeSet, error)
	stats     func(datasource.TraceStatsRequest) (datasource.TraceStats, error)
	traceLogs func(datasource.TraceLogsRequest) ([]datasource.Frame, error)
	volume    func(datasource.VolumeRequest) (*logvolume.Histogram, error)
	page      func(datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error)
	services  func(datasource.ServiceRequest) (datasource.ServiceList, error)

	askedMu sync.Mutex
	asked   []any
}

func (r *richDS) ask(req any) {
	r.askedMu.Lock()
	defer r.askedMu.Unlock()
	r.asked = append(r.asked, req)
}

func (r *richDS) requests() []any {
	r.askedMu.Lock()
	defer r.askedMu.Unlock()
	return append([]any(nil), r.asked...)
}

func (r *richDS) Lines(_ context.Context, req datasource.LinesRequest) ([]datasource.Frame, error) {
	r.ask(req)
	return r.lines(req)
}

func (r *richDS) LogFacets(_ context.Context, req datasource.FacetRequest) (datasource.Facets, error) {
	r.ask(req)
	return r.facets(req)
}

func (r *richDS) Trace(_ context.Context, id string, rng datasource.TimeRange, maxSpans int) (datasource.Frame, error) {
	r.ask(id)
	return r.trace(id, rng, maxSpans)
}

func (r *richDS) TraceAttributes(_ context.Context, req datasource.TraceAttributesRequest) ([]datasource.TraceAttributeSet, error) {
	r.ask(req)
	return r.attrs(req)
}

func (r *richDS) TraceStats(_ context.Context, req datasource.TraceStatsRequest) (datasource.TraceStats, error) {
	r.ask(req)
	return r.stats(req)
}

func (r *richDS) TraceLogs(_ context.Context, req datasource.TraceLogsRequest) ([]datasource.Frame, error) {
	r.ask(req)
	return r.traceLogs(req)
}

func (r *richDS) LogVolume(_ context.Context, req datasource.VolumeRequest) (*logvolume.Histogram, error) {
	r.ask(req)
	return r.volume(req)
}

func (r *richDS) QueryPage(_ context.Context, req datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error) {
	r.ask(req)
	return r.page(req)
}

func (r *richDS) PagesByOffset() bool { return true }

func (r *richDS) Services(_ context.Context, req datasource.ServiceRequest) (datasource.ServiceList, error) {
	r.ask(req)
	return r.services(req)
}

func series(labels map[string]string, at time.Time, values ...any) datasource.Frame {
	times := make([]any, len(values))
	for i := range values {
		times[i] = at.Add(time.Duration(i) * time.Minute)
	}
	return datasource.Frame{Labels: labels, Fields: []datasource.Field{
		{Name: "Time", Type: datasource.FieldTime, Values: times},
		{Name: "Value", Type: datasource.FieldNumber, Values: values},
	}}
}

type fakeSpecs struct {
	mu       sync.Mutex
	versions map[int]*spec.Dashboard
	err      error
	loads    int
}

func (s *fakeSpecs) VersionSpec(_ context.Context, _ pgtype.UUID, version int) (*spec.Dashboard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	if s.err != nil {
		return nil, s.err
	}
	d, ok := s.versions[version]
	if !ok {
		return nil, dashboards.ErrNotFound
	}
	return d, nil
}

func (s *fakeSpecs) loaded() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads
}

type fakeAccess struct {
	access folders.DashboardAccess
	err    error
	hidden bool
}

func (a *fakeAccess) Dashboard(context.Context, auth.Principal, pgtype.UUID) (folders.DashboardAccess, error) {
	return a.access, a.err
}

func (a *fakeAccess) RequireDashboard(folders.Need) gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.hidden {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "dashboard not found", "code": "not_found"})
			return
		}
		folders.SetDashboard(c, a.access)
		c.Next()
	}
}

type fakeBuilds struct {
	spec *spec.Dashboard
	err  error
}

func (b *fakeBuilds) ViewBuild(context.Context, auth.Principal, pgtype.UUID) (dashboards.Build, error) {
	return dashboards.Build{Spec: b.spec}, b.err
}

var principals = map[string]auth.Principal{
	"viewer":  {Kind: auth.KindUser, ID: "u1", Role: auth.RoleViewer, Email: "u1@example.com", Name: "Una"},
	"viewer2": {Kind: auth.KindUser, ID: "u2", Role: auth.RoleViewer, Email: "u2@example.com", Name: "Dos"},
	"key":     {Kind: auth.KindServiceAccount, ID: "k1", Role: auth.RoleViewer, Name: "ci"},
	"admin":   {Kind: auth.KindUser, ID: "a1", Role: auth.RoleAdmin, Name: "Ada"},
}

type env struct {
	t      *testing.T
	engine *gin.Engine
	h      *Handler
	runner *queryproxy.Runner
	reg    *datasource.Registry
	specs  *fakeSpecs
	access *fakeAccess
	builds *fakeBuilds
	prom   *fakeDS
	prom2  *fakeDS
	logs   *richDS
	ch     *fakeDS
	secret *fakeDS
	public *gin.RouterGroup
	api    auth.Routes
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		t:      t,
		specs:  &fakeSpecs{versions: map[int]*spec.Dashboard{1: board()}},
		access: &fakeAccess{access: folders.DashboardAccess{Abilities: folders.Abilities{View: true, Comment: true}}},
		builds: &fakeBuilds{spec: board()},
		prom:   &fakeDS{typ: "prometheus"},
		prom2:  &fakeDS{typ: "prometheus"},
		logs:   &richDS{fakeDS: &fakeDS{typ: "loki"}},
		ch:     &fakeDS{typ: "clickhouse"},
		secret: &fakeDS{typ: "prometheus"},
	}
	logger := slog.New(slog.DiscardHandler)
	reg, err := datasource.NewRegistry(logger,
		datasource.Instance{UID: "prom", Datasource: e.prom},
		datasource.Instance{UID: "prom2", Datasource: e.prom2},
		datasource.Instance{UID: "logs", Datasource: e.logs},
		datasource.Instance{UID: "ch", Datasource: e.ch},
		datasource.Instance{UID: "secret", Datasource: e.secret, Audience: datasource.AudienceAdmins},
	)
	if err != nil {
		t.Fatal(err)
	}
	e.reg = reg
	e.runner = queryproxy.NewRunner(reg, logger, queryproxy.WithSlots(queryproxy.NewSlots(nil, nil)))
	e.h = NewHandler(e.runner, e.specs, e.builds, e.access, reg, logger)
	e.engine = gin.New()
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		if p, ok := principals[c.GetHeader("X-As")]; ok {
			ctx := auth.WithPrincipal(c.Request.Context(), p)
			c.Request = c.Request.WithContext(datasource.WithAccess(ctx, datasource.Access{By: p}))
		}
		c.Next()
	})
	e.public = e.engine.Group("/api/v1/public")
	e.api = auth.NewRoutes(group)
	e.h.Register(e.api)
	return e
}

func (e *env) do(as, method, target string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader *bytes.Reader
	switch b := body.(type) {
	case nil:
		reader = bytes.NewReader(nil)
	case string:
		reader = bytes.NewReader([]byte(b))
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func (e *env) get(as, target string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(as, http.MethodGet, target, nil)
}

func (e *env) post(as, target string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(as, http.MethodPost, target, body)
}

type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	Ref   string `json:"ref"`
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return out
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	got := decode[errorBody](t, rec)
	if rec.Code != status || got.Code != code || got.Error != message {
		t.Errorf("got %d %q %q, want %d %q %q", rec.Code, got.Code, got.Error, status, code, message)
	}
}

type dataJSON struct {
	Frames    []frameJSON `json:"frames"`
	Exemplars []frameJSON `json:"exemplars"`
	Meta      struct {
		Kind        string `json:"kind"`
		From        string `json:"from"`
		To          string `json:"to"`
		StepMS      int64  `json:"step_ms"`
		Cached      bool   `json:"cached"`
		SourcePanel string `json:"source_panel"`
		Partial     bool   `json:"partial"`
		Truncated   bool   `json:"truncated"`
		SeriesShown int    `json:"series_shown"`
		SeriesTotal int    `json:"series_total"`
		Note        string `json:"note"`
		Rows        int    `json:"rows"`
		Oldest      string `json:"oldest"`
		Newest      string `json:"newest"`
		Queries     []struct {
			Ref       string `json:"ref"`
			Kind      string `json:"kind"`
			StepMS    int64  `json:"step_ms"`
			Exemplars string `json:"exemplars"`
			Executed  string `json:"executed"`
		} `json:"queries"`
		Page *struct {
			Page          int    `json:"page"`
			PageSize      int    `json:"page_size"`
			Total         *int64 `json:"total"`
			TotalRelation string `json:"total_relation"`
			HasNext       bool   `json:"has_next"`
			HasPrev       bool   `json:"has_prev"`
			Next          string `json:"next"`
		} `json:"page"`
	} `json:"meta"`
}

type frameJSON struct {
	Ref    string            `json:"ref"`
	Labels map[string]string `json:"labels"`
	Fields []struct {
		Name   string `json:"name"`
		Values []any  `json:"values"`
	} `json:"fields"`
}

func panel(id string, typ spec.PanelType, ds string, queries ...spec.Query) spec.Panel {
	return spec.Panel{ID: id, Title: id, Type: typ, Datasource: ds, GridPos: spec.GridPos{W: 12, H: 8}, Queries: queries}
}

func q(ref, text string) spec.Query { return spec.Query{Ref: ref, Query: text} }

func board() *spec.Dashboard {
	shifted := panel("shifted", spec.Timeseries, "prom", q("A", "up"))
	shifted.TimeFrom, shifted.TimeShift, shifted.MaxDataPoints = "now-6h", "1h", 100
	exemplar := q("A", "rate(x)")
	exemplar.Exemplar = true
	d := &spec.Dashboard{
		SpecVersion: spec.Version,
		Title:       "Board",
		Time:        spec.TimeRange{From: "now-1h", To: "now"},
		Variables: []spec.Variable{
			{Name: "job", Type: spec.QueryVariable, Datasource: "prom", Query: "label_values(job)"},
			{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Default: &spec.Selection{Values: []string{"prom"}}},
			{Name: "env", Type: spec.CustomVariable, Options: spec.PlainOptions("prod", "dev")},
		},
		Panels: []spec.Panel{
			panel("ts", spec.Timeseries, "prom", q("A", `up{job="$job"}`)),
			panel("tbl", spec.Table, "prom", q("A", "up")),
			{ID: "reuse", Title: "reuse", Type: spec.Timeseries, GridPos: spec.GridPos{W: 12, H: 8}, Queries: []spec.Query{{Source: &spec.DashboardSource{Panel: "ts"}}}},
			{ID: "hidden", Title: "hidden", Type: spec.Timeseries, GridPos: spec.GridPos{W: 12, H: 8}, Queries: []spec.Query{{Source: &spec.DashboardSource{Panel: "ts"}, Hide: true}}},
			panel("bad", spec.Timeseries, "prom", q("A", "bad")),
			panel("slow", spec.Timeseries, "prom", q("A", "slow")),
			panel("down", spec.Timeseries, "prom", q("A", "down")),
			panel("panic", spec.Timeseries, "prom", q("A", "panic")),
			panel("wide", spec.Timeseries, "prom", q("A", "wide"), q("B", "wide two")),
			panel("huge", spec.Table, "prom", q("A", "huge")),
			panel("mistyped", spec.Table, "prom", q("A", "mistyped")),
			panel("via", spec.Timeseries, "${ds}", q("A", "up")),
			shifted,
			panel("ex", spec.Timeseries, "prom", exemplar),
		},
	}
	for i := range d.Panels {
		d.Panels[i].GridPos.Y = i * 8
	}
	return d
}

func path(panelID string) string {
	return "/api/v1/dashboards/" + dashID + "/versions/1/panels/" + panelID + "/data"
}

func recorderOf(body []byte) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	rec.Body.Write(body)
	return rec
}
