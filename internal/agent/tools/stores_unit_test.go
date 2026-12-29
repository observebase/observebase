package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/pkg/spec"
)

func TestATraceIsSummarizedFromItsSpanColumns(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	col := func(name string, values ...any) datasource.Field { return datasource.Field{Name: name, Values: values} }
	f := datasource.Frame{Meta: &datasource.FrameMeta{Truncated: true, RowsTotal: 9}, Fields: []datasource.Field{
		col("SpanId", "a", "b", "c"),
		col("ParentSpanId", "x", "a", "b"),
		col("SpanName", "GET /", "call", "db"),
		col("ServiceName", "web", "web", "db"),
		col("StartTime", at, at.Add(time.Millisecond), at.Add(2*time.Millisecond)),
		col("Duration", int64(9e6), uint64(5e6), "1500000"),
		col("StatusCode", "Unset", "Unset", "Error"),
		col("SpanKind", "SPAN_KIND_SERVER", "Server", "Client"),
		col("SpanAttributes", `{"http.response.status_code":"502"}`, `{"http.status_code":503}`, `{"status_code":`),
		col("SpanLinks", `[{"trace_id":"t1"},{"trace_id":"t1"}]`, `[{"trace_id":"t2"}]`, `nope`),
	}}
	out := summarizeTrace("tid", f)
	raw, _ := json.Marshal(out)
	const want = `{"trace_id":"tid","spans":9,"spans_returned":3,"truncated":true,"services":[{"name":"web","spans":2,"errors":0},{"name":"db","spans":1,"errors":1}],"duration_ms":9,` +
		`"root":{"span_id":"a","name":"GET /","service":"web","depth":0,"http_status":502},"errors":[{"span_id":"c","parent_span_id":"b","name":"db","service":"db","depth":3}],` +
		`"relays":[{"service":"web","name":"GET /","http_status":502},{"service":"web","name":"call","http_status":503}],` +
		`"slowest":[{"span_id":"a","name":"GET /","service":"web","duration_ms":9,"self_time_ms":4,"depth":1,"http_status":502},{"span_id":"b","name":"call","service":"web","duration_ms":5,"self_time_ms":3.5,"depth":2,"http_status":503},{"span_id":"c","name":"db","service":"db","duration_ms":1.5,"self_time_ms":1.5,"depth":3}],` +
		`"links":2,"linked_traces":["t1","t2"]}`
	if string(raw) != want {
		t.Errorf("summary:\n got %s\nwant %s", raw, want)
	}
	if empty := summarizeTrace("e", datasource.Frame{}); empty.Spans != 0 || empty.Root != nil {
		t.Errorf("an empty trace = %+v", empty)
	}
	for attrs, want := range map[string]int{`{"http.status_code":"404"}`: 404, `{"http.response.status_code":700}`: 0, `{}`: 0, `{"status_code":{`: 0} {
		if got := httpStatusOf(attrs); got != want {
			t.Errorf("httpStatusOf(%s) = %d", attrs, got)
		}
	}
	if numberAt([]any{3}, 0) != 3 || numberAt([]any{true}, 0) != 0 || numberAt(nil, 2) != 0 {
		t.Error("numberAt")
	}
}

