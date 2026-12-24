package queryproxy

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/logpatterns"
	"github.com/observebase/observebase/pkg/spec"
)

func TestNamesRefusesRequestsOutsideItsBounds(t *testing.T) {
	t.Parallel()
	r := newRunner(t, nil, inst("prom", &fakeDS{typ: "prometheus"}), inst("ch", &fakeDS{typ: "clickhouse"}))
	long := func(n int) string { return strings.Repeat("x", n) }
	cases := []struct {
		name string
		req  NamesRequest
		want string
	}{
		{"negative limit", NamesRequest{Datasource: "prom", Limit: -1}, "limit must be between 1 and 500"},
		{"limit above the cap", NamesRequest{Datasource: "prom", Limit: 501}, "limit must be between 1 and 500"},
		{"long search", NamesRequest{Datasource: "prom", Search: long(201)}, "search must be at most 200 bytes"},
		{"long metric", NamesRequest{Datasource: "prom", Metric: long(257)}, "metric must be at most 256 bytes"},
		{"long label", NamesRequest{Datasource: "prom", Label: long(257)}, "label must be at most 256 bytes"},
		{"long table", NamesRequest{Datasource: "prom", Table: long(257)}, "table must be at most 256 bytes"},
		{"long scope", NamesRequest{Datasource: "prom", Scope: long(257)}, "scope must be at most 256 bytes"},
		{"values without a label", NamesRequest{Datasource: "prom", Kind: datasource.DiscoverLabelValues}, "label is required"},
		{"half a range", NamesRequest{Datasource: "prom", Range: datasource.TimeRange{From: t0}}, "from and to must be given together"},
		{"clickhouse labels without a table", NamesRequest{Datasource: "ch", Kind: datasource.DiscoverLabels}, "table or metric is required for ClickHouse labels"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := r.Names(viewer(), c.req)
			if err == nil || err.Error() != c.want || !errors.Is(err, ErrInvalidRequest) {
				t.Errorf("Names = %v, want %q", err, c.want)
			}
		})
	}
	if _, err := r.Names(viewer(), NamesRequest{Datasource: "nope"}); !errors.Is(err, ErrUnknownDatasource) {
		t.Errorf("unknown datasource = %v", err)
	}
	if _, err := r.Names(context.Background(), NamesRequest{Datasource: "prom"}); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("no access = %v", err)
	}
}

func TestNamesAnswersBusyWhenTheDatasourceHasNoFreeSlot(t *testing.T) {
	t.Parallel()
	slots := NewSlots(map[string]int{"prom": 1}, nil)
	r := NewRunner(newRegistry(t, inst("prom", &fakeDS{typ: "prometheus", catalog: &datasource.Catalog{}})), quiet(), WithSlots(slots), WithUpstreamWait(time.Millisecond))
	if usage := slots.Usage(context.Background()); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "prom", Limit: 1}}) {
		t.Errorf("Usage before any call = %+v", usage)
	}
	release, err := slots.Acquire(context.Background(), "prom")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if usage := slots.Usage(context.Background()); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "prom", InUse: 1, Limit: 1}}) {
		t.Errorf("Usage while held = %+v", usage)
	}
	if _, err := r.Names(viewer(), NamesRequest{Datasource: "prom"}); !errors.Is(err, ErrUpstreamBusy) {
		t.Errorf("Names = %v, want busy", err)
	}
}

func TestNamesAsksForOneMoreThanTheLimitAndTruncates(t *testing.T) {
	t.Parallel()
	help := strings.Repeat("é", 100)
	prom := &fakeDS{typ: "prometheus", catalog: &datasource.Catalog{
		Metrics:         []datasource.Metric{{Name: "a", Help: help}, {Name: "b"}, {Name: "c"}},
		Labels:          []string{"job"},
		Values:          []string{"1", "2", "3"},
		Families:        []datasource.Family{{Name: "f", Help: "short"}},
		FamiliesTotal:   0,
		RuntimeFamilies: 4,
	}}
	r := newRunner(t, nil, inst("prom", prom))
	got, err := r.Names(viewer(), NamesRequest{Datasource: "prom", Kind: datasource.DiscoverMetrics, Search: "s", Scope: "svc", Limit: 2, Range: hour})
	if err != nil {
		t.Fatal(err)
	}
	clipped := strings.Repeat("é", 80) + "..."
	want := Names{
		Datasource:      "prom",
		Metrics:         []datasource.Metric{{Name: "a", Help: clipped}, {Name: "b"}},
		Labels:          []string{"job"},
		Values:          []string{"1", "2"},
		Families:        []datasource.Family{{Name: "f", Help: "short"}},
		FamiliesTotal:   1,
		RuntimeFamilies: 4,
		Truncated:       true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Names = %+v, want %+v", got, want)
	}
	if want := []datasource.DiscoverRequest{{Kind: datasource.DiscoverInventory, Search: "s", Scope: "svc", Limit: 3, Range: hour}}; !reflect.DeepEqual(prom.asked, want) {
		t.Errorf("asked %+v, want %+v", prom.asked, want)
	}
}

