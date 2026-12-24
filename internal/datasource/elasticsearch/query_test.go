package elasticsearch_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
)

func aggsJSON(total int, aggs string) string {
	return `{"timed_out":false,"_shards":{"failed":0},"hits":{"total":{"value":` + itoa(total) + `,"relation":"eq"},"hits":[]},"aggregations":` + aggs + `}`
}

func countBuckets(counts ...int) string {
	parts := make([]string, len(counts))
	for i, n := range counts {
		parts[i] = `{"key":` + itoa(int(t0.UnixMilli())+i*60000) + `,"doc_count":` + itoa(n) + `}`
	}
	return `{"count":{"buckets":[` + strings.Join(parts, ",") + `]}}`
}

func filters(body map[string]any) []any {
	return body["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
}

func TestARangeQueryCountsHitsPerStep(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, aggsJSON(0, countBuckets(2, 0, 5)))
	d := open(t, f)
	var expanded string
	frames, err := d.QueryRange(t.Context(), datasource.Query{Text: `service.name: "$svc"`, TimeZone: "Asia/Kolkata", Variables: []datasource.Variable{{Name: "svc", Values: []string{"checkout"}}}, OnExpanded: func(s string) { expanded = s }}, r1, 90*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if expanded != `service.name: "checkout"` {
		t.Errorf("expanded = %q", expanded)
	}
	body := f.lastSearch(t)
	wantAggs := `{"count":{"date_histogram":{"extended_bounds":{"max":` + itoa(int(r1.To.UnixMilli())) + `,"min":` + itoa(int(r1.From.UnixMilli())) + `},"field":"@timestamp","fixed_interval":"90s","min_doc_count":0,"time_zone":"Asia/Kolkata"}}}`
	if jsonOf(t, body["aggs"]) != wantAggs || body["size"] != 0.0 || body["track_total_hits"] != false || body["timeout"] != "30000ms" {
		t.Errorf("body = %s", jsonOf(t, body))
	}
	got := filters(body)
	if jsonOf(t, got[0]) != `{"range":{"@timestamp":{"format":"strict_date_optional_time_nanos","gte":"2026-11-06T11:00:00Z","lt":"2026-11-06T12:00:00Z"}}}` || !strings.Contains(jsonOf(t, got[1]), `"service.name":"checkout"`) {
		t.Errorf("filter = %s", jsonOf(t, got))
	}
	want := []datasource.Frame{{Name: "count", Fields: []datasource.Field{
		{Name: "Time", Type: datasource.FieldTime, Values: []any{t0, t0.Add(time.Minute), t0.Add(2 * time.Minute)}},
		{Name: "Value", Type: datasource.FieldNumber, Values: []any{2.0, 0.0, 5.0}},
	}}}
	if !reflect.DeepEqual(frames, want) {
		t.Errorf("frames = %+v", frames)
	}
}

func TestFixedIntervalsUseTheLargestWholeUnit(t *testing.T) {
	t.Parallel()
	for step, want := range map[time.Duration]string{time.Millisecond: "1s", 1500 * time.Millisecond: "2s", 2 * time.Minute: "2m", 3 * time.Hour: "3h", 48 * time.Hour: "2d"} {
		f := newFake(t)
		f.answer(200, aggsJSON(0, countBuckets()))
		r := datasource.TimeRange{From: t0, To: t0.Add(10 * time.Minute)}
		if _, err := open(t, f).QueryRange(t.Context(), datasource.Query{Text: ""}, r, step); err != nil {
			t.Fatal(err)
		}
		hist := f.lastSearch(t)["aggs"].(map[string]any)["count"].(map[string]any)["date_histogram"].(map[string]any)
		if hist["fixed_interval"] != want || hist["time_zone"] != nil {
			t.Errorf("%s: histogram = %v", step, hist)
		}
	}
}

func TestARangeQueryRefusesTooManyBuckets(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f, func(o *elasticsearch.Options) { o.Limits.MaxPoints = 100 })
	day := datasource.TimeRange{From: t0, To: t0.Add(24 * time.Hour)}
	for name, tc := range map[string]struct {
		r    datasource.TimeRange
		step time.Duration
		want error
		text string
	}{
		"sub millisecond": {r1, time.Microsecond, datasource.ErrInvalidQuery, "invalid query: step must be at least 1ms"},
		"buckets":         {day, time.Second, datasource.ErrLimitExceeded, "query limit exceeded: step too small: 86401 buckets, max 11000"},
		"points":          {r1, time.Second, datasource.ErrLimitExceeded, "query limit exceeded: step too small: 3601 points per series, max points is 100"},
		"backwards":       {datasource.TimeRange{From: r1.To, To: r1.From}, time.Minute, datasource.ErrInvalidQuery, ""},
	} {
		_, err := d.QueryRange(t.Context(), datasource.Query{Text: "*"}, tc.r, tc.step)
		if !errors.Is(err, tc.want) || (tc.text != "" && err.Error() != tc.text) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "*"}, datasource.TimeRange{From: r1.To, To: r1.From}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("instant backwards = %v", err)
	}
	if n := len(f.searches()); n != 0 {
		t.Errorf("%d searches were sent", n)
	}
}