func TestTraceStatsStateHowExactTheirQuantilesAre(t *testing.T) {
	t.Parallel()
	p := func(v float64) *float64 { return &v }
	tempo := datasource.TraceStats{Spans: 10, Buckets: []datasource.TraceBucket{{Start: time.Unix(0, 0), P95: p(7)}, {P95: p(9)}, {}},
		Window: &datasource.TraceQuantiles{P95: p(8)}, GroupBy: "name", Groups: []datasource.TraceGroup{{Value: "a", Spans: 6}, {Value: "b", Spans: 4}}, Note: "store note"}
	approx := newTraceStatsOut(tempo)
	if approx.Quantiles != quantilesApproximate || approx.Note != approximateQuantilesNote+" store note" || describeP95(approx) != "8.0 ms" {
		t.Errorf("approximate = %+v", approx)
	}
	approx.Window = nil
	if describeP95(approx) != "9.0 ms in the peak bucket" || describeP95(traceStatsOut{}) != "n/a" || formatP95(nil) != "n/a" {
		t.Errorf("describeP95 = %q", describeP95(approx))
	}
	quantiles := func(out traceStatsOut) string {
		var parts []string
		for _, g := range out.Groups {
			p95, measured := "-", "-"
			if g.P95MS != nil {
				p95 = fmt.Sprint(*g.P95MS)
			}
			if g.Measured != nil {
				measured = fmt.Sprint(*g.Measured)
			}
			parts = append(parts, g.Value+":"+p95+"/"+measured)
		}
		return fmt.Sprintf("%s %v %s", out.Quantiles, out.Measured, strings.Join(parts, " "))
	}
	for _, tc := range []struct {
		name  string
		stats datasource.TraceStats
		d     datasource.TraceDurations
		err   error
		want  string
		note  string
	}{
		{"a failed read keeps Tempo's quantiles", tempo, datasource.TraceDurations{}, errors.New("x"), "approximate 0 a:-/- b:-/-",
			"The exact quantiles could not be read, so the window and group quantiles are Tempo's. " + approximateQuantilesNote + " store note"},
		{"a failed read with no quantiles says nothing", datasource.TraceStats{Note: "n"}, datasource.TraceDurations{}, errors.New("x"), " 0 ", "n"},
		{"every span read is exact", tempo, datasource.TraceDurations{Exact: true, Window: datasource.DurationQuantiles{Spans: 10, P95: 8.5}, Groups: []datasource.DurationQuantiles{{Value: "a", Spans: 6, P95: 3}}}, nil,
			"exact 10 a:3/- b:-/-", "Window and group quantiles are exact: they come from all 10 matching span durations, each the value at position q times n of the sorted durations. " + bucketQuantilesNote},
		{"a capped read is a sample", datasource.TraceStats{Spans: 50}, datasource.TraceDurations{Window: datasource.DurationQuantiles{Spans: 20, P95: 2}, GroupsTruncated: true, Groups: []datasource.DurationQuantiles{{Value: "x", Spans: 20, P95: 2}}}, nil,
			"sample 20 x:2/20", "Window and group quantiles rest on 20 of the 50 matching spans, the newest a trace search returned within its cap, so they are a sample and not exact; say so when you state one."},
		{"no spans measured", datasource.TraceStats{}, datasource.TraceDurations{Exact: true}, nil, "exact 0 ", "Window and group quantiles are exact: they come from all 0 matching span durations, each the value at position q times n of the sorted durations."},
	} {
		out := newTraceStatsOut(tc.stats)
		bucketNote := ""
		if tc.stats.Window != nil {
			bucketNote = bucketNoteOf("tempo", "ignored")
		}
		out.applyDurations(tc.d, tc.err, "route", bucketNote)
		if got := quantiles(out); got != tc.want || out.Note != tc.note {
			t.Errorf("%s:\n got %q %q\nwant %q %q", tc.name, got, out.Note, tc.want, tc.note)
		}
		if tc.name == "a capped read is a sample" && (out.GroupBy != "route" || !out.Truncated) {
			t.Errorf("groups = %q %v", out.GroupBy, out.Truncated)
		}
	}
	if bucketNoteOf("clickhouse", "own") != "own" {
		t.Error("bucketNoteOf keeps a store's own note")
	}
}