func TestNamesAnswersAnEmptyCatalogAndPassesDiscoverErrors(t *testing.T) {
	t.Parallel()
	empty := &fakeDS{typ: "prometheus"}
	failing := &fakeDS{typ: "prometheus", discover: datasource.Errorf(datasource.ErrUnavailable, "down")}
	ch := &fakeDS{typ: "clickhouse"}
	r := newRunner(t, nil, inst("empty", empty), inst("failing", failing), inst("ch", ch))
	got, err := r.Names(viewer(), NamesRequest{Datasource: "empty", Kind: datasource.DiscoverLabels, Inventory: true})
	want := Names{Datasource: "empty", Metrics: []datasource.Metric{}, Labels: []string{}, Values: []string{}, Families: []datasource.Family{}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("empty = %+v, %v", got, err)
	}
	if empty.asked[0].Kind != datasource.DiscoverInventory || empty.asked[0].Limit != DefaultNamesLimit+1 {
		t.Errorf("asked %+v", empty.asked)
	}
	if _, err := r.Names(viewer(), NamesRequest{Datasource: "failing"}); err == nil || err.Error() != "datasource unavailable: down" {
		t.Errorf("failing = %v", err)
	}
	if _, err := r.Names(viewer(), NamesRequest{Datasource: "ch", Kind: datasource.DiscoverLabelValues, Label: "l", Metric: "m"}); err != nil {
		t.Errorf("clickhouse with a metric = %v", err)
	}
}

func TestClipBytesCutsOnARuneBoundary(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"short", 5, "short"},
		{"abcdef", 3, "abc..."},
		{"aé", 2, "a..."},
		{"ééé", 4, "éé..."},
	}
	for _, c := range cases {
		if got := ClipBytes(c.in, c.n); got != c.want {
			t.Errorf("ClipBytes(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

type pageDS struct {
	*fakeDS
	byOffset bool
	frames   []datasource.Frame
	info     datasource.PageInfo
	err      error

	mu  sync.Mutex
	got []datasource.PageRequest
}

func (p *pageDS) PagesByOffset() bool { return p.byOffset }

func (p *pageDS) QueryPage(_ context.Context, req datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, req)
	return p.frames, p.info, p.err
}

type sortablePageDS struct {
	*pageDS
	sorts bool
}

func (s sortablePageDS) SortsPages() bool { return s.sorts }

type timeOrderedPageDS struct{ *pageDS }

func (timeOrderedPageDS) PagesOldestFirst() bool { return true }

func TestRunPageRefusesWhatTheSourceCannotPage(t *testing.T) {
	t.Parallel()
	r := newRunner(t, nil)
	logs := &pageDS{fakeDS: &fakeDS{typ: "loki"}}
	scope := datasource.CursorScope("logs", "q")
	sorted := datasource.EncodeCursor(datasource.PageCursor{Scope: scope, Page: 2, Sort: "-Duration"})
	plain := datasource.EncodeCursor(datasource.PageCursor{Scope: scope, Page: 2})
	foreign := datasource.EncodeCursor(datasource.PageCursor{Scope: "elsewhere", Page: 2})
	cases := []struct {
		name string
		ds   datasource.Datasource
		p    PageParams
		want string
	}{
		{"not a page source", &fakeDS{typ: "prometheus"}, PageParams{}, NotPageSource},
		{"bad sort", logs, PageParams{Sort: "two words"}, datasource.SortRule},
		{"sort on an unsortable source", logs, PageParams{Sort: "-Duration"}, SortUnsupported},
		{"sort on a source that does not sort", sortablePageDS{pageDS: logs}, PageParams{Sort: "-Duration"}, SortUnsupported},
		{"sort by a column on a source that orders only by time", timeOrderedPageDS{pageDS: logs}, PageParams{Sort: "-Duration"}, SortOnlyByTime},
		{"unreadable cursor", logs, PageParams{Cursor: "%%%"}, "cursor is not readable"},
		{"foreign cursor", logs, PageParams{Cursor: foreign}, "cursor does not belong to this query"},
		{"cursor with a sort", logs, PageParams{Cursor: sorted}, "this cursor was made with sort -Duration; send sort -Duration with it"},
		{"cursor without a sort", sortablePageDS{pageDS: logs, sorts: true}, PageParams{Cursor: plain, Sort: "-Duration"}, "this cursor was made without a sort; leave sort out"},
		{"page two without a cursor", logs, PageParams{Page: 2}, PageNeedsCursor},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := c.p
			p.UID, p.Query, p.Range, p.PageSize = "logs", datasource.Query{Text: "q"}, hour, 100
			_, err := r.RunPage(viewer(), inst("logs", c.ds), p)
			if err == nil || err.Error() != c.want || !errors.Is(err, ErrInvalidRequest) {
				t.Errorf("RunPage = %v, want %q", err, c.want)
			}
		})
	}
	if len(logs.got) != 0 {
		t.Errorf("a refused page reached the datasource: %+v", logs.got)
	}
}