const shopHit = `{"_index":"logs-shop","_id":"a1","_source":{"@timestamp":"2026-11-06T11:00:00.123456789Z","message":"payment declined","log":{"level":"error"},"service":{"name":"checkout"},"trace":{"id":"4bf92f3577b34da6a3ce929d0e0e4736"},"span":{"id":"00f067aa0ba902b7"},"http":{"response":{"status_code":502}},"tags":["a","b"],"ok":true}}`

func TestAnInstantQueryReturnsDocumentsAsLogLines(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, hitsJSON(2, "eq", shopHit, `{"_index":"logs-legacy","_id":"b2","_source":{"@timestamp":1793962800,"message":42}}`))
	d := open(t, f)
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "lucene:status:[500 TO 599]", Limits: datasource.Limits{MaxRows: 7}}, r1)
	if err != nil {
		t.Fatal(err)
	}
	body := f.lastSearch(t)
	if body["size"] != 7.0 || body["track_total_hits"] != 10000.0 || jsonOf(t, body["sort"]) != `[{"@timestamp":{"numeric_type":"date_nanos","order":"desc","unmapped_type":"date"}},{"_doc":"desc"}]` {
		t.Errorf("body = %s", jsonOf(t, body))
	}
	if got := jsonOf(t, filters(body)[1]); got != `{"query_string":{"analyze_wildcard":true,"query":"status:[500 TO 599]"}}` {
		t.Errorf("lucene clause = %s", got)
	}
	at := time.Date(2026, 11, 6, 11, 0, 0, 123456789, time.UTC)
	legacy := time.Unix(1793962800, 0).UTC()
	want := []datasource.Frame{{
		Fields: []datasource.Field{
			{Name: "Time", Type: datasource.FieldTime, Values: []any{at, legacy}},
			{Name: "TimeNs", Type: datasource.FieldString, Values: []any{"1793962800123456789", "1793962800000000000"}},
			{Name: "Body", Type: datasource.FieldString, Values: []any{"payment declined", "42"}},
			{Name: "level", Type: datasource.FieldString, Values: []any{"error", nil}},
			{Name: "ID", Type: datasource.FieldString, Values: []any{"a1", "b2"}},
			{Name: "Index", Type: datasource.FieldString, Values: []any{"logs-shop", "logs-legacy"}},
			{Name: "service", Type: datasource.FieldString, Values: []any{"checkout", nil}},
			{Name: "trace_id", Type: datasource.FieldString, Values: []any{"4bf92f3577b34da6a3ce929d0e0e4736", nil}},
			{Name: "span_id", Type: datasource.FieldString, Values: []any{"00f067aa0ba902b7", nil}},
			{Name: "Fields", Type: datasource.FieldString, Values: []any{`{"http.response.status_code":502,"ok":true,"tags":["a","b"]}`, `{}`}},
		},
		Meta: &datasource.FrameMeta{RowsTotal: 2},
	}}
	if !reflect.DeepEqual(frames, want) {
		t.Errorf("frames = %s", jsonOf(t, frames))
	}
}