func TestASnapshotIsSummarizedWithTheLabelsThatTellItsSeriesApart(t *testing.T) {
	t.Parallel()
	series := func(name string, labels map[string]string, times, values []any) datasource.Frame {
		return datasource.Frame{Name: name, Labels: labels, Fields: []datasource.Field{
			{Name: "time", Type: datasource.FieldTime, Values: times},
			{Name: "Value", Type: datasource.FieldNumber, Values: values},
		}}
	}
	const labels = `"labels":{"job":"%s","env":"prod","a":"%d","b":"%d","c":"%d","d":"%d","e":"%d"}`
	raw := json.RawMessage(`{"frames":[` +
		`{` + fmt.Sprintf(labels, "api", 1, 1, 1, 1, 1) + `,"fields":[{"name":"time","type":"time","values":["2026-05-01T12:00:00Z","bad",1777651200000]},{"name":"Value","type":"number","values":[3,1,5]}]},` +
		`{"name":"cpu",` + fmt.Sprintf(labels, "web", 2, 2, 2, 2, 2) + `,"fields":[{"name":"time","type":"time","values":[]},{"name":"usage","type":"number","values":[null,null],"entities":{"nan":[0],"neg_inf":[1]}}]},` +
		`{"fields":[{"name":"s","type":"string","values":["x"]}]}]}`)
	view, err := snapshotView(blockViewOut{}, observations.Snapshot{Data: raw, Panel: json.RawMessage(`{"title":"CPU","type":"timeseries","unit":"percent"}`), From: time.Unix(0, 0), To: time.Unix(60, 0)})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(view.Data)
	const want = `{"series":[{"name":"Value","labels":{"a":"1","b":"1","c":"1","d":"1","e":"1"},"points":3,"min":1,"max":5,"max_at":"2026-05-01T16:00:00Z","last":5},` +
		`{"name":"cpu usage","labels":{"a":"2","b":"2","c":"2","d":"2","e":"2"},"points":2,"last_non_finite":"-Inf","non_finite":{"nan":1,"neg_inf":1}}],"series_total":2,"other_frames":1}`
	if string(got) != want || view.Title != "CPU" || view.Unit != "percent" || view.From != "1970-01-01T00:00:00Z" {
		t.Errorf("view = %+v\n got %s\nwant %s", view, got, want)
	}
	if snapshotName(datasource.Frame{Name: "n"}, datasource.Field{Name: "Value"}) != "n" || timeAt([]any{true}, 0) != "" {
		t.Error("snapshotName or timeAt")
	}
	for _, data := range []string{`[`, `{"frames":7}`} {
		if _, err := snapshotView(blockViewOut{}, observations.Snapshot{Data: json.RawMessage(data)}); err == nil {
			t.Errorf("%s decoded", data)
		}
	}
	many := make([]datasource.Frame, maxSnapshotSeries+2)
	for i := range many {
		many[i] = series(strings.Repeat("n", 200)+fmt.Sprint(i), map[string]string{"i": fmt.Sprint(i)}, []any{1.0}, []any{1.0})
	}
	if s := summarizeSnapshot(many); s.SeriesTotal != maxSnapshotSeries+2 || len(s.Series) >= maxSnapshotSeries || jsonSize(s) > maxSnapshotSummaryBytes {
		t.Errorf("a long summary keeps %d series", len(s.Series))
	}
}

