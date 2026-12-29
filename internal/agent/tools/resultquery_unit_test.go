package tools

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/runresults"
)

type typed struct {
	datasource.Datasource
	kind string
}

func (t typed) Type() string { return t.kind }

func instanceOf(kind string) datasource.Instance {
	return datasource.Instance{UID: kind + "-1", Datasource: typed{kind: kind}}
}

func TestACardSourceHoldsItsSignalAndSpeaksItsLanguage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, signal, language string
		ok                     bool
	}{
		{"loki", "logs", "logql", true},
		{"loki", "logs", "sql", false},
		{"loki", "metrics", "promql", false},
		{"prometheus", "metrics", "promql", true},
		{"prometheus", "logs", "logql", false},
		{"tempo", "traces", "traceql", true},
		{"tempo", "traces", "tags", false},
		{"jaeger", "traces", "tags", true},
		{"elasticsearch", "logs", "kql", true},
		{"opensearch", "logs", "lucene", true},
		{"clickhouse", "logs", "sql", true},
		{"clickhouse", "traces", "sql", true},
		{"clickhouse", "metrics", "sql", false},
	} {
		res, ok := checkCardSource(instanceOf(tc.kind), tc.signal, tc.language)
		if ok != tc.ok {
			t.Errorf("%s %s %s: ok = %v (%s)", tc.kind, tc.signal, tc.language, ok, res.Content)
		}
	}
}

func TestTheHistogramCoversTheRangeInAtMostSixtyBuckets(t *testing.T) {
	t.Parallel()
	from := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	rng := datasource.TimeRange{From: from, To: from.Add(3 * time.Hour)}
	rows := []logRow{{at: from.Add(time.Minute)}, {at: from.Add(time.Minute)}, {at: from.Add(2*time.Hour + 59*time.Minute)}, {at: from.Add(4 * time.Hour)}, {}}
	got := histogramOf(rows, rng)
	if len(got) != 60 {
		t.Fatalf("%d buckets, want 60", len(got))
	}
	if got[0].Count != 2 || got[59].Count != 1 {
		t.Errorf("counts = %d first and %d last, want 2 and 1", got[0].Count, got[59].Count)
	}
	short := histogramOf(nil, datasource.TimeRange{From: from, To: from.Add(10 * time.Second)})
	if len(short) != 10 {
		t.Errorf("%d buckets for ten seconds, want 10", len(short))
	}
	if len(histogramOf(nil, datasource.TimeRange{From: from, To: from})) != 0 {
		t.Error("an empty range has buckets")
	}
}

func TestSeriesKeepTheLargestFirstAndDropNonFinitePoints(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	frame := func(name string, values ...any) datasource.Frame {
		times := make([]any, len(values))
		for i := range values {
			times[i] = at.Add(time.Duration(i) * time.Minute)
		}
		return datasource.Frame{Name: name, Labels: map[string]string{"job": name}, Fields: []datasource.Field{
			{Name: "Time", Type: datasource.FieldTime, Values: times},
			{Name: "Value", Type: datasource.FieldNumber, Values: values},
		}}
	}
	series, points := cardSeries([]datasource.Frame{
		frame("small", 1.0, 2.0),
		frame("large", 5.0, datasource.Number(math.NaN()), 90.0),
		{Name: "table", Fields: []datasource.Field{{Name: "a", Type: datasource.FieldString, Values: []any{"x"}}}},
	})
	if len(series) != 2 || series[0].name != "large" || points != 4 {
		t.Fatalf("series = %+v, points = %d", series, points)
	}
	if len(series[0].points) != 2 {
		t.Errorf("a non-finite point was kept: %v", series[0].points)
	}
}

func TestThinnedKeepsTheFirstAndLastPoint(t *testing.T) {
	t.Parallel()
	points := make([]runresults.Point, 500)
	for i := range points {
		points[i] = runresults.Point{float64(i), float64(i)}
	}
	got := thinned(points, runresults.MaxPoints)
	if len(got) != runresults.MaxPoints || got[0][0] != 0 || got[len(got)-1][0] != 499 {
		t.Errorf("thinned = %d points from %v to %v", len(got), got[0], got[len(got)-1])
	}
	if kept := thinned(points[:10], runresults.MaxPoints); len(kept) != 10 {
		t.Errorf("a short series was cut to %d", len(kept))
	}
}

