package elasticsearch_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
	"github.com/observebase/observebase/internal/logvolume"
	"github.com/observebase/observebase/pkg/telemetry"
)

func TestLinesAreReadInEitherDirectionAndCapped(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, hitsJSON(9, "gte", shopHit, shopHit))
	d := open(t, f)
	frames, err := d.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: "tags: a"}, Range: r1, Direction: datasource.Forward, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	body := f.lastSearch(t)
	if body["size"] != 2.0 || body["track_total_hits"] != 3.0 || jsonOf(t, body["sort"]) != `[{"@timestamp":{"numeric_type":"date_nanos","order":"asc","unmapped_type":"date"}},{"_doc":"asc"}]` {
		t.Errorf("body = %s", jsonOf(t, body))
	}
	if len(frames) != 1 || len(frames[0].Fields[0].Values) != 2 || !frames[0].Meta.Truncated || frames[0].Meta.Partial {
		t.Errorf("frames = %s", jsonOf(t, frames))
	}
	if _, err := d.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: ""}, Range: r1, Limit: 9000}); err != nil {
		t.Fatal(err)
	}
	if body := f.lastSearch(t); body["size"] != 5000.0 || !strings.Contains(jsonOf(t, body["sort"]), `"order":"desc"`) {
		t.Errorf("default body = %s", jsonOf(t, body))
	}

	for name, req := range map[string]datasource.LinesRequest{
		"limit":     {Range: r1},
		"range":     {Range: datasource.TimeRange{From: r1.To, To: r1.From}, Limit: 1},
		"aggregate": {Query: datasource.Query{Text: `{"aggs":{"a":{"max":{"field":"x"}}}}`}, Range: r1, Limit: 1},
		"bad kql":   {Query: datasource.Query{Text: "a:("}, Range: r1, Limit: 1},
	} {
		if _, err := d.Lines(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(500, `{}`)
	if _, err := d.Lines(t.Context(), datasource.LinesRequest{Range: r1, Limit: 1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}
	f.answer(200, `[`)
	if _, err := d.Lines(t.Context(), datasource.LinesRequest{Range: r1, Limit: 1}); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
}

func TestTraceLogsMatchTheTraceSpanAndService(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, hitsJSON(1, "eq", shopHit))
	d := open(t, f)
	frames, err := d.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7", Service: "checkout", Range: r1, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	body := f.lastSearch(t)
	if got := jsonOf(t, filters(body)[1:]); got != `[{"term":{"trace.id":"4bf92f3577b34da6a3ce929d0e0e4736"}},{"term":{"span.id":"00f067aa0ba902b7"}},{"term":{"service.name":"checkout"}}]` {
		t.Errorf("filters = %s", got)
	}
	if body["size"] != 50.0 || len(frames[0].Fields[0].Values) != 1 {
		t.Errorf("body %s frames %s", jsonOf(t, body), jsonOf(t, frames))
	}

	g := newFake(t)
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"date":{"type":"date"}},"tid":{"text":{"type":"text"}},"tid.keyword":{"keyword":{"type":"keyword","aggregatable":true}}}}`}
	textual := open(t, g, func(o *elasticsearch.Options) { o.Fields.TraceID = "tid" })
	if _, err := textual.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Service: "x", Range: r1, Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if got := jsonOf(t, filters(g.lastSearch(t))[1:]); got != `[{"term":{"tid.keyword":"4bf92f3577b34da6a3ce929d0e0e4736"}}]` {
		t.Errorf("keyword filter = %s", got)
	}
	if _, err := textual.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7", Range: r1, Limit: 1}); err == nil || err.Error() != "invalid query: no span id field in the mapping; set fields.spanId" {
		t.Errorf("no span field = %v", err)
	}
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"date":{"type":"date"}}}}`}
	bare := open(t, g)
	if _, err := bare.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Range: r1, Limit: 1}); err == nil || err.Error() != "invalid query: no trace id field in the mapping; set fields.traceId" {
		t.Errorf("no trace field = %v", err)
	}
	if _, err := d.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "nope", Range: r1, Limit: 1}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("bad id = %v", err)
	}
	h := newFake(t)
	h.fieldCaps = []string{`{"fields":{}}`, `{"fields":{}}`}
	if _, err := open(t, h).TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Range: r1, Limit: 1}); !errors.Is(err, datasource.ErrNoTimeField) {
		t.Errorf("no time field = %v", err)
	}
	h.root = ""
	h.fieldCaps = []string{`[`}
	if _, err := open(t, h).TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Range: r1, Limit: 1}); !unreadable(err) {
		t.Errorf("no mapping = %v", err)
	}
}

