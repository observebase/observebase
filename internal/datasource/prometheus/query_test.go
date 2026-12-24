package prometheus_test

import (
	"errors"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

const twoSeries = `{"resultType":"matrix","result":[
	{"metric":{"__name__":"http_requests_total","job":"web"},"values":[[1793962800,"1"],[1793962860.5,"abc"]]},
	{"metric":{"__name__":"http_requests_total","job":"api"},"values":[[1793962800,"2"]]},
	{"metric":{"__name__":"a_total"},"values":[[1793962800,"NaN"]]}
]}`

func TestARangeQueryPostsItsWindowStepAndTimeoutAndSortsTheFrames(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/query_range", 200, `{"status":"success","data":`+twoSeries+`}`)
	d := open(t, f)
	var mu sync.Mutex
	var expanded string
	q := datasource.Query{
		Text:       `rate(http_requests_total{job="$job"}[$__rate_interval])`,
		Variables:  []datasource.Variable{{Name: "job", Values: []string{"web"}}},
		Limits:     datasource.Limits{Timeout: 5 * time.Second},
		OnExpanded: func(text string) { mu.Lock(); expanded = text; mu.Unlock() },
	}
	frames, err := d.QueryRange(t.Context(), q, r1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	form := f.last(t, "/api/v1/query_range").Form
	want := url.Values{
		"query":   {`rate(http_requests_total{job="web"}[75s])`},
		"start":   {t0Seconds},
		"end":     {"1793966400.000"},
		"step":    {"60"},
		"timeout": {"5000ms"},
	}
	if !reflect.DeepEqual(form, want) {
		t.Errorf("form = %v, want %v", form, want)
	}
	mu.Lock()
	if expanded != want.Get("query") {
		t.Errorf("expanded = %q", expanded)
	}
	mu.Unlock()
	if len(frames) != 3 {
		t.Fatalf("frames = %+v", frames)
	}
	names := []string{frames[0].Name, frames[1].Labels["job"], frames[2].Labels["job"]}
	if !reflect.DeepEqual(names, []string{"a_total", "api", "web"}) || frames[0].Labels != nil {
		t.Errorf("order = %v, first labels %v", names, frames[0].Labels)
	}
	web := frames[2]
	wantTimes := []any{t0, t0.Add(60*time.Second + 500*time.Millisecond)}
	if !reflect.DeepEqual(values(web, 0), wantTimes) || !reflect.DeepEqual(values(web, 1), []any{1.0, nil}) {
		t.Errorf("web = %+v", web.Fields)
	}
	if web.Fields[0].Type != datasource.FieldTime || web.Fields[1].Type != datasource.FieldNumber {
		t.Errorf("types = %+v", web.Fields)
	}
	if got := values(frames[0], 1); len(got) != 1 || !isNonFinite(got[0]) {
		t.Errorf("NaN = %#v", got)
	}
}

func TestARangeQueryRefusesTooManyStepsBeforeAsking(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		q    datasource.Query
		r    datasource.TimeRange
		step time.Duration
		kind error
		text string
	}{
		"tiny step":    {datasource.Query{Text: "up"}, r1, time.Microsecond, datasource.ErrInvalidQuery, "invalid query: step must be at least 1ms"},
		"empty range":  {datasource.Query{Text: "up"}, datasource.TimeRange{From: t0, To: t0}, time.Minute, datasource.ErrInvalidQuery, "invalid query: time range from must be before to"},
		"many steps":   {datasource.Query{Text: "up"}, r1, 100 * time.Millisecond, datasource.ErrLimitExceeded, "query limit exceeded: step too small: 36000 steps, max 11000"},
		"many points":  {datasource.Query{Text: "up", Limits: datasource.Limits{MaxPoints: 10}}, r1, time.Minute, datasource.ErrLimitExceeded, "query limit exceeded: step too small: 61 points per series, max points is 10"},
		"bad promql":   {datasource.Query{Text: "sum(up"}, r1, time.Minute, datasource.ErrInvalidQuery, "invalid query: "},
		"bad variable": {datasource.Query{Text: "${"}, r1, time.Minute, datasource.ErrInvalidQuery, ""},
	} {
		f := newFake(t)
		d := open(t, f)
		_, err := d.QueryRange(t.Context(), tc.q, tc.r, tc.step)
		if !errors.Is(err, tc.kind) || !hasPrefix(err, tc.text) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.text)
		}
		if n := len(f.recorded()); n != 0 {
			t.Errorf("%s: %d calls were sent", name, n)
		}
	}
}