func TestADateFieldIsRoundedToMillisecondsAndSourceTimesAreParsed(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.fieldCaps = []string{`{"fields":{"ts":{"date":{"type":"date","aggregatable":true}},"msg":{"keyword":{"type":"keyword","aggregatable":true}}}}`}
	hits := []string{
		`{"_id":"1","_source":{"ts":"2026-11-06T11:00:00.123456789Z","msg":"rfc"}}`,
		`{"_id":"2","_source":{"ts":"2026-11-06 11:00:01.5","msg":"spaced"}}`,
		`{"_id":"3","_source":{"ts":"2026-11-06","msg":"day"}}`,
		`{"_id":"4","_source":{"ts":"1793962800000","msg":"millis text"}}`,
		`{"_id":"5","_source":{"ts":1793962800000000,"msg":"micros"}}`,
		`{"_id":"6","_source":{"ts":1793962800000000000,"msg":"nanos"}}`,
		`{"_id":"7","_source":{"ts":1.7939628e9,"msg":"float"}}`,
		`{"_id":"8","_source":{"ts":"soon","msg":"bad"}}`,
		`{"_id":"9","_source":"not an object"}`,
	}
	f.answer(200, `{"timed_out":true,"hits":{"total":{"value":20,"relation":"gte"},"hits":[`+strings.Join(hits, ",")+`]}}`)
	d := open(t, f, func(o *elasticsearch.Options) { o.TimeField = "ts"; o.Fields.Message = "msg" })
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "", Limits: datasource.Limits{MaxRows: 9}}, r1)
	if err != nil {
		t.Fatal(err)
	}
	second := time.Unix(1793962800, 0).UTC()
	want := []any{
		time.Date(2026, 11, 6, 11, 0, 0, 123000000, time.UTC),
		time.Date(2026, 11, 6, 11, 0, 1, 500000000, time.UTC),
		time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC),
		second, second, second, second,
		time.Time{}, time.Time{},
	}
	if got := frames[0].Fields[0].Values; !reflect.DeepEqual(got, want) {
		t.Errorf("times = %v", got)
	}
	if ns := frames[0].Fields[1].Values[0]; ns != "1793962800123000000" {
		t.Errorf("rounded ns = %v", ns)
	}
	if meta := frames[0].Meta; !meta.Truncated || !meta.Partial || meta.RowsTotal != 0 {
		t.Errorf("meta = %+v", meta)
	}
}

func TestAnUnreadableSearchResponseIsReported(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, `{"hits":`)
	if _, err := open(t, f).QueryInstant(t.Context(), datasource.Query{Text: "*"}, r1); !unreadable(err) {
		t.Errorf("err = %v", err)
	}
}

type aggFixture struct {
	Request  json.RawMessage `json:"request"`
	Response json.RawMessage `json:"response"`
	Want     struct {
		Series []struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
			Points [][2]any          `json:"points"`
		} `json:"series"`
		Table *struct {
			Columns []string `json:"columns"`
			Rows    [][]any  `json:"rows"`
		} `json:"table"`
	} `json:"want"`
}

