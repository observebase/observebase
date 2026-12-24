package elasticsearch_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
	"github.com/observebase/observebase/pkg/telemetry"
)

const (
	traceA    = "0af7651916cd43dd8448eb211c80319c"
	spanCaps  = `{"fields":{"startTimeMillis":{"date":{"type":"date","aggregatable":true}},"process.serviceName":{"keyword":{"type":"keyword","aggregatable":true}},"operationName":{"keyword":{"type":"keyword","aggregatable":true}},"traceID":{"keyword":{"type":"keyword","aggregatable":true}},"duration":{"long":{"type":"long","aggregatable":true}}}}`
	traceSecs = 1795752613
)

var traceRange = datasource.TimeRange{From: time.Unix(traceSecs-60, 0).UTC(), To: time.Unix(traceSecs+60, 0).UTC()}

func jaegerSpans(t *testing.T) []json.RawMessage {
	t.Helper()
	var spans []json.RawMessage
	if err := json.Unmarshal([]byte(fixture(t, "jaeger_spans.json")), &spans); err != nil {
		t.Fatal(err)
	}
	return spans
}

func spanHits(total int, timedOut bool, spans ...json.RawMessage) string {
	hits := make([]string, len(spans))
	for i, s := range spans {
		hits[i] = `{"_source":` + string(s) + `,"sort":[` + itoa(i) + `,"s` + itoa(i) + `"]}`
	}
	out, _ := json.Marshal(timedOut)
	return `{"timed_out":` + string(out) + `,"hits":{"total":{"value":` + itoa(total) + `},"hits":[` + strings.Join(hits, ",") + `]}}`
}

func openSpans(t *testing.T, f *fakeES) *elasticsearch.SpanIndex {
	t.Helper()
	f.fieldCaps = []string{spanCaps}
	ds, err := elasticsearch.Open(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: f.URL, Index: "jaeger-span-*", Spans: elasticsearch.SpansJaeger})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := ds.(*elasticsearch.SpanIndex)
	if !ok {
		t.Fatalf("open = %T", ds)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenBuildsASpanIndexOnlyForJaegerSpans(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	plain, err := elasticsearch.Open(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: f.URL, Index: "logs"})
	if _, ok := plain.(*elasticsearch.Datasource); err != nil || !ok {
		t.Errorf("plain = %T %v", plain, err)
	}
	if _, err := elasticsearch.Open(elasticsearch.Options{Flavor: "x", URL: f.URL, Index: "logs"}); err == nil {
		t.Error("a bad flavor opened")
	}
	s := openSpans(t, f)
	if pattern, field := s.Index(); s.SpanFormat() != "jaeger" || !reflect.DeepEqual(s.Signals(), []string{telemetry.Traces}) || pattern != "jaeger-span-*" || field != elasticsearch.JaegerTimeField {
		t.Errorf("span index = %s %v %s %s", s.SpanFormat(), s.Signals(), pattern, field)
	}
	if _, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: f.URL, Index: "s", Spans: "zipkin"}); err == nil || err.Error() != "elasticsearch: spans must be jaeger" {
		t.Errorf("format = %v", err)
	}
	if _, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: f.URL, Index: "s", Spans: "jaeger", TimeField: "@timestamp"}); err == nil || err.Error() != "elasticsearch: an index of Jaeger spans uses the time field startTimeMillis" {
		t.Errorf("time field = %v", err)
	}
	if _, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: f.URL, Index: "s", Spans: "jaeger", TimeField: "startTimeMillis"}); err != nil {
		t.Errorf("named time field = %v", err)
	}
	if _, err := s.TraceLogs(t.Context(), datasource.TraceLogsRequest{}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("trace logs = %v", err)
	}
}