func TestAnInstantQueryAsksAtTheEndOfTheRange(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/query", 200, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"job":"web"},"value":[1793966400,"4"]}]}}`)
	d := open(t, f)
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "sum by (job) (rate(x[$__interval]))", MinInterval: 2 * time.Minute}, r1)
	if err != nil {
		t.Fatal(err)
	}
	form := f.last(t, "/api/v1/query").Form
	if form.Get("query") != "sum by (job) (rate(x[120s]))" || form.Get("time") != "1793966400.000" || form.Get("timeout") != "30000ms" {
		t.Errorf("form = %v", form)
	}
	if len(frames) != 1 || frames[0].Labels["job"] != "web" || !reflect.DeepEqual(values(frames[0], 1), []any{4.0}) {
		t.Errorf("frames = %+v", frames)
	}

	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "rate(x[$__interval])"}, r1); err != nil {
		t.Fatal(err)
	}
	if got := f.last(t, "/api/v1/query").Form.Get("query"); got != "rate(x[15s])" {
		t.Errorf("the interval of an hour = %q, want the scrape interval", got)
	}
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "up"}, datasource.TimeRange{}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("no range = %v", err)
	}
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "up{"}, r1); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("bad promql = %v", err)
	}
}

func TestResultsOfEachTypeBecomeFrames(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		data   string
		frames []datasource.Frame
		kind   error
		text   string
	}{
		"scalar": {data: `{"resultType":"scalar","result":[1793962800,"2.5"]}`, frames: []datasource.Frame{{Fields: []datasource.Field{
			{Name: "Time", Type: datasource.FieldTime, Values: []any{t0}},
			{Name: "Value", Type: datasource.FieldNumber, Values: []any{2.5}},
		}}}},
		"string": {data: `{"resultType":"string","result":[1793962800,"hello"]}`, frames: []datasource.Frame{{Fields: []datasource.Field{
			{Name: "Time", Type: datasource.FieldTime, Values: []any{t0}},
			{Name: "Value", Type: datasource.FieldString, Values: []any{"hello"}},
		}}}},
		"null result":   {data: `{"resultType":"vector","result":null}`, frames: []datasource.Frame{}},
		"empty vector":  {data: `{"resultType":"vector","result":[]}`, frames: []datasource.Frame{}},
		"unknown type":  {data: `{"resultType":"streams","result":[]}`, kind: datasource.ErrUnavailable, text: `datasource unavailable: upstream returned unsupported result type "streams"`},
		"data":          {data: `[]`, kind: errUnreadable},
		"scalar shape":  {data: `{"resultType":"scalar","result":{}}`, kind: errUnreadable},
		"scalar time":   {data: `{"resultType":"scalar","result":["x","1"]}`, kind: errUnreadable},
		"result object": {data: `{"resultType":"vector","result":{}}`, kind: errUnreadable},
		"series shape":  {data: `{"resultType":"vector","result":[1]}`, kind: errUnreadable},
		"cut short":     {data: `{"resultType":"vector","result":"x"}`, kind: errUnreadable},
		"histogram":     {data: `{"resultType":"vector","result":[{"metric":{},"histogram":[1793962800,{"count":"1"}]}]}`, kind: datasource.ErrInvalidQuery, text: "invalid query: native histogram samples are not supported"},
		"histograms":    {data: `{"resultType":"matrix","result":[{"metric":{},"histograms":[[1793962800,{"count":"1"}]]}]}`, kind: datasource.ErrInvalidQuery, text: "invalid query: native histogram samples are not supported"},
	} {
		f := newFake(t)
		f.answer("/api/v1/query", 200, `{"status":"success","data":`+tc.data+`}`)
		d := open(t, f)
		frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "up"}, r1)
		if tc.kind != nil {
			if !isKind(err, tc.kind) || !hasPrefix(err, tc.text) {
				t.Errorf("%s: err = %v, want %q", name, err, tc.text)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(frames, tc.frames) {
			t.Errorf("%s: frames = %+v, err = %v", name, frames, err)
		}
	}
}

func TestSeriesAndPointLimitsStopTheRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		limits datasource.Limits
		text   string
	}{
		"series": {datasource.Limits{MaxSeries: 2}, "query limit exceeded: series limit exceeded: more than 2 series"},
		"points": {datasource.Limits{MaxPoints: 3}, "query limit exceeded: points limit exceeded: more than 3 points"},
	} {
		f := newFake(t)
		f.answer("/api/v1/query_range", 200, `{"status":"success","data":`+twoSeries+`}`)
		d := open(t, f)
		_, err := d.QueryRange(t.Context(), datasource.Query{Text: "up", Limits: tc.limits}, datasource.TimeRange{From: t0, To: t0.Add(time.Minute)}, time.Minute)
		if !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != tc.text {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestWarningsMarkTheFramesPartialWithoutNamingAnAddress(t *testing.T) {
	t.Parallel()
	for name, data := range map[string]string{
		"frames":    `{"resultType":"vector","result":[{"metric":{"job":"web"},"value":[1793962800,"1"]}]}`,
		"no frames": `{"resultType":"vector","result":[]}`,
	} {
		f := newFake(t)
		f.answer("/api/v1/query", 200, `{"status":"success","data":`+data+`,"warnings":["some series were dropped","","dial tcp 10.1.2.3:9090: refused"]}`)
		d := open(t, f)
		frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "up"}, r1)
		if err != nil {
			t.Fatal(err)
		}
		if len(frames) != 1 || frames[0].Meta == nil || !frames[0].Meta.Partial {
			t.Fatalf("%s: frames = %+v", name, frames)
		}
		warning := frames[0].Meta.Warning
		if !strings.Contains(warning, "some series were dropped") || !strings.Contains(warning, "the datasource reported a warning") || strings.Contains(warning, "10.1.2.3") {
			t.Errorf("%s: warning = %q", name, warning)
		}
	}
}

func TestAdhocFiltersAndGroupByRewriteTheQuery(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		text    string
		filters []datasource.AdhocFilter
		groupBy []string
		want    string
		err     string
	}{
		"matchers": {
			text:    `sum(rate(x{job="web"}[5m])) / sum(y)`,
			filters: []datasource.AdhocFilter{{Key: "env", Op: "=", Value: "prod"}, {Key: "pod", Op: "!~", Value: "canary.*"}, {Key: "zone", Op: "!=", Value: "b"}, {Key: "dc", Op: "=~", Value: "eu|us"}},
			want:    `sum(rate(x{dc=~"eu|us",env="prod",job="web",pod!~"canary.*",zone!="b"}[5m])) / sum(y{dc=~"eu|us",env="prod",pod!~"canary.*",zone!="b"})`,
		},
		"or":       {text: "up", filters: []datasource.AdhocFilter{{Key: "a", Op: "=", Value: "1"}, {Key: "b", Op: "=", Value: "2", Condition: datasource.AdhocOr}}, err: `invalid query: adhoc filter condition "or" is not supported on Prometheus`},
		"ordering": {text: "up", filters: []datasource.AdhocFilter{{Key: "a", Op: ">", Value: "1"}}, err: `invalid query: adhoc filter operator ">" is not supported on Prometheus; label matchers have no comparison`},
		"unknown":  {text: "up", filters: []datasource.AdhocFilter{{Key: "a", Op: "~~", Value: "1"}}, err: `invalid query: adhoc filter operator "~~" is not supported`},
		"regex":    {text: "up", filters: []datasource.AdhocFilter{{Key: "a", Op: "=~", Value: "("}}, err: `invalid query: adhoc filter on "a": `},
		"parse":    {text: "up{", filters: []datasource.AdhocFilter{{Key: "a", Op: "=", Value: "1"}}, err: "invalid query: "},
		"by":       {text: `sum by (job) (rate(x[5m])) + max(y)`, groupBy: []string{"job", "pod"}, want: `sum by (job, pod) (rate(x[5m])) + max by (job, pod) (y)`},
		"without":  {text: `sum without (pod, zone) (x)`, groupBy: []string{"pod"}, want: `sum without (zone) (x)`},
		"no agg":   {text: `rate(x[5m])`, groupBy: []string{"pod"}, want: `rate(x[5m])`},
		"by parse": {text: `sum(x`, groupBy: []string{"pod"}, err: "invalid query: "},
	} {
		f := newFake(t)
		d := open(t, f)
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: tc.text, Filters: tc.filters, GroupBy: tc.groupBy}, r1)
		if tc.err != "" {
			if !errors.Is(err, datasource.ErrInvalidQuery) || !hasPrefix(err, tc.err) {
				t.Errorf("%s: err = %v, want %q", name, err, tc.err)
			}
			if n := len(f.recorded()); n != 0 {
				t.Errorf("%s: %d calls were sent", name, n)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := f.last(t, "/api/v1/query").Form.Get("query"); got != tc.want {
			t.Errorf("%s: query = %s\nwant %s", name, got, tc.want)
		}
	}
}