func TestRunPageWalksByCursorWithinTheFirstRange(t *testing.T) {
	t.Parallel()
	frame := series(nil, t0, 1.0)
	logs := &pageDS{fakeDS: &fakeDS{typ: "clickhouse"}, frames: []datasource.Frame{frame}, info: datasource.PageInfo{Page: 1, PageSize: 100, HasNext: true, Next: &datasource.PageCursor{Page: 2, EndNs: 7}}}
	source := sortablePageDS{pageDS: logs, sorts: true}
	r := newRunner(t, nil, inst("logs", source))
	in := inst("logs", source)
	p := PageParams{UID: "logs", Query: datasource.Query{Text: "q"}, Range: hour, PageSize: 100, Sort: "-Duration", AsWritten: true}
	first, err := r.RunPage(viewer(), in, p)
	if err != nil {
		t.Fatal(err)
	}
	if first.HasPrev || first.Prev != "" || first.Range != hour || !reflect.DeepEqual(first.Frames, []datasource.Frame{frame}) {
		t.Errorf("first page = %+v", first)
	}
	cursor, err := datasource.DecodeCursor(first.Next, datasource.CursorScope("logs", "q"))
	want := datasource.PageCursor{Scope: datasource.CursorScope("logs", "q"), Page: 2, FromNs: hour.From.UnixNano(), ToNs: hour.To.UnixNano(), EndNs: 7, Sort: "-Duration"}
	if err != nil || !reflect.DeepEqual(*cursor, want) {
		t.Errorf("next cursor = %+v, %v", cursor, err)
	}
	logs.info = datasource.PageInfo{Page: 2, PageSize: 100}
	logs.frames = nil
	p.Cursor, p.Range = first.Next, datasource.TimeRange{From: t0.Add(-time.Hour), To: t0}
	second, err := r.RunPage(viewer(), in, p)
	if err != nil {
		t.Fatal(err)
	}
	if !second.HasPrev || second.Prev != first.Next || second.Next != "" || second.Range != hour || second.Frames == nil || len(second.Frames) != 0 {
		t.Errorf("second page = %+v", second)
	}
	got := logs.got[1]
	if got.Page != 2 || got.Range != hour || !reflect.DeepEqual(got.Cursor, &want) || !reflect.DeepEqual(got.Sort, &datasource.PageSort{Column: "Duration", Descending: true}) || !got.AsWritten || got.PageSize != 100 {
		t.Errorf("second request = %+v", got)
	}
}

func TestRunPageReadsAnOffsetPageAndPassesUpstreamErrors(t *testing.T) {
	t.Parallel()
	logs := &pageDS{fakeDS: &fakeDS{typ: "elasticsearch"}, byOffset: true, info: datasource.PageInfo{Page: 3}}
	r := newRunner(t, nil)
	got, err := r.RunPage(viewer(), inst("logs", logs), PageParams{UID: "logs", Range: hour, Page: 3, PageSize: 50})
	if err != nil || !got.HasPrev || got.Prev != "" || logs.got[0].Page != 3 {
		t.Errorf("offset page = %+v, %v", got, err)
	}
	logs.err = datasource.Errorf(datasource.ErrTimeout, "slow")
	if _, err := r.RunPage(viewer(), inst("logs", logs), PageParams{UID: "logs", Range: hour, PageSize: 50}); !errors.Is(err, datasource.ErrTimeout) {
		t.Errorf("upstream error = %v", err)
	}
	ctx, cancel := context.WithCancel(viewer())
	cancel()
	if _, err := r.RunPage(ctx, inst("logs", logs), PageParams{UID: "logs", Range: hour, PageSize: 50}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled = %v", err)
	}
}

