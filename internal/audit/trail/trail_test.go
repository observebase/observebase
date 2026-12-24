package trail

import (
	"context"
	"encoding/base64"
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

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail/trailtest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	rec    *audit.Recorder
	reader *Reader
	logs   *logtest.Capture
	srv    *httptest.Server
	now    time.Time

	mu       sync.Mutex
	role     auth.Role
	still    auth.Role
	stillErr error
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	d.Exec(t, `SELECT audit_events_add_partition((now() AT TIME ZONE 'UTC')::date - n) FROM generate_series(1, 3) n`)
	rec := audit.New(audit.Config{DB: d.DB})
	audit.Install(rec)
	t.Cleanup(func() { audit.Install(nil) })
	logger, logs := logtest.New()
	e := &env{t: t, d: d, rec: rec, logs: logs, now: time.Now().UTC().Truncate(time.Minute), role: auth.RoleAdmin, still: auth.RoleAdmin}
	e.reader = NewReader(d.DB, logger)
	e.reader.now = func() time.Time { return e.now }
	e.srv = httptest.NewServer(e.router(e.reader, logger))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) router(reader *Reader, logger *slog.Logger) http.Handler {
	mw, err := e.rec.Middleware()
	if err != nil {
		e.t.Fatal(err)
	}
	r := gin.New()
	r.Use(mw, func(c *gin.Context) {
		e.mu.Lock()
		p := auth.Principal{Kind: auth.KindUser, ID: uuid.NewString(), Name: "Ada", Role: e.role}
		e.mu.Unlock()
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	})
	NewHandler(reader, e, logger).Register(auth.NewRoutes(r.Group("/api/v1")))
	return r
}

func (e *env) RequestPrincipal(*http.Request) (auth.Principal, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return auth.Principal{Kind: auth.KindUser, Role: e.still}, true, e.stillErr
}

func (e *env) set(fn func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	fn()
}

func (e *env) flush() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.rec.Run(ctx)
}

func (e *env) insert(events ...trailtest.Event) []string {
	return trailtest.Insert(e.t, e.d, events...)
}

func (e *env) ago(d time.Duration) time.Time { return e.now.Add(-d) }

type reply struct {
	status  int
	header  http.Header
	trailer http.Header
	body    string
	readErr error
}