func TestAggregationsFoldIntoSeriesOrATable(t *testing.T) {
	t.Parallel()
	paths, err := fs.Glob(os.DirFS("testdata"), "aggs_*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("fixtures = %v %v", paths, err)
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			raw := []byte(fixture(t, path))
			var fx aggFixture
			if err := json.Unmarshal(raw, &fx); err != nil {
				t.Fatal(err)
			}
			f := newFake(t)
			f.answer(200, aggsJSON(4, string(fx.Response)))
			frames, err := open(t, f).QueryRange(t.Context(), datasource.Query{Text: string(fx.Request)}, r1, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			body := f.lastSearch(t)
			var request map[string]any
			_ = json.Unmarshal(fx.Request, &request)
			if jsonOf(t, body["aggs"]) != jsonOf(t, request["aggs"]) || body["size"] != 0.0 || body["track_total_hits"] != true {
				t.Errorf("body = %s", jsonOf(t, body))
			}
			if fx.Want.Table != nil {
				if len(frames) != 1 {
					t.Fatalf("frames = %+v", frames)
				}
				var columns []string
				for _, field := range frames[0].Fields {
					columns = append(columns, field.Name)
				}
				if !reflect.DeepEqual(columns, fx.Want.Table.Columns) {
					t.Errorf("columns = %v", columns)
				}
				for r, row := range fx.Want.Table.Rows {
					for c, want := range row {
						if got := frames[0].Fields[c].Values[r]; jsonOf(t, got) != jsonOf(t, want) {
							t.Errorf("row %d column %s = %v, want %v", r, columns[c], got, want)
						}
					}
				}
				return
			}
			if len(frames) != len(fx.Want.Series) {
				t.Fatalf("frames = %s", jsonOf(t, frames))
			}
			for i, s := range fx.Want.Series {
				got := frames[i]
				if got.Name != s.Name || !reflect.DeepEqual(got.Labels, s.Labels) || len(got.Fields[0].Values) != len(s.Points) {
					t.Errorf("series %d = %s", i, jsonOf(t, got))
					continue
				}
				for p, point := range s.Points {
					at := time.UnixMilli(int64(point[0].(float64))).UTC()
					if got.Fields[0].Values[p] != at || jsonOf(t, got.Fields[1].Values[p]) != jsonOf(t, point[1]) {
						t.Errorf("series %d point %d = %v %v", i, p, got.Fields[0].Values[p], got.Fields[1].Values[p])
					}
				}
			}
		})
	}
}

func TestAggregationsStayWithinTheLimits(t *testing.T) {
	t.Parallel()
	series := `{"aggs":{"by":{"terms":{"field":"service.name"},"aggs":{"t":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m"}}}}}}`
	seriesResp := `{"by":{"buckets":[{"key":"a","t":{"buckets":[{"key":0,"doc_count":1},{"key":60000,"doc_count":1}]}},{"key":"b","t":{"buckets":[{"key":0,"doc_count":1}]}}]}}`
	table := `{"aggs":{"by":{"terms":{"field":"service.name"}}}}`
	tableResp := `{"by":{"buckets":[{"key":"a","doc_count":3},{"key":"b","doc_count":1}]}}`
	for name, tc := range map[string]struct {
		query, resp string
		lim         datasource.Limits
		err         string
		truncated   bool
	}{
		"series": {series, seriesResp, datasource.Limits{MaxSeries: 1}, "query limit exceeded: series limit exceeded: more than 1 series", false},
		"points": {series, seriesResp, datasource.Limits{MaxPoints: 2}, "query limit exceeded: points limit exceeded: more than 2 points", false},
		"rows":   {table, tableResp, datasource.Limits{MaxRows: 1}, "", true},
	} {
		f := newFake(t)
		f.answer(200, aggsJSON(4, tc.resp))
		frames, err := open(t, f).QueryInstant(t.Context(), datasource.Query{Text: tc.query, Limits: tc.lim}, r1)
		if tc.err != "" {
			if !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != tc.err {
				t.Errorf("%s: err = %v", name, err)
			}
			continue
		}
		if err != nil || frames[0].Meta == nil || frames[0].Meta.Truncated != tc.truncated || len(frames[0].Fields[0].Values) != 1 {
			t.Errorf("%s: frames = %s %v", name, jsonOf(t, frames), err)
		}
	}
}