func TestExemplarsAreReadAsOneFramePerSeries(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/query_exemplars", 200, `{"status":"success","data":[
		{"seriesLabels":{"__name__":"latency_bucket","job":"web"},"exemplars":[
			{"labels":{"trace_id":"b"},"value":"0.5","timestamp":1793962860.25},
			{"labels":{"trace_id":"a","span_id":"s"},"value":"x","timestamp":1793962800}
		]},
		{"seriesLabels":{"__name__":"latency_bucket","job":"api"},"exemplars":[{"labels":{},"value":"1","timestamp":1793962800}]},
		{"seriesLabels":{"__name__":"empty"},"exemplars":[]},
		{"seriesLabels":{},"exemplars":[{"labels":{"trace_id":"c"},"value":"2","timestamp":1793962800}]}
	]}`)
	d := open(t, f)
	frames, err := d.QueryExemplars(t.Context(), datasource.Query{Text: "latency_bucket"}, r1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	form := f.last(t, "/api/v1/query_exemplars").Form
	if form.Get("query") != "latency_bucket" || form.Get("start") != t0Seconds || form.Get("end") != "1793966400.000" {
		t.Errorf("form = %v", form)
	}
	if len(frames) != 3 {
		t.Fatalf("frames = %+v", frames)
	}
	if frames[0].Name != "" || frames[1].Labels["job"] != "api" || frames[2].Labels["job"] != "web" {
		t.Errorf("order = %+v", frames)
	}
	web := frames[2]
	var names []string
	for _, field := range web.Fields {
		names = append(names, field.Name)
	}
	if !reflect.DeepEqual(names, []string{"Time", "Value", "span_id", "trace_id"}) {
		t.Errorf("fields = %v", names)
	}
	if !reflect.DeepEqual(values(web, 0), []any{t0, t0.Add(60250 * time.Millisecond)}) || !reflect.DeepEqual(values(web, 1), []any{nil, 0.5}) ||
		!reflect.DeepEqual(values(web, 2), []any{"s", ""}) || !reflect.DeepEqual(values(web, 3), []any{"a", "b"}) {
		t.Errorf("web = %+v", web.Fields)
	}
	if frames[1].Labels == nil || len(frames[1].Fields) != 2 {
		t.Errorf("api = %+v", frames[1])
	}
}

func TestExemplarQueriesRefuseBadInputAndReadEmptyAnswers(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	if _, err := d.QueryExemplars(t.Context(), datasource.Query{Text: "x"}, datasource.TimeRange{}, time.Minute); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("no range = %v", err)
	}
	if _, err := d.QueryExemplars(t.Context(), datasource.Query{Text: "x"}, r1, 0); !hasPrefix(err, "invalid query: step must be at least 1ms") {
		t.Errorf("no step = %v", err)
	}
	if _, err := d.QueryExemplars(t.Context(), datasource.Query{Text: "x{"}, r1, time.Minute); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("bad promql = %v", err)
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d calls were sent", n)
	}
	f.answer("/api/v1/query_exemplars", 200, `{"status":"success","data":null}`)
	if frames, err := d.QueryExemplars(t.Context(), datasource.Query{Text: "x"}, r1, time.Minute); err != nil || len(frames) != 0 {
		t.Errorf("null = %+v, %v", frames, err)
	}
	f.answer("/api/v1/query_exemplars", 200, `{"status":"success","data":{}}`)
	if _, err := d.QueryExemplars(t.Context(), datasource.Query{Text: "x"}, r1, time.Minute); !unreadable(err) {
		t.Errorf("object = %v", err)
	}
	f.answer("/api/v1/query_exemplars", 400, `{"status":"error","errorType":"bad_data","error":"no"}`)
	if _, err := d.QueryExemplars(t.Context(), datasource.Query{Text: "x"}, r1, time.Minute); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("refused = %v", err)
	}
}

func isNonFinite(v any) bool {
	_, ok := v.(datasource.NonFinite)
	return ok
}
