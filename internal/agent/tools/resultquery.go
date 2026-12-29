package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/runresults"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	noTraceIDColumn = "the query returned no TraceId column; select the trace id as TraceId"
	noLogTimeColumn = "the query returned no time column, so its rows are not log lines; select the time and the text of each line, or save figures as a metrics card"
	noSearchSource  = "%s cannot be searched; its %s datasource must page its rows"

	traceReadSize = datasource.MinPageSize
	maxHistogram  = runresults.MaxLogBuckets
)

type cardRead struct {
	snapshot any
	counts   string
}

func checkCardSource(inst datasource.Instance, signal, language string) (Result, bool) {
	if !slices.Contains(datasource.SignalsOf(inst.Datasource), signal) {
		return invalid("%s is a %s datasource and holds no %s; call list_datasources", inst.UID, inst.Datasource.Type(), signal), false
	}
	allowed := runresults.LanguagesFor(signal, inst.Datasource.Type())
	if !slices.Contains(allowed, language) {
		return invalid("language %q does not fit %s, a %s datasource; its %s query language is %s", language, inst.UID, inst.Datasource.Type(), signal, strings.Join(allowed, " or ")), false
	}
	return Result{}, true
}

func (r *Registry) readCard(ctx context.Context, inst datasource.Instance, signal, query string, rng datasource.TimeRange) (cardRead, Result, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, queryproxy.DraftLimits.Timeout+queryproxy.DraftGrace)
	defer cancel()
	principal, _ := auth.FromContext(ctx)
	user := queryproxy.UserFor(principal)
	switch signal {
	case runresults.Logs:
		return r.logsCard(ctx, inst, query, rng, user)
	case runresults.Traces:
		return r.tracesCard(ctx, inst, query, rng, user)
	}
	return r.metricsCard(ctx, inst, query, rng, user)
}

func cardFailure(inst datasource.Instance, err error) (cardRead, Result, bool, error) {
	res, err := datasourceFailure("Ran a query on "+inst.UID, err)
	return cardRead{}, res, false, err
}

func (r *Registry) metricsCard(ctx context.Context, inst datasource.Instance, query string, rng datasource.TimeRange, user datasource.QueryUser) (cardRead, Result, bool, error) {
	dash, selections, res, ok := adhocDashboard(inst, spec.Timeseries, instantInput{Datasource: inst.UID, Query: query}, "")
	if !ok {
		return cardRead{}, res, false, nil
	}
	out, err := r.deps.Runner.RunPanel(ctx, queryproxy.Request{
		Dashboard: dash, PanelID: adhocPanelID, Range: rng, Selections: selections,
		MaxDataPoints: runresults.MaxPoints, Limits: queryproxy.DraftLimits, Explore: true, User: user,
	})
	if err != nil {
		return cardFailure(inst, err)
	}
	var frames []datasource.Frame
	for _, q := range out.Queries {
		frames = append(frames, q.Frames...)
	}
	series, points := cardSeries(frames)
	shown := series
	if len(shown) > runresults.MaxSeries {
		shown = shown[:runresults.MaxSeries]
	}
	snapshot := runresults.MetricsSnapshot{Series: make([]runresults.Series, len(shown))}
	for i, s := range shown {
		snapshot.Series[i] = runresults.Series{Name: s.name, Labels: s.labels, Points: thinned(s.points, runresults.MaxPoints)}
	}
	counts := plural(len(series), "series", "series")
	if len(shown) < len(series) {
		counts += fmt.Sprintf(", highest %d drawn", len(shown))
	}
	counts += " · " + plural(points, "point", "points")
	return cardRead{snapshot: snapshot, counts: counts}, Result{}, true, nil
}

type readSeries struct {
	name   string
	labels map[string]string
	points []runresults.Point
	peak   float64
}

