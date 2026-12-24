package jaeger_test

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/jaeger"
	"github.com/observebase/observebase/pkg/telemetry"
)

var (
	newer = time.Unix(0, 1793966400000000000).UTC()
	older = time.Unix(0, 1793966399000000000).UTC()
)

func TestASearchListsTraceSummariesNewestFirst(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	var mu sync.Mutex
	var expanded string
	q := datasource.Query{
		Text:       `service=$svc operation="POST /checkout" http.status_code=500 minDuration=10ms maxDuration=2s`,
		Variables:  []datasource.Variable{{Name: "svc", Values: []string{"checkout"}}},
		OnExpanded: func(text string) { mu.Lock(); expanded = text; mu.Unlock() },
	}
	frames, err := d.QueryRange(t.Context(), q, r1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	params := f.last(t, "/api/v3/trace-summaries").Params
	want := map[string]string{
		"query.serviceName":   "checkout",
		"query.operationName": "POST /checkout",
		"query.attributes":    `{"http.status_code":"500"}`,
		"query.durationMin":   "10ms",
		"query.durationMax":   "2s",
		"query.startTimeMin":  "2026-11-06T11:00:00Z",
		"query.startTimeMax":  "2026-11-06T12:00:00Z",
		"query.searchDepth":   "10000",
	}
	for key, value := range want {
		if params.Get(key) != value {
			t.Errorf("%s = %q, want %q", key, params.Get(key), value)
		}
	}
	if len(params) != len(want) {
		t.Errorf("params = %v", params)
	}
	mu.Lock()
	if !strings.HasPrefix(expanded, "service=checkout ") {
		t.Errorf("expanded = %q", expanded)
	}
	mu.Unlock()
	if len(frames) != 1 || frames[0].Meta != nil {
		t.Fatalf("frames = %+v", frames)
	}
	got := frames[0]
	checks := map[string][]any{
		"TraceId":     {"1b2c3d4e5f60718293a4b5c6d7e8f901", "00f7651916cd43dd8448eb211c80319c"},
		"SpanId":      {"1b2c3d4e5f60718293a4b5c6d7e8f901", "00f7651916cd43dd8448eb211c80319c"},
		"SpanName":    {"GET /", "POST /checkout"},
		"ServiceName": {"frontend", "checkout"},
		"StartTime":   {newer, older},
		"Duration":    {int64(0), int64(50 * time.Millisecond)},
		"Spans":       {1.0, 8.0},
		"Errors":      {0.0, 3.0},
	}
	for name, values := range checks {
		if got := column(t, got, name); !reflect.DeepEqual(got, values) {
			t.Errorf("%s = %#v, want %#v", name, got, values)
		}
	}
}

func TestASearchAtTheDepthIsMarkedTruncated(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "service=checkout", Limits: datasource.Limits{MaxRows: 2}}, r1)
	if err != nil || len(frames) != 1 || frames[0].Meta == nil || !frames[0].Meta.Truncated {
		t.Fatalf("frames = %+v, %v", frames, err)
	}
	if depth := f.last(t, "/api/v3/trace-summaries").Params.Get("query.searchDepth"); depth != "2" {
		t.Errorf("depth = %s", depth)
	}
	f.answer("/api/v3/trace-summaries", 200, `{"summaries":[]}`)
	frames, err = d.QueryInstant(t.Context(), datasource.Query{Text: "minDuration=1s"}, r1)
	if err != nil || len(frames) != 0 {
		t.Errorf("empty = %+v, %v", frames, err)
	}
	if params := f.last(t, "/api/v3/trace-summaries").Params; params.Has("query.serviceName") || params.Has("query.attributes") {
		t.Errorf("params = %v", params)
	}
	f.answer("/api/v3/trace-summaries", 200, `{"summaries":{}}`)
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "service=a"}, r1); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
}

