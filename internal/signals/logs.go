package signals

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/loki"
	"github.com/observebase/observebase/internal/logpatterns"
	"github.com/observebase/observebase/internal/logvolume"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/telemetry"
)

const (
	otelLogs = "otel_logs"

	MinNewPatternLines = 20
	patternServices    = 5
	patternsPerService = 3
	currentPatterns    = 50
	previousPatterns   = logpatterns.MaxClusters
	patternSample      = 2000
	patternConcurrency = 2
)

var (
	errNoLogData       = errors.New("no log data")
	errUnsupportedLogs = errors.New("unsupported log datasource type")
)

var logReaders = map[string]readFunc{
	"loki":       readLokiLogs,
	"clickhouse": readOtelLogs,
}

var lokiLevelLabels = []string{"level", "lvl", "severity_text", "severity", "detected_level"}

var labelName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (q querier) serviceField(ctx context.Context, window time.Duration) (string, error) {
	got, err := q.runner.Services(ctx, queryproxy.ServicesRequest{Datasource: q.in.UID, Signal: telemetry.Logs, Window: min(window, queryproxy.MaxServicesWindow)})
	if err != nil {
		return "", err
	}
	if !labelName.MatchString(got.Field) {
		return "", errNoLogData
	}
	return got.Field, nil
}

func (q querier) patterns(ctx context.Context, text string, rng datasource.TimeRange, limit int) (queryproxy.LogPatterns, error) {
	return q.runner.LogPatterns(ctx, q.in, queryproxy.PatternsRequest{Query: datasource.Query{Text: text, Limits: readLimits}, Range: rng, Limit: limit, Sample: patternSample})
}

func lokiGroups(field string) string {
	return strings.Join(append([]string{field}, lokiLevelLabels...), ", ")
}

func lokiCountsQuery(field, selector string, window time.Duration, offset string) string {
	return "topk(" + strconv.Itoa(readLimits.MaxSeries) + ", sum by (" + lokiGroups(field) + ") (count_over_time(" + selector + "[" + promSeconds(window) + "]" + offset + ")))"
}

func lokiStepsQuery(field, selector string, step time.Duration) string {
	return "sum by (" + lokiGroups(field) + ") (count_over_time(" + selector + "[" + promSeconds(step) + "]))"
}

func isErrorLevel(f datasource.Frame) bool {
	return logvolume.KindOf(loki.VolumeLevel(f.Labels)) == logvolume.Error
}

func readLokiLogs(ctx context.Context, q querier, span readSpan) (Reading, error) {
	window := span.window()
	field, err := q.serviceField(ctx, window)
	if err != nil {
		return Reading{}, err
	}
	selector := "{" + field + `=~".+"}`
	at := datasource.TimeRange{From: span.mid, To: span.to}
	current, err := q.instant(ctx, lokiCountsQuery(field, selector, window, ""), at)
	if err != nil {
		return Reading{}, err
	}
	previous, err := q.instant(ctx, lokiCountsQuery(field, selector, window, " offset "+promSeconds(window)), at)
	if err != nil {
		return Reading{}, err
	}
	readings := newServiceReadings()
	for _, side := range []struct {
		frames []datasource.Frame
		window func(*ServiceReading) *Window
	}{
		{current, func(s *ServiceReading) *Window { return &s.Current }},
		{previous, func(s *ServiceReading) *Window { return &s.Previous }},
	} {
		for _, f := range side.frames {
			name := f.Labels[field]
			v, ok := lastValue(f)
			if name == "" || !ok {
				continue
			}
			w := side.window(readings.get(name))
			w.Calls += v
			if isErrorLevel(f) {
				w.Errors += v
			}
		}
	}
	if len(readings) == 0 {
		return Reading{}, errNoLogData
	}
	step := span.onsetStep()
	var missing []Unavailable
	if frames, err := q.series(ctx, lokiStepsQuery(field, selector, step), at, step); err == nil {
		readings.lokiSteps(frames, field, step)
	} else {
		missing = append(missing, unavailableOf(q.in.UID, telemetry.Logs, err))
	}
	out := readings.list()
	readNewPatterns(ctx, q, span, out, func(service string) string { return "{" + field + "=" + strconv.Quote(service) + "}" })
	return Reading{Source: selector, Services: out, Truncated: len(current) >= readLimits.MaxSeries || len(previous) >= readLimits.MaxSeries, Unavailable: missing}, nil
}