func cardSeries(frames []datasource.Frame) ([]readSeries, int) {
	var out []readSeries
	total := 0
	for _, f := range frames {
		if !f.IsSeries() {
			continue
		}
		for _, field := range f.Fields[1:] {
			s := readSeries{name: cmp.Or(f.Name, field.Name), labels: f.Labels}
			for row, v := range field.Values {
				at, ok := cardTime(f.Fields[0].Values[row])
				value, isNumber := datasource.Float(v)
				if !ok || !isNumber || math.IsNaN(value) || math.IsInf(value, 0) {
					continue
				}
				s.points = append(s.points, runresults.Point{float64(at.UnixMilli()), value})
				s.peak = max(s.peak, math.Abs(value))
			}
			total += len(s.points)
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b readSeries) int { return cmp.Compare(b.peak, a.peak) })
	return out, total
}

func thinned(points []runresults.Point, limit int) []runresults.Point {
	if len(points) <= limit {
		return append([]runresults.Point{}, points...)
	}
	out := make([]runresults.Point, limit)
	for i := range out {
		out[i] = points[i*(len(points)-1)/(limit-1)]
	}
	return out
}

func cardTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t, true
	case string:
		at, err := time.Parse(time.RFC3339Nano, t)
		return at, err == nil
	}
	return time.Time{}, false
}

type logRow struct {
	at   time.Time
	text string
}

func logFields(f datasource.Frame) (timeField, bodyField int) {
	timeField = slices.IndexFunc(f.Fields, func(field datasource.Field) bool { return field.Type == datasource.FieldTime })
	bodyField = slices.IndexFunc(f.Fields, func(field datasource.Field) bool {
		return field.Type == datasource.FieldString && slices.Contains([]string{"body", "line", "message", "msg", "log"}, strings.ToLower(field.Name))
	})
	if bodyField < 0 {
		bodyField = slices.IndexFunc(f.Fields, func(field datasource.Field) bool {
			return field.Type == datasource.FieldString && field.Name != datasource.TimeNsFieldName
		})
	}
	return timeField, bodyField
}

func logRowsOf(frames []datasource.Frame) ([]logRow, bool) {
	var rows []logRow
	for _, f := range frames {
		timeField, bodyField := logFields(f)
		for row := range f.Rows() {
			var line logRow
			ns, hasNs := datasource.TimeNsOf(f, row)
			switch {
			case hasNs:
				line.at = time.Unix(0, ns).UTC()
			case timeField >= 0:
				line.at, _ = cardTime(f.Fields[timeField].Values[row])
			default:
				return nil, false
			}
			if bodyField >= 0 {
				line.text, _ = f.Fields[bodyField].Values[row].(string)
			}
			rows = append(rows, line)
		}
	}
	return rows, true
}

func (r *Registry) pageOf(ctx context.Context, inst datasource.Instance, query string, rng datasource.TimeRange, size int, user datasource.QueryUser) (queryproxy.PageResult, error) {
	return r.deps.Runner.RunPage(ctx, inst, queryproxy.PageParams{
		UID: inst.UID, Range: rng, Page: 1, PageSize: size,
		Query: datasource.Query{Text: query, Limits: queryproxy.DraftLimits, User: user},
	})
}

func (r *Registry) logsCard(ctx context.Context, inst datasource.Instance, query string, rng datasource.TimeRange, user datasource.QueryUser) (cardRead, Result, bool, error) {
	if _, ok := inst.Datasource.(datasource.PageSource); !ok {
		return cardRead{}, invalid(noSearchSource, inst.UID, inst.Datasource.Type()), false, nil
	}
	page, err := r.pageOf(ctx, inst, query, rng, datasource.MaxPageSize, user)
	if err != nil {
		return cardFailure(inst, err)
	}
	rows, ok := logRowsOf(page.Frames)
	if !ok {
		return cardRead{}, invalid("%s", noLogTimeColumn), false, nil
	}
	patterns, err := r.cardPatterns(ctx, inst, query, rng, user)
	if err != nil {
		return cardRead{}, Result{}, false, err
	}
	snapshot := runresults.LogsSnapshot{Histogram: r.cardHistogram(ctx, inst, query, rng, user, rows), Patterns: patterns, Lines: make([]runresults.Line, 0, runresults.MaxLogLines)}
	for _, row := range rows[:min(len(rows), runresults.MaxLogLines)] {
		snapshot.Lines = append(snapshot.Lines, runresults.Line{At: row.at.UTC().Format(time.RFC3339Nano), Text: clipText(row.text, maxCardText)})
	}
	counts := countWords(totalOf(page, len(rows)), "line", "lines") + " · " + plural(len(patterns), "pattern", "patterns")
	return cardRead{snapshot: snapshot, counts: counts}, Result{}, true, nil
}

