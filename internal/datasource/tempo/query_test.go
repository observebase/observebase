package tempo_test

import (
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/tempo"
)

func TestASearchAsksForTheNewestTracesAndKeepsTheSearchColumns(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/search", 200, searchJSON(``,
		searchTrace(traceA, "checkout", "POST /checkout", t0.Add(30*time.Minute), 80, 3, 1),
		searchTrace("F7651916CD43DD8448EB211C80319C", "frontend", "GET /", t0.Add(40*time.Minute), 5, 1, 0)))
	d := open(t, f)
	var mu sync.Mutex
	var expanded string
	q := datasource.Query{
		Text:       `{ resource.service.name = "$svc" }`,
		Variables:  []datasource.Variable{{Name: "svc", Values: []string{"checkout"}}},
		OnExpanded: func(text string) { mu.Lock(); expanded = text; mu.Unlock() },
	}
	frames, err := d.QueryRange(t.Context(), q, datasource.TimeRange{From: t0, To: t0.Add(time.Hour - 500*time.Millisecond)}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	params := f.last(t, "/api/search").Params
	want := url.Values{
		"q":     {`{ resource.service.name = "checkout" } with (most_recent=true)`},
		"start": {"1793962800"},
		"end":   {"1793966400"},
		"limit": {"10000"},
	}
	if !reflect.DeepEqual(params, want) {
		t.Errorf("params = %v", params)
	}
	mu.Lock()
	if expanded != `{ resource.service.name = "checkout" }` {
		t.Errorf("expanded = %q", expanded)
	}
	mu.Unlock()
	if len(frames) != 1 {
		t.Fatalf("frames = %+v", frames)
	}
	frame := frames[0]
	checks := map[string][]any{
		"TraceId":     {"00f7651916cd43dd8448eb211c80319c", traceA},
		"SpanName":    {"GET /", "POST /checkout"},
		"ServiceName": {"frontend", "checkout"},
		"StartTime":   {t0.Add(40 * time.Minute), t0.Add(30 * time.Minute)},
		"Duration":    {int64(5 * time.Millisecond), int64(80 * time.Millisecond)},
		"Spans":       {1.0, 3.0},
		"Errors":      {0.0, 1.0},
	}
	for name, values := range checks {
		if got := column(t, frame, name); !reflect.DeepEqual(got, values) {
			t.Errorf("%s = %#v, want %#v", name, got, values)
		}
	}
	wantMeta := &datasource.FrameMeta{Hint: tempo.SearchDurationHint, JobsDone: 1, JobsTotal: 1, InspectedBytes: 100}
	if !reflect.DeepEqual(frame.Meta, wantMeta) {
		t.Errorf("meta = %+v", frame.Meta)
	}
}

func TestASearchWithHintsIsSentAsWritten(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	for text, want := range map[string]string{
		`{} with (most_recent=false)`:  `{} with (most_recent=false)`,
		`{ name = "with (x)" }`:        `{ name = "with (x)" } with (most_recent=true)`,
		"{ name = `with(x)` } WITH ( ": "{ name = `with(x)` } WITH (",
	} {
		_, _ = d.QueryInstant(t.Context(), datasource.Query{Text: text}, r1)
		if got := f.last(t, "/api/search").Params.Get("q"); got != want {
			t.Errorf("%s: q = %q, want %q", text, got, want)
		}
	}
}

func TestASearchWithoutServiceStatsDropsTheCountColumns(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/search", 200, searchJSON(`{}`, searchTrace(traceA, "checkout", "POST /checkout", t0, 80, -1, 0)))
	d := open(t, f)
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}"}, r1)
	if err != nil || len(frames) != 1 {
		t.Fatalf("frames = %+v, %v", frames, err)
	}
	if hasColumn(frames[0], "Spans") || frames[0].Meta == nil || frames[0].Meta.Hint != tempo.SearchDurationHint || frames[0].Meta.JobsTotal != 0 {
		t.Errorf("frame = %+v", frames[0])
	}
}