func TestLimitNotesSayHowToReadTheRest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		truncated, partial, hasNext, canPage bool
		want                                 string
	}{
		{false, false, false, false, ""},
		{true, false, true, true, FullPageNote},
		{true, false, false, true, MoreRowsNote},
		{true, false, false, false, NarrowNote},
		{false, true, false, false, PartialNote},
		{true, true, false, false, NarrowNote + ". " + PartialNote},
	}
	for _, c := range cases {
		if got := LimitNote(c.truncated, c.partial, c.hasNext, c.canPage); got != c.want {
			t.Errorf("LimitNote(%v, %v, %v, %v) = %q, want %q", c.truncated, c.partial, c.hasNext, c.canPage, got, c.want)
		}
	}
	if got := SeriesCapNote(50, 80); got != "showing the 50 of 80 series with the largest peaks, positive or negative; narrow the query or add a filter to see the rest" {
		t.Errorf("SeriesCapNote = %q", got)
	}
}

type lineDS struct {
	*fakeDS
	lines func(datasource.LinesRequest) ([]datasource.Frame, error)

	mu  sync.Mutex
	got []datasource.LinesRequest
}

func (l *lineDS) Lines(_ context.Context, req datasource.LinesRequest) ([]datasource.Frame, error) {
	l.mu.Lock()
	l.got = append(l.got, req)
	l.mu.Unlock()
	return l.lines(req)
}

type patternDS struct {
	*lineDS
	patterns []datasource.NativePattern
	err      error
	asked    []datasource.PatternRequest
}

func (p *patternDS) LogPatterns(_ context.Context, req datasource.PatternRequest) ([]datasource.NativePattern, error) {
	p.asked = append(p.asked, req)
	return p.patterns, p.err
}

func logFrame(times []time.Time, bodies []any, levels []any) datasource.Frame {
	ts := make([]any, len(times))
	for i, at := range times {
		ts[i] = at
	}
	return datasource.Frame{Fields: []datasource.Field{
		{Name: "Timestamp", Type: datasource.FieldTime, Values: ts},
		{Name: "body", Type: datasource.FieldString, Values: bodies},
		{Name: "SeverityText", Type: datasource.FieldString, Values: levels},
	}}
}

func sampledFrames(datasource.LinesRequest) ([]datasource.Frame, error) {
	at := t0.Add(10 * time.Minute)
	return []datasource.Frame{
		{Fields: []datasource.Field{{Name: "Body", Type: datasource.FieldString}}},
		logFrame([]time.Time{at, at.Add(time.Minute), at}, []any{"user 1 failed", "user 2 failed", 7}, []any{"error", "error", "info"}),
	}, nil
}

func TestLogPatternsClustersSampledLinesWhenNoPatternSourceAnswers(t *testing.T) {
	t.Parallel()
	ch := &lineDS{fakeDS: &fakeDS{typ: "clickhouse"}, lines: sampledFrames}
	r := newRunner(t, nil)
	query := datasource.Query{Text: "q", Limits: datasource.Limits{MaxRows: 9}}
	got, err := r.LogPatterns(viewer(), inst("ch", ch), PatternsRequest{Query: query, Range: hour, Limit: 5, Sample: 100})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != PatternSourceServer || got.LinesSampled != 2 || got.LinesMatched != 2 || got.Truncated || len(got.Patterns) != 1 {
		t.Fatalf("LogPatterns = %+v", got)
	}
	p := got.Patterns[0]
	if p.Pattern != "user <*> failed" || p.Count != 2 || p.Level != "error" || p.First != "2024-03-01T00:10:00Z" || p.Last != "2024-03-01T00:11:00Z" || len(p.Trend) != logpatterns.TrendBuckets || p.Trend[5] != (TrendBucket{Start: "2024-03-01T00:10:00Z", Count: 2}) {
		t.Errorf("pattern = %+v", p)
	}
	want := datasource.LinesRequest{Query: datasource.Query{Text: "q", Limits: datasource.Limits{MaxRows: 100}}, Range: hour, Direction: datasource.Backward, Limit: 100}
	if !reflect.DeepEqual(ch.got, []datasource.LinesRequest{want}) {
		t.Errorf("lines asked %+v", ch.got)
	}
}