func TestLogLinesTakeTheirTimeAndTheirBody(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	frames := []datasource.Frame{{Fields: []datasource.Field{
		{Name: "labels", Type: datasource.FieldString, Values: []any{"x"}},
		{Name: "Time", Type: datasource.FieldTime, Values: []any{at}},
		{Name: "Body", Type: datasource.FieldString, Values: []any{"upstream timeout"}},
	}}, {Fields: []datasource.Field{
		{Name: datasource.TimeNsFieldName, Type: datasource.FieldString, Values: []any{"1000000000"}},
		{Name: "other", Type: datasource.FieldString, Values: []any{"plain text"}},
	}}}
	rows, ok := logRowsOf(frames)
	if !ok || len(rows) != 2 || rows[0].text != "upstream timeout" || !rows[0].at.Equal(at) || rows[1].text != "plain text" || rows[1].at.UnixNano() != 1000000000 {
		t.Errorf("rows = %+v", rows)
	}
}

func TestATableWithoutATimeIsNotLogLines(t *testing.T) {
	t.Parallel()
	table := func(values ...any) []datasource.Frame {
		return []datasource.Frame{{Fields: []datasource.Field{{Name: "ServiceName", Type: datasource.FieldString, Values: values}}}}
	}
	if rows, ok := logRowsOf(table("checkout", "cart")); ok {
		t.Errorf("a table of services was read as log lines %+v", rows)
	}
	if rows, ok := logRowsOf(table()); !ok || len(rows) != 0 {
		t.Errorf("an empty read gave %+v, %v", rows, ok)
	}
}

func TestTraceRowsReadTheTraceColumns(t *testing.T) {
	t.Parallel()
	frame := datasource.Frame{Fields: []datasource.Field{
		{Name: "TraceId", Type: datasource.FieldString, Values: []any{"abc", "def"}},
		{Name: "SpanName", Type: datasource.FieldString, Values: []any{"GET /cart", "POST /pay"}},
		{Name: "Duration", Type: datasource.FieldNumber, Values: []any{int64(12_500_000), 3e6}},
		{Name: "Spans", Type: datasource.FieldNumber, Values: []any{4, 2.0}},
		{Name: "Errors", Type: datasource.FieldNumber, Values: []any{0, uint64(1)}},
	}}
	rows, ok := traceRowsOf([]datasource.Frame{frame})
	if !ok || len(rows) != 2 {
		t.Fatalf("rows = %+v, ok = %v", rows, ok)
	}
	if rows[0] != (runresults.TraceRow{ID: "abc", RootSpan: "GET /cart", DurationMS: 12.5, Spans: 4}) || rows[1].DurationMS != 3 || !rows[1].Error {
		t.Errorf("rows = %+v", rows)
	}
	if _, ok := traceRowsOf([]datasource.Frame{{Fields: []datasource.Field{{Name: "x", Type: datasource.FieldString, Values: []any{"a"}}}}}); ok {
		t.Error("a frame without TraceId was read")
	}
	if rows, ok := traceRowsOf([]datasource.Frame{{}}); !ok || len(rows) != 0 {
		t.Errorf("an empty frame: %v %v", rows, ok)
	}
}

func TestCountsSayWhenATotalIsALowerBound(t *testing.T) {
	t.Parallel()
	exact := queryproxy.PageResult{Info: datasource.PageInfo{Total: 1512, TotalRelation: datasource.TotalExact}}
	if got := countWords(totalOf(exact, 500), "line", "lines"); got != "1,512 lines" {
		t.Errorf("exact = %q", got)
	}
	atLeast := queryproxy.PageResult{Info: datasource.PageInfo{Total: 10000, TotalRelation: datasource.TotalAtLeast}}
	if got := countWords(totalOf(atLeast, 500), "line", "lines"); got != "at least 10,000 lines" {
		t.Errorf("at least = %q", got)
	}
	unknown := queryproxy.PageResult{Info: datasource.PageInfo{TotalRelation: datasource.TotalUnknown, HasNext: true}}
	if got := countWords(totalOf(unknown, 500), "line", "lines"); got != "at least 500 lines" {
		t.Errorf("unknown = %q", got)
	}
	if got := countWords(totalOf(queryproxy.PageResult{}, 1), "line", "lines"); got != "1 line" {
		t.Errorf("one = %q", got)
	}
}

func TestACaptionIsAppendedToTheCounts(t *testing.T) {
	t.Parallel()
	if got := summaryOf("2 lines", ""); got != "2 lines" {
		t.Errorf("summary = %q", got)
	}
	if got := summaryOf("2 lines", "declined"); got != "2 lines - declined" {
		t.Errorf("summary = %q", got)
	}
	if got := clipText(strings.Repeat("é", 600), 500); len([]rune(got)) != 500 {
		t.Errorf("clipped to %d runes", len([]rune(got)))
	}
}