func TestASearchReportsTruncationPartialnessAndTheRowLimit(t *testing.T) {
	t.Parallel()
	two := []string{
		searchTrace(traceA, "checkout", "POST /checkout", t0, 80, 3, 1),
		searchTrace(traceB, "frontend", "GET /", t0.Add(time.Minute), 5, 1, 0),
	}
	for name, tc := range map[string]struct {
		body    string
		maxRows int
		frames  int
		meta    *datasource.FrameMeta
		err     string
	}{
		"at the limit": {searchJSON(`{}`, two...), 2, 1, &datasource.FrameMeta{Truncated: true, Hint: tempo.SearchDurationHint}, ""},
		"over":         {searchJSON(`{}`, two...), 1, 0, nil, "query limit exceeded: row limit exceeded: more than 1 traces"},
		"partial":      {searchJSON(`{"completedJobs":1,"totalJobs":4,"inspectedBytes":12}`, two...), 10, 1, &datasource.FrameMeta{Partial: true, JobsDone: 1, JobsTotal: 4, InspectedBytes: 12, Hint: tempo.SearchDurationHint}, ""},
		"empty":        {searchJSON(`{}`), 10, 0, nil, ""},
		"empty part":   {searchJSON(`{"completedJobs":0,"totalJobs":2}`), 10, 1, &datasource.FrameMeta{Partial: true, JobsTotal: 2}, ""},
	} {
		f := newFake(t)
		f.answer("/api/search", 200, tc.body)
		d := open(t, f)
		frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}", Limits: datasource.Limits{MaxRows: tc.maxRows}}, r1)
		if tc.err != "" {
			if !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != tc.err {
				t.Errorf("%s: err = %v", name, err)
			}
			continue
		}
		if err != nil || len(frames) != tc.frames {
			t.Errorf("%s: frames = %+v, %v", name, frames, err)
			continue
		}
		if tc.frames > 0 && !reflect.DeepEqual(frames[0].Meta, tc.meta) {
			t.Errorf("%s: meta = %+v, want %+v", name, frames[0].Meta, tc.meta)
		}
	}
}

func TestALongSearchWalksBackInGrowingWindowsAndStopsAtTheLimit(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	var mu sync.Mutex
	answers := []string{
		searchJSON(``, searchTrace(traceA, "checkout", "a", t0.Add(4*time.Hour), 1, 1, 0)),
		searchJSON(``, searchTrace(traceA, "checkout", "a", t0.Add(4*time.Hour), 1, 1, 0), searchTrace(traceB, "frontend", "b", t0.Add(2*time.Hour), 1, 1, 0)),
		searchJSON(``, searchTrace("2c3d4e5f60718293a4b5c6d7e8f90112", "cart", "c", t0, 1, 1, 0)),
	}
	f.on("/api/search", func(url.Values) reply {
		mu.Lock()
		defer mu.Unlock()
		body := answers[0]
		if len(answers) > 1 {
			answers = answers[1:]
		}
		return reply{200, body}
	})
	d := open(t, f)
	long := datasource.TimeRange{From: t0, To: t0.Add(7 * time.Hour)}
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}", Limits: datasource.Limits{MaxRows: 5}}, long)
	if err != nil || len(frames) != 1 {
		t.Fatalf("frames = %+v, %v", frames, err)
	}
	if ids := column(t, frames[0], "SpanName"); !reflect.DeepEqual(ids, []any{"a", "b", "c"}) {
		t.Errorf("rows = %v", ids)
	}
	var windows []string
	for _, c := range f.all("/api/search") {
		windows = append(windows, c.Params.Get("start")+"-"+c.Params.Get("end")+"/"+c.Params.Get("limit"))
	}
	hour := func(h int) string { return strconv.FormatInt(t0.Add(time.Duration(h)*time.Hour).Unix(), 10) }
	want := []string{hour(6) + "-" + hour(7) + "/5", hour(4) + "-" + hour(6) + "/4", hour(0) + "-" + hour(4) + "/3"}
	if !reflect.DeepEqual(windows, want) {
		t.Errorf("windows = %v, want %v", windows, want)
	}

	g := newFake(t)
	g.answer("/api/search", 200, searchJSON(``, searchTrace(traceA, "checkout", "a", t0, 1, 1, 0), searchTrace(traceB, "frontend", "b", t0, 1, 1, 0)))
	d = open(t, g)
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}", Limits: datasource.Limits{MaxRows: 2}}, long); err != nil {
		t.Fatal(err)
	}
	if n := len(g.all("/api/search")); n != 1 {
		t.Errorf("a full first window still asked %d times", n)
	}
}