func TestAggregationShapesThatCannotBeDrawnAreRefused(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ query, resp, want string }{
		"unknown type":   {`{"aggs":{"x":{"geo_bounds":{"field":"host.ip"}}}}`, `{}`, `invalid query: unsupported aggregation "x" (type geo_bounds)`},
		"not an object":  {`{"aggs":{"x":5}}`, `{}`, `invalid query: unsupported aggregation "x" (type )`},
		"two types":      {`{"aggs":{"x":{"avg":{"field":"a"},"max":{"field":"a"}}}}`, `{}`, `invalid query: unsupported aggregation "x" (type max): one type per aggregation`},
		"two buckets":    {`{"aggs":{"a":{"terms":{"field":"tags"}},"b":{"terms":{"field":"tags"}}}}`, `{}`, `invalid query: unsupported aggregation "b" (type terms): one bucket aggregation per level`},
		"time in time":   {`{"aggs":{"a":{"date_histogram":{"field":"@timestamp"},"aggs":{"b":{"histogram":{"field":"@timestamp"}}}}}}`, `{}`, `invalid query: unsupported aggregation "b" (type histogram): a time bucket inside a time bucket`},
		"metric beside":  {`{"aggs":{"a":{"terms":{"field":"tags"}},"m":{"avg":{"field":"x"}}}}`, `{}`, `invalid query: unsupported aggregation "a" (type terms): a metric beside a bucket aggregation in a table`},
		"bad buckets":    {`{"aggs":{"a":{"terms":{"field":"tags"}}}}`, `{"a":{"buckets":5}}`, errUnreadable.Error()},
		"bad metric":     {`{"aggs":{"a":{"terms":{"field":"tags"},"aggs":{"m":{"avg":{"field":"x"}}}}}}`, `{"a":{"buckets":[{"key":"k","m":{"value":"x"}}]}}`, errUnreadable.Error()},
		"bad stats":      {`{"aggs":{"m":{"stats":{"field":"x"}}}}`, `{"m":[]}`, errUnreadable.Error()},
		"bad percentile": {`{"aggs":{"m":{"percentiles":{"field":"x"}}}}`, `{"m":{"values":[{"key":"a"}]}}`, errUnreadable.Error()},
		"bad keyed":      {`{"aggs":{"m":{"percentiles":{"field":"x"}}}}`, `{"m":{"values":{"50":"a"}}}`, errUnreadable.Error()},
		"bad wrapper":    {`{"aggs":{"m":{"percentiles":{"field":"x"}}}}`, `{"m":[]}`, errUnreadable.Error()},
		"bad keyed map":  {`{"aggs":{"a":{"filters":{"filters":{}}}}}`, `{"a":{"buckets":{"x":5}}}`, errUnreadable.Error()},
		"bad list":       {`{"aggs":{"a":{"terms":{"field":"tags"}}}}`, `{"a":{"buckets":[5]}}`, errUnreadable.Error()},
		"bad series":     {`{"aggs":{"t":{"date_histogram":{"field":"@timestamp"},"aggs":{"m":{"avg":{"field":"x"}}}}}}`, `{"t":{"buckets":[{"key":0,"m":{"value":"x"}}]}}`, errUnreadable.Error()},
		"bad nested":     {`{"aggs":{"t":{"date_histogram":{"field":"@timestamp"},"aggs":{"b":{"terms":{"field":"tags"}}}}}}`, `{"t":{"buckets":[{"key":0,"b":{"buckets":5}}]}}`, errUnreadable.Error()},
		"bad outer":      {`{"aggs":{"a":{"terms":{"field":"tags"},"aggs":{"t":{"date_histogram":{"field":"@timestamp"}}}}}}`, `{"a":{"buckets":5}}`, errUnreadable.Error()},
		"bad inner":      {`{"aggs":{"a":{"terms":{"field":"tags"},"aggs":{"t":{"date_histogram":{"field":"@timestamp"}}}}}}`, `{"a":{"buckets":[{"key":"x","t":{"buckets":5}}]}}`, errUnreadable.Error()},
		"bad table":      {`{"aggs":{"a":{"terms":{"field":"tags"},"aggs":{"b":{"terms":{"field":"tags"}}}}}}`, `{"a":{"buckets":[{"key":"x","b":{"buckets":5}}]}}`, errUnreadable.Error()},
	} {
		f := newFake(t)
		f.answer(200, aggsJSON(1, tc.resp))
		_, err := open(t, f).QueryInstant(t.Context(), datasource.Query{Text: tc.query}, r1)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestStatsPercentilesAndKeyedBucketsBecomeTableColumns(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, aggsJSON(9, `{"kinds":{"buckets":{"errors":{"doc_count":2,"lat":{"values":{"99.0":40,"50.0":null}},"st":{"count":2,"min":1,"max":3,"avg":2,"sum":4}},"ok":{"key":"fine","doc_count":7,"lat":{"values":[{"key":50,"value":5}]},"st":{"count":0,"min":null}}}}}`))
	frames, err := open(t, f).QueryInstant(t.Context(), datasource.Query{Text: `{"aggs":{"kinds":{"filters":{"filters":{}},"aggs":{"lat":{"percentiles":{"field":"d"}},"st":{"extended_stats":{"field":"d"}}}}}}`}, r1)
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	for _, field := range frames[0].Fields {
		columns = append(columns, field.Name+":"+string(field.Type))
	}
	if strings.Join(columns, " ") != "kinds:string count:number lat 50:number lat 99:number st avg:number st sum:number st min:number st max:number st count:number" {
		t.Errorf("columns = %v", columns)
	}
	if got := jsonOf(t, frames[0].Fields); !strings.Contains(got, `"values":["errors","fine"]`) || !strings.Contains(got, `{"name":"lat 99","type":"number","values":[40,null]}`) {
		t.Errorf("fields = %s", got)
	}

	f.answer(200, aggsJSON(3, `{"m":{"value":null},"n":{"value":3}}`))
	frames, err = open(t, f).QueryInstant(t.Context(), datasource.Query{Text: `{"aggs":{"m":{"avg":{"field":"d"}},"n":{"cardinality":{"field":"d"}}}}`}, r1)
	if err != nil || jsonOf(t, frames[0].Fields) != `[{"name":"count","type":"number","values":[3]},{"name":"m","type":"number","values":[null]},{"name":"n","type":"number","values":[3]}]` {
		t.Errorf("metrics = %s %v", jsonOf(t, frames), err)
	}
}

