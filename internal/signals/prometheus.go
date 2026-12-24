package signals

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	serviceLabel  = "service_name"
	previousLabel = "window"
	previousValue = "previous"
	serverSpans   = `span_kind="SPAN_KIND_SERVER"`
	errorSpans    = `status_code="STATUS_CODE_ERROR"`
)

type durationMetric struct {
	name string
	toMs float64
}

var spanMetricFamilies = []struct {
	calls     string
	durations []durationMetric
}{
	{"traces_span_metrics_calls_total", []durationMetric{{"traces_span_metrics_duration_milliseconds_bucket", 1}, {"traces_span_metrics_duration_seconds_bucket", 1000}}},
	{"traces_spanmetrics_calls_total", []durationMetric{{"traces_spanmetrics_latency_bucket", 1}, {"traces_spanmetrics_duration_seconds_bucket", 1000}}},
	{"calls_total", []durationMetric{{"duration_milliseconds_bucket", 1}, {"duration_seconds_bucket", 1000}}},
}

func spanMetricNames() []string {
	var names []string
	for _, f := range spanMetricFamilies {
		names = append(names, f.calls)
		for _, d := range f.durations {
			names = append(names, d.name)
		}
	}
	return names
}

type spanMetrics struct {
	calls    string
	duration durationMetric
}

func pickSpanMetrics(present map[string]bool) (spanMetrics, bool) {
	for _, f := range spanMetricFamilies {
		if !present[f.calls] {
			continue
		}
		picked := spanMetrics{calls: f.calls}
		for _, d := range f.durations {
			if present[d.name] {
				picked.duration = d
				break
			}
		}
		return picked, true
	}
	return spanMetrics{}, false
}

func promSeconds(d time.Duration) string { return strconv.FormatInt(int64(d/time.Second), 10) + "s" }

func bothWindows(perWindow func(offset string) string, window time.Duration) string {
	return "topk(" + strconv.Itoa(MaxReadServices) + ", " + perWindow("") + ") or label_replace(topk(" + strconv.Itoa(MaxReadServices) + ", " +
		perWindow(" offset "+promSeconds(window)) + `), "` + previousLabel + `", "` + previousValue + `", "", "")`
}

func callsQuery(m spanMetrics, window time.Duration, errorsOnly bool) string {
	matchers := serverSpans
	if errorsOnly {
		matchers += "," + errorSpans
	}
	return bothWindows(func(offset string) string {
		return "sum by (" + serviceLabel + ") (increase(" + m.calls + "{" + matchers + "}[" + promSeconds(window) + "]" + offset + "))"
	}, window)
}

func p95Query(m spanMetrics, window time.Duration) string {
	return bothWindows(func(offset string) string {
		return "histogram_quantile(0.95, sum by (" + serviceLabel + ", le) (rate(" + m.duration.name + "{" + serverSpans + "}[" + promSeconds(window) + "]" + offset + ")))"
	}, window)
}

const moveRateWindow = "5m"

func (m spanMetrics) moveQuery(service string, measure Measure) string {
	if m.calls == "" {
		return ""
	}
	matchers := serviceLabel + "=" + strconv.Quote(service) + "," + serverSpans
	switch measure {
	case MeasureRequests:
		return "sum(rate(" + m.calls + "{" + matchers + "}[" + moveRateWindow + "]))"
	case MeasureErrors:
		return "sum(rate(" + m.calls + "{" + matchers + "," + errorSpans + "}[" + moveRateWindow + "])) * 60"
	case MeasureLatency:
		if m.duration.name == "" {
			return ""
		}
		query := "histogram_quantile(0.95, sum by (le) (rate(" + m.duration.name + "{" + matchers + "}[" + moveRateWindow + "])))"
		if m.duration.toMs != 1 {
			query += " * " + strconv.FormatFloat(m.duration.toMs, 'f', -1, 64)
		}
		return query
	}
	return ""
}

func errorStepsQuery(m spanMetrics, step time.Duration) string {
	return "sum by (" + serviceLabel + ") (rate(" + m.calls + "{" + serverSpans + "," + errorSpans + "}[" + promSeconds(max(step, 2*minOnsetStep)) + "])) * 60"
}