func TestASearchRefusesABadQueryBeforeAsking(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	future := datasource.TimeRange{From: time.Now().Add(time.Hour), To: time.Now().Add(2 * time.Hour)}
	for name, tc := range map[string]struct {
		text string
		r    datasource.TimeRange
		kind error
		want string
	}{
		"bare word":      {"checkout", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 0: expected key=value, as in service=checkout"},
		"no key":         {"service=a =b", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 10: expected key=value, as in service=checkout"},
		"quote in key":   {`ser"vice"=a`, r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 0: expected key=value"},
		"unterminated":   {`service="abc`, r1, datasource.ErrInvalidQuery, "invalid query: unterminated string at offset 8"},
		"no value":       {"service=", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 0: service needs a value"},
		"twice":          {"service=a service=b", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 10: service is given twice"},
		"duration":       {"service=a minDuration=soon", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 22: minDuration must be a duration such as 500ms or 2s"},
		"negative":       {"service=a maxDuration=-1s", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 22: maxDuration must be a duration"},
		"operation":      {"operation=charge", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 0: operation needs service=<name>"},
		"tags":           {"minDuration=1s error=true", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 15: tags need service=<name>"},
		"order":          {"service=a minDuration=2s maxDuration=1s", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 0: minDuration is above maxDuration"},
		"utf8":           {"service=a k=\"\xff\"", r1, datasource.ErrInvalidQuery, "invalid query: invalid Jaeger search at offset 12: k is not valid UTF-8"},
		"future":         {"service=a", future, datasource.ErrRangeInFuture, ""},
		"no range":       {"service=a", datasource.TimeRange{}, datasource.ErrInvalidQuery, "invalid query: time range requires from and to"},
		"bad macro":      {"service=${", r1, datasource.ErrInvalidQuery, ""},
		"escaped quotes": {`service="a\"b" k="x y"`, future, datasource.ErrRangeInFuture, ""},
	} {
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: tc.text}, tc.r)
		if !errors.Is(err, tc.kind) || !hasPrefix(err, tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d calls were sent", n)
	}
}

func TestATraceIDReadsTheWholeTrace(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: ` "` + strings.ToUpper(traceID) + `" `}, r1)
	if err != nil || len(frames) != 1 {
		t.Fatalf("frames = %+v, %v", frames, err)
	}
	c := f.last(t, "/api/v3/traces/"+traceID)
	if c.Params.Get("startTime") != "2026-11-06T11:00:00Z" || c.Params.Get("endTime") != "2026-11-06T12:00:00Z" {
		t.Errorf("params = %v", c.Params)
	}
	trace := frames[0]
	if got := column(t, trace, "SpanName"); len(got) != 3 {
		t.Errorf("spans = %v", got)
	}
	if trace.Meta == nil || trace.Meta.Bytes != int64(len(fixture(t, "trace.json"))) || trace.Meta.Truncated {
		t.Errorf("meta = %+v", trace.Meta)
	}

	cut, err := d.Trace(t.Context(), traceID, r1, 2)
	if err != nil || len(column(t, cut, "SpanId")) != 2 || !cut.Meta.Truncated || cut.Meta.RowsTotal != 3 {
		t.Errorf("cut = %+v, %v", cut.Meta, err)
	}
}

func TestAMissingOrBrokenTraceIsReported(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		body   string
		kind   error
	}{
		"json 404":    {404, `{"error":{"code":404,"message":"trace not found"}}`, datasource.ErrNotFound},
		"no spans":    {200, `{"result":{"resourceSpans":[]}}`, datasource.ErrNotFound},
		"not served":  {404, `404 page not found`, datasource.ErrUnavailable},
		"unreadable":  {200, `{"result":[]}`, errUnreadable},
		"bad span id": {200, `{"result":{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"!!","spanId":"!!"}]}]}]}}`, datasource.ErrUnavailable},
		"failing":     {500, `boom`, datasource.ErrUnavailable},
	} {
		f := newFake(t)
		f.answer("/api/v3/traces/"+traceID, tc.status, tc.body)
		d := open(t, f)
		_, err := d.Trace(t.Context(), traceID, r1, 10)
		if !isKind(err, tc.kind) {
			t.Errorf("%s: trace err = %v", name, err)
		}
		frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: traceID}, r1)
		if errors.Is(tc.kind, datasource.ErrNotFound) {
			if err != nil || len(frames) != 0 {
				t.Errorf("%s: a missing trace reads as %+v, %v", name, frames, err)
			}
		} else if err == nil {
			t.Errorf("%s: query read %+v", name, frames)
		}
	}
}

func TestPagesAreCutFromOneSearch(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	if !d.PagesByOffset() {
		t.Error("jaeger pages by offset")
	}
	q := datasource.Query{Text: "service=checkout"}
	frames, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 1})
	want := datasource.PageInfo{Page: 1, PageSize: 1, HasNext: true, Total: 1, TotalRelation: datasource.TotalAtLeast, Window: 10000}
	if err != nil || len(frames) != 1 || !reflect.DeepEqual(info, want) {
		t.Errorf("page 1 = %+v, %+v, %v", frames, info, err)
	}
	if depth := f.last(t, "/api/v3/trace-summaries").Params.Get("query.searchDepth"); depth != "2" {
		t.Errorf("page 1 depth = %s", depth)
	}
	frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, Page: 2, PageSize: 1})
	want = datasource.PageInfo{Page: 2, PageSize: 1, Total: 2, TotalRelation: datasource.TotalExact, Window: 10000}
	if err != nil || len(frames) != 1 || column(t, frames[0], "ServiceName")[0] != "checkout" || !reflect.DeepEqual(info, want) {
		t.Errorf("page 2 = %+v, %+v, %v", frames, info, err)
	}
	frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, Page: 3, PageSize: 5})
	if err != nil || len(frames) != 0 || info.HasNext {
		t.Errorf("page 3 = %+v, %+v, %v", frames, info, err)
	}

	for name, req := range map[string]datasource.PageRequest{
		"no range":     {Query: q, PageSize: 1},
		"no size":      {Query: q, Range: r1},
		"trace id":     {Query: datasource.Query{Text: traceID}, Range: r1, PageSize: 1},
		"bad search":   {Query: datasource.Query{Text: "nope"}, Range: r1, PageSize: 1},
		"bad macro":    {Query: datasource.Query{Text: "${"}, Range: r1, PageSize: 1},
		"past window":  {Query: datasource.Query{Text: "service=a", Limits: datasource.Limits{MaxRows: 2}}, Range: r1, Page: 3, PageSize: 1},
		"future range": {Query: q, Range: datasource.TimeRange{From: time.Now().Add(time.Hour), To: time.Now().Add(2 * time.Hour)}, PageSize: 1},
	} {
		if _, _, err := d.QueryPage(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	_, _, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: traceID}, Range: r1, PageSize: 1})
	if !hasPrefix(err, "invalid query: paging needs a Jaeger search, not a trace id") {
		t.Errorf("trace id = %v", err)
	}
	_, _, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "service=a", Limits: datasource.Limits{MaxRows: 2}}, Range: r1, Page: 3, PageSize: 1})
	if !hasPrefix(err, "invalid query: pages past 2 traces are not available") {
		t.Errorf("past window = %v", err)
	}
	f.answer("/api/v3/trace-summaries", 503, `down`)
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestTraceListsNeedAServiceAndFilterByRouteAndDuration(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	if _, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Range: r1}); !hasPrefix(err, "invalid query: Jaeger searches one service at a time, so name the service") {
		t.Errorf("no service = %v", err)
	}
	if _, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "a"}}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("no range = %v", err)
	}
	all, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "checkout", Operation: "POST /checkout"}, Range: r1, Errors: true})
	want := []datasource.TraceSummary{
		{ID: "1b2c3d4e5f60718293a4b5c6d7e8f901", RootService: "frontend", Route: "GET /", Start: newer},
		{ID: "00f7651916cd43dd8448eb211c80319c", RootService: "checkout", Route: "POST /checkout", Start: older, Duration: 50 * time.Millisecond},
	}
	if err != nil || !reflect.DeepEqual(all.Traces, want) || !all.Complete {
		t.Errorf("all = %+v, %v", all, err)
	}
	params := f.last(t, "/api/v3/trace-summaries").Params
	if params.Get("query.attributes") != `{"error":"true"}` || params.Get("query.operationName") != "POST /checkout" || params.Get("query.searchDepth") != "2000" {
		t.Errorf("params = %v", params)
	}
	routed, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "checkout", Route: "GET /"}, Range: r1, Limit: 2})
	if err != nil || len(routed.Traces) != 1 || routed.Traces[0].Route != "GET /" || routed.Complete {
		t.Errorf("routed = %+v, %v", routed, err)
	}
	slow, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "checkout"}, Range: r1, MinDuration: 10 * time.Millisecond, Limit: 50})
	if err != nil || len(slow.Traces) != 1 || slow.Traces[0].Route != "POST /checkout" || !slow.Complete {
		t.Errorf("slow = %+v, %v", slow, err)
	}
	if params := f.last(t, "/api/v3/trace-summaries").Params; params.Has("query.attributes") || params.Get("query.searchDepth") != "50" {
		t.Errorf("slow params = %v", params)
	}
	f.answer("/api/v3/trace-summaries", 400, `{"error":{"message":"bad"}}`)
	if _, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "checkout"}, Range: r1}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("refused = %v", err)
	}
}

