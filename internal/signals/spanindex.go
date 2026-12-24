package signals

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
)

const (
	spanIndexService  = "process.serviceName"
	spanIndexDuration = "duration"
	spanIndexWindow   = "window"
	spanIndexByName   = "service"
	spanIndexP95      = "p95"
	spanIndexSource   = "jaeger spans"
	microsPerMilli    = 1000
	windowCurrent     = "current"
	windowPrevious    = "previous"
)

func spanTag(key, value string) map[string]any {
	return map[string]any{"bool": map[string]any{"minimum_should_match": 1, "should": []any{
		map[string]any{"term": map[string]any{"tag." + tagField(key): value}},
		map[string]any{"nested": map[string]any{
			"path":            "tags",
			"ignore_unmapped": true,
			"query": map[string]any{"bool": map[string]any{"filter": []any{
				map[string]any{"term": map[string]any{"tags.key": key}},
				map[string]any{"term": map[string]any{"tags.value": value}},
			}}},
		}},
	}}}
}

func tagField(key string) string { return strings.ReplaceAll(key, ".", "@") }

func partial(frames []datasource.Frame) bool {
	return slices.ContainsFunc(frames, func(f datasource.Frame) bool { return f.Meta != nil && f.Meta.Partial })
}

func spanIndexQuery(span readSpan, errorsOnly bool) string {
	filter := []any{spanTag("span.kind", "server")}
	byService := map[string]any{"terms": map[string]any{"field": spanIndexService, "size": MaxReadServices + 1}}
	if errorsOnly {
		filter = append(filter, map[string]any{"bool": map[string]any{"minimum_should_match": 1, "should": []any{spanTag("error", "true"), spanTag("otel.status_code", "ERROR")}}})
	} else {
		byService["aggs"] = map[string]any{spanIndexP95: map[string]any{"percentiles": map[string]any{"field": spanIndexDuration, "percents": []float64{95}}}}
	}
	body := map[string]any{
		"query": map[string]any{"bool": map[string]any{"filter": filter}},
		"aggs": map[string]any{spanIndexWindow: map[string]any{
			"date_range": map[string]any{"field": elasticsearch.JaegerTimeField, "ranges": []any{
				map[string]any{"key": windowPrevious, "from": span.from.UnixMilli(), "to": span.mid.UnixMilli()},
				map[string]any{"key": windowCurrent, "from": span.mid.UnixMilli(), "to": span.to.UnixMilli()},
			}},
			"aggs": map[string]any{spanIndexByName: byService},
		}},
	}
	text, _ := json.Marshal(body)
	return string(text)
}

func readSpanIndex(ctx context.Context, q querier, span readSpan) (Reading, error) {
	index, ok := q.in.Datasource.(datasource.SpanIndexSource)
	if !ok || index.SpanFormat() != elasticsearch.SpansJaeger {
		return Reading{}, errNotSpanIndex
	}
	rng := datasource.TimeRange{From: span.from, To: span.to}
	calls, err := q.instant(ctx, spanIndexQuery(span, false), rng)
	if err != nil {
		return Reading{}, err
	}
	errs, err := q.instant(ctx, spanIndexQuery(span, true), rng)
	if err != nil {
		return Reading{}, err
	}
	out, err := spanIndexReading(calls, errs)
	if err != nil {
		return Reading{}, err
	}
	out.Source = spanIndexSource
	if named, ok := q.in.Datasource.(datasource.IndexSource); ok {
		if pattern, _ := named.Index(); pattern != "" {
			out.Source = pattern
		}
	}
	return out, nil
}

func spanIndexReading(calls, errs []datasource.Frame) (Reading, error) {
	if partial(calls) || partial(errs) {
		return Reading{}, errPartial
	}
	windows := map[string]*windowRead{windowCurrent: newWindowRead(), windowPrevious: newWindowRead()}
	table := tableOf(calls)
	for i := range table.rows() {
		w, ok := windows[table.text(elasticsearch.JaegerTimeField, i)]
		name := table.text(spanIndexService, i)
		if !ok || name == "" {
			continue
		}
		if len(w.services) == MaxReadServices {
			w.truncated = true
			continue
		}
		read := Window{Calls: table.number("count", i)}
		if p95 := table.number(spanIndexP95+" 95", i) / microsPerMilli; p95 > 0 && finite(p95) {
			read.P95Ms, read.HasP95 = p95, true
		}
		w.services[name] = read
	}
	errors := tableOf(errs)
	for i := range errors.rows() {
		w, ok := windows[errors.text(elasticsearch.JaegerTimeField, i)]
		name := errors.text(spanIndexService, i)
		if !ok {
			continue
		}
		if read, seen := w.services[name]; seen {
			read.Errors = errors.number("count", i)
			w.services[name] = read
		}
	}
	cur, prev := windows[windowCurrent], windows[windowPrevious]
	if len(cur.services) == 0 && len(prev.services) == 0 {
		return Reading{}, errNoSpanData
	}
	return Reading{Services: pairWindows(cur, prev), Truncated: cur.truncated || prev.truncated}, nil
}
