package tempo_test

import (
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/tempo"
)

const checkoutFilter = `{ resource.service.name = "checkout" }`

var (
	statsRange = datasource.TimeRange{From: t0, To: t0.Add(2 * time.Minute)}
	t0ms       = strconv.FormatInt(t0.UnixMilli(), 10)
	t1ms       = strconv.FormatInt(t0.Add(time.Minute).UnixMilli(), 10)
)

func ms(v float64) *float64 { return &v }

func p(q string) string { return `{"key":"p","value":{"doubleValue":` + q + `}}` }

func service(v string) string {
	return `{"key":"resource.service.name","value":{"stringValue":"` + v + `"}}`
}

func statsAnswers(t *testing.T, f *fakeTempo, groupSpans string) {
	t.Helper()
	answer := func(params url.Values) reply {
		q := params.Get("q")
		instant := params.Get("step") == ""
		grouped := strings.Contains(q, " by (")
		errorsOnly := strings.Contains(q, "status = error")
		var body string
		switch {
		case strings.Contains(q, "histogram_over_time"):
			body = `{"series":[
				{"labels":[{"key":"__bucket","value":{"doubleValue":0.004}}],"samples":[{"timestampMs":"` + t0ms + `","value":"2"},{"timestampMs":"` + t1ms + `","value":1}]},
				{"labels":[{"key":"__bucket","value":{"stringValue":"0.016"}}],"samples":[{"timestampMs":"` + t0ms + `","value":"0"}]},
				{"labels":[],"samples":[{"timestampMs":"` + t0ms + `","value":"5"}]}]}`
		case strings.Contains(q, "quantile_over_time") && instant && grouped:
			body = `{"series":[{"labels":[` + p("0.5") + `,` + service("checkout") + `],"value":"0.002"},{"labels":[` + p("0.5") + `],"value":"0.1"}]}`
		case strings.Contains(q, "quantile_over_time") && instant:
			body = `{"series":[{"labels":[` + p("0.5") + `],"value":"0.01"},{"labels":[` + p("0.99") + `],"samples":[{"timestampMs":"` + t0ms + `","value":"0.5"},{"timestampMs":"` + t1ms + `","value":"0.25"}]},{"labels":[` + p("0.95") + `],"value":"+Inf"},{"labels":[` + p("0.75") + `]}],"metrics":{"completedJobs":1,"totalJobs":2}}`
		case strings.Contains(q, "quantile_over_time"):
			body = `{"series":[
				{"labels":[` + p("0.5") + `],"samples":[{"timestampMs":"` + t0ms + `","value":"0.012"},{"timestampMs":"` + t1ms + `","value":"NaN"}]},
				{"labels":[{"key":"p","value":{"stringValue":"0.95"}}],"samples":[{"timestampMs":"` + t0ms + `","value":0.02}]},
				{"labels":[` + p("0.75") + `],"samples":[{"timestampMs":"` + t0ms + `","value":"1"}]},
				{"labels":[],"samples":[{"timestampMs":"` + t0ms + `","value":"1"}]}]}`
		case grouped && errorsOnly:
			body = `{"series":[{"labels":[` + service("checkout") + `],"value":"1"}]}`
		case grouped:
			body = groupSpans
		case errorsOnly:
			body = `{"series":[{"labels":[],"samples":[{"timestampMs":"` + t0ms + `","value":"1"},{"timestampMs":"` + t1ms + `","value":"-4"}]}]}`
		default:
			body = `{"series":[{"labels":[],"samples":[{"timestampMs":"` + t0ms + `","value":"3"},{"timestampMs":"` + t1ms + `","value":2},{"timestampMs":"1793962740000","value":"9"}]}]}`
		}
		return reply{200, body}
	}
	f.on("/api/metrics/query_range", answer)
	f.on("/api/metrics/query", answer)
}

