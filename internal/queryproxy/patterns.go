package queryproxy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/logpatterns"
)

const (
	PatternSourceLoki          = "loki"
	PatternSourceElasticsearch = "elasticsearch"
	PatternSourceServer        = "server"

	patternSteps      = 60
	patternBodyField  = "Body"
	patternsNeedBody  = "patterns need a query that selects Body"
	patternsReadTypes = "patterns read Loki, ClickHouse, Elasticsearch and OpenSearch datasources"
)

var patternLevelFields = []string{"level", "SeverityText"}

type PatternsRequest struct {
	Query  datasource.Query
	Range  datasource.TimeRange
	Limit  int
	Sample int
}

type TrendBucket struct {
	Start string `json:"start"`
	Count int64  `json:"count"`
}

type LogPattern struct {
	Pattern string        `json:"pattern"`
	Count   int64         `json:"count"`
	Sample  string        `json:"sample"`
	First   string        `json:"first"`
	Last    string        `json:"last"`
	Trend   []TrendBucket `json:"trend"`
	Level   string        `json:"level"`
}

type LogPatterns struct {
	Source       string       `json:"source"`
	LinesSampled int          `json:"lines_sampled"`
	LinesMatched int64        `json:"lines_matched"`
	Patterns     []LogPattern `json:"patterns"`
	Truncated    bool         `json:"truncated"`
}

func (r *Runner) LogPatterns(ctx context.Context, inst datasource.Instance, req PatternsRequest) (LogPatterns, error) {
	lines, ok := inst.Datasource.(datasource.LineSource)
	if !ok {
		return LogPatterns{}, fmt.Errorf("%w: %s", ErrInvalidRequest, patternsReadTypes)
	}
	if err := req.Range.Validate(); err != nil {
		return LogPatterns{}, err
	}
	if native, ok := inst.Datasource.(datasource.LogPatternSource); ok {
		found, err := r.nativePatterns(ctx, inst.UID, native, req)
		switch {
		case err == nil:
			folded := foldNative(found, req.Limit, req.Range, inst.Datasource.Type())
			if inst.Datasource.Type() != PatternSourceLoki || folded.LinesMatched >= int64(req.Sample) {
				return folded, nil
			}
		case !errors.Is(err, datasource.ErrNotFound):
			return LogPatterns{}, err
		}
	}
	frames, err := r.sampleLines(ctx, inst.UID, lines, req)
	if err != nil {
		return LogPatterns{}, err
	}
	sampled, err := sampledLines(frames)
	if err != nil {
		return LogPatterns{}, err
	}
	patterns, truncated := logpatterns.Cluster(sampled, req.Limit, req.Range.From, req.Range.To)
	out := LogPatterns{Source: PatternSourceServer, LinesSampled: len(sampled), LinesMatched: int64(len(sampled)), Patterns: make([]LogPattern, len(patterns)), Truncated: truncated}
	for i, p := range patterns {
		out.Patterns[i] = LogPattern{Pattern: p.Pattern, Count: p.Count, Sample: p.Sample, First: patternTime(p.First), Last: patternTime(p.Last), Trend: trendOf(p.Trend), Level: p.Level}
	}
	return out, nil
}

func (r *Runner) nativePatterns(ctx context.Context, datasourceUID string, source datasource.LogPatternSource, req PatternsRequest) ([]datasource.NativePattern, error) {
	release, err := r.AcquireUpstreamBounded(ctx, datasourceUID)
	if err != nil {
		return nil, err
	}
	defer release()
	found, err := source.LogPatterns(ctx, datasource.PatternRequest{Query: req.Query, Range: req.Range, Step: max(req.Range.To.Sub(req.Range.From)/patternSteps, time.Second)})
	datasource.NoteQuery(ctx, datasourceUID, req.Query.Text, req.Range, len(found))
	return found, err
}

func (r *Runner) sampleLines(ctx context.Context, datasourceUID string, source datasource.LineSource, req PatternsRequest) ([]datasource.Frame, error) {
	release, err := r.AcquireUpstreamBounded(ctx, datasourceUID)
	if err != nil {
		return nil, err
	}
	defer release()
	query := req.Query
	query.Limits.MaxRows = req.Sample
	frames, err := source.Lines(ctx, datasource.LinesRequest{Query: query, Range: req.Range, Direction: datasource.Backward, Limit: req.Sample})
	datasource.NoteQuery(ctx, datasourceUID, req.Query.Text, req.Range, datasource.FrameRows(frames))
	return frames, err
}

func foldNative(found []datasource.NativePattern, limit int, rng datasource.TimeRange, source string) LogPatterns {
	out := LogPatterns{Source: source, Patterns: []LogPattern{}}
	for _, p := range found {
		var count int64
		var first, last time.Time
		trend := logpatterns.NewTrend(rng.From, rng.To)
		for _, s := range p.Samples {
			count += s.Count
			trend.Add(s.At, s.Count)
			if first.IsZero() || s.At.Before(first) {
				first = s.At
			}
			if s.At.After(last) {
				last = s.At
			}
		}
		if count == 0 {
			continue
		}
		out.LinesMatched += count
		out.Patterns = append(out.Patterns, LogPattern{Pattern: p.Pattern, Count: count, First: patternTime(first), Last: patternTime(last), Trend: trendOf(trend.Buckets()), Level: logpatterns.PatternLevel(p.Pattern)})
	}
	slices.SortStableFunc(out.Patterns, func(a, b LogPattern) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Pattern, b.Pattern))
	})
	if len(out.Patterns) > limit {
		out.Patterns, out.Truncated = out.Patterns[:limit], true
	}
	return out
}

func trendOf(buckets []logpatterns.TrendBucket) []TrendBucket {
	out := make([]TrendBucket, len(buckets))
	for i, b := range buckets {
		out[i] = TrendBucket{Start: patternTime(b.Start), Count: b.Count}
	}
	return out
}

func sampledLines(frames []datasource.Frame) ([]logpatterns.Line, error) {
	var lines []logpatterns.Line
	for _, f := range frames {
		rows := f.Rows()
		if rows == 0 {
			continue
		}
		timeField, bodyField, levelField := -1, -1, -1
		for i, field := range f.Fields {
			switch {
			case timeField < 0 && field.Type == datasource.FieldTime:
				timeField = i
			case bodyField < 0 && strings.EqualFold(field.Name, patternBodyField):
				bodyField = i
			case levelField < 0 && slices.ContainsFunc(patternLevelFields, func(name string) bool { return strings.EqualFold(field.Name, name) }):
				levelField = i
			}
		}
		if bodyField < 0 {
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "%s", patternsNeedBody)
		}
		for row := range rows {
			text, ok := f.Fields[bodyField].Values[row].(string)
			if !ok {
				continue
			}
			lines = append(lines, logpatterns.Line{Time: lineTime(f, timeField, row), Text: text, Level: lineLevel(f, levelField, row)})
		}
	}
	return lines, nil
}

func lineLevel(f datasource.Frame, levelField, row int) string {
	if levelField < 0 || row >= len(f.Fields[levelField].Values) {
		return ""
	}
	level, _ := f.Fields[levelField].Values[row].(string)
	return level
}

func lineTime(f datasource.Frame, timeField, row int) time.Time {
	if ns, ok := datasource.TimeNsOf(f, row); ok {
		return time.Unix(0, ns).UTC()
	}
	if timeField < 0 || row >= len(f.Fields[timeField].Values) {
		return time.Time{}
	}
	at, _ := f.Fields[timeField].Values[row].(time.Time)
	return at.UTC()
}

func patternTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