func TestPagesAreReadByOffsetWithinTheResultWindow(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, hitsJSON(1200, "eq", shopHit))
	d := open(t, f)
	if !d.PagesByOffset() {
		t.Error("pages are not by offset")
	}
	frames, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: `{"query":{"term":{"tags":"a"}},"size":3}`}, Range: r1, Page: 3, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	body := f.lastSearch(t)
	if body["from"] != 200.0 || body["size"] != 100.0 || body["track_total_hits"] != true {
		t.Errorf("body = %s", jsonOf(t, body))
	}
	if want := (datasource.PageInfo{Page: 3, PageSize: 100, Total: 1200, TotalRelation: datasource.TotalExact, HasNext: true, Window: 500}); !reflect.DeepEqual(info, want) {
		t.Errorf("info = %+v", info)
	}
	if len(frames) != 1 || frames[0].Meta == nil || frames[0].Meta.Partial {
		t.Errorf("frames = %s", jsonOf(t, frames))
	}
	f.answer(200, hitsJSON(10000, "gte"))
	_, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: ""}, Range: r1, PageSize: 250})
	if err != nil || info.Page != 1 || info.TotalRelation != datasource.TotalAtLeast || !info.HasNext || f.lastSearch(t)["from"] != nil {
		t.Errorf("first page = %+v %v", info, err)
	}
	_, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Range: r1, Page: 2, PageSize: 250})
	if err != nil || info.HasNext {
		t.Errorf("last page = %+v %v", info, err)
	}

	window := "invalid query: pages past 500 results are not available on this index; narrow the time range"
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Range: r1, Page: 6, PageSize: 100}); err == nil || err.Error() != window {
		t.Errorf("past window = %v", err)
	}
	f.answer(400, `{"error":{"type":"illegal_argument_exception","reason":"Result window is too large, from + size must be less than or equal to: [500]"}}`)
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Range: r1, Page: 1, PageSize: 100}); err == nil || err.Error() != window {
		t.Errorf("upstream window = %v", err)
	}
	f.answer(500, `{}`)
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Range: r1, PageSize: 100}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}
	f.answer(200, `[`)
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Range: r1, PageSize: 100}); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
	for name, req := range map[string]datasource.PageRequest{
		"size":      {Range: r1},
		"aggregate": {Query: datasource.Query{Text: `{"aggs":{"a":{"max":{"field":"x"}}}}`}, Range: r1, PageSize: 1},
		"bad kql":   {Query: datasource.Query{Text: "a:("}, Range: r1, PageSize: 1},
	} {
		if _, _, err := d.QueryPage(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	g := newFake(t)
	g.settings = reply{200, `{"a":{"settings":{"index":{"max_result_window":1234567}}}}`}
	if _, _, err := open(t, g).QueryPage(t.Context(), datasource.PageRequest{Range: r1, Page: 1234568, PageSize: 1}); err == nil || !strings.Contains(err.Error(), "pages past 1,234,567 results") {
		t.Errorf("grouped = %v", err)
	}
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"keyword":{"type":"keyword"}}}}`}
	if _, _, err := open(t, g).QueryPage(t.Context(), datasource.PageRequest{Range: r1, PageSize: 1}); !errors.Is(err, datasource.ErrNoTimeField) {
		t.Errorf("no time = %v", err)
	}
}

func TestFacetsCountTheValuesOfEachField(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, fixture(t, "facets.json"))
	d := open(t, f)
	facets, err := d.LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: "*"}, Range: r1, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, field := range facets.Fields {
		names = append(names, field.Name+":"+field.Kind)
	}
	if strings.Join(names, " ") != "log.level:keyword service.name:keyword host.ip:ip http.response.status_code:number message:text span.id:keyword tags:keyword trace.id:keyword" || facets.Truncated {
		t.Errorf("fields = %v", names)
	}
	byName := map[string]datasource.FacetField{}
	for _, field := range facets.Fields {
		byName[field.Name] = field
	}
	if got := byName["log.level"]; !got.Exact || got.Cardinality != 3 || got.Truncated || !reflect.DeepEqual(got.Values, []datasource.FacetValue{{Value: "info", Count: 100}, {Value: "warn", Count: 50}, {Value: "error", Count: 50}}) {
		t.Errorf("level = %+v", got)
	}
	if got := byName["host.ip"]; !got.Truncated || got.Cardinality != 200 {
		t.Errorf("host = %+v", got)
	}
	if got := byName["http.response.status_code"]; got.Values[0] != (datasource.FacetValue{Value: "200", Count: 50}) {
		t.Errorf("status = %+v", got)
	}
	if got := byName["message"]; got.Exact {
		t.Errorf("message = %+v", got)
	}
	body := f.lastSearch(t)
	aggs := body["aggs"].(map[string]any)
	if jsonOf(t, aggs["message"]) != `{"terms":{"field":"message.keyword","size":3}}` || jsonOf(t, aggs["message__card"]) != `{"cardinality":{"field":"message.keyword"}}` || body["size"] != 0.0 {
		t.Errorf("aggs = %s", jsonOf(t, body))
	}

	f.answer(200, `{"timed_out":true,"aggregations":{"tags":{"buckets":[{"key":"a","key_as_string":"A","doc_count":1}]},"tags__card":{"value":1}}}`)
	paged := open(t, f, func(o *elasticsearch.Options) { o.MaxAggregations = 2 })
	facets, err = paged.LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: "*"}, Range: r1, Fields: []string{"tags", "nope", "event.sequence", "labels", "error.stack_trace", "@timestamp"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOf(t, facets.Fields); got != `[{"name":"tags","kind":"keyword","exact":false,"cardinality":1,"values":[{"value":"A","count":1}],"truncated":false},{"name":"nope","kind":"unknown","exact":false,"values":[],"truncated":false},{"name":"event.sequence","kind":"keyword","exact":false,"values":[],"truncated":false},{"name":"labels","kind":"flattened","exact":false,"values":[],"truncated":false},{"name":"error.stack_trace","kind":"text","exact":false,"values":[],"truncated":false},{"name":"@timestamp","kind":"date_nanos","exact":false,"values":[],"truncated":false}]` {
		t.Errorf("requested = %s", got)
	}
	if n := len(f.searches()); n != 3 {
		t.Errorf("%d searches, want one per field pair", n)
	}

	f.answer(200, `{"aggregations":{"tags":[],"tags__card":{"value":1}}}`)
	if _, err := d.LogFacets(t.Context(), datasource.FacetRequest{Range: r1, Fields: []string{"tags"}}); !unreadable(err) {
		t.Errorf("unreadable terms = %v", err)
	}
	f.answer(200, `[`)
	if _, err := d.LogFacets(t.Context(), datasource.FacetRequest{Range: r1, Fields: []string{"tags"}}); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
	f.answer(503, `{}`)
	if _, err := d.LogFacets(t.Context(), datasource.FacetRequest{Range: r1, Fields: []string{"tags"}}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}
	for name, req := range map[string]datasource.FacetRequest{
		"range":     {Range: datasource.TimeRange{From: r1.To, To: r1.From}},
		"aggregate": {Query: datasource.Query{Text: `{"aggs":{"a":{"max":{"field":"x"}}}}`}, Range: r1},
		"bad kql":   {Query: datasource.Query{Text: "a:("}, Range: r1},
	} {
		if _, err := d.LogFacets(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	g := newFake(t)
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"keyword":{"type":"keyword"}}}}`}
	if _, err := open(t, g).LogFacets(t.Context(), datasource.FacetRequest{Range: r1}); !errors.Is(err, datasource.ErrNoTimeField) {
		t.Errorf("no time = %v", err)
	}
}

