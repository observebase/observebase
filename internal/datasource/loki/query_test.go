package loki_test

import (
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

func TestALogQueryReadsTheNewestLinesPerStream(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(rangePath, 200, streams(
		streamJSON(`{"app":"shop","level":"error"}`, entry{t0.Add(2 * time.Second), "payment failed"}, entry{t0.Add(time.Second), "retrying"}),
		streamJSON(`{"app":"cart"}`, entry{t0.Add(3 * time.Second), "added item"}),
	))
	d := open(t, f)
	var mu sync.Mutex
	var expanded string
	q := datasource.Query{
		Text:       `{app=~"$app"} |= "pay"`,
		Variables:  []datasource.Variable{{Name: "app", Values: []string{"shop", "cart"}}},
		Limits:     datasource.Limits{MaxRows: 3},
		OnExpanded: func(text string) { mu.Lock(); expanded = text; mu.Unlock() },
	}
	frames, err := d.QueryRange(t.Context(), q, r1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	params := f.last(t, rangePath).Params
	mu.Lock()
	sent := expanded
	mu.Unlock()
	want := url.Values{"query": {sent}, "start": {"2026-11-06T11:00:00Z"}, "end": {"2026-11-06T12:00:00Z"}, "limit": {"3"}, "direction": {"backward"}}
	if !reflect.DeepEqual(params, want) || sent == q.Text {
		t.Errorf("params = %v, expanded %q", params, sent)
	}
	if len(frames) != 2 || frames[0].Labels["app"] != "cart" || frames[1].Labels["app"] != "shop" {
		t.Fatalf("frames = %+v", frames)
	}
	if frames[0].Meta == nil || !frames[0].Meta.Truncated {
		t.Errorf("three lines at a limit of three read as complete: %+v", frames[0].Meta)
	}
	shop := frames[1]
	if !reflect.DeepEqual(column(t, shop, "Body"), []any{"payment failed", "retrying"}) || !reflect.DeepEqual(column(t, shop, "level"), []any{"error", "error"}) {
		t.Errorf("shop = %+v", shop.Fields)
	}
	if !reflect.DeepEqual(column(t, shop, "Time"), []any{t0.Add(2 * time.Second), t0.Add(time.Second)}) || hasColumn(frames[0], "level") {
		t.Errorf("times = %+v", shop.Fields)
	}

	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: `{app="shop"}`}, r1); err != nil {
		t.Fatal(err)
	}
	if limit := f.last(t, rangePath).Params.Get("limit"); limit != "5000" {
		t.Errorf("the line limit = %s, want the cap", limit)
	}
}