func TestASpanIndexListsTheServicesOfItsSpans(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	s := openSpans(t, f)
	f.answer(200, aggsJSON(0, `{"values":{"buckets":[{"key":"frontend"},{"key":"cart"}]}}`))
	list, err := s.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Traces, Range: traceRange, Limit: 10})
	if err != nil || !reflect.DeepEqual(list, datasource.ServiceList{Signal: telemetry.Traces, Field: "process.serviceName", Values: []string{"cart", "frontend"}}) {
		t.Errorf("list = %+v %v", list, err)
	}
	if !strings.Contains(jsonOf(t, f.lastSearch(t)["query"]), `"startTimeMillis"`) {
		t.Errorf("body = %s", jsonOf(t, f.lastSearch(t)))
	}
	if _, err := s.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Logs}); err == nil || err.Error() != "invalid query: an index of Jaeger spans holds traces, not logs" {
		t.Errorf("logs = %v", err)
	}
	f.answer(500, `{}`)
	if _, err := s.Services(t.Context(), datasource.ServiceRequest{}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}
}

func TestATraceIsReadAsOneFrameOfSpans(t *testing.T) {
	t.Parallel()
	spans := jaegerSpans(t)
	f := newFake(t)
	s := openSpans(t, f)
	f.answer(200, spanHits(4, false, spans[3], spans[1], spans[0], spans[2]))
	frame, err := s.Trace(t.Context(), traceA, traceRange, 10)
	if err != nil {
		t.Fatal(err)
	}
	col := map[string][]any{}
	for _, field := range frame.Fields {
		col[field.Name] = field.Values
	}
	if len(frame.Fields) != 14 || !reflect.DeepEqual(col["SpanId"], []any{"b7ad6b7169203331", "c7ad6b7169203332", "e7ad6b7169203333", "f7ad6b7169203334"}) {
		t.Fatalf("frame = %s", jsonOf(t, frame))
	}
	checks := map[string][]any{
		"TraceId":       {traceA, traceA, traceA, traceA},
		"ParentSpanId":  {"", "b7ad6b7169203331", "c7ad6b7169203332", "e7ad6b7169203333"},
		"ServiceName":   {"frontend", "frontend", "cart", "cart"},
		"StartTime":     {time.UnixMicro(1795752613000000).UTC(), time.UnixMicro(1795752613010000).UTC(), time.UnixMicro(1795752613020000).UTC(), time.UnixMicro(1795752613030000).UTC()},
		"Duration":      {int64(250 * time.Millisecond), int64(230 * time.Millisecond), int64(210 * time.Millisecond), int64(190 * time.Millisecond)},
		"StatusCode":    {"Error", "Error", "Error", col["StatusCode"][3]},
		"StatusMessage": {"upstream failed", "", col["StatusMessage"][2], ""},
		"SpanKind":      {"Server", "Client", "Server", "Client"},
	}
	for name, want := range checks {
		if !reflect.DeepEqual(col[name], want) {
			t.Errorf("%s = %v, want %v", name, col[name], want)
		}
	}
	if attrs := col["SpanAttributes"][0]; attrs != `{"http.request.method":"GET","http.response.status_code":500,"http.route":"/api/cart","otel.scope.name":"test"}` {
		t.Errorf("attributes = %v", attrs)
	}
	if resource := col["ResourceAttributes"][0]; resource != `{"host.name":"fe-1","service.name":"frontend"}` {
		t.Errorf("resource = %v", resource)
	}
	if links := col["SpanLinks"][1].(string); !strings.Contains(links, "1af7651916cd43dd8448eb211c80319c") || !strings.Contains(links, "d7ad6b7169203339") {
		t.Errorf("links = %v", links)
	}
	if events := col["SpanEvents"][2].(string); !strings.Contains(events, "exception") || !strings.Contains(events, "redis timeout") || col["SpanEvents"][0] != "[]" {
		t.Errorf("events = %v", col["SpanEvents"])
	}
	if frame.Meta == nil || frame.Meta.Truncated || frame.Meta.Partial || frame.Meta.Bytes == 0 {
		t.Errorf("meta = %+v", frame.Meta)
	}
	body := f.lastSearch(t)
	if got := jsonOf(t, body["query"]); !strings.Contains(got, `{"terms":{"traceID":["`+traceA+`","`+traceA[1:]+`"]}}`) || !strings.Contains(got, `"startTimeMillis"`) {
		t.Errorf("query = %s", got)
	}
	if body["size"] != 11.0 || body["track_total_hits"] != true || jsonOf(t, body["sort"]) != `[{"startTime":{"order":"asc"}},{"spanID":{"order":"asc"}}]` || body["_source"] != nil {
		t.Errorf("body = %s", jsonOf(t, body))
	}
}