const maxCardText = 500

func (r *Registry) cardHistogram(ctx context.Context, inst datasource.Instance, query string, rng datasource.TimeRange, user datasource.QueryUser, rows []logRow) []runresults.Bucket {
	source, ok := inst.Datasource.(datasource.LogVolumeSource)
	if !ok {
		return histogramOf(rows, rng)
	}
	step := max(time.Second, ((rng.To.Sub(rng.From)/maxHistogram)+time.Second-1)/time.Second*time.Second)
	count := int((rng.To.Sub(rng.From) + step - 1) / step)
	release, err := r.deps.Runner.AcquireUpstreamBounded(ctx, inst.UID)
	if err != nil {
		return histogramOf(rows, rng)
	}
	defer release()
	hist, err := source.LogVolume(ctx, datasource.VolumeRequest{
		Query:   datasource.Query{Text: query, Limits: queryproxy.DraftLimits, User: user},
		Range:   datasource.TimeRange{From: rng.From, To: rng.From.Add(time.Duration(count) * step)},
		Counted: rng,
		Step:    step,
	})
	if err != nil {
		return histogramOf(rows, rng)
	}
	volume := hist.Volume()
	out := make([]runresults.Bucket, 0, min(len(volume.Buckets), maxHistogram))
	for _, b := range volume.Buckets[:min(len(volume.Buckets), maxHistogram)] {
		out = append(out, runresults.Bucket{At: b.Start.UTC().Format(time.RFC3339Nano), Count: int(min(b.Error+b.Warning+b.Info+b.Other, math.MaxInt32))})
	}
	return out
}

func histogramOf(rows []logRow, rng datasource.TimeRange) []runresults.Bucket {
	span := rng.To.Sub(rng.From)
	width := max(time.Second, (span+maxHistogram-1)/maxHistogram)
	count := int((span + width - 1) / width)
	if count < 1 {
		return []runresults.Bucket{}
	}
	buckets := make([]runresults.Bucket, count)
	for i := range buckets {
		buckets[i].At = rng.From.Add(time.Duration(i) * width).UTC().Format(time.RFC3339Nano)
	}
	for _, row := range rows {
		i := int(row.at.Sub(rng.From) / width)
		if row.at.IsZero() || i < 0 || i >= count {
			continue
		}
		buckets[i].Count++
	}
	return buckets
}

type total struct {
	n     int64
	exact bool
}

func totalOf(page queryproxy.PageResult, rows int) total {
	switch page.Info.TotalRelation {
	case datasource.TotalExact:
		return total{n: page.Info.Total, exact: true}
	case datasource.TotalAtLeast:
		return total{n: page.Info.Total}
	}
	return total{n: int64(rows), exact: !page.Info.HasNext}
}

func countWords(t total, one, many string) string {
	words := many
	if t.n == 1 {
		words = one
	}
	text := withCommas(t.n) + " " + words
	if !t.exact {
		return "at least " + text
	}
	return text
}

func (r *Registry) cardPatterns(ctx context.Context, inst datasource.Instance, query string, rng datasource.TimeRange, user datasource.QueryUser) ([]runresults.Pattern, error) {
	if _, ok := inst.Datasource.(datasource.LineSource); !ok {
		return []runresults.Pattern{}, nil
	}
	read := func(window datasource.TimeRange, limit int) (queryproxy.LogPatterns, error) {
		return r.deps.Runner.LogPatterns(ctx, inst, queryproxy.PatternsRequest{
			Query: datasource.Query{Text: query, Limits: queryproxy.DraftLimits, User: user}, Range: window, Limit: limit, Sample: defaultPatternSample,
		})
	}
	found, err := read(rng, runresults.MaxLogPatterns)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, err
		}
		return []runresults.Pattern{}, nil
	}
	earlier := map[string]bool{}
	before := datasource.TimeRange{From: rng.From.Add(-rng.To.Sub(rng.From)), To: rng.From}
	if previous, err := read(before, maxPatternLimit); err == nil {
		for _, p := range previous.Patterns {
			earlier[p.Pattern] = true
		}
	} else if ctx.Err() != nil {
		return nil, err
	}
	out := make([]runresults.Pattern, 0, len(found.Patterns))
	for _, p := range found.Patterns[:min(len(found.Patterns), runresults.MaxLogPatterns)] {
		out = append(out, runresults.Pattern{Pattern: clipText(p.Pattern, maxCardText), Count: int(min(p.Count, math.MaxInt32)), New: !earlier[p.Pattern]})
	}
	return out, nil
}