func TestDependenciesReadTheServiceGraph(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	got, err := d.Dependencies(t.Context(), r1)
	want := []datasource.ServiceDependency{{Parent: "frontend", Child: "checkout", Calls: 12}, {Parent: "checkout", Child: "payments", Calls: 7}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("dependencies = %+v, %v", got, err)
	}
	params := f.last(t, "/api/dependencies").Params
	if params.Get("endTs") != "1793966400000" || params.Get("lookback") != "3600000" {
		t.Errorf("params = %v", params)
	}
	if _, err := d.Dependencies(t.Context(), datasource.TimeRange{}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("no range = %v", err)
	}
	f.answer("/api/dependencies", 200, `{"data":{}}`)
	if _, err := d.Dependencies(t.Context(), r1); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
}

func TestDiscoverListsSearchKeysServicesAndOperations(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabels})
	if err != nil || !reflect.DeepEqual(cat.Labels, []string{"operation", "service"}) {
		t.Errorf("labels = %+v, %v", cat, err)
	}
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: jaeger.ServiceKey, Search: "c"})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"checkout"}) {
		t.Errorf("services = %+v, %v", cat, err)
	}
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "operation", Metric: "service=checkout"})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"POST /checkout", "charge"}) {
		t.Errorf("operations = %+v, %v", cat, err)
	}
	if service := f.last(t, "/api/v3/operations").Params.Get("service"); service != "checkout" {
		t.Errorf("service = %q", service)
	}
	for name, tc := range map[string]struct {
		req  datasource.DiscoverRequest
		want string
	}{
		"kind":       {datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics}, `invalid query: discover kind "metrics" is not supported by jaeger`},
		"tag":        {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "http.method"}, "invalid query: a Jaeger datasource lists the values of service and operation; other tags are free-form"},
		"no service": {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "operation"}, "invalid query: operation values need a service: pass metric as service=checkout"},
		"bad metric": {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "operation", Metric: "checkout"}, "invalid query: invalid Jaeger search"},
	} {
		if _, err := d.Discover(t.Context(), tc.req); !hasPrefix(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer("/api/v3/operations", 200, `{"operations":"x"}`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "operation", Metric: "service=a"}); !unreadable(err) {
		t.Errorf("unreadable operations = %v", err)
	}
	f.answer("/api/v3/services", 503, `down`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "service"}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("services down = %v", err)
	}
}