func TestLogPatternsFoldsNativePatternsByCountThenText(t *testing.T) {
	t.Parallel()
	at := t0.Add(30 * time.Minute)
	native := []datasource.NativePattern{
		{Pattern: "level=info b", Samples: []datasource.PatternSample{{At: at, Count: 2}}},
		{Pattern: "level=error a", Samples: []datasource.PatternSample{{At: at.Add(time.Minute), Count: 1}, {At: at, Count: 1}}},
		{Pattern: "none", Samples: []datasource.PatternSample{{At: at, Count: 0}}},
		{Pattern: "c", Samples: []datasource.PatternSample{{At: at, Count: 1}}},
	}
	es := &patternDS{lineDS: &lineDS{fakeDS: &fakeDS{typ: "elasticsearch"}, lines: sampledFrames}, patterns: native}
	r := newRunner(t, nil)
	got, err := r.LogPatterns(viewer(), inst("es", es), PatternsRequest{Range: hour, Limit: 2, Sample: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != PatternSourceElasticsearch || got.LinesMatched != 5 || !got.Truncated || got.LinesSampled != 0 || len(got.Patterns) != 2 || len(es.got) != 0 {
		t.Fatalf("LogPatterns = %+v", got)
	}
	a, b := got.Patterns[0], got.Patterns[1]
	if a.Pattern != "level=error a" || a.Count != 2 || a.Level != "error" || a.First != "2024-03-01T00:30:00Z" || a.Last != "2024-03-01T00:31:00Z" || a.Trend[15].Count != 2 {
		t.Errorf("first = %+v", a)
	}
	if b.Pattern != "level=info b" || b.Level != "info" {
		t.Errorf("second = %+v", b)
	}
	if es.asked[0].Step != time.Minute {
		t.Errorf("step = %v", es.asked[0].Step)
	}
	es.asked = nil
	if _, err := r.LogPatterns(viewer(), inst("es", es), PatternsRequest{Range: datasource.TimeRange{From: t0, To: t0.Add(time.Second)}, Limit: 2}); err != nil || es.asked[0].Step != time.Second {
		t.Errorf("a short range steps by a second: %+v, %v", es.asked, err)
	}
}

func TestLogPatternsFallsBackFromLokiOnlyWhenItSawFewerLinesThanTheSample(t *testing.T) {
	t.Parallel()
	native := []datasource.NativePattern{{Pattern: "x", Samples: []datasource.PatternSample{{At: t0, Count: 3}}}}
	r := newRunner(t, nil)
	cases := []struct {
		name   string
		sample int
		err    error
		want   string
	}{
		{"enough", 3, nil, PatternSourceLoki},
		{"too few", 4, nil, PatternSourceServer},
		{"not found", 3, datasource.ErrNotFound, PatternSourceServer},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			loki := &patternDS{lineDS: &lineDS{fakeDS: &fakeDS{typ: "loki"}, lines: sampledFrames}, patterns: native, err: c.err}
			got, err := r.LogPatterns(viewer(), inst("loki", loki), PatternsRequest{Range: hour, Limit: 5, Sample: c.sample})
			if err != nil || got.Source != c.want {
				t.Errorf("LogPatterns = %+v, %v, want source %s", got, err, c.want)
			}
		})
	}
}

func TestLogPatternsRefusesAndPassesErrors(t *testing.T) {
	t.Parallel()
	r := newRunner(t, nil)
	failing := func(datasource.LinesRequest) ([]datasource.Frame, error) {
		return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
	}
	noBody := func(datasource.LinesRequest) ([]datasource.Frame, error) {
		return []datasource.Frame{{Fields: []datasource.Field{{Name: "Line", Type: datasource.FieldString, Values: []any{"x"}}}}}, nil
	}
	cases := []struct {
		name string
		ds   datasource.Datasource
		rng  datasource.TimeRange
		want string
	}{
		{"not a line source", &fakeDS{typ: "prometheus"}, hour, "invalid request: " + patternsReadTypes},
		{"no range", &lineDS{fakeDS: &fakeDS{typ: "loki"}, lines: sampledFrames}, datasource.TimeRange{}, "invalid query: time range requires from and to"},
		{"native failure", &patternDS{lineDS: &lineDS{fakeDS: &fakeDS{typ: "loki"}, lines: sampledFrames}, err: datasource.Errorf(datasource.ErrTimeout, "slow")}, hour, "query timed out: slow"},
		{"lines failure", &lineDS{fakeDS: &fakeDS{typ: "loki"}, lines: failing}, hour, "datasource unavailable: down"},
		{"no body", &lineDS{fakeDS: &fakeDS{typ: "clickhouse"}, lines: noBody}, hour, "invalid query: " + patternsNeedBody},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := r.LogPatterns(viewer(), inst("ds", c.ds), PatternsRequest{Range: c.rng, Limit: 5, Sample: 10})
			if err == nil || err.Error() != c.want {
				t.Errorf("LogPatterns = %v, want %q", err, c.want)
			}
		})
	}
	ctx, cancel := context.WithCancel(viewer())
	cancel()
	for _, ds := range []datasource.Datasource{
		&lineDS{fakeDS: &fakeDS{typ: "loki"}, lines: sampledFrames},
		&patternDS{lineDS: &lineDS{fakeDS: &fakeDS{typ: "loki"}, lines: sampledFrames}},
	} {
		if _, err := r.LogPatterns(ctx, inst("ds", ds), PatternsRequest{Range: hour, Limit: 5, Sample: 10}); !errors.Is(err, context.Canceled) {
			t.Errorf("canceled = %v", err)
		}
	}
}