func TestTraceStatsFoldSpanCountsQuantilesAndGroups(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	statsAnswers(t, f, `{"series":[
		{"labels":[`+service("checkout")+`],"value":"5"},
		{"labels":[{"key":"resource.service.name","value":{"intValue":"7"}}],"value":"2"},
		{"labels":[`+service("")+`],"value":"1"},
		{"labels":[{"key":"resource.service.name","value":{}}],"value":"1"},
		{"labels":[],"value":"1"},
		{"labels":[`+service("huge")+`],"value":"1e300"}]}`)
	d := open(t, f)
	stats, err := d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: " " + checkoutFilter + " ", GroupBy: "resource.service.name", Range: statsRange, Step: 59500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	want := datasource.TraceStats{
		Step:    59500 * time.Millisecond,
		Partial: true,
		Spans:   5,
		Errors:  1,
		Buckets: []datasource.TraceBucket{
			{Start: t0, Spans: 3, Errors: 1, P50: ms(12), P95: ms(20)},
			{Start: t0.Add(59500 * time.Millisecond), Spans: 2},
			{Start: t0.Add(119 * time.Second)},
		},
		Histogram: []datasource.DurationBucket{{LeMS: 4, Count: 3}},
		Window:    &datasource.TraceQuantiles{P50: ms(10), P99: ms(250)},
		GroupBy:   "resource.service.name",
		Groups: []datasource.TraceGroup{
			{Value: "checkout", Spans: 5, Errors: 1, TraceQuantiles: datasource.TraceQuantiles{P50: ms(2)}},
			{Value: "7", Spans: 2},
			{Value: "huge"},
		},
	}
	if !reflect.DeepEqual(stats, want) {
		t.Errorf("stats = %s\nwant %s", jsonOf(t, stats), jsonOf(t, want))
	}
	var queries []string
	for _, c := range f.recorded() {
		if !strings.HasPrefix(c.Path, "/api/metrics/") {
			continue
		}
		queries = append(queries, c.Path+" "+c.Params.Get("q")+" step="+c.Params.Get("step"))
		if c.Params.Get("start") != strconv.FormatInt(t0.UnixNano(), 10) || c.Params.Get("end") != strconv.FormatInt(t0.Add(2*time.Minute).UnixNano(), 10) {
			t.Errorf("window = %v", c.Params)
		}
	}
	errorsFilter := `{ resource.service.name = "checkout" && status = error }`
	wantQueries := []string{
		"/api/metrics/query " + checkoutFilter + " | count_over_time() by (resource.service.name) step=",
		"/api/metrics/query " + checkoutFilter + " | quantile_over_time(duration, 0.5, 0.95, 0.99) by (resource.service.name) step=",
		"/api/metrics/query " + checkoutFilter + " | quantile_over_time(duration, 0.5, 0.95, 0.99) step=",
		"/api/metrics/query " + errorsFilter + " | count_over_time() by (resource.service.name) step=",
		"/api/metrics/query_range " + checkoutFilter + " | count_over_time() step=60s",
		"/api/metrics/query_range " + checkoutFilter + " | histogram_over_time(duration) step=60s",
		"/api/metrics/query_range " + checkoutFilter + " | quantile_over_time(duration, 0.5, 0.95, 0.99) step=60s",
		"/api/metrics/query_range " + errorsFilter + " | count_over_time() step=60s",
	}
	slices.Sort(queries)
	slices.Sort(wantQueries)
	if !reflect.DeepEqual(queries, wantQueries) {
		t.Errorf("queries = %s", strings.Join(queries, "\n"))
	}
}

func TestTraceStatsWithoutAGroupAskFiveQuestionsAndCapGroups(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	statsAnswers(t, f, `{"series":[]}`)
	d := open(t, f)
	stats, err := d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "{}", Range: statsRange, Step: 300 * time.Millisecond})
	if err != nil || stats.GroupBy != "" || stats.Groups != nil {
		t.Fatalf("stats = %+v, %v", stats, err)
	}
	var sawErrors bool
	for _, c := range f.recorded() {
		if c.Params.Get("step") != "" && c.Params.Get("step") != "1s" {
			t.Errorf("step = %s", c.Params.Get("step"))
		}
		sawErrors = sawErrors || strings.HasPrefix(c.Params.Get("q"), "{ status = error } |")
	}
	if n := len(f.recorded()); n != 5 || !sawErrors {
		t.Errorf("%d questions, errors asked %v", n, sawErrors)
	}

	var many []string
	for i := range 21 {
		many = append(many, `{"labels":[`+service("s"+strconv.Itoa(100+i))+`],"value":"1"}`)
	}
	g := newFake(t)
	statsAnswers(t, g, `{"series":[`+strings.Join(many, ",")+`]}`)
	d = open(t, g)
	stats, err = d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "{}", GroupBy: "name", Range: statsRange, Step: time.Minute})
	if err != nil || len(stats.Groups) != 20 || !stats.GroupsTruncated || stats.Groups[0].Value != "s100" {
		t.Errorf("capped = %d groups, truncated %v, %v", len(stats.Groups), stats.GroupsTruncated, err)
	}
}