func TestUnreadableStreamsAreRefused(t *testing.T) {
	t.Parallel()
	for name, result := range map[string]string{
		"short entry":  `[{"stream":{},"values":[["1"]]}]`,
		"numeric time": `[{"stream":{},"values":[[1,"x"]]}]`,
		"bad time":     `[{"stream":{},"values":[["x","x"]]}]`,
		"not an array": `{"stream":{}}`,
		"bad stream":   `[1]`,
		"cut short":    `[{"stream":{},"values":[]}`,
		"string":       `"x"`,
	} {
		f := newFake(t)
		f.answer(rangePath, 200, ok(`{"resultType":"streams","result":`+result+`}`))
		d := open(t, f)
		if _, err := d.QueryRange(t.Context(), datasource.Query{Text: `{app="x"}`}, r1, time.Minute); !unreadable(err) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f := newFake(t)
	f.answer(rangePath, 200, ok(`{"resultType":"streams","result":null}`))
	if frames, err := open(t, f).QueryRange(t.Context(), datasource.Query{Text: `{app="x"}`}, r1, time.Minute); err != nil || len(frames) != 0 {
		t.Errorf("null = %+v, %v", frames, err)
	}
	f.answer(rangePath, 200, ok(`[]`))
	if _, err := open(t, f).QueryRange(t.Context(), datasource.Query{Text: `{app="x"}`}, r1, time.Minute); !unreadable(err) {
		t.Errorf("data = %v", err)
	}
}

func TestAMetricQueryAsksForStepsAndReadsSeries(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(rangePath, 200, matrix(
		`{"metric":{"level":"warn"},"values":[[1793962800,"1"],[1793962860.5,"x"]]}`,
		`{"metric":{},"values":[[1793962800,"7"]]}`,
		`{"metric":{"level":"error"},"values":[[1793962800,"2"]]}`,
	))
	d := open(t, f)
	frames, err := d.QueryRange(t.Context(), datasource.Query{Text: `sum by (level) (count_over_time({app="shop"}[$__interval]))`}, r1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	params := f.last(t, rangePath).Params
	if params.Get("query") != `sum by (level) (count_over_time({app="shop"}[60s]))` || params.Get("step") != "60" || params.Get("start") != "2026-11-06T11:00:00Z" || params.Has("limit") {
		t.Errorf("params = %v", params)
	}
	if len(frames) != 3 || frames[0].Labels != nil || frames[1].Labels["level"] != "error" || frames[2].Labels["level"] != "warn" {
		t.Fatalf("frames = %+v", frames)
	}
	if got := column(t, frames[2], "Value"); !reflect.DeepEqual(got, []any{1.0, nil}) {
		t.Errorf("values = %v", got)
	}
	if got := column(t, frames[2], "Time"); !reflect.DeepEqual(got, []any{t0, t0.Add(60500 * time.Millisecond)}) {
		t.Errorf("times = %v", got)
	}

	f.answer(queryPath, 200, ok(`{"resultType":"vector","result":[{"metric":{"app":"shop"},"value":[1793966400,"12"]}]}`))
	frames, err = d.QueryInstant(t.Context(), datasource.Query{Text: `sum by (app) (count_over_time({app="shop"}[1h]))`}, r1)
	if err != nil || len(frames) != 1 || !reflect.DeepEqual(column(t, frames[0], "Value"), []any{12.0}) {
		t.Errorf("instant = %+v, %v", frames, err)
	}
	if params := f.last(t, queryPath).Params; params.Get("time") != "2026-11-06T12:00:00Z" || params.Has("start") {
		t.Errorf("instant params = %v", params)
	}
}

func TestAMetricQueryStopsAtItsLimits(t *testing.T) {
	t.Parallel()
	metric := `count_over_time({app="shop"}[1m])`
	for name, tc := range map[string]struct {
		q    datasource.Query
		r    datasource.TimeRange
		step time.Duration
		body string
		kind error
		text string
	}{
		"tiny step":   {datasource.Query{Text: metric}, r1, time.Microsecond, "", datasource.ErrInvalidQuery, "invalid query: step must be at least 1ms"},
		"no range":    {datasource.Query{Text: metric}, datasource.TimeRange{}, time.Minute, "", datasource.ErrInvalidQuery, "invalid query: time range requires from and to"},
		"many steps":  {datasource.Query{Text: metric}, r1, 100 * time.Millisecond, "", datasource.ErrLimitExceeded, "query limit exceeded: step too small: 36000 steps, max 11000"},
		"many points": {datasource.Query{Text: metric, Limits: datasource.Limits{MaxPoints: 10}}, r1, time.Minute, "", datasource.ErrLimitExceeded, "query limit exceeded: step too small: 61 points per series, max points is 10"},
		"bad macro":   {datasource.Query{Text: "${"}, r1, time.Minute, "", datasource.ErrInvalidQuery, ""},
		"series":      {datasource.Query{Text: metric, Limits: datasource.Limits{MaxSeries: 1}}, r1, time.Minute, matrix(`{"metric":{"a":"1"},"values":[]}`, `{"metric":{"a":"2"},"values":[]}`), datasource.ErrLimitExceeded, "query limit exceeded: series limit exceeded: more than 1 series"},
		"points":      {datasource.Query{Text: metric, Limits: datasource.Limits{MaxPoints: 70}}, r1, time.Minute, matrix(`{"metric":{},"values":[` + points(71) + `]}`), datasource.ErrLimitExceeded, "query limit exceeded: points limit exceeded: more than 70 points"},
		"result type": {datasource.Query{Text: metric}, r1, time.Minute, ok(`{"resultType":"scalar","result":[1,"1"]}`), datasource.ErrUnavailable, `datasource unavailable: upstream returned unsupported result type "scalar"`},
		"bad sample":  {datasource.Query{Text: metric}, r1, time.Minute, matrix(`{"metric":{},"values":[["x","1"]]}`), errUnreadable, ""},
	} {
		f := newFake(t)
		if tc.body != "" {
			f.answer(rangePath, 200, tc.body)
		}
		d := open(t, f)
		_, err := d.QueryRange(t.Context(), tc.q, tc.r, tc.step)
		if !isKind(err, tc.kind) || !hasPrefix(err, tc.text) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.text)
		}
		if tc.body == "" && len(f.recorded()) != 0 {
			t.Errorf("%s: a call was sent", name)
		}
	}
	f := newFake(t)
	if _, err := open(t, f).QueryInstant(t.Context(), datasource.Query{Text: "x"}, datasource.TimeRange{}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("instant without a range = %v", err)
	}
}