func TestSampledLinesReadNanosecondTimesAndMissingLevels(t *testing.T) {
	t.Parallel()
	frame := datasource.Frame{Fields: []datasource.Field{
		{Name: datasource.TimeNsFieldName, Type: datasource.FieldString, Values: []any{"1709251200000000001", "x"}},
		{Name: "Body", Type: datasource.FieldString, Values: []any{"a", "b"}},
		{Name: "level", Type: datasource.FieldString, Values: []any{"warn"}},
	}}
	got, err := sampledLines([]datasource.Frame{frame})
	want := []logpatterns.Line{{Time: t0.Add(time.Nanosecond), Text: "a", Level: "warn"}, {Text: "b"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("sampledLines = %+v, %v", got, err)
	}
	short := datasource.Frame{Fields: []datasource.Field{
		{Name: "Body", Type: datasource.FieldString, Values: []any{"a", "b"}},
		{Name: "Time", Type: datasource.FieldTime, Values: []any{t0}},
	}}
	got, err = sampledLines([]datasource.Frame{short})
	if want := []logpatterns.Line{{Time: t0, Text: "a"}, {Text: "b"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("short time field = %+v, %v", got, err)
	}
	if patternTime(time.Time{}) != "" {
		t.Error("a zero time is written empty")
	}
}

type serviceDS struct {
	*fakeDS
	list servicesList

	mu  sync.Mutex
	got []datasource.ServiceRequest
}

type servicesList func(datasource.ServiceRequest) (datasource.ServiceList, error)

func (s *serviceDS) Services(_ context.Context, req datasource.ServiceRequest) (datasource.ServiceList, error) {
	s.mu.Lock()
	s.got = append(s.got, req)
	s.mu.Unlock()
	return s.list(req)
}

func (s *serviceDS) calls() []datasource.ServiceRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]datasource.ServiceRequest(nil), s.got...)
}