func TestTraceStatsRefuseAQueryTheyCannotAsk(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	future := datasource.TimeRange{From: time.Now().Add(time.Hour), To: time.Now().Add(2 * time.Hour)}
	for name, tc := range map[string]struct {
		req  datasource.TraceStatsRequest
		kind error
		want string
	}{
		"no filter": {datasource.TraceStatsRequest{Query: `resource.service.name = "a"`, Range: statsRange, Step: time.Minute}, datasource.ErrInvalidQuery, "invalid query: trace stats need a TraceQL spanset filter"},
		"group":     {datasource.TraceStatsRequest{Query: "{}", GroupBy: "service name", Range: statsRange, Step: time.Minute}, datasource.ErrInvalidQuery, "invalid query: group_by must be one TraceQL attribute"},
		"long":      {datasource.TraceStatsRequest{Query: "{}", GroupBy: "span." + strings.Repeat("a", 130), Range: statsRange, Step: time.Minute}, datasource.ErrInvalidQuery, "invalid query: group_by must be one TraceQL attribute"},
		"future":    {datasource.TraceStatsRequest{Query: "{}", Range: future, Step: time.Minute}, datasource.ErrRangeInFuture, ""},
	} {
		if _, err := d.TraceStats(t.Context(), tc.req); !errors.Is(err, tc.kind) || !hasPrefix(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d calls were sent", n)
	}
	for _, groupBy := range []string{".http.method", "span.http.route", "resource.k8s.pod-name", "status", "kind", "statusMessage"} {
		statsAnswers(t, f, `{"series":[]}`)
		if _, err := d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "{}", GroupBy: groupBy, Range: statsRange, Step: time.Minute}); err != nil {
			t.Errorf("%s: %v", groupBy, err)
		}
	}
	f.answer("/api/metrics/query_range", 400, `parse error at line 4, col 2: syntax error: unexpected |`)
	_, err := d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "{}", Range: statsRange, Step: time.Minute})
	if !errors.Is(err, datasource.ErrInvalidQuery) || !strings.HasPrefix(err.Error(), "invalid query: Invalid TraceQL at line 4, column 2: unexpected |") {
		t.Errorf("refused = %v", err)
	}
}

func spanJSON(name string, start time.Time, duration time.Duration, attrs ...string) string {
	return `{"name":"` + name + `","startTimeUnixNano":"` + strconv.FormatInt(start.UnixNano(), 10) + `","durationNanos":"` + strconv.FormatInt(int64(duration), 10) + `","attributes":[` + strings.Join(attrs, ",") + `]}`
}

func attr(key, value string) string {
	return `{"key":"` + key + `","value":{"stringValue":"` + value + `"}}`
}

func durationAnswer() string {
	return `{"traces":[
		{"traceID":"A","spanSets":[{"matched":3,"spans":[
			` + spanJSON("POST /checkout", t0.Add(time.Minute), 10*time.Millisecond, attr("status", "error"), attr("service.name", "checkout")) + `,
			` + spanJSON("charge", t0.Add(2*time.Minute), 30*time.Millisecond, attr("status", "ok"), attr("service.name", "payments")) + `,
			` + spanJSON("early", t0.Add(-time.Minute), time.Second) + `]}]},
		{"traceID":"a","spanSets":[{"spans":[` + spanJSON("again", t0.Add(time.Minute), time.Second) + `]}]},
		{"traceID":"B","spanSets":[{"matched":1,"spans":[` + spanJSON("charge", t0.Add(3*time.Minute), 20*time.Millisecond, attr("service.name", "nil")) + `]}]}
	],"metrics":{}}`
}