func TestFacetsOfAWideMappingAreTruncated(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString(`{"fields":{"@timestamp":{"date":{"type":"date"}}`)
	for i := range 25 {
		b.WriteString(`,"f` + itoa(10+i) + `":{"keyword":{"type":"keyword","aggregatable":true}}`)
	}
	b.WriteString(`}}`)
	f := newFake(t)
	f.fieldCaps = []string{b.String()}
	facets, err := open(t, f).LogFacets(t.Context(), datasource.FacetRequest{Range: r1})
	if err != nil || !facets.Truncated || len(facets.Fields) != 20 {
		t.Errorf("facets = %d %v %v", len(facets.Fields), facets.Truncated, err)
	}
}

func TestPatternsComeFromCategorizeTextOnElasticsearchOnly(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, fixture(t, "categorize.json"))
	d := open(t, f)
	from := time.UnixMilli(1793959200000).UTC()
	patterns, err := d.LogPatterns(t.Context(), datasource.PatternRequest{Query: datasource.Query{Text: "*"}, Range: datasource.TimeRange{From: from, To: from.Add(30 * time.Minute)}, Step: 10 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if len(patterns) < 2 || patterns[0].Pattern != "connection to refused after retry" || !reflect.DeepEqual(patterns[0].Samples, []datasource.PatternSample{{At: from, Count: 3}, {At: from.Add(20 * time.Minute), Count: 7}}) {
		t.Errorf("patterns = %+v", patterns)
	}
	body := f.lastSearch(t)
	if jsonOf(t, body["aggs"]) != `{"patterns":{"aggs":{"over_time":{"date_histogram":{"field":"@timestamp","fixed_interval":"10m"}}},"categorize_text":{"field":"message","max_matched_tokens":5,"similarity_threshold":70,"size":100}}}` || body["sort"] != nil {
		t.Errorf("body = %s", jsonOf(t, body))
	}
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"no license": {403, `{"error":{"type":"security_exception","reason":"current license is non-compliant for [categorize-text-agg]"}}`, datasource.ErrNotFound},
		"no agg":     {400, `{"error":{"type":"x_content_parse_exception","reason":"[1:2] Unknown aggregation type [categorize_text]"}}`, datasource.ErrNotFound},
		"denied":     {403, `{}`, datasource.ErrAuthFailed},
		"rejected":   {400, `{"error":"bad"}`, datasource.ErrInvalidQuery},
		"unreadable": {200, `{"aggregations":{"patterns":[]}}`, errUnreadable},
		"not json":   {200, `[`, errUnreadable},
	} {
		f.answer(tc.status, tc.body)
		if _, err := d.LogPatterns(t.Context(), datasource.PatternRequest{Range: r1, Step: time.Minute}); !isKind(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(200, `{"aggregations":{"patterns":{"buckets":[{"key":"","over_time":{"buckets":[]}}]}}}`)
	if got, err := d.LogPatterns(t.Context(), datasource.PatternRequest{Range: r1, Step: time.Minute}); err != nil || len(got) != 0 {
		t.Errorf("blank = %+v %v", got, err)
	}
	for name, req := range map[string]datasource.PatternRequest{
		"range":     {Range: datasource.TimeRange{From: r1.To, To: r1.From}, Step: time.Minute},
		"aggregate": {Query: datasource.Query{Text: `{"aggs":{"a":{"max":{"field":"x"}}}}`}, Range: r1, Step: time.Minute},
		"bad kql":   {Query: datasource.Query{Text: "a:("}, Range: r1, Step: time.Minute},
	} {
		if _, err := d.LogPatterns(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	tight := open(t, f, func(o *elasticsearch.Options) { o.Limits.MaxPoints = 10 })
	if _, err := tight.LogPatterns(t.Context(), datasource.PatternRequest{Range: r1, Step: time.Minute}); !errors.Is(err, datasource.ErrLimitExceeded) {
		t.Errorf("points = %v", err)
	}
	g := newFake(t)
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"date":{"type":"date"}}}}`}
	if _, err := open(t, g).LogPatterns(t.Context(), datasource.PatternRequest{Range: r1, Step: time.Minute}); err == nil || err.Error() != "invalid query: no message field in the mapping; set fields.message" {
		t.Errorf("no message = %v", err)
	}
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"keyword":{"type":"keyword"}}}}`}
	if _, err := open(t, g).LogPatterns(t.Context(), datasource.PatternRequest{Range: r1, Step: time.Minute}); !errors.Is(err, datasource.ErrNoTimeField) {
		t.Errorf("no time = %v", err)
	}

	os := newFake(t)
	if _, err := open(t, os, func(o *elasticsearch.Options) { o.Flavor = elasticsearch.OpenSearch }).LogPatterns(t.Context(), datasource.PatternRequest{Range: r1, Step: time.Minute}); !errors.Is(err, datasource.ErrNotFound) || len(os.recorded()) != 0 {
		t.Errorf("opensearch = %v", err)
	}
}