func TestServicesReadsAWindowEndingNowAndCachesIt(t *testing.T) {
	t.Parallel()
	many := make([]string, MaxServices+1)
	for i := range many {
		many[i] = string(rune('a' + i%26))
	}
	tempo := &serviceDS{fakeDS: &fakeDS{typ: "tempo"}, list: func(req datasource.ServiceRequest) (datasource.ServiceList, error) {
		if req.Signal == "fail" {
			return datasource.ServiceList{}, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		return datasource.ServiceList{Signal: "traces", Field: "service.name", Values: many}, nil
	}}
	r := newRunner(t, []RunnerOption{WithServicesTimeout(time.Minute)}, inst("tempo", tempo), inst("prom", &fakeDS{typ: "prometheus"}))
	now := t0.Add(time.Hour)
	ctx := datasource.WithNow(viewer(), now)
	got, err := r.Services(ctx, ServicesRequest{Datasource: "tempo", Signal: "traces"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Datasource != "tempo" || got.Signal != "traces" || got.Field != "service.name" || got.Window != time.Hour || len(got.Services) != MaxServices || !got.Truncated {
		t.Errorf("Services = %+v", got)
	}
	want := datasource.ServiceRequest{Signal: "traces", Range: datasource.TimeRange{From: t0, To: now}, Limit: MaxServices + 1}
	if calls := tempo.calls(); !reflect.DeepEqual(calls, []datasource.ServiceRequest{want}) {
		t.Errorf("asked %+v", calls)
	}
	if again, err := r.Services(ctx, ServicesRequest{Datasource: "tempo", Signal: "traces"}); err != nil || !reflect.DeepEqual(again, got) || len(tempo.calls()) != 1 {
		t.Errorf("a second read is served from the cache: %v, %d calls", err, len(tempo.calls()))
	}
	if _, err := r.Services(datasource.WithNow(viewer(), now.Add(time.Minute)), ServicesRequest{Datasource: "tempo", Signal: "traces", Window: 2 * time.Hour}); err != nil || len(tempo.calls()) != 2 {
		t.Errorf("another window reads again: %v, %d calls", err, len(tempo.calls()))
	}
	for range 2 {
		if _, err := r.Services(ctx, ServicesRequest{Datasource: "tempo", Signal: "fail"}); err == nil || err.Error() != "datasource unavailable: down" {
			t.Errorf("failure = %v", err)
		}
	}
	if len(tempo.calls()) != 4 {
		t.Errorf("a failure is not cached: %d calls", len(tempo.calls()))
	}
}

func TestServicesRefusesABadWindowOrSource(t *testing.T) {
	t.Parallel()
	r := newRunner(t, nil, inst("prom", &fakeDS{typ: "prometheus"}))
	cases := []struct {
		req  ServicesRequest
		want string
	}{
		{ServicesRequest{Datasource: "prom", Window: 30 * time.Second}, "window must be between 1m0s and 6h0m0s"},
		{ServicesRequest{Datasource: "prom", Window: 7 * time.Hour}, "window must be between 1m0s and 6h0m0s"},
		{ServicesRequest{Datasource: "prom"}, "services are read on Loki, Tempo, Jaeger, ClickHouse, Elasticsearch, OpenSearch and Prometheus datasources; prom is a prometheus datasource"},
	}
	for _, c := range cases {
		if _, err := r.Services(viewer(), c.req); err == nil || err.Error() != c.want || !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("Services(%+v) = %v, want %q", c.req, err, c.want)
		}
	}
	if _, err := r.Services(viewer(), ServicesRequest{Datasource: "nope"}); !errors.Is(err, ErrUnknownDatasource) {
		t.Errorf("unknown = %v", err)
	}
	tempo := &serviceDS{fakeDS: &fakeDS{typ: "tempo"}}
	r = newRunner(t, nil, inst("tempo", tempo))
	ctx, cancel := context.WithCancel(viewer())
	cancel()
	if _, err := r.Services(ctx, ServicesRequest{Datasource: "tempo"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled = %v", err)
	}
}

func numberSeries(values ...any) datasource.Frame {
	times := make([]any, len(values))
	for i := range values {
		times[i] = t0
	}
	return datasource.Frame{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: times}, {Name: "v", Type: datasource.FieldNumber, Values: values}}}
}

func TestCapSeriesKeepsTheLargestPeaks(t *testing.T) {
	t.Parallel()
	if !CapsSeries(spec.Timeseries) || !CapsSeries(spec.Trend) || CapsSeries(spec.Table) {
		t.Error("only time series and trend panels cap series")
	}
	table := datasource.Frame{Fields: []datasource.Field{{Name: "s", Type: datasource.FieldString, Values: []any{"x"}}}}
	wide := numberSeries(1.0)
	wide.Fields = append(wide.Fields, datasource.Field{Name: "w", Type: datasource.FieldNumber, Values: []any{-9.0}})
	frames := []datasource.Frame{numberSeries(2.0), table, numberSeries(math.Inf(1), 0.5), wide, numberSeries(-5.0)}
	kept, shown, total := CapSeries(frames, 2)
	want := []datasource.Frame{table, {Fields: []datasource.Field{wide.Fields[0], wide.Fields[2]}}, numberSeries(-5.0)}
	if shown != 2 || total != 5 || !reflect.DeepEqual(kept, want) {
		t.Errorf("CapSeries = %+v, %d, %d", kept, shown, total)
	}
	tied, shown, total := CapSeries([]datasource.Frame{numberSeries(3.0), numberSeries(3.0)}, 1)
	if shown != 1 || total != 2 || !reflect.DeepEqual(tied, []datasource.Frame{numberSeries(3.0)}) {
		t.Errorf("tied peaks keep the first: %+v, %d, %d", tied, shown, total)
	}
	same, shown, total := CapSeries(frames, 5)
	if shown != 5 || total != 5 || !reflect.DeepEqual(same, frames) {
		t.Errorf("under the cap = %d of %d", shown, total)
	}
}

func TestShareSeriesSplitsALimitFairly(t *testing.T) {
	t.Parallel()
	cases := []struct {
		counts []int
		limit  int
		want   []int
	}{
		{[]int{10, 1, 0, 5}, 9, []int{4, 1, 0, 4}},
		{[]int{5, 5, 5}, 2, []int{1, 1, 0}},
		{[]int{10, 10}, 5, []int{3, 2}},
		{[]int{2, 3}, 10, []int{2, 3}},
		{[]int{4}, 0, []int{0}},
		{nil, 4, []int{}},
	}
	for _, c := range cases {
		if got := ShareSeries(c.counts, c.limit); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ShareSeries(%v, %d) = %v, want %v", c.counts, c.limit, got, c.want)
		}
	}
}