func TestAPartialAggregationIsMarked(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, `{"_shards":{"failed":1},"hits":{"total":{"value":1,"relation":"eq"}},"aggregations":{"m":{"value":1}}}`)
	frames, err := open(t, f).QueryInstant(t.Context(), datasource.Query{Text: `{"aggs":{"m":{"max":{"field":"d"}}}}`}, r1)
	if err != nil || frames[0].Meta == nil || !frames[0].Meta.Partial {
		t.Errorf("frames = %s %v", jsonOf(t, frames), err)
	}
}

func TestAQueryBodyKeepsOnlyReadKeys(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, hitsJSON(0, "eq"))
	d := open(t, f)
	if _, err := d.QueryRange(t.Context(), datasource.Query{Text: `{"query":{"term":{"tags":"a"}},"size":3,"sort":[{"@timestamp":"asc"}],"_source":["message"],"fields":["tags"],"runtime_mappings":{}}`}, r1, time.Minute); err != nil {
		t.Fatal(err)
	}
	body := f.lastSearch(t)
	if body["size"] != 3.0 || jsonOf(t, body["sort"]) != `[{"@timestamp":"asc"}]` || jsonOf(t, body["_source"]) != `["message"]` || jsonOf(t, body["fields"]) != `["tags"]` || body["runtime_mappings"] == nil || jsonOf(t, filters(body)[1]) != `{"term":{"tags":"a"}}` {
		t.Errorf("body = %s", jsonOf(t, body))
	}
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: `{"size":99999}`}, r1); err != nil {
		t.Fatal(err)
	}
	if body := f.lastSearch(t); body["size"] != 5000.0 || jsonOf(t, filters(body)[1]) != `{"match_all":{}}` {
		t.Errorf("capped body = %s", jsonOf(t, body))
	}

	for name, tc := range map[string]struct{ query, want string }{
		"script":        {`{"query":{"script":{"script":"1"}}}`, `invalid query: scripts are not allowed in a query body: remove "script"`},
		"script score":  {`{"query":{"function_score":{"script_score":{}}}}`, `invalid query: scripts are not allowed in a query body: remove "script_score"`},
		"sort script":   {`{"sort":[{"_script":{}}]}`, `invalid query: scripts are not allowed in a query body: remove "_script"`},
		"agg script":    {`{"aggs":{"a":{"terms":{"script":"x"}}}}`, `invalid query: scripts are not allowed in a query body: remove "script"`},
		"pipeline":      {`{"aggs":{"a":{"bucket_script":{"init_script":"x"}}}}`, `invalid query: scripts are not allowed in a query body: remove "init_script"`},
		"filter script": {`{"aggs":{"a":{"filter":{"script":{}}}}}`, `invalid query: scripts are not allowed in a query body: remove "script"`},
		"unknown key":   {`{"highlight":{}}`, `invalid query: unsupported key "highlight" in the query body`},
		"not json":      {`{"query":`, `invalid query: query body is not valid JSON: unexpected EOF`},
		"trailing":      {`{} {}`, `invalid query: unexpected data after the query body`},
		"broken kql":    {`service.name:(`, ``},
		"ad hoc op":     {``, `invalid query: ad hoc filter operator "~~" is not supported`},
	} {
		q := datasource.Query{Text: tc.query}
		if name == "ad hoc op" {
			q.Filters = []datasource.AdhocFilter{{Key: "tags", Op: "~~", Value: "x"}}
		}
		_, err := d.QueryInstant(t.Context(), q, r1)
		if !errors.Is(err, datasource.ErrInvalidQuery) || (tc.want != "" && err.Error() != tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: `${missing:raw`}, r1); err == nil {
		t.Error("a broken macro was sent")
	}
}