func TestASearchThatRunsOutOfTimeReturnsWhatItHasAsPartial(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.on("/api/search", func(url.Values) reply { return reply{200, searchJSON(``)} })
	d := open(t, f, func(o *tempo.Options) { o.Limits.Timeout = 500 * time.Millisecond })
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}"}, r1)
	if err != nil || len(frames) != 1 || frames[0].Meta == nil || !frames[0].Meta.Partial {
		t.Fatalf("frames = %+v, %v", frames, err)
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d searches were sent without time to answer", n)
	}

	release := make(chan struct{})
	slow := newFake(t)
	t.Cleanup(func() { close(release) })
	slow.on("/api/search", func(url.Values) reply {
		<-release
		return reply{200, searchJSON(``)}
	})
	d = open(t, slow, func(o *tempo.Options) { o.Limits.Timeout = 1200 * time.Millisecond })
	frames, err = d.QueryInstant(t.Context(), datasource.Query{Text: "{}"}, r1)
	if err != nil || len(frames) != 1 || frames[0].Meta == nil || !frames[0].Meta.Partial {
		t.Errorf("slow = %+v, %v", frames, err)
	}
}

func TestASearchRefusesBadInputBeforeAsking(t *testing.T) {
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
		"empty":     {"  ", r1, datasource.ErrInvalidQuery, `invalid query: a Tempo query needs a trace id or a TraceQL query such as {resource.service.name="checkout"}`},
		"no range":  {"{}", datasource.TimeRange{}, datasource.ErrInvalidQuery, "invalid query: time range requires from and to"},
		"future":    {"{}", future, datasource.ErrRangeInFuture, "invalid query: the time range starts in the future"},
		"bad macro": {"{ name = ${ }", r1, datasource.ErrInvalidQuery, ""},
	} {
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: tc.text}, tc.r)
		if !errors.Is(err, tc.kind) || !hasPrefix(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d calls were sent", n)
	}
}

func TestATraceQLParseErrorIsReadBackAgainstTheQueryAsWritten(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		query string
		body  string
		want  string
	}{
		"middle": {`{ .a = }`, `invalid TraceQL query: parse error at line 1, col 8: syntax error: unexpected }`, `invalid query: Invalid TraceQL at line 1, column 8 after "{ .a =": unexpected }.`},
		"end":    {`{ .a = 1`, `parse error at line 1, col 10: syntax error: unexpected with, expecting $end`, `invalid query: Invalid TraceQL at line 1, column 9 after "{ .a = 1": unexpected end of the query.`},
		"long":   {"{ resource.service.name = \"checkout\" &&\n  span.http.method = }", `parse error at line 2, col 21: syntax error: unexpected }.`, `invalid query: Invalid TraceQL at line 2, column 21 after "...ckout\" &&\n  span.http.method =": unexpected }.`},
		"start":  {`}`, `parse error at line 1, col 1: unexpected }`, `invalid query: Invalid TraceQL at line 1, column 1: unexpected }.`},
		"beyond": {`{ x }`, `parse error at line 3, col 1: odd`, `invalid query: Invalid TraceQL at line 1, column 6 after "{ x }": unexpected end of the query.`},
		"plain":  {`{ x }`, `unsupported query`, `invalid query: unsupported query`},
	} {
		f := newFake(t)
		f.answer("/api/search", 400, tc.body)
		d := open(t, f)
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: tc.query}, r1)
		if !errors.Is(err, datasource.ErrInvalidQuery) || err.Error() != tc.want {
			t.Errorf("%s: err = %v\nwant %s", name, err, tc.want)
		}
	}
	f := newFake(t)
	f.answer("/api/search", 500, `parse error at line 1, col 1: odd`)
	d := open(t, f)
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}"}, r1); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("a server failure is not a parse error: %v", err)
	}
}