func TestFramesRoundTripNonFiniteNumbersThroughTheWire(t *testing.T) {
	t.Parallel()
	frames := []datasource.Frame{{Name: "n", Labels: map[string]string{"a": "b"}, Fields: []datasource.Field{
		{Name: "Time", Type: datasource.FieldTime, Values: []any{t0, nil, t0, t0, t0, t0}},
		{Name: "Value", Type: datasource.FieldNumber, Values: []any{1.5, math.NaN(), math.Inf(1), datasource.NonFinite(math.Inf(-1)), float32(2), nil}},
		{Name: "Name", Type: datasource.FieldString, Values: []any{"x", "y", "z", "w", "v", "u"}},
	}}}
	data, err := MarshalFrames([]QueryResult{{Ref: "A", Frames: frames}, {Ref: "B"}})
	if err != nil {
		t.Fatal(err)
	}
	ms := t0.UnixMilli()
	want := `[{"ref":"A","name":"n","labels":{"a":"b"},"fields":[` +
		`{"name":"Time","type":"time","values":[` + strconv.FormatInt(ms, 10) + `,null,` + strconv.FormatInt(ms, 10) + `,` + strconv.FormatInt(ms, 10) + `,` + strconv.FormatInt(ms, 10) + `,` + strconv.FormatInt(ms, 10) + `]},` +
		`{"name":"Value","type":"number","values":[1.5,null,null,null,2,null],"entities":{"nan":[1],"inf":[2],"neg_inf":[3]}},` +
		`{"name":"Name","type":"string","values":["x","y","z","w","v","u"]}]}]`
	if string(data) != want {
		t.Errorf("MarshalFrames =\n%s\nwant\n%s", data, want)
	}
	back, err := UnmarshalFrames(data)
	if err != nil {
		t.Fatal(err)
	}
	values := back[0].Fields[1].Values
	if values[0] != 1.5 || !math.IsNaN(float64(values[1].(datasource.NonFinite))) || values[2] != datasource.NonFinite(math.Inf(1)) || values[3] != datasource.NonFinite(math.Inf(-1)) || values[4] != 2.0 || values[5] != nil {
		t.Errorf("restored values = %#v", values)
	}
	if back[0].Name != "n" || back[0].Labels["a"] != "b" || back[0].Fields[0].Type != datasource.FieldTime {
		t.Errorf("restored frame = %+v", back[0])
	}
	if empty, err := MarshalFrames(nil); err != nil || string(empty) != "[]" {
		t.Errorf("no frames = %s, %v", empty, err)
	}
}

func TestMarshalFramesRefusesMistypedTimes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		field datasource.Field
		want  string
	}{
		{datasource.Field{Name: "Time", Type: datasource.FieldTime, Values: []any{"now"}}, `time field "Time" holds a string value`},
		{datasource.Field{Name: "Value", Type: datasource.FieldNumber, Values: []any{t0}}, `number field "Value" holds a time value`},
	}
	for _, c := range cases {
		_, err := MarshalFrames([]QueryResult{{Ref: "A", Frames: []datasource.Frame{{Fields: []datasource.Field{c.field}}}}})
		if err == nil || err.Error() != c.want {
			t.Errorf("MarshalFrames = %v, want %q", err, c.want)
		}
	}
}

func TestUnmarshalFramesIgnoresEntityIndexesOutsideTheValues(t *testing.T) {
	t.Parallel()
	got, err := UnmarshalFrames([]byte(`[{"ref":"A","fields":[{"name":"v","type":"number","values":[null],"entities":{"nan":[-1,1],"inf":[0]}}]}]`))
	if err != nil || !reflect.DeepEqual(got[0].Fields[0].Values, []any{datasource.NonFinite(math.Inf(1))}) {
		t.Errorf("UnmarshalFrames = %+v, %v", got, err)
	}
	if _, err := UnmarshalFrames([]byte(`{`)); err == nil {
		t.Error("broken JSON is refused")
	}
}

func TestRunPageSendsATimeSortToASourceThatOrdersByTime(t *testing.T) {
	t.Parallel()
	logs := &pageDS{fakeDS: &fakeDS{typ: "loki"}, info: datasource.PageInfo{Page: 1, PageSize: 100, HasNext: true, Next: &datasource.PageCursor{Page: 2, StartNs: 9}}}
	source := timeOrderedPageDS{pageDS: logs}
	r := newRunner(t, nil, inst("logs", source))
	res, err := r.RunPage(viewer(), inst("logs", source), PageParams{UID: "logs", Query: datasource.Query{Text: "q"}, Range: hour, PageSize: 100, Sort: "Timestamp"})
	if err != nil {
		t.Fatal(err)
	}
	if got := logs.got[0].Sort; got == nil || got.Column != datasource.PageTimeColumn || got.Descending {
		t.Errorf("sort = %+v", got)
	}
	cursor, err := datasource.DecodeCursor(res.Next, datasource.CursorScope("logs", "q"))
	if err != nil || cursor.StartNs != 9 || cursor.Sort != "Timestamp" {
		t.Errorf("next cursor = %+v, %v", cursor, err)
	}
}