func points(n int) string {
	var out []byte
	for i := range n {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, `[`+strconv.Itoa(1793962800+i)+`,"1"]`...)
	}
	return string(out)
}

func TestLinesReadInTheAskedDirectionUpToTheCap(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(rangePath, 200, streams(streamJSON(`{"app":"shop"}`, entry{t0, "a"})))
	d := open(t, f)
	for name, tc := range map[string]struct {
		req       datasource.LinesRequest
		limit     string
		direction string
	}{
		"forward":   {datasource.LinesRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Direction: datasource.Forward, Limit: 20}, "20", "forward"},
		"backward":  {datasource.LinesRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Limit: 9000}, "5000", "backward"},
		"no limit":  {datasource.LinesRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Direction: "sideways"}, "1", "backward"},
		"one limit": {datasource.LinesRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Limit: 1}, "1", "backward"},
	} {
		frames, err := d.Lines(t.Context(), tc.req)
		if err != nil || len(frames) != 1 {
			t.Errorf("%s: %+v, %v", name, frames, err)
		}
		params := f.last(t, rangePath).Params
		if params.Get("limit") != tc.limit || params.Get("direction") != tc.direction {
			t.Errorf("%s: params = %v", name, params)
		}
	}
	for name, req := range map[string]datasource.LinesRequest{
		"metric":    {Query: datasource.Query{Text: `rate({app="shop"}[1m])`}, Range: r1, Limit: 1},
		"no range":  {Query: datasource.Query{Text: `{app="shop"}`}, Limit: 1},
		"bad macro": {Query: datasource.Query{Text: `{app="${"}`}, Range: r1, Limit: 1},
	} {
		if _, err := d.Lines(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(rangePath, 503, `down`)
	if _, err := d.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Limit: 1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestPagesFollowACursorPastLinesAlreadyShown(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	all := []entry{{t0.Add(4 * time.Second), "four"}, {t0.Add(3 * time.Second), "three-a"}, {t0.Add(3 * time.Second), "three-b"}, {t0.Add(time.Second), "one"}}
	f.on(rangePath, func(params url.Values) reply {
		end, _ := time.Parse(time.RFC3339Nano, params.Get("end"))
		limit, _ := strconv.Atoi(params.Get("limit"))
		var kept []entry
		for _, e := range all {
			if e.at.Before(end) && len(kept) < limit {
				kept = append(kept, e)
			}
		}
		return reply{200, streams(streamJSON(`{"app":"shop"}`, kept...))}
	})
	d := open(t, f)
	if d.PagesByOffset() {
		t.Error("loki pages by cursor")
	}
	q := datasource.Query{Text: `{app="shop"}`}
	frames, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 2})
	if err != nil || !info.HasNext || info.Next == nil || info.TotalRelation != datasource.TotalAtLeast || len(frames) != 1 {
		t.Fatalf("page 1 = %+v, %+v, %v", frames, info, err)
	}
	if got := column(t, frames[0], "Body"); len(got) != 2 || got[0] != "four" {
		t.Errorf("page 1 = %v", got)
	}
	if info.Next.EndNs != t0.Add(3*time.Second).UnixNano()+1 || len(info.Next.Seen) != 1 {
		t.Errorf("cursor = %+v", info.Next)
	}
	frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 2, Cursor: info.Next})
	if err != nil || info.HasNext || info.Page != 2 || info.Total != 4 || len(frames) != 1 {
		t.Fatalf("page 2 = %+v, %+v, %v", frames, info, err)
	}
	if got := column(t, frames[0], "Body"); len(got) != 2 || got[1] != "one" {
		t.Errorf("page 2 = %v", got)
	}
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: datasource.TimeRange{From: t0, To: t0.Add(3*time.Second + 1)}, PageSize: 1, Cursor: &datasource.PageCursor{Page: 2, EndNs: t0.Add(3*time.Second).UnixNano() + 1}}); !hasPrefix(err, "query limit exceeded: "+datasource.PageTimestampShared) {
		t.Errorf("shared timestamp = %v", err)
	}
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "sum(x)"}, Range: r1, PageSize: 2}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("metric = %v", err)
	}
	f.answer(rangePath, 200, streams())
	frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 2})
	if err != nil || len(frames) != 0 || info.HasNext || info.Total != 0 {
		t.Errorf("empty = %+v, %+v, %v", frames, info, err)
	}
}