func TestTheDefaultLanguageCanBeLucene(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, hitsJSON(1, "eq", shopHit))
	d := open(t, f, func(o *elasticsearch.Options) { o.QueryLanguage = elasticsearch.QueryLanguageLucene })
	if got := d.QueryLanguage(); got != "lucene" {
		t.Errorf("query language = %q", got)
	}
	for text, want := range map[string]string{
		"level:error AND NOT x": `{"query_string":{"analyze_wildcard":true,"query":"level:error AND NOT x"}}`,
		"":                      `{"match_all":{}}`,
		"kql: tags: a":          `{"match":{"tags":"a"}}`,
	} {
		if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: text}, r1); err != nil {
			t.Fatal(err)
		}
		if got := jsonOf(t, filters(f.lastSearch(t))[1]); !strings.Contains(got, strings.TrimSuffix(strings.TrimPrefix(want, "{"), "}")) && got != want {
			t.Errorf("%q = %s", text, got)
		}
	}
	for text, want := range map[string]elasticsearch.Form{"{}": elasticsearch.FormDSL, "lucene: a": elasticsearch.FormLucene, "KQL:a": elasticsearch.FormKQL, "a": elasticsearch.FormLucene} {
		if form, _ := elasticsearch.Classify(text, elasticsearch.QueryLanguageLucene); form != want {
			t.Errorf("classify %q = %v", text, form)
		}
	}
}