func TestATraceIDIsLookedUpInEveryStoredForm(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	s := openSpans(t, f)
	f.answer(200, spanHits(1, true, json.RawMessage(`{"traceID":"A4567890ABCDEF","spanID":"1","parentSpanID":"2","startTime":1,"duration":-5,"tag":{"otel@status_code":"ok"},"references":[{"refType":"CHILD_OF","spanID":"3"},{"refType":"FOLLOWS_FROM","traceID":"A4567890ABCDEF","spanID":"2"},{"refType":"FOLLOWS_FROM"}]}`)))
	frame, err := s.Trace(t.Context(), "000000000000000000a4567890abcdef", traceRange, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOf(t, f.lastSearch(t)["query"]); !strings.Contains(got, `{"terms":{"traceID":["000000000000000000a4567890abcdef","a4567890abcdef","00a4567890abcdef"]}}`) {
		t.Errorf("query = %s", got)
	}
	row := map[string]any{}
	for _, field := range frame.Fields {
		row[field.Name] = field.Values[0]
	}
	want := map[string]any{"TraceId": "00a4567890abcdef", "SpanId": "0000000000000001", "ParentSpanId": "0000000000000002", "Duration": int64(0), "StatusCode": "Ok"}
	for name, value := range want {
		if row[name] != value {
			t.Errorf("%s = %v, want %v", name, row[name], value)
		}
	}
	if links := row["SpanLinks"].(string); !strings.Contains(links, "0000000000000003") || strings.Count(links, "span_id") != 1 {
		t.Errorf("links = %s", links)
	}
	if !frame.Meta.Partial {
		t.Errorf("meta = %+v", frame.Meta)
	}
}

func TestATraceReadStopsAtTheSpanLimit(t *testing.T) {
	t.Parallel()
	spans := jaegerSpans(t)
	f := newFake(t)
	s := openSpans(t, f)
	f.answer(200, spanHits(4, false, spans[:3]...))
	frame, err := s.Trace(t.Context(), traceA, traceRange, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Fields[0].Values) != 2 || !frame.Meta.Truncated || frame.Meta.RowsTotal != 4 {
		t.Errorf("frame = %s", jsonOf(t, frame))
	}
	for name, tc := range map[string]struct {
		id     string
		r      datasource.TimeRange
		status int
		body   string
		want   error
	}{
		"bad id":     {"xyz", traceRange, 200, "", datasource.ErrInvalidQuery},
		"range":      {traceA, datasource.TimeRange{From: traceRange.To, To: traceRange.From}, 200, "", datasource.ErrInvalidQuery},
		"not found":  {traceA, traceRange, 200, spanHits(0, false), datasource.ErrNotFound},
		"unreadable": {traceA, traceRange, 200, `[`, errUnreadable},
		"no span id": {traceA, traceRange, 200, spanHits(1, false, json.RawMessage(`{"traceID":"a"}`)), errUnreadable},
		"upstream":   {traceA, traceRange, 503, `{}`, datasource.ErrUnavailable},
	} {
		f.answer(tc.status, tc.body)
		if _, err := s.Trace(t.Context(), tc.id, tc.r, 5); !isKind(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestTraceAttributesListThePairsOfEachFoundTrace(t *testing.T) {
	t.Parallel()
	spans := jaegerSpans(t)
	f := newFake(t)
	s := openSpans(t, f)
	f.mu.Lock()
	f.search = func(body map[string]any) reply {
		if strings.Contains(jsonOf(t, body["query"]), traceA) {
			return reply{200, spanHits(4, false, spans...)}
		}
		return reply{200, spanHits(0, false)}
	}
	f.mu.Unlock()
	sets, err := s.TraceAttributes(t.Context(), datasource.TraceAttributesRequest{IDs: []string{"4bf92f3577b34da6a3ce929d0e0e4736", traceA}, Range: traceRange})
	if err != nil || len(sets) != 1 || sets[0].ID != traceA {
		t.Fatalf("sets = %+v %v", sets, err)
	}
	for _, pair := range []datasource.TraceAttribute{{Key: "kind", Value: "Server"}, {Key: "name", Value: "HGET"}, {Key: "status", Value: "Error"}, {Key: "resource.host.name", Value: "fe-1"}, {Key: "resource.service.name", Value: "cart"}, {Key: "span.app.retries", Value: "3"}, {Key: "span.http.response.status_code", Value: "500"}} {
		if !slices.Contains(sets[0].Attributes, pair) {
			t.Errorf("missing %+v in %+v", pair, sets[0].Attributes)
		}
	}
	if !slices.IsSortedFunc(sets[0].Attributes, func(a, b datasource.TraceAttribute) int {
		return strings.Compare(a.Key+"\x00"+a.Value, b.Key+"\x00"+b.Value)
	}) {
		t.Error("pairs are not sorted")
	}
	if size := f.lastSearch(t)["size"]; size != 2000.0 {
		t.Errorf("size = %v", size)
	}

	f.answer(503, `{}`)
	if _, err := s.TraceAttributes(t.Context(), datasource.TraceAttributesRequest{IDs: []string{traceA}, Range: traceRange, MaxSpans: 3}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}
	ctx, cancel := contextCancelled(t)
	defer cancel()
	if _, err := s.TraceAttributes(ctx, datasource.TraceAttributesRequest{IDs: []string{traceA, traceA}, Range: traceRange}); err == nil {
		t.Error("a cancelled read succeeded")
	}
}

func TestListingTracesMatchesEveryConditionAndReadsTheirRoots(t *testing.T) {
	t.Parallel()
	spans := jaegerSpans(t)
	f := newFake(t)
	s := openSpans(t, f)
	every := `"c0":{"doc_count":1},"c1":{"doc_count":2},"c2":{"doc_count":1},"c3":{"doc_count":1},"c4":{"doc_count":1}`
	buckets := `{"traces":{"sum_other_doc_count":0,"buckets":[` +
		`{"key":"` + traceA + `","start":{"value":1795752613000000},"longest":{"value":250000},` + every + `},` +
		`{"key":"abc","start":{"value":1795752614000000},"longest":{"value":1000},"c0":{"doc_count":1},"c1":{"doc_count":1},"c2":{"doc_count":1},"c3":{"doc_count":0},"c4":{"doc_count":1}},` +
		`{"key":"1234","start":{"value":1795752615000000},"longest":{"value":null},` + every + `}]}}`
	f.mu.Lock()
	f.search = func(body map[string]any) reply {
		if body["aggs"] != nil {
			return reply{200, aggsJSON(0, buckets)}
		}
		return reply{200, spanHits(2, false, spans[0], spans[0])}
	}
	f.mu.Unlock()
	req := datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "frontend", Operation: "GET /api/cart", Route: "GET /api/cart"}, Range: traceRange, Errors: true, MinDuration: 1500 * time.Microsecond}
	list, err := s.ListTraces(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	want := datasource.TraceList{Complete: true, Traces: []datasource.TraceSummary{
		{ID: "0000000000001234", Start: time.UnixMicro(1795752615000000).UTC()},
		{ID: traceA, RootService: "frontend", Route: "GET /api/cart", Start: time.UnixMicro(1795752613000000).UTC(), Duration: 250 * time.Millisecond},
	}}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("list = %+v", list)
	}
	searches := f.searches()
	agg := searches[0]["aggs"].(map[string]any)["traces"].(map[string]any)
	if got := jsonOf(t, agg["terms"]); got != `{"field":"traceID","order":{"start":"desc"},"size":8000}` {
		t.Errorf("terms = %s", got)
	}
	sub := agg["aggs"].(map[string]any)
	if len(sub) != 7 || jsonOf(t, sub["c4"]) != `{"filter":{"range":{"duration":{"gte":1500}}}}` || !strings.Contains(jsonOf(t, sub["c3"]), `"tag.otel@status_code":"ERROR"`) {
		t.Errorf("sub aggs = %s", jsonOf(t, sub))
	}
	if got := jsonOf(t, searches[1]["query"]); !strings.Contains(got, `{"terms":{"traceID":["`+traceA+`","1234"]}}`) || !strings.Contains(got, `"references.refType":"CHILD_OF"`) || searches[1]["size"] != 4.0 {
		t.Errorf("roots = %s", jsonOf(t, searches[1]))
	}

	list, err = s.ListTraces(t.Context(), datasource.TraceListRequest{Range: traceRange, Limit: 1, Filter: datasource.TraceFilter{Service: "frontend"}})
	if err != nil || len(list.Traces) != 1 || list.Complete {
		t.Errorf("limited = %+v %v", list, err)
	}
	last := f.searches()[2]
	if got := jsonOf(t, last["aggs"].(map[string]any)["traces"]); !strings.Contains(got, `"size":2`) || strings.Contains(got, `"c0"`) || !strings.Contains(jsonOf(t, last["query"]), `{"term":{"process.serviceName":"frontend"}}`) {
		t.Errorf("one condition = %s", jsonOf(t, last))
	}

	f.answer(200, aggsJSON(0, `{"traces":{"buckets":[]}}`))
	list, err = s.ListTraces(t.Context(), datasource.TraceListRequest{Range: traceRange})
	if err != nil || !list.Complete || len(list.Traces) != 0 || list.Traces == nil {
		t.Errorf("empty = %+v %v", list, err)
	}
	if got := jsonOf(t, f.lastSearch(t)); !strings.Contains(got, `"size":2001`) || strings.Contains(got, `"term"`) {
		t.Errorf("no condition = %s", got)
	}
}

func TestListingTracesReportsUnreadableAnswers(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	s := openSpans(t, f)
	candidates := aggsJSON(0, `{"traces":{"buckets":[{"key":"`+traceA+`","start":{"value":1}}]}}`)
	for name, tc := range map[string]struct {
		candidates, roots reply
		want              error
	}{
		"candidates":     {reply{200, `[`}, reply{}, errUnreadable},
		"bucket":         {reply{200, aggsJSON(0, `{"traces":{"buckets":[5]}}`)}, reply{}, errUnreadable},
		"upstream":       {reply{502, `{}`}, reply{}, datasource.ErrUnavailable},
		"roots":          {reply{200, candidates}, reply{200, `[`}, errUnreadable},
		"root key":       {reply{200, candidates}, reply{200, spanHits(1, false, json.RawMessage(`[]`))}, errUnreadable},
		"root span":      {reply{200, candidates}, reply{200, spanHits(1, false, json.RawMessage(`{"traceID":"x"}`))}, errUnreadable},
		"roots upstream": {reply{200, candidates}, reply{429, `{}`}, datasource.ErrUnavailable},
	} {
		f.mu.Lock()
		f.search = func(body map[string]any) reply {
			if body["aggs"] != nil {
				return tc.candidates
			}
			return tc.roots
		}
		f.mu.Unlock()
		if _, err := s.ListTraces(t.Context(), datasource.TraceListRequest{Range: traceRange}); !isKind(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(200, aggsJSON(0, `{"traces":{"buckets":[{"key":"`+traceA+`","start":{"value":1}}]}}`))
	f.mu.Lock()
	f.search = func(body map[string]any) reply {
		if body["aggs"] != nil {
			return reply{200, candidates}
		}
		return reply{200, spanHits(0, true)}
	}
	f.mu.Unlock()
	if list, err := s.ListTraces(t.Context(), datasource.TraceListRequest{Range: traceRange}); err != nil || list.Complete {
		t.Errorf("partial roots = %+v %v", list, err)
	}
	if _, err := s.ListTraces(t.Context(), datasource.TraceListRequest{Range: datasource.TimeRange{From: traceRange.To, To: traceRange.From}}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("range = %v", err)
	}
}

func TestTraceStatsFoldSpanCountsErrorsAndQuantiles(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	s := openSpans(t, f)
	from := time.Unix(traceSecs, 0).UTC()
	ms := func(d time.Duration) string { return itoa(int(from.Add(d).UnixMilli())) }
	f.answer(200, `{"_shards":{"failed":1},"aggregations":{"time":{"buckets":[`+
		`{"key":`+ms(0)+`,"doc_count":4,"errors":{"doc_count":1},"q":{"values":{"50.0":1000,"95.0":2500,"99.0":null}}},`+
		`{"key":`+ms(-time.Minute)+`,"doc_count":9},`+
		`{"key":`+ms(time.Minute)+`,"doc_count":0},`+
		`{"key":`+ms(2*time.Minute)+`,"doc_count":2,"errors":{"doc_count":2},"q":{"values":{"50.0":null}}}]},`+
		`"hist":{"buckets":[{"key":"0","doc_count":0},{"key":"10","doc_count":3},{"key":"x","doc_count":1}]}}}`)
	stats, err := s.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "process.serviceName: cart", Range: datasource.TimeRange{From: from, To: from.Add(150 * time.Second)}, Step: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Spans != 6 || stats.Errors != 3 || !stats.Partial || len(stats.Buckets) != 3 || stats.Note == "" || !reflect.DeepEqual(stats.Histogram, []datasource.DurationBucket{{LeMS: 1.024, Count: 3}}) {
		t.Errorf("stats = %+v", stats)
	}
	first := stats.Buckets[0]
	if first.Start != from || first.Spans != 4 || *first.P50 != 1 || *first.P95 != 2.5 || first.P99 != nil || stats.Buckets[1].Spans != 0 || stats.Buckets[2].P50 != nil {
		t.Errorf("buckets = %+v", stats.Buckets)
	}
	body := f.lastSearch(t)
	if got := jsonOf(t, body["query"]); !strings.Contains(got, `"process.serviceName":"cart"`) {
		t.Errorf("query = %s", got)
	}
	aggs := body["aggs"].(map[string]any)
	if hist := aggs["time"].(map[string]any)["date_histogram"]; jsonOf(t, hist) != `{"field":"startTimeMillis","fixed_interval":"60000ms","min_doc_count":1}` {
		t.Errorf("histogram = %s", jsonOf(t, hist))
	}
	if ranges := aggs["hist"].(map[string]any)["range"].(map[string]any)["ranges"].([]any); len(ranges) != 41 || jsonOf(t, ranges[0]) != `{"key":"0","to":2}` || jsonOf(t, ranges[40]) != `{"from":549755813889,"key":"40"}` {
		t.Errorf("ranges = %s", jsonOf(t, ranges))
	}

	f.answer(200, `{}`)
	stats, err = s.TraceStats(t.Context(), datasource.TraceStatsRequest{Range: datasource.TimeRange{From: from, To: from.Add(time.Millisecond)}, Step: time.Millisecond})
	if err != nil || len(stats.Buckets) != 1 || stats.Note != "" || stats.Histogram == nil || jsonOf(t, filtersOfSpans(f.lastSearch(t))[1]) != `{"match_all":{}}` {
		t.Errorf("empty = %+v %v", stats, err)
	}
	for name, tc := range map[string]struct {
		req  datasource.TraceStatsRequest
		resp reply
		want error
	}{
		"step":       {datasource.TraceStatsRequest{Range: traceRange}, reply{200, `{}`}, datasource.ErrInvalidQuery},
		"range":      {datasource.TraceStatsRequest{Range: datasource.TimeRange{From: traceRange.To, To: traceRange.From}, Step: time.Second}, reply{200, `{}`}, datasource.ErrInvalidQuery},
		"dsl":        {datasource.TraceStatsRequest{Query: `{"size":1}`, Range: traceRange, Step: time.Second}, reply{200, `{}`}, datasource.ErrInvalidQuery},
		"kql":        {datasource.TraceStatsRequest{Query: `a:(`, Range: traceRange, Step: time.Second}, reply{200, `{}`}, datasource.ErrInvalidQuery},
		"unreadable": {datasource.TraceStatsRequest{Range: traceRange, Step: time.Second}, reply{200, `[`}, errUnreadable},
		"upstream":   {datasource.TraceStatsRequest{Range: traceRange, Step: time.Second}, reply{500, `{}`}, datasource.ErrUnavailable},
	} {
		f.answer(tc.resp.status, tc.resp.body)
		if _, err := s.TraceStats(t.Context(), tc.req); !isKind(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := s.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: `{"size":1}`, Range: traceRange, Step: time.Second}); err == nil || !strings.Contains(err.Error(), "a Query DSL body may hold only query") {
		t.Errorf("dsl hint = %v", err)
	}
	g := newFake(t)
	gs := openSpans(t, g)
	g.mu.Lock()
	g.fieldCaps = []string{`[`}
	g.mu.Unlock()
	if _, err := gs.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "a: b", Range: traceRange, Step: time.Second}); !unreadable(err) {
		t.Errorf("no mapping = %v", err)
	}
}

func filtersOfSpans(body map[string]any) []any {
	return body["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
}

func TestTraceDurationsGroupSpansAndPageThroughThem(t *testing.T) {
	t.Parallel()
	spans := jaegerSpans(t)
	f := newFake(t)
	s := openSpans(t, f)
	small := json.RawMessage(`{"spanID":"1","duration":1000,"operationName":"op","process":{"serviceName":"x"}}`)
	page := make([]json.RawMessage, 5000)
	for i := range page {
		page[i] = small
	}
	f.mu.Lock()
	f.search = func(body map[string]any) reply {
		if body["search_after"] == nil {
			return reply{200, spanHits(5002, false, page...)}
		}
		return reply{200, spanHits(0, false, spans[0], spans[2])}
	}
	f.mu.Unlock()
	out, err := s.TraceDurations(t.Context(), datasource.TraceDurationRequest{GroupBy: "service", Range: traceRange})
	if err != nil {
		t.Fatal(err)
	}
	if out.Window.Spans != 5002 || out.Window.Errors != 2 || !out.Exact || len(out.Groups) != 3 {
		t.Errorf("durations = %+v", out)
	}
	searches := f.searches()
	if len(searches) != 2 || searches[0]["size"] != 5000.0 || searches[0]["track_total_hits"] != true || searches[1]["track_total_hits"] != false || jsonOf(t, searches[1]["search_after"]) != `[4999,"s4999"]` || jsonOf(t, searches[0]["_source"]) != `["duration","spanID","operationName","process.serviceName","tags","tag","process"]` {
		t.Errorf("searches = %d %v %v", len(searches), searches[0]["size"], searches[1]["search_after"])
	}

	groups := map[string][]string{
		"span.app.retries":   {"3"},
		"resource.host.name": {"fe-1"},
		"name":               {"GET /api/cart", "oteldemo.CartService/GetCart", "HGET"},
		"kind":               {"Server", "Client"},
		"status":             {"Error", "Ok"},
		"statusMessage":      {"upstream failed"},
		"operationName":      {"GET /api/cart"},
	}
	f.answer(200, spanHits(4, true, spans...))
	for groupBy, values := range groups {
		out, err := s.TraceDurations(t.Context(), datasource.TraceDurationRequest{GroupBy: groupBy, Range: traceRange, MaxSpans: 4, Query: "operationName: x"})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, g := range out.Groups {
			got = append(got, g.Value)
		}
		for _, v := range values {
			if !slices.Contains(got, v) {
				t.Errorf("%s groups = %v, missing %s", groupBy, got, v)
			}
		}
		if out.Exact {
			t.Errorf("%s: a timed out scan is exact", groupBy)
		}
	}
	if out, err := s.TraceDurations(t.Context(), datasource.TraceDurationRequest{Range: traceRange}); err != nil || out.Groups != nil || out.Window.Spans != 4 {
		t.Errorf("ungrouped = %+v %v", out, err)
	}

	for name, req := range map[string]datasource.TraceDurationRequest{
		"scope":     {GroupBy: "trace.id", Range: traceRange},
		"bare":      {GroupBy: "span.", Range: traceRange},
		"long":      {GroupBy: "span." + strings.Repeat("k", 129), Range: traceRange},
		"no dot":    {GroupBy: "everything", Range: traceRange},
		"range":     {Range: datasource.TimeRange{From: traceRange.To, To: traceRange.From}},
		"bad query": {Query: "a:(", Range: traceRange},
	} {
		if _, err := s.TraceDurations(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(200, spanHits(1, false, json.RawMessage(`{"traceID":"x"}`)))
	if _, err := s.TraceDurations(t.Context(), datasource.TraceDurationRequest{Range: traceRange}); !unreadable(err) {
		t.Errorf("bad span = %v", err)
	}
	f.answer(500, `{}`)
	if _, err := s.TraceDurations(t.Context(), datasource.TraceDurationRequest{Range: traceRange}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}
}