func readSpanMetrics(ctx context.Context, q querier, span readSpan) (Reading, error) {
	at := datasource.TimeRange{From: span.mid, To: span.to}
	probe, err := q.instant(ctx, probeQuery(), at)
	if err != nil {
		return Reading{}, err
	}
	present := map[string]bool{}
	for _, f := range probe {
		present[f.Name] = true
	}
	metrics, ok := pickSpanMetrics(present)
	if !ok {
		return Reading{}, errNoSpanData
	}
	window := span.window()
	readings := newServiceReadings()
	calls, err := q.instant(ctx, callsQuery(metrics, window, false), at)
	if err != nil {
		return Reading{}, err
	}
	readings.fill(calls, func(w *Window, v float64) { w.Calls = v })
	errs, err := q.instant(ctx, callsQuery(metrics, window, true), at)
	if err != nil {
		return Reading{}, err
	}
	readings.fill(errs, func(w *Window, v float64) { w.Errors = v })
	if metrics.duration.name != "" {
		p95, err := q.instant(ctx, p95Query(metrics, window), at)
		if err != nil {
			return Reading{}, err
		}
		readings.fill(p95, func(w *Window, v float64) {
			if finite(v) {
				w.P95Ms, w.HasP95 = v*metrics.duration.toMs, true
			}
		})
	}
	step := span.onsetStep()
	if steps, err := q.series(ctx, errorStepsQuery(metrics, step), at, step); err == nil {
		readings.steps(steps, step)
	}
	out := readings.list()
	reading := Reading{Source: metrics.calls, Services: out, Truncated: len(out) >= MaxReadServices, spans: metrics}
	if rolled, err := spanMetricVersions(ctx, q, metrics, span); err == nil {
		reading.Rollouts = rolled
	}
	return reading, nil
}

func probeQuery() string {
	return `group by (__name__) ({__name__=~"` + strings.Join(spanMetricNames(), "|") + `"})`
}

type serviceReadings map[string]*ServiceReading

func newServiceReadings() serviceReadings { return serviceReadings{} }

func (r serviceReadings) get(name string) *ServiceReading {
	s, ok := r[name]
	if !ok {
		s = &ServiceReading{Service: name}
		r[name] = s
	}
	return s
}

func (r serviceReadings) fill(frames []datasource.Frame, set func(*Window, float64)) {
	for _, f := range frames {
		name := f.Labels[serviceLabel]
		v, ok := lastValue(f)
		if name == "" || !ok {
			continue
		}
		s := r.get(name)
		if f.Labels[previousLabel] == previousValue {
			set(&s.Previous, v)
		} else {
			set(&s.Current, v)
		}
	}
}

func (r serviceReadings) steps(frames []datasource.Frame, step time.Duration) {
	for _, f := range frames {
		s, ok := r[f.Labels[serviceLabel]]
		if !ok || len(f.Fields) < 2 {
			continue
		}
		for i, at := range f.Fields[0].Values {
			t, isTime := at.(time.Time)
			v, isNumber := datasource.Float(f.Fields[1].Values[i])
			if isTime && isNumber {
				s.ErrorSteps = append(s.ErrorSteps, Step{At: t.Add(-step).UTC(), PerMinute: v})
			}
		}
	}
}

func (r serviceReadings) list() []ServiceReading {
	out := make([]ServiceReading, 0, len(r))
	for _, s := range r {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b ServiceReading) int {
		return cmp.Or(cmp.Compare(b.Current.Calls+b.Previous.Calls, a.Current.Calls+a.Previous.Calls), cmp.Compare(a.Service, b.Service))
	})
	if len(out) > MaxReadServices {
		out = out[:MaxReadServices]
	}
	return out
}

func lastValue(f datasource.Frame) (float64, bool) {
	if len(f.Fields) < 2 || len(f.Fields[1].Values) == 0 {
		return 0, false
	}
	values := f.Fields[1].Values
	return datasource.Float(values[len(values)-1])
}