type stepKey struct {
	service string
	at      time.Time
}

func (r serviceReadings) lokiSteps(frames []datasource.Frame, field string, step time.Duration) {
	lines, errs := map[stepKey]float64{}, map[stepKey]float64{}
	for _, f := range frames {
		name := f.Labels[field]
		if _, ok := r[name]; !ok || len(f.Fields) < 2 {
			continue
		}
		isError := isErrorLevel(f)
		for i, when := range f.Fields[0].Values {
			t, isTime := when.(time.Time)
			v, isNumber := datasource.Float(f.Fields[1].Values[i])
			if !isTime || !isNumber {
				continue
			}
			key := stepKey{service: name, at: t.Add(-step).UTC()}
			lines[key] += v
			if isError {
				errs[key] += v
			}
		}
	}
	r.addSteps(lines, errs, step)
}

func (r serviceReadings) addSteps(lines, errs map[stepKey]float64, step time.Duration) {
	perMinute := time.Minute.Seconds() / step.Seconds()
	for key, v := range lines {
		s := r[key.service]
		s.LineSteps = append(s.LineSteps, Step{At: key.at, PerMinute: v * perMinute})
		s.ErrorSteps = append(s.ErrorSteps, Step{At: key.at, PerMinute: errs[key] * perMinute})
	}
	for _, s := range r {
		byTime := func(a, b Step) int { return a.At.Compare(b.At) }
		slices.SortFunc(s.LineSteps, byTime)
		slices.SortFunc(s.ErrorSteps, byTime)
	}
}

func chErrorLogs() string {
	aliases := logvolume.Aliases(logvolume.Error)
	for i, a := range aliases {
		aliases[i] = "'" + a + "'"
	}
	return "lower(SeverityText) IN (" + strings.Join(aliases, ", ") + ")"
}

func logWindowsQuery(span readSpan) string {
	mid := chTime(span.mid)
	current, previous := "Timestamp >= "+mid, "Timestamp < "+mid
	failing := chErrorLogs()
	return "SELECT toString(ServiceName) AS service, " +
		"toFloat64(countIf(" + current + ")) AS lines_current, " +
		"toFloat64(countIf(" + previous + ")) AS lines_previous, " +
		"toFloat64(countIf(" + current + " AND " + failing + ")) AS errors_current, " +
		"toFloat64(countIf(" + previous + " AND " + failing + ")) AS errors_previous\n" +
		"FROM " + otelLogs + " WHERE Timestamp >= " + chTime(span.from) + " AND Timestamp < " + chTime(span.to) + " AND ServiceName != ''\n" +
		"GROUP BY service ORDER BY lines_current + lines_previous DESC, service LIMIT " + strconv.Itoa(MaxReadServices+1)
}

func logBucketsQuery(span readSpan, step time.Duration) string {
	stepSeconds := strconv.FormatInt(int64(step/time.Second), 10)
	return "SELECT toString(ServiceName) AS service, " +
		"toFloat64(intDiv(toUnixTimestamp(Timestamp) - " + strconv.FormatInt(span.mid.Unix(), 10) + ", " + stepSeconds + ")) AS bucket, " +
		"toFloat64(count()) AS lines, toFloat64(countIf(" + chErrorLogs() + ")) AS errors\n" +
		"FROM " + otelLogs + " WHERE Timestamp >= " + chTime(span.mid) + " AND Timestamp < " + chTime(span.to) + " AND ServiceName != ''\n" +
		"GROUP BY service, bucket ORDER BY service, bucket LIMIT " + strconv.Itoa(readLimits.MaxRows)
}

func chQuoted(text string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
}