func (e *env) get(path string, query ...string) reply {
	e.t.Helper()
	v := url.Values{}
	for i := 0; i+1 < len(query); i += 2 {
		v.Set(query[i], query[i+1])
	}
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, e.srv.URL+"/api/v1/audit"+path+"?"+v.Encode(), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, readErr := io.ReadAll(resp.Body)
	return reply{status: resp.StatusCode, header: resp.Header, trailer: resp.Trailer, body: string(raw), readErr: readErr}
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func targets(events []Event) []string {
	out := []string{}
	for _, ev := range events {
		out = append(out, str(ev.TargetName))
	}
	return out
}

type recorded struct {
	outcome, reason string
	data            map[string]any
}

func (e *env) recorded(action string, keys ...string) []recorded {
	e.t.Helper()
	e.flush()
	var out []recorded
	for _, ev := range e.d.AuditEvents(e.t, action) {
		r := recorded{outcome: ev.Outcome, reason: ev.Reason, data: map[string]any{}}
		for _, k := range keys {
			if v, ok := ev.Data[k]; ok {
				r.data[k] = v
			}
		}
		out = append(out, r)
	}
	return out
}

func TestTheSearchPagesNewestFirstWithACursorBoundToItsQuery(t *testing.T) {
	e := newEnv(t)
	e.insert(
		trailtest.Event{At: e.ago(3 * time.Minute), TargetName: "alpha-1"},
		trailtest.Event{At: e.ago(2 * time.Minute), TargetName: "alpha-2"},
		trailtest.Event{At: e.ago(90 * time.Second), TargetName: "beta"},
		trailtest.Event{At: e.ago(time.Minute), TargetName: "alpha-3", TargetKind: "dashboard", Status: 201},
		trailtest.Event{At: e.ago(25 * time.Hour), TargetName: "alpha-0"},
		trailtest.Event{At: e.now, TargetName: "alpha-now"},
	)
	q := "target_name:alpha*"
	first := e.get("/events", "q", q, "limit", "2")
	if first.status != http.StatusOK {
		t.Fatalf("search = %d %s", first.status, first.body)
	}
	page := decode[SearchJSON](t, first.body)
	if got := targets(page.Events); !slices.Equal(got, []string{"alpha-3", "alpha-2"}) || page.NextCursor == nil {
		t.Fatalf("first page = %v, cursor %v", got, page.NextCursor)
	}
	want := windowJSON{Form: "kql", Since: httpapi.FormatTime(e.ago(24 * time.Hour)), Until: httpapi.FormatTime(e.now), Warnings: []string{}}
	if fmt.Sprint(page.windowJSON) != fmt.Sprint(want) {
		t.Errorf("window = %+v, want %+v", page.windowJSON, want)
	}
	top := page.Events[0]
	if top.Action != "dashboard.update" || top.Outcome != "success" || *top.Status != 201 || str(top.TargetKind) != "dashboard" ||
		top.ActorKind != "user" || str(top.ActorName) != "Ada" || top.Origin != "web" || top.ServerID != "test" || string(top.Data) != "{}" ||
		top.OccurredAt != e.ago(time.Minute).Format(time.RFC3339Nano) || top.RequestID != nil || top.ClientIP != nil {
		t.Errorf("event = %+v", top)
	}

	second := decode[SearchJSON](t, e.get("/events", "q", q, "limit", "2", "cursor", *page.NextCursor).body)
	if got := targets(second.Events); !slices.Equal(got, []string{"alpha-1"}) || second.NextCursor != nil {
		t.Errorf("second page = %v, cursor %v", got, second.NextCursor)
	}
	if second.Since != page.Since || second.Until != page.Until {
		t.Errorf("the cursor keeps the window: %s..%s", second.Since, second.Until)
	}
	if !strings.Contains(e.get("/events", "q", q, "limit", "2", "cursor", *page.NextCursor).body, `"next_cursor":null`) {
		t.Error("the last page answers next_cursor null")
	}

	for _, c := range []struct{ query, cursor, want string }{
		{"target_name:beta", *page.NextCursor, errCursorForeign.Msg},
		{q, "%%%", errCursorUnreadable.Msg},
	} {
		r := e.get("/events", "q", c.query, "cursor", c.cursor)
		if r.status != http.StatusBadRequest || r.body != fmt.Sprintf(`{"error":%q,"code":"invalid_request"}`, c.want) {
			t.Errorf("cursor %q = %d %s", c.cursor, r.status, r.body)
		}
	}
	wide := decode[SearchJSON](t, e.get("/events", "q", "alpha*", "since", "now-26h", "until", e.now.Add(time.Second).Format(time.RFC3339)).body)
	if got := targets(wide.Events); !slices.Equal(got, []string{"alpha-now", "alpha-3", "alpha-2", "alpha-1", "alpha-0"}) {
		t.Errorf("wide = %v", got)
	}

	got := e.recorded(string(ActionSearch), "view", "row_count", "query", "form")
	want2 := []recorded{
		{outcome: "success", data: map[string]any{"view": "events", "row_count": 2.0, "query": q, "form": "kql"}},
		{outcome: "failed", reason: "invalid_request", data: map[string]any{"query": "target_name:beta"}},
		{outcome: "failed", reason: "invalid_request", data: map[string]any{"query": q}},
		{outcome: "success", data: map[string]any{"view": "events", "row_count": 5.0, "query": "alpha*", "form": "kql"}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want2) {
		t.Errorf("recorded reads =\n%v\nwant (a repeated read within the window is not recorded again)\n%v", got, want2)
	}
}

func TestTheSearchPagesByOffsetAndCountsWhatMatchesTheFilter(t *testing.T) {
	e := newEnv(t)
	e.insert(
		trailtest.Event{At: e.ago(5 * time.Minute), TargetName: "alpha-1"},
		trailtest.Event{At: e.ago(4 * time.Minute), TargetName: "alpha-2"},
		trailtest.Event{At: e.ago(3 * time.Minute), TargetName: "beta"},
		trailtest.Event{At: e.ago(2 * time.Minute), TargetName: "alpha-3"},
		trailtest.Event{At: e.ago(time.Minute), TargetName: "alpha-4"},
		trailtest.Event{At: e.ago(30 * time.Hour), TargetName: "alpha-old"},
	)
	q := "target_name:alpha*"
	since, until := e.ago(2*time.Hour).Format(time.RFC3339), e.now.Format(time.RFC3339)
	first := decode[SearchJSON](t, e.get("/events", "q", q, "limit", "2", "since", since, "until", until).body)
	if got := targets(first.Events); !slices.Equal(got, []string{"alpha-4", "alpha-3"}) || first.TotalCount != 4 || first.NextCursor == nil {
		t.Fatalf("first page = %v, total %d, cursor %v", got, first.TotalCount, first.NextCursor)
	}
	second := decode[SearchJSON](t, e.get("/events", "q", q, "limit", "2", "offset", "2", "since", since, "until", until).body)
	if got := targets(second.Events); !slices.Equal(got, []string{"alpha-2", "alpha-1"}) || second.TotalCount != 4 || second.NextCursor != nil {
		t.Errorf("offset page = %v, total %d, cursor %v", got, second.TotalCount, second.NextCursor)
	}
	beyond := decode[SearchJSON](t, e.get("/events", "q", q, "limit", "2", "offset", "4", "since", since, "until", until).body)
	if len(beyond.Events) != 0 || beyond.TotalCount != 4 {
		t.Errorf("past the end = %v, total %d", targets(beyond.Events), beyond.TotalCount)
	}
	byCursor := decode[SearchJSON](t, e.get("/events", "q", q, "limit", "2", "cursor", *first.NextCursor).body)
	if got := targets(byCursor.Events); !slices.Equal(got, []string{"alpha-2", "alpha-1"}) || byCursor.TotalCount != 4 {
		t.Errorf("cursor page = %v, total %d", got, byCursor.TotalCount)
	}
	wide := decode[SearchJSON](t, e.get("/events", "q", q, "since", "now-48h").body)
	if wide.TotalCount != 5 {
		t.Errorf("a wider window counts %d, want 5", wide.TotalCount)
	}
	none := decode[SearchJSON](t, e.get("/events", "q", "target_name:nothing").body)
	if len(none.Events) != 0 || none.TotalCount != 0 {
		t.Errorf("no match = %d events, total %d", len(none.Events), none.TotalCount)
	}
	both := e.get("/events", "q", q, "offset", "1", "cursor", *first.NextCursor)
	if both.status != http.StatusBadRequest || !strings.Contains(both.body, "use cursor or offset, not both") {
		t.Errorf("cursor with offset = %d %s", both.status, both.body)
	}
	if r := e.get("/events", "offset", "100001"); r.status != http.StatusBadRequest {
		t.Errorf("offset 100001 = %d %s", r.status, r.body)
	}
}

func TestEveryReadRefusesABadRequestWithItsProblem(t *testing.T) {
	e := newEnv(t)
	long := "now-" + strings.Repeat("1", MaxTimeBytes)
	cases := []struct {
		name, path string
		query      []string
		status     int
		code, msg  string
	}{
		{"limit", "/events", []string{"limit", "0"}, 400, "invalid_request", "limit must be an integer from 1 to 1000"},
		{"time", "/events", []string{"since", "soon"}, 400, "invalid_request", "since \"soon\" is not a time: use an RFC 3339 time, epoch milliseconds or a relative time such as now-24h"},
		{"long time", "/events", []string{"until", long}, 400, "invalid_request", "until is longer than 128 bytes"},
		{"order", "/events", []string{"since", "now", "until", "now-1h"}, 400, "invalid_request", "since must be before until"},
		{"span", "/events", []string{"since", "now-400d"}, 400, "invalid_request", "the window from since to until is longer than 366 days; search a shorter window"},
		{"no field", "/facets", nil, 400, "invalid_request", "field is required: name the field to count, such as actor_name; GET /audit/fields lists them"},
		{"facet limit", "/facets", []string{"field", "actor_name", "limit", "101"}, 400, "invalid_request", "limit must be an integer from 1 to 100"},
		{"buckets zero", "/histogram", []string{"buckets", "0"}, 400, "invalid_request", "buckets must be an integer from 1 to 200"},
		{"buckets over", "/histogram", []string{"buckets", "201"}, 400, "invalid_request", "buckets must be an integer from 1 to 200"},
		{"buckets padded", "/histogram", []string{"buckets", "01"}, 400, "invalid_request", "buckets must be an integer from 1 to 200"},
		{"format", "/export", []string{"format", "xml"}, 400, "invalid_request", "format must be ndjson or csv"},
		{"no id", "/events/not-an-id", nil, 404, "not_found", "no audit event has this id"},
		{"v4 id", "/events/" + uuid.NewString(), nil, 404, "not_found", "no audit event has this id"},
		{"unknown id", "/events/" + trailtest.IDAt(e.now).String(), nil, 404, "not_found", "no audit event has this id"},
	}
	for _, c := range cases {
		r := e.get(c.path, c.query...)
		if p := decode[Problem](t, r.body); r.status != c.status || p.Code != c.code || p.Message != c.msg {
			t.Errorf("%s = %d %s, want %d %s %s", c.name, r.status, r.body, c.status, c.code, c.msg)
		}
	}
	for _, c := range []struct{ path, field string }{{"/events", ""}, {"/facets", "actor_name"}, {"/histogram", ""}, {"/aggregate", ""}, {"/export", ""}} {
		r := e.get(c.path, "q", "status:>>", "field", c.field)
		p := decode[Problem](t, r.body)
		if r.status != http.StatusUnprocessableEntity || p.Code != CodeQueryInvalid || p.Start == nil || p.End == nil || *p.End < *p.Start {
			t.Errorf("%s with a bad query = %d %s", c.path, r.status, r.body)
		}
	}
	for _, c := range []struct{ path, field, q, want string }{
		{"/facets", "nope", "", `cannot count "nope"`},
		{"/facets", "data", "", `cannot count "data"`},
		{"/aggregate", "", "action:x", "the query has no aggs"},
	} {
		r := e.get(c.path, "field", c.field, "q", c.q)
		if p := decode[Problem](t, r.body); r.status != 422 || p.Code != CodeQueryInvalid || p.Start != nil || !strings.Contains(p.Message, c.want) {
			t.Errorf("%s %s = %d %s", c.path, c.field, r.status, r.body)
		}
	}
	e.set(func() { e.role = auth.RoleEditor })
	if r := e.get("/fields"); r.status != http.StatusForbidden || !strings.Contains(r.body, forbidden.Code) {
		t.Errorf("an Editor = %d %s", r.status, r.body)
	}
}

func TestFacetsHistogramsAndAggregationsCountTheWindow(t *testing.T) {
	e := newEnv(t)
	e.now = e.now.Truncate(30 * time.Minute).Add(-time.Minute)
	e.insert(
		trailtest.Event{At: e.ago(150 * time.Second), Actor: "Ada"},
		trailtest.Event{At: e.ago(90 * time.Second), Actor: "Ada"},
		trailtest.Event{At: e.ago(30 * time.Second), Actor: "Bob", Status: 500, Outcome: "failed"},
		trailtest.Event{At: e.ago(10 * time.Minute), Actor: "Cy"},
	)
	since, until := e.ago(4*time.Minute).Format(time.RFC3339), e.now.Format(time.RFC3339)

	facets := e.get("/facets", "field", "actor", "since", since, "until", until)
	if want := `{"field":"actor","values":[{"value":"Ada","count":2},{"value":"Bob","count":1}],"form":"kql","since":"` + since + `","until":"` + until + `","warnings":[]}`; facets.body != want {
		t.Errorf("facets = %s\nwant %s", facets.body, want)
	}
	hist := decode[HistogramJSON](t, e.get("/histogram", "since", since, "until", until, "buckets", "4").body)
	var counts []int64
	for _, b := range hist.Buckets {
		counts = append(counts, b.Count)
	}
	if hist.StepMs != 60000 || hist.Total != 3 || !slices.Equal(counts, []int64{0, 1, 1, 1}) || hist.Buckets[0].Time != since {
		t.Errorf("histogram = %+v", hist)
	}
	if def := decode[HistogramJSON](t, e.get("/histogram").body); def.StepMs != (30*time.Minute).Milliseconds() || len(def.Buckets) != 49 || def.Total != 4 {
		t.Errorf("default histogram = step %d, %d buckets, total %d", def.StepMs, len(def.Buckets), def.Total)
	}

	dsl := `{"query":{"range":{"occurred_at":{"gte":"` + since + `"}}},"aggs":{"who":{"terms":{"field":"actor_name"},"aggs":{"worst":{"max":{"field":"status"}},"p":{"percentiles":{"field":"status","percents":[50]}}}}}}`
	agg := e.get("/aggregate", "q", dsl)
	got := decode[AggregationJSON](t, agg.body)
	if agg.status != http.StatusOK || got.Form != "dsl" || len(got.Levels) != 1 || got.Levels[0] != (levelJSON{Name: "who", Type: "terms", Field: "actor_name"}) || got.Truncated {
		t.Fatalf("aggregate = %d %s", agg.status, agg.body)
	}
	if len(got.Metrics) != 2 || got.Metrics[1] != (metricJSON{Name: "worst", Type: "max"}) || got.Metrics[0].Key == nil || *got.Metrics[0].Key != "50" {
		t.Errorf("metrics = %s", agg.body)
	}
	if fmt.Sprint(got.Rows[0].Keys, got.Rows[0].DocCount, *got.Rows[0].Values[0]) != "[Ada] 2 200" ||
		fmt.Sprint(got.Rows[1].Keys, got.Rows[1].DocCount, *got.Rows[1].Values[0]) != "[Bob] 1 500" || len(got.Rows) != 2 {
		t.Errorf("rows = %s", agg.body)
	}
	byTime := decode[AggregationJSON](t, e.get("/aggregate", "since", since, "until", until, "q", `{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1m"}}}}`).body)
	if len(byTime.Rows) != 3 || byTime.Rows[0].Keys[0] != e.ago(3*time.Minute).Format(time.RFC3339Nano) {
		t.Errorf("date histogram rows = %+v", byTime.Rows)
	}

	fields := decode[FieldListJSON](t, e.get("/fields").body)
	if len(fields.Fields) != len(filter.Fields()) {
		t.Fatalf("fields = %d", len(fields.Fields))
	}
	for _, f := range fields.Fields {
		if f.Aliases == nil || f.Values == nil || f.Description == "" {
			t.Errorf("field %+v has a null list or no description", f)
		}
	}
	if f := fields.Fields[slices.IndexFunc(fields.Fields, func(f FieldJSON) bool { return f.Name == "outcome" })]; !slices.Equal(f.Values, []string{"success", "denied", "failed", "unknown"}) || f.Type != "enum" {
		t.Errorf("outcome field = %+v", f)
	}

	views := e.recorded(string(ActionSearch), "view", "field", "row_count")
	want := []recorded{
		{outcome: "success", data: map[string]any{"view": "facets", "field": "actor", "row_count": 2.0}},
		{outcome: "success", data: map[string]any{"view": "histogram", "row_count": 4.0}},
		{outcome: "success", data: map[string]any{"view": "aggregate", "row_count": 2.0}},
		{outcome: "success", data: map[string]any{"view": "aggregate", "row_count": 3.0}},
	}
	if fmt.Sprint(views) != fmt.Sprint(want) {
		t.Errorf("recorded =\n%v\nwant\n%v", views, want)
	}
}

func TestAnEventShowsTheEventsOfItsRequestAndRun(t *testing.T) {
	e := newEnv(t)
	request, run := uuid.NewString(), uuid.NewString()
	ids := e.insert(
		trailtest.Event{At: e.ago(2 * time.Minute), TargetName: "main", Request: request, Run: run},
		trailtest.Event{At: e.ago(time.Minute), TargetName: "same request", Request: request, Run: run},
		trailtest.Event{At: e.ago(3 * time.Hour), TargetName: "same run", Request: uuid.NewString(), Run: run},
		trailtest.Event{At: e.ago(2 * time.Hour), TargetName: "request too far", Request: request},
		trailtest.Event{At: e.ago(time.Minute), TargetName: "alone"},
	)
	got := decode[DetailJSON](t, e.get("/events/"+strings.ToUpper(ids[0])).body)
	if got.Event.ID != ids[0] || !slices.Equal(targets(got.SameRequest), []string{"same request", "main"}) ||
		!slices.Equal(targets(got.SameRun), []string{"same request", "main", "same run"}) {
		t.Errorf("detail = %s, same request %v, same run %v", got.Event.ID, targets(got.SameRequest), targets(got.SameRun))
	}
	if r := e.get("/events/" + ids[4]); !strings.Contains(r.body, `"same_request":[],"same_run":[]`) {
		t.Errorf("an event of no request = %s", r.body)
	}
	got2 := e.recorded(string(ActionSearch), "view", "row_count", "query")
	if fmt.Sprint(got2) != fmt.Sprint([]recorded{
		{outcome: "success", data: map[string]any{"view": "event", "row_count": 1.0, "query": "id:" + ids[0]}},
		{outcome: "success", data: map[string]any{"view": "event", "row_count": 1.0, "query": "id:" + ids[4]}},
	}) {
		t.Errorf("recorded = %v", got2)
	}

	missing := trailtest.IDAt(e.now).String()
	e.get("/events/" + missing)
	e.get("/events/nope")
	failed := e.recorded(string(ActionSearch), "query")[2:]
	if fmt.Sprint(failed) != fmt.Sprint([]recorded{
		{outcome: "failed", reason: "not_found", data: map[string]any{"query": "id:" + missing}},
		{outcome: "failed", reason: "not_found", data: map[string]any{"query": "id:nope"}},
	}) {
		t.Errorf("failed reads = %v", failed)
	}
}

func bulk(e *env, n int, name string) {
	e.d.Exec(e.t, `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, status, actor_kind, actor_name, initiator, origin, target_name, server_id, server_version)
SELECT $4, gen_random_uuid(), $1::timestamptz - n * interval '1 millisecond', 'content', 'dashboard.update', 'success', 200, 'user', 'Ada', 'user', 'web', $3, 'test', 'test'
FROM generate_series(1, $2::int) n`, e.now, n, name, workspace.DefaultID)
}

func TestTheExportStreamsEveryMatchingRowAsNDJSONOrCSV(t *testing.T) {
	e := newEnv(t)
	e.insert(
		trailtest.Event{At: e.ago(3 * time.Minute), TargetName: "one, \"quoted\""},
		trailtest.Event{At: e.ago(2 * time.Minute), TargetName: "two"},
		trailtest.Event{At: e.ago(time.Minute), TargetName: "three"},
	)
	stamp := e.now.Format("20060102T150405Z")
	nd := e.get("/export", "q", "action:dashboard.update")
	if nd.status != http.StatusOK || nd.header.Get("Content-Type") != "application/x-ndjson" ||
		nd.header.Get("Content-Disposition") != `attachment; filename="audit-`+stamp+`.ndjson"` ||
		nd.header.Get(RowLimitHeader) != "1000000" || nd.trailer.Get(TruncatedHeader) != "false" {
		t.Fatalf("ndjson = %d %v %v", nd.status, nd.header, nd.trailer)
	}
	var names []string
	for line := range strings.Lines(nd.body) {
		names = append(names, str(decode[Event](t, line).TargetName))
	}
	if !slices.Equal(names, []string{"three", "two", "one, \"quoted\""}) {
		t.Errorf("ndjson rows = %v", names)
	}

	csvReply := e.get("/export", "format", "csv")
	lines := strings.Split(strings.TrimSuffix(csvReply.body, "\n"), "\n")
	if csvReply.header.Get("Content-Type") != "text/csv; charset=utf-8" || !strings.HasSuffix(csvReply.header.Get("Content-Disposition"), `.csv"`) ||
		lines[0] != strings.Join(csvHeader, ",") || len(lines) != 4 {
		t.Fatalf("csv = %v\n%s", csvReply.header, csvReply.body)
	}
	if !strings.Contains(lines[3], `,"one, ""quoted""",`) || !strings.Contains(lines[1], ",200,,user,,Ada,,user,") {
		t.Errorf("csv rows = %q", lines[1:])
	}

	bulk(e, 1001, "bulk")
	all := e.get("/export", "q", "target_name:bulk")
	if n := strings.Count(all.body, "\n"); n != 1001 || all.trailer.Get(TruncatedHeader) != "false" {
		t.Errorf("a two page export = %d rows, truncated %q", n, all.trailer.Get(TruncatedHeader))
	}
	p, err := e.reader.Prepare(t.Context(), ActionExport, Request{Text: "target_name:bulk"})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	sink := Sink{Begin: func() io.Writer { return &out }, Flush: func() {}}
	if res, err := e.reader.Export(t.Context(), p, FormatNDJSON, 2, sink); err != nil || res != (Export{Rows: 2, Truncated: true}) || strings.Count(out.String(), "\n") != 2 {
		t.Errorf("a limited export = %+v, %v", res, err)
	}
	if _, err := e.reader.Export(t.Context(), p, FormatCSV, 5, Sink{Begin: func() io.Writer { return failingWriter{} }, Flush: func() {}}); err == nil {
		t.Error("a failing writer fails the export")
	}

	got := e.recorded(string(ActionExport), "format", "row_count", "truncated", "query")
	want := []recorded{
		{outcome: "success", data: map[string]any{"format": "ndjson", "row_count": 3.0, "truncated": false, "query": "action:dashboard.update"}},
		{outcome: "success", data: map[string]any{"format": "csv", "row_count": 3.0, "truncated": false, "query": ""}},
		{outcome: "success", data: map[string]any{"format": "ndjson", "row_count": 1001.0, "truncated": false, "query": "target_name:bulk"}},
		{outcome: "success", data: map[string]any{"format": "ndjson", "row_count": 2.0, "truncated": true, "query": "target_name:bulk"}},
		{outcome: "failed", reason: "export_failed", data: map[string]any{"format": "csv", "row_count": 5.0, "truncated": false, "query": "target_name:bulk"}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("recorded =\n%v\nwant\n%v", got, want)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestAnExportStopsWhenTheCallerIsNoLongerAnAdmin(t *testing.T) {
	e := newEnv(t)
	bulk(e, 1001, "bulk")
	e.set(func() { e.still = auth.RoleEditor })
	cut := e.get("/export")
	if cut.status != http.StatusOK || cut.readErr == nil || strings.Count(cut.body, "\n") != 1000 {
		t.Errorf("a demoted export = %d, %d rows, read error %v", cut.status, strings.Count(cut.body, "\n"), cut.readErr)
	}
	e.set(func() { e.still, e.stillErr = auth.RoleAdmin, errors.New("principal store down: secret-dsn") })
	if failed := e.get("/export"); failed.readErr == nil {
		t.Error("a failed role check aborts the download")
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "export audit events failed"), "audit_export_failed", "secret-dsn")

	got := e.recorded(string(ActionExport), "row_count")
	want := []recorded{
		{outcome: "denied", reason: forbidden.Code, data: map[string]any{"row_count": 1000.0}},
		{outcome: "failed", reason: "export_failed", data: map[string]any{"row_count": 1000.0}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("recorded = %v, want %v", got, want)
	}
}

func TestASlowReadAnswersQueryTimeoutAndABrokenOneASafe500(t *testing.T) {
	e := newEnv(t)
	tx, err := e.d.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), "LOCK TABLE audit_events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	e.reader.timeout = 100 * time.Millisecond
	for _, path := range []string{"/events", "/histogram", "/aggregate?q=" + url.QueryEscape(`{"aggs":{"a":{"terms":{"field":"action"}}}}`)} {
		path, raw, _ := strings.Cut(path, "?")
		query, _ := url.ParseQuery(raw)
		r := e.get(path, "q", query.Get("q"))
		if want := fmt.Sprintf(`{"error":%q,"code":"query_timeout"}`, ErrTimeout.Error()); r.status != 422 || r.body != want {
			t.Errorf("%s while locked = %d %s", path, r.status, r.body)
		}
	}
	if r := e.get("/facets", "field", "action"); r.status != 422 {
		t.Errorf("facets while locked = %d", r.status)
	}
	if _, err := e.reader.Count(t.Context(), filter.Query{}, filter.Window{From: e.ago(time.Hour), To: e.now}, 0); !errors.Is(err, ErrTimeout) {
		t.Errorf("count while locked = %v", err)
	}
	_ = tx.Rollback()
	if got := e.recorded(string(ActionSearch)); len(got) != 4 || got[0].reason != CodeQueryTimeout {
		t.Errorf("recorded = %v", got)
	}

	closed, err := db.Open(t.Context(), db.Config{URL: e.d.URL(), TestWorkspace: workspace.Default()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	audit.Install(nil)
	logger, logs := logtest.New()
	broken := httptest.NewServer(e.router(NewReader(closed, logger), logger))
	defer broken.Close()
	e.srv = broken
	if r := e.get("/events"); r.status != 500 || r.body != `{"code":"internal","error":"the audit trail could not be read"}` {
		t.Errorf("broken read = %d %s", r.status, r.body)
	}
	e.get("/events/nope")
	logs.AssertSafeFailure(t, logs.Find(t, "search audit events failed"), "audit_read_failed", e.d.URL())
	logs.AssertSafeFailure(t, logs.Find(t, "audit read not recorded"), "audit_record_failed")
}

func TestReadsForOtherSurfacesCountAndListWithoutRecording(t *testing.T) {
	e := newEnv(t)
	e.insert(
		trailtest.Event{At: e.ago(3 * time.Minute), TargetName: "a"},
		trailtest.Event{At: e.ago(2 * time.Minute), TargetName: "b"},
		trailtest.Event{At: e.ago(time.Minute), TargetName: "c"},
	)
	w := filter.Window{From: e.ago(time.Hour), To: e.now}
	q, _ := filter.Parse("action:dashboard.*")
	for upTo, want := range map[int]int64{0: 3, 2: 2} {
		if n, err := e.reader.Count(t.Context(), q, w, upTo); err != nil || n != want {
			t.Errorf("count up to %d = %d, %v", upTo, n, err)
		}
	}
	rows, err := e.reader.Rows(t.Context(), q, w, filter.Page{Limit: 2, Ascending: true})
	if err != nil || !slices.Equal(targets(rows), []string{"a", "b"}) {
		t.Errorf("rows = %v, %v", targets(rows), err)
	}
	var refused *QueryRefused
	if _, err := e.reader.Rows(t.Context(), q, filter.Window{}, filter.Page{}); !errors.As(err, &refused) {
		t.Errorf("rows without a window = %v", err)
	}
	if _, err := e.reader.Count(t.Context(), q, w, -1); !errors.As(err, &refused) {
		t.Errorf("a negative count = %v", err)
	}
	if _, err := e.reader.Rows(t.Context(), q, w, filter.Page{Limit: 5000}); !errors.As(err, &refused) {
		t.Errorf("an oversized page = %v", err)
	}
	if got := e.recorded(string(ActionSearch)); len(got) != 0 {
		t.Errorf("recorded = %v", got)
	}

	p, _ := Prepare(Request{Text: "x"}, e.now)
	page := Page{Events: rows}
	if got := p.Cut(page, 5); len(got.Events) != 2 || got.NextCursor != "" {
		t.Errorf("a cut past the page = %+v", got)
	}
	cut := p.Cut(page, 1)
	again, err := Prepare(Request{Text: "x", Cursor: cut.NextCursor}, e.now)
	if len(cut.Events) != 1 || err != nil || again.after.ID != rows[0].ID || !again.after.OccurredAt.Equal(rows[0].at) {
		t.Errorf("a cut page continues after its last event: %+v %v", again.after, err)
	}
}

func TestAFollowSendsNewMatchingEventsOnceInCommitOrder(t *testing.T) {
	e := newEnv(t)
	e.insert(trailtest.Event{At: e.ago(time.Minute), TargetName: "f-0"})
	ctx := t.Context()
	q := "target_name:f-*"
	f, err := e.reader.Follow(ctx, q, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := parseEventID(f.Start()); !ok {
		t.Errorf("start = %q", f.Start())
	}
	next := func(f *Follow) ([]string, []string) {
		t.Helper()
		got, err := f.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var names, ids []string
		for _, g := range got {
			names, ids = append(names, str(g.Event.TargetName)), append(ids, g.ID)
		}
		return names, ids
	}
	if names, _ := next(f); names != nil {
		t.Errorf("a new follow sends what was there before = %v", names)
	}
	e.insert(trailtest.Event{At: e.ago(30 * time.Second), TargetName: "f-1"})
	e.insert(trailtest.Event{At: e.ago(40 * time.Second), TargetName: "g-1"})
	e.insert(trailtest.Event{At: e.ago(50 * time.Second), TargetName: "f-2"})
	names, ids := next(f)
	if !slices.Equal(names, []string{"f-1", "f-2"}) {
		t.Fatalf("followed = %v, want commit order", names)
	}
	if again, _ := next(f); again != nil {
		t.Errorf("sent twice: %v", again)
	}
	resumed, err := e.reader.Follow(ctx, q, ids[0])
	if err != nil || resumed.Start() != ids[0] {
		t.Fatalf("resume = %v, start %q", err, resumed.Start())
	}
	if names, _ := next(resumed); !slices.Equal(names, []string{"f-2"}) {
		t.Errorf("resumed = %v", names)
	}

	all, err := e.reader.Since(ctx, filter.Position{}, 2)
	if err != nil || !slices.Equal(targets([]Event{all[0].Event, all[1].Event}), []string{"f-0", "f-1"}) || all[1].At.Xid <= all[0].At.Xid {
		t.Fatalf("since = %+v, %v", all, err)
	}
	rest, err := e.reader.Since(ctx, all[1].At, 10)
	if err != nil || len(rest) != 2 || str(rest[1].Event.TargetName) != "f-2" {
		t.Errorf("since after = %+v, %v", rest, err)
	}
	if _, err := e.reader.Since(ctx, filter.Position{}, 0); err == nil {
		t.Error("a since of no rows is refused")
	}

	at, _, _ := parseEventID(ids[0])
	old := eventID(at, e.ago(25*time.Hour))
	for raw, want := range map[string]string{
		"x":                               "the Last-Event-ID header must be the id of a frame of this stream",
		"1-2":                             "the Last-Event-ID header must be the id of a frame of this stream",
		"a-2-3":                           "the Last-Event-ID header must be the id of a frame of this stream",
		"1-x-3":                           "the Last-Event-ID header must be the id of a frame of this stream",
		eventID(at, e.now.Add(time.Hour)): "the Last-Event-ID header must be the id of a frame of this stream",
		old:                               "the stream resumes only within 24 hours of the last event it sent, and that event is from " + e.ago(25*time.Hour).Format(time.RFC3339) + "; read the events since then with a search",
	} {
		var invalid *InvalidRequest
		if _, err := e.reader.Follow(ctx, q, raw); !errors.As(err, &invalid) || invalid.Msg != want {
			t.Errorf("Last-Event-ID %q = %v", raw, err)
		}
	}
	var parse *filter.Error
	if _, err := e.reader.Follow(ctx, "status:>>", ""); !errors.As(err, &parse) {
		t.Errorf("a bad query = %v", err)
	}
	got := e.recorded(string(ActionSearch), "view", "query")
	stream := fmt.Sprint(recorded{outcome: "success", data: map[string]any{"view": "stream", "query": q}})
	if len(got) != 9 || fmt.Sprint(got[0]) != stream || fmt.Sprint(got[1]) != stream || got[2].reason != CodeInvalidRequest || got[8].reason != CodeQueryInvalid {
		t.Errorf("recorded = %v", got)
	}
}

func TestPrepareResolvesTheWindowAndRefusesForeignOrBrokenCursors(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	p, err := Prepare(Request{Text: "x", Since: "1777600000000", Until: "2026-05-01T11:00:00.1234567Z"}, now)
	if err != nil || !p.Window.From.Equal(time.UnixMilli(1777600000000)) || p.Window.To.Nanosecond() != 123456000 {
		t.Errorf("window = %+v, %v", p.Window, err)
	}
	valid := encodeCursor(p, p.Window.From.Add(time.Second), uuid.NewString())
	enc := func(c cursor) string {
		raw, _ := json.Marshal(c)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	good := cursor{Version: 1, Scope: scopeOf("x"), FromUs: 0, ToUs: 10, AtUs: 5, ID: uuid.NewString()}
	with := func(fn func(*cursor)) string {
		c := good
		fn(&c)
		return enc(c)
	}
	for name, c := range map[string]struct {
		text, cursor string
		want         error
	}{
		"valid":      {"x", valid, nil},
		"foreign":    {"y", valid, errCursorForeign},
		"too long":   {"x", strings.Repeat("a", MaxCursorBytes+1), errCursorUnreadable},
		"not base64": {"x", "!!", errCursorUnreadable},
		"not json":   {"x", base64.RawURLEncoding.EncodeToString([]byte("[")), errCursorUnreadable},
		"version":    {"x", with(func(c *cursor) { c.Version = 2 }), errCursorUnreadable},
		"id":         {"x", with(func(c *cursor) { c.ID = "nope" }), errCursorUnreadable},
		"empty":      {"x", with(func(c *cursor) { c.ToUs = 0 }), errCursorUnreadable},
		"at before":  {"x", with(func(c *cursor) { c.AtUs = -1 }), errCursorUnreadable},
		"at after":   {"x", with(func(c *cursor) { c.AtUs = 10 }), errCursorUnreadable},
		"too wide":   {"x", with(func(c *cursor) { c.ToUs, c.AtUs = MaxSpan.Microseconds()+1, 1 }), errCursorUnreadable},
		"bad query":  {"status:>>", "", nil},
	} {
		_, err := Prepare(Request{Text: c.text, Cursor: c.cursor}, now)
		var parse *filter.Error
		if name == "bad query" && !errors.As(err, &parse) || name != "bad query" && !errors.Is(err, c.want) {
			t.Errorf("%s = %v, want %v", name, err, c.want)
		}
	}
	if scopeOf("x") == scopeOf("x ") || len(scopeOf("x")) != scopeHexLen {
		t.Error("the scope is a short hash of the exact query text")
	}
}

func TestProblemOfMapsEachErrorToItsStatusAndCode(t *testing.T) {
	t.Parallel()
	five := 5
	for _, c := range []struct {
		err  error
		want Problem
		ok   bool
	}{
		{&filter.Error{Pos: 5, End: 2, Msg: "bad"}, Problem{Status: 422, Code: CodeQueryInvalid, Message: "bad", Start: &five, End: &five}, true},
		{fmt.Errorf("wrapped: %w", &InvalidRequest{Msg: "no"}), Problem{Status: 400, Code: CodeInvalidRequest, Message: "no"}, true},
		{&QueryRefused{Msg: "refused"}, Problem{Status: 422, Code: CodeQueryInvalid, Message: "refused"}, true},
		{ErrTimeout, Problem{Status: 422, Code: CodeQueryTimeout, Message: ErrTimeout.Error()}, true},
		{ErrNoLongerAdmin, Problem{Status: 403, Code: forbidden.Code, Message: forbidden.RoleMessage}, true},
		{ErrNotFound, Problem{Status: 404, Code: CodeNotFound, Message: "no audit event has this id"}, true},
		{errors.New("other"), Problem{}, false},
	} {
		got, ok := ProblemOf(c.err)
		if ok != c.ok || fmt.Sprint(got.Status, got.Code, got.Message, deref(got.Start), deref(got.End)) != fmt.Sprint(c.want.Status, c.want.Code, c.want.Message, deref(c.want.Start), deref(c.want.End)) {
			t.Errorf("%v = %+v %v", c.err, got, ok)
		}
	}
	if refused(nil) != nil {
		t.Error("no error stays no error")
	}
}

func deref(n *int) int {
	if n == nil {
		return -1
	}
	return *n
}

func TestStepsBucketsAndAggregationRows(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	for span, want := range map[time.Duration]time.Duration{
		time.Minute: time.Second, 2 * time.Hour: 5 * time.Minute, 24 * time.Hour: 30 * time.Minute, 366 * 24 * time.Hour: 7 * 24 * time.Hour,
	} {
		if got := StepFor(filter.Window{From: at, To: at.Add(span)}, DefaultBuckets); got != want {
			t.Errorf("step for %v = %v, want %v", span, got, want)
		}
	}
	if got := binStart(at.Add(90*time.Second), time.Minute); !got.Equal(at.Add(time.Minute)) {
		t.Errorf("bin start = %v", got)
	}
	row := aggRow([]any{at, nil, "x", int64(7), 3.0, 1.5, nil}, 4)
	if fmt.Sprint(row.Keys) != "[2026-05-01T00:00:00Z <nil> x 7]" || row.DocCount != 3 || *row.Values[0] != 1.5 || row.Values[1] != nil {
		t.Errorf("row = %+v", row)
	}
	for raw, ok := range map[string]bool{"1-2-3": true, "1-2": false, "x-2-3": false, "1--2-3": false, "1-2-x": false, "1-9223372036854775808-3": false} {
		if _, _, got := parseEventID(raw); got != ok {
			t.Errorf("parse %q = %v", raw, got)
		}
	}
	id := eventID(filter.Position{Xid: 9, Seq: 4}, at)
	if pos, when, ok := parseEventID(id); !ok || pos != (filter.Position{Xid: 9, Seq: 4}) || !when.Equal(at) {
		t.Errorf("round trip %q = %v %v", id, pos, when)
	}
	e := Event{ID: "i", Seq: 2, Status: new(int32), Data: json.RawMessage(`{"a":1}`)}
	if rec := e.csvRecord(); len(rec) != len(csvHeader) || rec[1] != "2" || rec[7] != "0" || rec[8] != "" || rec[37] != `{"a":1}` {
		t.Errorf("csv record = %q", rec)
	}
}