func TestTraceDurationsAreExactQuantilesOfTheSelectedSpans(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/search", 200, durationAnswer())
	d := open(t, f)
	got, err := d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: checkoutFilter, GroupBy: "resource.service.name", Range: r1})
	if err != nil {
		t.Fatal(err)
	}
	want := datasource.TraceDurations{
		Window: datasource.DurationQuantiles{Spans: 3, Errors: 1, P50: 20, P95: 30, P99: 30},
		Groups: []datasource.DurationQuantiles{
			{Value: "checkout", Spans: 1, Errors: 1, P50: 10, P95: 10, P99: 10},
			{Value: "payments", Spans: 1, P50: 30, P95: 30, P99: 30},
		},
		Exact: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("durations = %+v\nwant %+v", got, want)
	}
	params := f.last(t, "/api/search").Params
	if params.Get("q") != checkoutFilter+" | select(status, resource.service.name) with (most_recent=true)" || params.Get("spss") != "100" || params.Get("limit") != "5000" {
		t.Errorf("params = %v", params)
	}

	got, err = d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "{}", GroupBy: "name", Range: r1})
	if err != nil || len(got.Groups) != 2 || got.Groups[0].Value != "charge" || got.Groups[0].Spans != 2 {
		t.Errorf("by name = %+v, %v", got, err)
	}
	got, err = d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "{}", GroupBy: "status", Range: r1})
	if err != nil || len(got.Groups) != 2 || f.last(t, "/api/search").Params.Get("q") != "{} | select(status) with (most_recent=true)" {
		t.Errorf("by status = %+v, %v", got, err)
	}
	got, err = d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "{}", GroupBy: ".http.method", Range: r1})
	if err != nil || len(got.Groups) != 0 || got.Window.Spans != 3 {
		t.Errorf("by a missing attribute = %+v, %v", got, err)
	}
	got, err = d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "{}", Range: r1, MaxSpans: 1})
	if err != nil || got.Exact || got.Window.Spans != 1 {
		t.Errorf("capped = %+v, %v", got, err)
	}
}

func TestTraceDurationsSayWhenTheyAreSampled(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"more matched": `{"traces":[{"traceID":"A","spanSets":[{"matched":9,"spans":[` + spanJSON("a", t0.Add(time.Minute), time.Millisecond) + `]}]}]}`,
		"partial":      `{"traces":[],"metrics":{"completedJobs":1,"totalJobs":2}}`,
	} {
		f := newFake(t)
		f.answer("/api/search", 200, body)
		d := open(t, f)
		got, err := d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "{}", Range: r1})
		if err != nil || got.Exact {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	f := newFake(t)
	d := open(t, f, func(o *tempo.Options) { o.Limits.Timeout = 500 * time.Millisecond })
	got, err := d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "{}", Range: r1})
	if err != nil || got.Exact || len(f.recorded()) != 0 {
		t.Errorf("no time = %+v, %v", got, err)
	}
}

func TestTraceDurationsRefuseAQueryTheyCannotAsk(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	for name, req := range map[string]datasource.TraceDurationRequest{
		"no filter": {Query: "x", Range: r1},
		"group":     {Query: "{}", GroupBy: "a b", Range: r1},
		"future":    {Query: "{}", Range: datasource.TimeRange{From: time.Now().Add(time.Hour), To: time.Now().Add(2 * time.Hour)}},
	} {
		if _, err := d.TraceDurations(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer("/api/search", 400, `parse error at line 1, col 4: syntax error: unexpected |`)
	if _, err := d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "{x}", Range: r1}); !hasPrefix(err, `invalid query: Invalid TraceQL at line 1, column 4 after "{x}": unexpected |.`) {
		t.Errorf("refused = %v", err)
	}
}

func TestTraceAttributesPairEveryScalarOfEachTrace(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/traces/"+traceA, 200, traceJSON(
		otlpSpan(traceA, "b7ad6b7169203331", "", "POST /checkout", t0, 0),
		otlpSpan(traceA, "00f067aa0ba902b7", "b7ad6b7169203331", "charge", t0.Add(time.Millisecond), 2)))
	d := open(t, f)
	sets, err := d.TraceAttributes(t.Context(), datasource.TraceAttributesRequest{IDs: []string{traceA, traceB}, Range: r1, MaxSpans: 1})
	if err != nil || len(sets) != 1 || sets[0].ID != traceA {
		t.Fatalf("sets = %+v, %v", sets, err)
	}
	got := map[string]string{}
	for _, a := range sets[0].Attributes {
		got[a.Key] += a.Value + ";"
	}
	for key, value := range map[string]string{
		"name":                  "POST /checkout;",
		"resource.service.name": "checkout;",
		"resource.replicas":     "2;",
		"span.http.method":      "POST;",
		"span.retry":            "true;",
		"span.ratio":            "0.5;",
	} {
		if got[key] != value {
			t.Errorf("%s = %q in %v", key, got[key], got)
		}
	}
	if _, ok := got["resource.tags"]; ok {
		t.Errorf("a list was paired: %v", got)
	}

	f.answer("/api/traces/"+traceB, 500, `boom`)
	if _, err := d.TraceAttributes(t.Context(), datasource.TraceAttributesRequest{IDs: []string{traceA, traceB}, Range: r1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("failing = %v", err)
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
