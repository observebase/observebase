package signals

import (
	"context"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	tempoServerSpans = "{ kind = server }"
	tempoService     = "resource.service.name"
)

var errPartial = datasource.Errorf(datasource.ErrLimitExceeded, "the datasource answered only part of the read")

func readTempoSpans(ctx context.Context, q querier, span readSpan) (Reading, error) {
	current, err := q.traceStats(ctx, tempoStatsRequest(span.mid, span.to))
	if err != nil {
		return Reading{}, err
	}
	previous, err := q.traceStats(ctx, tempoStatsRequest(span.from, span.mid))
	if err != nil {
		return Reading{}, err
	}
	return tempoReading(current, previous)
}

func tempoStatsRequest(from, to time.Time) datasource.TraceStatsRequest {
	return datasource.TraceStatsRequest{
		Query:   tempoServerSpans,
		GroupBy: tempoService,
		Range:   datasource.TimeRange{From: from, To: to},
		Step:    to.Sub(from),
		Limits:  readLimits,
	}
}

func tempoReading(current, previous datasource.TraceStats) (Reading, error) {
	if current.Partial || previous.Partial {
		return Reading{}, errPartial
	}
	cur, prev := tempoWindow(current), tempoWindow(previous)
	if len(cur.services) == 0 && len(prev.services) == 0 {
		return Reading{}, errNoSpanData
	}
	return Reading{Source: tempoServerSpans, Services: pairWindows(cur, prev), Truncated: cur.truncated || prev.truncated}, nil
}

func tempoWindow(stats datasource.TraceStats) *windowRead {
	w := newWindowRead()
	w.truncated = stats.GroupsTruncated
	for _, g := range stats.Groups {
		if g.Value == "" || g.Spans <= 0 {
			continue
		}
		read := Window{Calls: float64(g.Spans), Errors: float64(g.Errors)}
		if g.P95 != nil && finite(*g.P95) && *g.P95 > 0 {
			read.P95Ms, read.HasP95 = *g.P95, true
		}
		w.services[g.Value] = read
	}
	return w
}