func TestVolumeCountsLevelsPerStep(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, fixture(t, "volume.json"))
	d := open(t, f, func(o *elasticsearch.Options) { o.LevelKinds = map[string]logvolume.Kind{"warn": logvolume.Error} })
	hist, err := d.LogVolume(t.Context(), datasource.VolumeRequest{Query: datasource.Query{Text: `{"runtime_mappings":{"x":{"type":"keyword"}}}`}, Range: r1, Step: 20 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	v := hist.Volume()
	want := []logvolume.Bucket{
		{Start: t0, Error: 5, Info: 4, Other: 1},
		{Start: t0.Add(20 * time.Minute), Info: 5},
		{Start: t0.Add(40 * time.Minute), Error: 3, Info: 1, Other: 4},
	}
	if v.Total != 23 || !reflect.DeepEqual(v.Buckets[:3], want) {
		t.Errorf("volume = %+v", v)
	}
	body := f.lastSearch(t)
	if got := jsonOf(t, body["aggs"].(map[string]any)["volume"].(map[string]any)["aggs"]); got != `{"level":{"terms":{"field":"log.level","size":20}}}` || body["runtime_mappings"] == nil {
		t.Errorf("body = %s", jsonOf(t, body))
	}

	f.answer(200, aggsJSON(0, `{}`))
	g := newFake(t)
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"date":{"type":"date"}},"level":{"text":{"type":"text"}}}}`}
	g.answer(200, `{"hits":{"total":{"value":0}}}`)
	hist, err = open(t, g).LogVolume(t.Context(), datasource.VolumeRequest{Range: r1, Counted: datasource.TimeRange{From: t0.Add(30 * time.Minute), To: r1.To}, Step: time.Minute})
	if err != nil || hist.Volume().Total != 0 {
		t.Fatalf("empty = %v", err)
	}
	if body := g.lastSearch(t); body["aggs"].(map[string]any)["volume"].(map[string]any)["aggs"] != nil || !strings.Contains(jsonOf(t, filters(body)[0]), `"gte":"2026-11-06T11:30:00Z"`) {
		t.Errorf("unleveled body = %s", jsonOf(t, body))
	}

	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"timed out":  {200, `{"timed_out":true}`, datasource.ErrTimeout},
		"shards":     {200, `{"_shards":{"failed":2}}`, datasource.ErrUnavailable},
		"unreadable": {200, `{"aggregations":{"volume":[]}}`, errUnreadable},
		"not json":   {200, `[`, errUnreadable},
		"upstream":   {502, `{}`, datasource.ErrUnavailable},
	} {
		f.answer(tc.status, tc.body)
		if _, err := d.LogVolume(t.Context(), datasource.VolumeRequest{Range: r1, Step: time.Minute}); !isKind(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for name, req := range map[string]datasource.VolumeRequest{
		"range":      {Range: datasource.TimeRange{From: r1.To, To: r1.From}, Step: time.Minute},
		"step":       {Range: r1, Step: 1500 * time.Millisecond},
		"small step": {Range: r1},
		"aggregate":  {Query: datasource.Query{Text: `{"aggs":{"a":{"max":{"field":"x"}}}}`}, Range: r1, Step: time.Minute},
		"bad kql":    {Query: datasource.Query{Text: "a:("}, Range: r1, Step: time.Minute},
	} {
		if _, err := d.LogVolume(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	tight := open(t, f, func(o *elasticsearch.Options) { o.Limits.MaxPoints = 10 })
	if _, err := tight.LogVolume(t.Context(), datasource.VolumeRequest{Range: r1, Step: time.Second}); !errors.Is(err, datasource.ErrLimitExceeded) {
		t.Errorf("points = %v", err)
	}
	h := newFake(t)
	h.fieldCaps = []string{`{"fields":{"@timestamp":{"keyword":{"type":"keyword"}}}}`}
	if _, err := open(t, h).LogVolume(t.Context(), datasource.VolumeRequest{Range: r1, Step: time.Minute}); !errors.Is(err, datasource.ErrNoTimeField) {
		t.Errorf("no time = %v", err)
	}
}

func TestServicesListTheServiceFieldValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, aggsJSON(0, `{"values":{"buckets":[{"key":"payments"},{"key":"cart"},{"key":7,"key_as_string":"seven"}]}}`))
	d := open(t, f)
	list, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if list.Signal != telemetry.Logs || list.Field != "service.name" || !reflect.DeepEqual(list.Values, []string{"cart", "payments"}) {
		t.Errorf("list = %+v", list)
	}
	if got := jsonOf(t, f.lastSearch(t)); got != `{"aggs":{"values":{"terms":{"field":"service.name","size":2}}},"query":{"range":{"@timestamp":{"format":"epoch_millis","gte":`+itoa(int(r1.From.UnixMilli()))+`,"lte":`+itoa(int(r1.To.UnixMilli()))+`}}},"size":0,"track_total_hits":false}` {
		t.Errorf("body = %s", got)
	}
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Traces, Range: r1}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("traces = %v", err)
	}
	f.answer(200, `{"aggregations":[]}`)
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1}); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}

	g := newFake(t)
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"date":{"type":"date"}}}}`}
	if list, err := open(t, g).Services(t.Context(), datasource.ServiceRequest{Range: r1}); err != nil || list.Field != "" || list.Values == nil || len(list.Values) != 0 {
		t.Errorf("no service field = %+v %v", list, err)
	}
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"date":{"type":"date"}},"app":{"text":{"type":"text"}}}}`}
	if _, err := open(t, g).Services(t.Context(), datasource.ServiceRequest{Range: r1}); err == nil || err.Error() != "invalid query: field app is text and has no keyword subfield; values cannot be listed" {
		t.Errorf("text service = %v", err)
	}
	g.fieldCaps = []string{`{"fields":{"@timestamp":{"keyword":{"type":"keyword"}}}}`}
	if _, err := open(t, g).Services(t.Context(), datasource.ServiceRequest{Range: r1}); !errors.Is(err, datasource.ErrNoTimeField) {
		t.Errorf("no time = %v", err)
	}
	h := newFake(t)
	h.fieldCaps = []string{`[`}
	if _, err := open(t, h).Services(t.Context(), datasource.ServiceRequest{Range: r1}); !unreadable(err) {
		t.Errorf("no mapping = %v", err)
	}
}