func TestDiscoverTablesSamplesEachServicesSpanNames(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables})
	if err != nil {
		t.Fatal(err)
	}
	if cat.Truncated || !reflect.DeepEqual(cat.Labels, []string{"operation", "service"}) || cat.Sample == nil {
		t.Fatalf("catalog = %+v", cat)
	}
	services := column(t, *cat.Sample, "service")
	names := column(t, *cat.Sample, "span_name")
	if !reflect.DeepEqual(services, []any{"checkout", "checkout", "frontend", "frontend", "payments", "payments"}) || names[0] != "POST /checkout" || names[1] != "charge" {
		t.Errorf("sample = %v %v", services, names)
	}

	var many, ops []string
	for i := range 31 {
		many = append(many, `"s`+strconv.Itoa(100+i)+`"`)
	}
	for i := range 51 {
		ops = append(ops, `{"name":"op`+strconv.Itoa(100+i)+`"}`)
	}
	f.answer("/api/v3/services", 200, `{"services":[`+strings.Join(many, ",")+`]}`)
	f.answer("/api/v3/operations", 200, `{"operations":[`+strings.Join(ops, ",")+`]}`)
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables})
	if err != nil {
		t.Fatal(err)
	}
	if !cat.Truncated || len(column(t, *cat.Sample, "service")) != 30*50 {
		t.Errorf("capped = %v, %d", cat.Truncated, len(column(t, *cat.Sample, "service")))
	}
	f.answer("/api/v3/operations", 500, `boom`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("operations down = %v", err)
	}
	f.answer("/api/v3/services", 500, `boom`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("services down = %v", err)
	}
}

func TestServicesAreListedSortedAndVariablesAreRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	got, err := d.Services(t.Context(), datasource.ServiceRequest{Limit: 2})
	want := datasource.ServiceList{Signal: telemetry.Traces, Field: "service", Values: []string{"checkout", "frontend"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("services = %+v, %v", got, err)
	}
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Logs}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("logs = %v", err)
	}
	if _, err := d.VariableValues(t.Context(), datasource.Query{Text: "service"}, r1); !hasPrefix(err, "invalid query: query variables are not supported by jaeger") {
		t.Errorf("variables = %v", err)
	}
}

func TestLintPointsAtTheBrokenPair(t *testing.T) {
	t.Parallel()
	d := open(t, newFake(t))
	for name, tc := range map[string]struct {
		query string
		want  []datasource.Diagnostic
	}{
		"search":   {"service=checkout error=true", []datasource.Diagnostic{}},
		"trace id": {traceID, []datasource.Diagnostic{}},
		"twice":    {"service=a service=b", []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: "service is given twice", Start: 10, End: 19}}},
		"duration": {"service=a minDuration=x", []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: "minDuration must be a duration such as 500ms or 2s", Start: 22, End: 23}}},
		"variable": {"service=a minDuration=$d", []datasource.Diagnostic{{Severity: datasource.SeverityWarning, Message: "could not lint around a variable: minDuration must be a duration such as 500ms or 2s", Start: 22, End: 24}}},
	} {
		got, err := d.Lint(t.Context(), tc.query)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: diagnostics = %+v, %v", name, got, err)
		}
	}
	got, err := d.Lint(t.Context(), "service=${")
	if err != nil || len(got) != 1 || got[0].Severity != datasource.SeverityError {
		t.Errorf("macro = %+v, %v", got, err)
	}
}
