package signals

import (
	"context"
	"strconv"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	spansTable      = "otel_traces"
	chServerSpans   = "lower(toString(SpanKind)) IN ('server', 'span_kind_server')"
	chErrorSpans    = "lower(StatusCode) IN ('error', 'status_code_error')"
	nanosPerMilli   = 1e6
	missingP95Value = -1
)

func chTime(t time.Time) string {
	return "toDateTime64(" + strconv.FormatInt(t.Unix(), 10) + ", 9, 'UTC')"
}

func windowsQuery(span readSpan) string {
	mid := chTime(span.mid)
	current, previous := "Timestamp >= "+mid, "Timestamp < "+mid
	return "SELECT toString(ServiceName) AS service, " +
		"toFloat64(countIf(" + current + ")) AS calls_current, " +
		"toFloat64(countIf(" + previous + ")) AS calls_previous, " +
		"toFloat64(countIf(" + current + " AND " + chErrorSpans + ")) AS errors_current, " +
		"toFloat64(countIf(" + previous + " AND " + chErrorSpans + ")) AS errors_previous, " +
		"if(countIf(" + current + ") > 0, quantileIf(0.95)(Duration, " + current + ") / " + strconv.Itoa(nanosPerMilli) + ", " + strconv.Itoa(missingP95Value) + ") AS p95_current_ms, " +
		"if(countIf(" + previous + ") > 0, quantileIf(0.95)(Duration, " + previous + ") / " + strconv.Itoa(nanosPerMilli) + ", " + strconv.Itoa(missingP95Value) + ") AS p95_previous_ms\n" +
		"FROM " + spansTable + " WHERE Timestamp >= " + chTime(span.from) + " AND Timestamp < " + chTime(span.to) + " AND " + chServerSpans + " AND ServiceName != ''\n" +
		"GROUP BY service ORDER BY calls_current + calls_previous DESC, service LIMIT " + strconv.Itoa(MaxReadServices+1)
}

func errorBucketsQuery(span readSpan, step time.Duration) string {
	stepSeconds := strconv.FormatInt(int64(step/time.Second), 10)
	return "SELECT toString(ServiceName) AS service, " +
		"toFloat64(intDiv(toUnixTimestamp(Timestamp) - " + strconv.FormatInt(span.mid.Unix(), 10) + ", " + stepSeconds + ")) AS bucket, " +
		"toFloat64(count()) AS errors\n" +
		"FROM " + spansTable + " WHERE Timestamp >= " + chTime(span.mid) + " AND Timestamp < " + chTime(span.to) + " AND " + chServerSpans + " AND " + chErrorSpans + " AND ServiceName != ''\n" +
		"GROUP BY service, bucket ORDER BY service, bucket LIMIT " + strconv.Itoa(readLimits.MaxRows)
}

func readOtelTraces(ctx context.Context, q querier, span readSpan) (Reading, error) {
	rng := datasource.TimeRange{From: span.from, To: span.to}
	frames, err := q.instant(ctx, windowsQuery(span), rng)
	if err != nil {
		return Reading{}, err
	}
	table := tableOf(frames)
	if table.rows() == 0 {
		return Reading{}, errNoSpanData
	}
	readings := newServiceReadings()
	for i := range table.rows() {
		name := table.text("service", i)
		if name == "" {
			continue
		}
		s := readings.get(name)
		s.Current.Calls, s.Previous.Calls = table.number("calls_current", i), table.number("calls_previous", i)
		s.Current.Errors, s.Previous.Errors = table.number("errors_current", i), table.number("errors_previous", i)
		if v := table.number("p95_current_ms", i); v >= 0 && finite(v) {
			s.Current.P95Ms, s.Current.HasP95 = v, true
		}
		if v := table.number("p95_previous_ms", i); v >= 0 && finite(v) {
			s.Previous.P95Ms, s.Previous.HasP95 = v, true
		}
	}
	step := span.onsetStep()
	if buckets, err := q.instant(ctx, errorBucketsQuery(span, step), datasource.TimeRange{From: span.mid, To: span.to}); err == nil {
		b := tableOf(buckets)
		perMinute := time.Minute.Seconds() / step.Seconds()
		for i := range b.rows() {
			s, ok := readings[b.text("service", i)]
			if !ok {
				continue
			}
			at := span.mid.Add(time.Duration(b.number("bucket", i)) * step)
			s.ErrorSteps = append(s.ErrorSteps, Step{At: at.UTC(), PerMinute: b.number("errors", i) * perMinute})
		}
	}
	out := readings.list()
	reading := Reading{Source: spansTable, Services: out, Truncated: table.rows() > MaxReadServices}
	if rolled, err := otelTracesVersions(ctx, q, span); err == nil {
		reading.Rollouts = rolled
	}
	return reading, nil
}

type table struct{ fields map[string][]any }

func tableOf(frames []datasource.Frame) table {
	t := table{fields: map[string][]any{}}
	if len(frames) == 0 {
		return t
	}
	for _, f := range frames[0].Fields {
		t.fields[f.Name] = f.Values
	}
	return t
}

func (t table) rows() int {
	for _, values := range t.fields {
		return len(values)
	}
	return 0
}

func (t table) cell(name string, i int) any {
	values := t.fields[name]
	if i >= len(values) {
		return nil
	}
	return values[i]
}

func (t table) text(name string, i int) string {
	s, _ := t.cell(name, i).(string)
	return s
}

func (t table) number(name string, i int) float64 {
	v := t.cell(name, i)
	if n, ok := datasource.Float(v); ok {
		return n
	}
	if s, ok := v.(string); ok {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			return n
		}
	}
	return 0
}