func TestAnAggregateIsPlannedForItsStore(t *testing.T) {
	t.Parallel()
	q := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		store spec.DatasourceType
		in    aggregateInput
		want  string
	}{
		{spec.Prometheus, aggregateInput{Op: "p99"}, "op must be one of total, ratio, quantile, max, min, avg"},
		{spec.Prometheus, aggregateInput{Op: opTotal, Quantile: q(0.5)}, "quantile goes with op quantile, and op quantile needs one, such as 0.99"},
		{spec.Prometheus, aggregateInput{Op: opQuantile, Quantile: q(1.5)}, "quantile must be above 0 and at most 1, such as 0.99"},
		{spec.Prometheus, aggregateInput{Op: opTotal, By: []string{"a", "b", "c", "d", "e", "f"}}, "by takes at most 5 labels"},
		{spec.Prometheus, aggregateInput{Op: opTotal, By: []string{"bad-label"}}, `by: "bad-label" is not a label name`},
		{spec.Prometheus, aggregateInput{Op: opQuantile, Quantile: q(0.9), Query: "rate(x[5m])"}, `query must be the series selector of a histogram, such as http_server_duration_seconds{service_name="cart"}`},
		{spec.Prometheus, aggregateInput{Op: opTotal, Unwrap: "d"}, "unwrap is for Loki; on Prometheus name the series in query"},
		{spec.Prometheus, aggregateInput{Op: opRatio, Query: "a", Denominator: "sum(b)"}, `denominator must be a series selector such as http_requests_total{service_name="cart"}, not an expression: the server adds increase and sum itself`},
		{spec.Loki, aggregateInput{Op: opRatio, Query: `{a="b"}`, Denominator: `{a="b"}`, Unwrap: "d"}, "unwrap does not go with ratio, which divides line counts"},
		{spec.Loki, aggregateInput{Op: opRatio, Query: `{a="b"} |= "e"`, Denominator: `rate({a="b"}[1m])`}, `denominator must be a log query that starts with a stream selector, such as {service_name="cart"} |= "error", not a metric query: the server adds the range function itself`},
		{spec.Loki, aggregateInput{Op: opMax, Query: `{a="b"}`}, "op max needs unwrap, the numeric field to measure, such as duration_ms"},
		{spec.Loki, aggregateInput{Op: opMax, Query: `{a="b"}`, Unwrap: "1x"}, "unwrap must be a label or field name such as duration_ms, or duration(field) or bytes(field)"},
		{spec.Loki, aggregateInput{Op: opTotal, Query: `{a="b"}`, Unwrap: "bytes(size)", By: []string{"app"}}, `sum by (app) (sum_over_time({a="b"} | unwrap bytes(size) | __error__="" [60s]))`},
		{spec.Loki, aggregateInput{Op: opQuantile, Quantile: q(0.99), Query: `{a="b"}`, Unwrap: "ms"}, `quantile_over_time(0.99, {a="b"} | unwrap ms | __error__="" [60s]) by ()`},
		{spec.Loki, aggregateInput{Op: opAvg, Query: `{a="b"}`, Unwrap: "ms"}, `avg_over_time({a="b"} | unwrap ms | __error__="" [60s]) by ()`},
		{spec.Tempo, aggregateInput{Op: opTotal}, "measure_aggregate reads Prometheus and Loki datasources; on tempo use query_instant with the store's own aggregate"},
	} {
		plan, problem := planAggregate(tc.in, tc.store, time.Minute)
		if got := problem + plan.query; got != tc.want {
			t.Errorf("%s %+v:\n got %q\nwant %q", tc.store, tc.in, got, tc.want)
		}
	}
	frame := func(labels map[string]string, v any) datasource.Frame {
		return datasource.Frame{Labels: labels, Fields: []datasource.Field{{Type: datasource.FieldTime, Values: []any{1.0}}, {Type: datasource.FieldNumber, Values: []any{v}}}}
	}
	values, truncated := aggregatedValues([]datasource.Frame{frame(map[string]string{"g": "a"}, 0.5), frame(map[string]string{"g": "b"}, math.NaN()), frame(map[string]string{"g": "c"}, math.Inf(1)), {}})
	attachParts(values, []datasource.Frame{frame(map[string]string{"g": "a"}, 1.0)}, []datasource.Frame{frame(map[string]string{"g": "a"}, 2.0), frame(map[string]string{"g": "b"}, math.Inf(1))})
	raw, _ := json.Marshal(values)
	if string(raw) != `[{"labels":{"g":"a"},"value":0.5,"numerator":1,"denominator":2},{"labels":{"g":"b"},"undefined":true},{"labels":{"g":"c"},"non_finite":"+Inf"}]` || truncated {
		t.Errorf("values = %s", raw)
	}
	for _, tc := range []struct {
		out  aggregateOut
		want string
	}{
		{aggregateOut{Empty: true}, "no value"},
		{aggregateOut{Values: values}, "3 groups"},
		{aggregateOut{Values: values[:1]}, "0.5"},
		{aggregateOut{Values: values[1:2]}, "undefined, nothing was counted in the window"},
		{aggregateOut{Values: values[2:]}, "+Inf"},
	} {
		if got := describeAggregated(tc.out); got != tc.want {
			t.Errorf("describeAggregated = %q, want %q", got, tc.want)
		}
	}
	if !strings.HasPrefix(emptyAggregateNote(spec.Loki), "No line matched") || !strings.HasPrefix(emptyAggregateNote(spec.Prometheus), "No series matched") {
		t.Error("emptyAggregateNote")
	}
	over := make([]datasource.Frame, maxSeriesOut+1)
	for i := range over {
		over[i] = frame(nil, 1.0)
	}
	if got, cut := aggregatedValues(over); len(got) != maxSeriesOut || !cut {
		t.Errorf("aggregatedValues kept %d", len(got))
	}
}

func TestALongP95ReadsInSecondsOrMinutes(t *testing.T) {
	for ms, want := range map[float64]string{999.9: "999.9 ms", 1500: "1.5 s", 599999.2: "10.0 min"} {
		if got := formatP95(&ms); got != want {
			t.Errorf("formatP95(%v) = %q, want %q", ms, got, want)
		}
	}
}