func (r *Registry) tracesCard(ctx context.Context, inst datasource.Instance, query string, rng datasource.TimeRange, user datasource.QueryUser) (cardRead, Result, bool, error) {
	if _, ok := inst.Datasource.(datasource.PageSource); !ok {
		return cardRead{}, invalid(noSearchSource, inst.UID, inst.Datasource.Type()), false, nil
	}
	page, err := r.pageOf(ctx, inst, query, rng, traceReadSize, user)
	if err != nil {
		return cardFailure(inst, err)
	}
	rows, ok := traceRowsOf(page.Frames)
	if !ok {
		return cardRead{}, invalid("%s", noTraceIDColumn), false, nil
	}
	slices.SortStableFunc(rows, func(a, b runresults.TraceRow) int { return cmp.Compare(b.DurationMS, a.DurationMS) })
	shown := rows[:min(len(rows), runresults.MaxTraces)]
	snapshot := runresults.TracesSnapshot{Traces: append([]runresults.TraceRow{}, shown...)}
	counts := countWords(totalOf(page, len(rows)), "trace", "traces")
	return cardRead{snapshot: snapshot, counts: counts}, Result{}, true, nil
}

var (
	traceIDNames   = []string{"traceid", "trace_id"}
	traceNameNames = []string{"spanname", "span_name", "rootspan", "root_span", "name", "operationname"}
	spanCountNames = []string{"spans", "spancount", "span_count"}
	errorCountName = []string{"errors", "errorcount", "error_count"}
	statusNames    = []string{"statuscode", "status_code"}
)

func fieldNamed(f datasource.Frame, names []string) int {
	return slices.IndexFunc(f.Fields, func(field datasource.Field) bool {
		return slices.Contains(names, strings.ToLower(field.Name))
	})
}

func cardNumber(f datasource.Frame, field, row int) float64 {
	if field < 0 {
		return 0
	}
	switch n := f.Fields[field].Values[row].(type) {
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case uint64:
		return float64(n)
	}
	v, _ := datasource.Float(f.Fields[field].Values[row])
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func cardText(f datasource.Frame, field, row int) string {
	if field < 0 {
		return ""
	}
	s, _ := f.Fields[field].Values[row].(string)
	return s
}

func traceRowsOf(frames []datasource.Frame) ([]runresults.TraceRow, bool) {
	var rows []runresults.TraceRow
	for _, f := range frames {
		id := fieldNamed(f, traceIDNames)
		if id < 0 {
			if f.Rows() == 0 {
				continue
			}
			return nil, false
		}
		name, duration := fieldNamed(f, traceNameNames), fieldNamed(f, []string{"duration", "duration_ns"})
		durationMS := fieldNamed(f, []string{"durationms", "duration_ms"})
		spans, errCount, status := fieldNamed(f, spanCountNames), fieldNamed(f, errorCountName), fieldNamed(f, statusNames)
		for row := range f.Rows() {
			ms := cardNumber(f, durationMS, row)
			if duration >= 0 {
				ms = cardNumber(f, duration, row) / float64(time.Millisecond)
			}
			code := strings.ToLower(cardText(f, status, row))
			rows = append(rows, runresults.TraceRow{
				ID: cardText(f, id, row), RootSpan: clipText(cardText(f, name, row), maxCardText), DurationMS: max(ms, 0),
				Spans: int(max(cardNumber(f, spans, row), 0)), Error: cardNumber(f, errCount, row) > 0 || strings.Contains(code, "error"),
			})
		}
	}
	return rows, true
}

func clipText(s string, runes int) string {
	if len(s) <= runes {
		return s
	}
	cut := []rune(s)
	if len(cut) <= runes {
		return s
	}
	return string(cut[:runes])
}