func TestPagesOldestFirstWalkForwardFromTheStartOfTheRange(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	all := []entry{{t0.Add(time.Second), "one"}, {t0.Add(3 * time.Second), "three-a"}, {t0.Add(3 * time.Second), "three-b"}, {t0.Add(4 * time.Second), "four"}}
	f.on(rangePath, func(params url.Values) reply {
		start, _ := time.Parse(time.RFC3339Nano, params.Get("start"))
		limit, _ := strconv.Atoi(params.Get("limit"))
		var kept []entry
		for _, e := range all {
			if !e.at.Before(start) && len(kept) < limit {
				kept = append(kept, e)
			}
		}
		return reply{200, streams(streamJSON(`{"app":"shop"}`, kept...))}
	})
	d := open(t, f)
	q := datasource.Query{Text: `{app="shop"}`}
	oldest := &datasource.PageSort{Column: datasource.PageTimeColumn}
	frames, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 2, Sort: oldest})
	if err != nil || !info.HasNext || info.Next == nil || len(frames) != 1 {
		t.Fatalf("page 1 = %+v, %+v, %v", frames, info, err)
	}
	if got := column(t, frames[0], "Body"); len(got) != 2 || got[0] != "one" {
		t.Errorf("page 1 = %v", got)
	}
	if params := f.last(t, rangePath).Params; params.Get("direction") != "forward" {
		t.Errorf("direction = %q", params.Get("direction"))
	}
	if info.Next.StartNs != t0.Add(3*time.Second).UnixNano() || info.Next.EndNs != 0 || len(info.Next.Seen) != 1 {
		t.Errorf("cursor = %+v", info.Next)
	}
	frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 2, Sort: oldest, Cursor: info.Next})
	if err != nil || info.HasNext || info.Page != 2 || info.Total != 4 || len(frames) != 1 {
		t.Fatalf("page 2 = %+v, %+v, %v", frames, info, err)
	}
	if got := column(t, frames[0], "Body"); len(got) != 2 || got[1] != "four" {
		t.Errorf("page 2 = %v", got)
	}
}

func TestTraceLogsTryStructuredMetadataThenTheLineText(t *testing.T) {
	t.Parallel()
	const traceID = "0af7651916cd43dd8448eb211c80319c"
	f := newFake(t)
	f.answer(labelsPath, 200, strs("__stream_shard__", "job", "service"))
	var mu sync.Mutex
	var asked []string
	f.on(rangePath, func(params url.Values) reply {
		mu.Lock()
		asked = append(asked, params.Get("query"))
		first := len(asked) == 1
		mu.Unlock()
		if first {
			return reply{200, streams()}
		}
		return reply{200, streams(streamJSON(`{"service":"checkout"}`, entry{t0, traceID + " failed"}))}
	})
	d := open(t, f)
	frames, err := d.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: traceID, SpanID: "00f067aa0ba902b7", Service: "checkout", Range: r1, Limit: 10})
	if err != nil || len(frames) != 1 {
		t.Fatalf("frames = %+v, %v", frames, err)
	}
	mu.Lock()
	want := []string{
		`{service="checkout"} | trace_id="` + traceID + `" | span_id="00f067aa0ba902b7"`,
		`{service="checkout"} |= "` + traceID + `" |= "00f067aa0ba902b7"`,
	}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("queries = %q", asked)
	}
	mu.Unlock()
	if limit := f.last(t, rangePath).Params.Get("limit"); limit != "10" {
		t.Errorf("limit = %s", limit)
	}

	g := newFake(t)
	g.answer(labelsPath, 200, strs("__name__", "pod", "namespace"))
	g.answer(rangePath, 200, streams(streamJSON(`{"namespace":"a"}`, entry{t0, "x"})))
	frames, err = open(t, g).TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: traceID, Service: "nowhere", Range: r1, Limit: 1})
	if err != nil || len(frames) != 1 || g.last(t, rangePath).Params.Get("query") != `{namespace=~".+"} | trace_id="`+traceID+`"` {
		t.Errorf("no service label = %+v, %v, %v", frames, err, g.recorded())
	}

	h := newFake(t)
	h.answer(labelsPath, 200, ok(`[]`))
	frames, err = open(t, h).TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: traceID, Range: r1, Limit: 1})
	if err != nil || len(frames) != 0 || len(h.all(rangePath)) != 0 {
		t.Errorf("no labels = %+v, %v", frames, err)
	}
	h.answer(labelsPath, 503, `down`)
	if _, err := open(t, h).TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: traceID, Range: r1, Limit: 1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("labels down = %v", err)
	}
	if _, err := open(t, h).TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "nope", Range: r1, Limit: 1}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("bad id = %v", err)
	}
}