func TestATraceIDReadsTheWholeTrace(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	body := traceJSON(
		otlpSpan(traceA, "00f067aa0ba902b7", "b7ad6b7169203331", "charge", t0.Add(10*time.Millisecond), 2),
		otlpSpan(traceA, "b7ad6b7169203331", "", "POST /checkout", t0, 0),
		otlpSpan(traceA, "00f067aa0ba902b8", "b7ad6b7169203331", "reserve", t0.Add(20*time.Millisecond), 1))
	f.answer("/api/traces/"+traceA, 200, body)
	d := open(t, f)
	frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "`" + strings.ToUpper(traceA) + "`"}, datasource.TimeRange{From: t0, To: t0.Add(time.Hour + time.Millisecond)})
	if err != nil || len(frames) != 1 {
		t.Fatalf("frames = %+v, %v", frames, err)
	}
	params := f.last(t, "/api/traces/"+traceA).Params
	if params.Get("start") != "1793962800" || params.Get("end") != "1793966401" {
		t.Errorf("params = %v", params)
	}
	if names := column(t, frames[0], "SpanName"); !reflect.DeepEqual(names, []any{"POST /checkout", "charge", "reserve"}) {
		t.Errorf("names = %v", names)
	}
	if frames[0].Meta == nil || frames[0].Meta.Bytes != int64(len(body)) {
		t.Errorf("meta = %+v", frames[0].Meta)
	}
	cut, err := d.Trace(t.Context(), traceA, r1, 1)
	if err != nil || !cut.Meta.Truncated || cut.Meta.RowsTotal != 3 || len(column(t, cut, "SpanId")) != 1 {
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
		"missing":    {404, `trace not found`, datasource.ErrNotFound},
		"no spans":   {200, `{"batches":[]}`, datasource.ErrNotFound},
		"unreadable": {200, `{"batches":{}}`, errUnreadable},
		"bad span":   {200, `{"batches":[{"scopeSpans":[{"spans":[{"traceId":"!!","spanId":"!!"}]}]}]}`, datasource.ErrUnavailable},
		"failing":    {500, `boom`, datasource.ErrUnavailable},
	} {
		f := newFake(t)
		f.answer("/api/traces/"+traceA, tc.status, tc.body)
		d := open(t, f)
		if _, err := d.Trace(t.Context(), traceA, r1, 10); !isKind(err, tc.kind) {
			t.Errorf("%s: trace = %v", name, err)
		}
		frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: traceA}, r1)
		if errors.Is(tc.kind, datasource.ErrNotFound) {
			if err != nil || len(frames) != 0 {
				t.Errorf("%s: a missing trace reads as %+v, %v", name, frames, err)
			}
		} else if err == nil {
			t.Errorf("%s: query read %+v", name, frames)
		}
	}
}

func TestPagesFollowACursorBackInTime(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	rows := []string{
		searchTrace(traceA, "a", "first", t0.Add(50*time.Minute), 1, 1, 0),
		searchTrace(traceB, "b", "second", t0.Add(40*time.Minute), 1, 1, 0),
		searchTrace("2c3d4e5f60718293a4b5c6d7e8f90112", "c", "third", t0.Add(40*time.Minute+200*time.Millisecond), 1, 1, 0),
		searchTrace("3d4e5f60718293a4b5c6d7e8f9011223", "d", "fourth", t0.Add(30*time.Minute), 1, 1, 0),
	}
	f.on("/api/search", func(params url.Values) reply {
		end, _ := strconv.ParseInt(params.Get("end"), 10, 64)
		var kept []string
		for i, at := range []time.Duration{50 * time.Minute, 40 * time.Minute, 40*time.Minute + 200*time.Millisecond, 30 * time.Minute} {
			if t0.Add(at).Unix() <= end {
				kept = append(kept, rows[i])
			}
		}
		return reply{200, searchJSON(``, kept...)}
	})
	d := open(t, f)
	if d.PagesByOffset() {
		t.Error("tempo pages by cursor")
	}
	q := datasource.Query{Text: "{}"}
	frames, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 2})
	if err != nil || len(frames) != 1 || !info.HasNext || info.Next == nil || info.TotalRelation != datasource.TotalAtLeast || info.Total != 2 {
		t.Fatalf("page 1 = %+v, %+v, %v", frames, info, err)
	}
	if names := column(t, frames[0], "SpanName"); !reflect.DeepEqual(names, []any{"first", "third"}) {
		t.Errorf("page 1 = %v", names)
	}
	if f.last(t, "/api/search").Params.Get("limit") != "3" {
		t.Errorf("page 1 limit = %v", f.last(t, "/api/search").Params)
	}
	cursor := info.Next
	if cursor.Page != 2 || cursor.EndNs != t0.Add(40*time.Minute+200*time.Millisecond).UnixNano()+1 || !reflect.DeepEqual(cursor.Seen, []string{"2c3d4e5f60718293a4b5c6d7e8f90112"}) {
		t.Errorf("cursor = %+v", cursor)
	}
	frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 2, Cursor: cursor})
	if err != nil || len(frames) != 1 || info.HasNext || info.Page != 2 || info.Total != 4 || info.TotalRelation != datasource.TotalExact {
		t.Fatalf("page 2 = %+v, %+v, %v", frames, info, err)
	}
	if names := column(t, frames[0], "SpanName"); !reflect.DeepEqual(names, []any{"second", "fourth"}) {
		t.Errorf("page 2 = %v", names)
	}
	if f.last(t, "/api/search").Params.Get("limit") != "4" {
		t.Errorf("page 2 limit = %v", f.last(t, "/api/search").Params)
	}

	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: r1, PageSize: 1, Cursor: &datasource.PageCursor{Page: 2, EndNs: t0.Add(40*time.Minute + 500*time.Millisecond).UnixNano()}}); !hasPrefix(err, "query limit exceeded: "+datasource.PageTimestampShared) {
		t.Errorf("shared second = %v", err)
	}
}