func clickhouseLinesQuery(service string) string {
	return "SELECT Timestamp, SeverityText, Body FROM " + otelLogs + " WHERE $__timeFilter(Timestamp) AND ServiceName = " + chQuoted(service) + " ORDER BY Timestamp DESC"
}

func readOtelLogs(ctx context.Context, q querier, span readSpan) (Reading, error) {
	frames, err := q.instant(ctx, logWindowsQuery(span), datasource.TimeRange{From: span.from, To: span.to})
	if err != nil {
		return Reading{}, err
	}
	table := tableOf(frames)
	if table.rows() == 0 {
		return Reading{}, errNoLogData
	}
	readings := newServiceReadings()
	for i := range table.rows() {
		name := table.text("service", i)
		if name == "" {
			continue
		}
		s := readings.get(name)
		s.Current.Calls, s.Previous.Calls = table.number("lines_current", i), table.number("lines_previous", i)
		s.Current.Errors, s.Previous.Errors = table.number("errors_current", i), table.number("errors_previous", i)
	}
	step := span.onsetStep()
	var missing []Unavailable
	buckets, err := q.instant(ctx, logBucketsQuery(span, step), datasource.TimeRange{From: span.mid, To: span.to})
	if err != nil {
		missing = append(missing, unavailableOf(q.in.UID, telemetry.Logs, err))
	} else {
		b := tableOf(buckets)
		lines, errs := map[stepKey]float64{}, map[stepKey]float64{}
		for i := range b.rows() {
			name := b.text("service", i)
			if _, ok := readings[name]; !ok {
				continue
			}
			key := stepKey{service: name, at: span.mid.Add(time.Duration(b.number("bucket", i)) * step).UTC()}
			lines[key], errs[key] = b.number("lines", i), b.number("errors", i)
		}
		readings.addSteps(lines, errs, step)
	}
	out := readings.list()
	readNewPatterns(ctx, q, span, out, clickhouseLinesQuery)
	return Reading{Source: otelLogs, Services: out, Truncated: table.rows() > MaxReadServices, Unavailable: missing}, nil
}

func readNewPatterns(ctx context.Context, q querier, span readSpan, services []ServiceReading, queryFor func(service string) string) {
	var group errgroup.Group
	group.SetLimit(patternConcurrency)
	read := 0
	for i := range services {
		if read == patternServices {
			break
		}
		if services[i].Current.Calls < MinNewPatternLines {
			continue
		}
		read++
		group.Go(func() error {
			services[i].NewPatterns = newPatternsOf(ctx, q, span, queryFor(services[i].Service))
			return nil
		})
	}
	_ = group.Wait()
}

func newPatternsOf(ctx context.Context, q querier, span readSpan, text string) []NewPattern {
	current, err := q.patterns(ctx, text, datasource.TimeRange{From: span.mid, To: span.to}, currentPatterns)
	if err != nil {
		return nil
	}
	previous, err := q.patterns(ctx, text, datasource.TimeRange{From: span.from, To: span.mid}, previousPatterns)
	if err != nil || previous.Truncated || previous.LinesSampled >= patternSample || previous.Source != current.Source {
		return nil
	}
	seen := map[string]bool{}
	for _, p := range previous.Patterns {
		seen[p.Pattern] = true
	}
	stepMinutes := span.window().Minutes() / logpatterns.TrendBuckets
	var out []NewPattern
	for _, p := range current.Patterns {
		if p.Count < MinNewPatternLines || seen[p.Pattern] {
			continue
		}
		found := NewPattern{Pattern: p.Pattern, Lines: p.Count}
		found.First, _ = time.Parse(time.RFC3339Nano, p.First)
		for _, b := range p.Trend {
			if start, err := time.Parse(time.RFC3339Nano, b.Start); err == nil {
				found.Steps = append(found.Steps, Step{At: start.UTC(), PerMinute: float64(b.Count) / stepMinutes})
			}
		}
		out = append(out, found)
		if len(out) == patternsPerService {
			break
		}
	}
	return out
}