func TestAdHocFiltersBecomeFilterClauses(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "", Filters: []datasource.AdhocFilter{
		{Key: "message", Op: "=", Value: "boom"},
		{Key: "error.stack_trace", Op: "!=", Value: "at x"},
		{Key: "service.name", Op: "=~", Value: "check.*"},
		{Key: "unmapped", Op: "!~", Value: "x"},
		{Key: "http.response.status_code", Op: ">", Value: "499"},
		{Key: "http.response.status_code", Op: "<", Value: "600"},
		{Key: "tags", Op: "=", Value: "a", Scope: 1},
		{Key: "tags", Op: "=", Value: "b", Scope: 1, Condition: datasource.AdhocOr},
	}}, r1)
	if err != nil {
		t.Fatal(err)
	}
	got := filters(f.lastSearch(t))[2:]
	want := `[{"term":{"message.keyword":"boom"}},` +
		`{"bool":{"must_not":[{"match_phrase":{"error.stack_trace":"at x"}}]}},` +
		`{"regexp":{"service.name":{"case_insensitive":true,"value":"check.*"}}},` +
		`{"bool":{"must_not":[{"regexp":{"unmapped":{"case_insensitive":true,"value":"x"}}}]}},` +
		`{"range":{"http.response.status_code":{"gt":"499"}}},` +
		`{"range":{"http.response.status_code":{"lt":"600"}}},` +
		`{"bool":{"minimum_should_match":1,"should":[{"bool":{"filter":[{"term":{"tags":"a"}}]}},{"bool":{"filter":[{"term":{"tags":"b"}}]}}]}}]`
	if jsonOf(t, got) != want {
		t.Errorf("filters = %s", jsonOf(t, got))
	}
	_, err = d.QueryInstant(t.Context(), datasource.Query{Filters: []datasource.AdhocFilter{{Op: "="}}}, r1)
	if !errors.Is(err, datasource.ErrInvalidQuery) || err.Error() != "invalid query: ad hoc filter has no field" {
		t.Errorf("no key = %v", err)
	}
}

func TestAnEmptyResultExplainsAnUnknownFieldOrAMissedValue(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	f.answer(200, aggsJSON(0, countBuckets(0, 0)))
	frames, err := d.QueryRange(t.Context(), datasource.Query{Text: "Service.Name: checkout"}, r1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if frames[0].Meta == nil || frames[0].Meta.Hint != `Field "Service.Name" is not in the mapping; did you mean "service.name"?` {
		t.Errorf("unknown field hint = %s", jsonOf(t, frames[0].Meta))
	}
	frames, err = d.QueryRange(t.Context(), datasource.Query{Text: "zzzz: checkout"}, r1, time.Minute)
	if err != nil || frames[0].Meta.Hint != `Field "zzzz" is not in the mapping; text fields to try: message, error.stack_trace.` {
		t.Errorf("text fields hint = %s %v", jsonOf(t, frames), err)
	}

	f.mu.Lock()
	f.search = func(body map[string]any) reply {
		if body["aggs"] == nil {
			return reply{200, hitsJSON(0, "eq")}
		}
		return reply{200, aggsJSON(5, `{"service.name":{"buckets":[{"key":"checkout","doc_count":4},{"key":"cart","doc_count":1}]},"service.name__card":{"value":2},"log.level":{"buckets":[{"key":"info","doc_count":5}]},"log.level__card":{"value":9}}`)}
	}
	f.mu.Unlock()
	for text, want := range map[string]string{
		"service.name: Checkout":                   "No document has service.name = Checkout in this range, but it has checkout; values are case sensitive, so seen: checkout, cart.",
		"service.name: payments":                   "No document has service.name = payments in this range; values seen: checkout, cart.",
		"log.level: error":                         "",
		"service.name: checkout":                   "",
		"service.name: a and (tags: b or tags: c)": "No document has service.name = a in this range; values seen: checkout, cart.",
		"service.name: a or service.name: b":       "",
	} {
		frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: text}, r1)
		if err != nil {
			t.Fatal(err)
		}
		hint := ""
		if frames[0].Meta != nil {
			hint = frames[0].Meta.Hint
		}
		if hint != want {
			t.Errorf("%q hint = %q", text, hint)
		}
	}
	page, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "service.name: payments"}, Range: r1, PageSize: 10})
	if err != nil || page[0].Meta.Hint == "" {
		t.Errorf("page hint = %s %v", jsonOf(t, page), err)
	}
}