func TestPagesRefuseATraceIDAndReportPartialEmptyPages(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	for name, req := range map[string]datasource.PageRequest{
		"no range":  {Query: datasource.Query{Text: "{}"}, PageSize: 1},
		"trace id":  {Query: datasource.Query{Text: traceA}, Range: r1, PageSize: 1},
		"empty":     {Query: datasource.Query{Text: ""}, Range: r1, PageSize: 1},
		"in future": {Query: datasource.Query{Text: "{}"}, Range: datasource.TimeRange{From: time.Now().Add(time.Hour), To: time.Now().Add(2 * time.Hour)}, PageSize: 1},
	} {
		if _, _, err := d.QueryPage(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: traceA}, Range: r1, PageSize: 1}); !hasPrefix(err, "invalid query: paging needs a TraceQL search") {
		t.Errorf("trace id = %v", err)
	}
	for name, tc := range map[string]struct {
		metrics string
		frames  int
		partial bool
		total   datasource.TotalRelation
	}{
		"partial": {`{"completedJobs":1,"totalJobs":3}`, 1, true, datasource.TotalUnknown},
		"done":    {`{}`, 0, false, datasource.TotalExact},
	} {
		f.answer("/api/search", 200, searchJSON(tc.metrics))
		frames, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "{}"}, Range: r1, PageSize: 5})
		if err != nil || len(frames) != tc.frames || info.HasNext || info.TotalRelation != tc.total {
			t.Errorf("%s: %+v, %+v, %v", name, frames, info, err)
			continue
		}
		if tc.frames == 1 && (frames[0].Meta == nil || frames[0].Meta.Partial != tc.partial) {
			t.Errorf("%s: meta = %+v", name, frames[0].Meta)
		}
	}
	f.answer("/api/search", 200, searchJSON(`{"completedJobs":1,"totalJobs":3}`, searchTrace(traceA, "a", "x", t0, 1, 1, 0)))
	frames, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "{}"}, Range: r1, PageSize: 5})
	if err != nil || len(frames) != 1 || !frames[0].Meta.Partial {
		t.Errorf("partial rows = %+v, %v", frames, err)
	}
	f.answer("/api/search", 503, `down`)
	if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "{}"}, Range: r1, PageSize: 5}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestTraceListsAreBuiltAsTraceQL(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		req  datasource.TraceListRequest
		want string
	}{
		"none": {datasource.TraceListRequest{}, "{}"},
		"all": {datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: `chec"kout`, Route: `GET /a\b`, Operation: "charge"}, Errors: true, MinDuration: 1500 * time.Microsecond},
			`{ trace:rootName = "GET /a\\b" } && { resource.service.name = "chec\"kout" } && { name = "charge" } && { status = error } && { trace:duration >= 1500us }`},
		"tiny": {datasource.TraceListRequest{MinDuration: time.Nanosecond}, "{ trace:duration >= 1us }"},
	} {
		if got := tempo.ListQuery(tc.req); got != tc.want {
			t.Errorf("%s: %s\nwant %s", name, got, tc.want)
		}
	}
}

func TestTraceListsSayWhetherTheyAreComplete(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	list, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "checkout"}, Range: r1})
	if err != nil || len(list.Traces) != 2 || !list.Complete {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list.Traces[0] != (datasource.TraceSummary{ID: traceB, RootService: "frontend", Route: "GET /", Start: t0.Add(40 * time.Minute), Duration: 5 * time.Millisecond}) {
		t.Errorf("first = %+v", list.Traces[0])
	}
	if params := f.last(t, "/api/search").Params; params.Get("limit") != strconv.Itoa(datasource.TraceListBudget) || !strings.HasPrefix(params.Get("q"), `{ resource.service.name = "checkout" }`) {
		t.Errorf("params = %v", params)
	}
	list, err = d.ListTraces(t.Context(), datasource.TraceListRequest{Range: r1, Limit: 2})
	if err != nil || list.Complete {
		t.Errorf("at the limit = %+v, %v", list, err)
	}
	f.answer("/api/search", 200, searchJSON(`{"completedJobs":1,"totalJobs":2}`))
	list, err = d.ListTraces(t.Context(), datasource.TraceListRequest{Range: r1})
	if err != nil || list.Complete {
		t.Errorf("partial = %+v, %v", list, err)
	}
	if _, err := d.ListTraces(t.Context(), datasource.TraceListRequest{}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("no range = %v", err)
	}
	f.answer("/api/search", 503, `down`)
	if _, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Range: r1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}
