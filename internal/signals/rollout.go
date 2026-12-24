package signals

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	versionLabel     = "service_version"
	versionAttribute = "service.version"
	minRolloutSpans  = 10
	maxVersionRows   = 1000
	versionsDeadline = 5 * time.Second
)

type Rollout struct {
	Service string
	Version string
	At      time.Time
}

type versionSeen struct {
	service, version string
	before, current  float64
	first            time.Time
}

func rolloutsOf(seen []versionSeen, span readSpan) []Rollout {
	earlier := map[string]bool{}
	for _, v := range seen {
		if v.before > 0 {
			earlier[v.service] = true
		}
	}
	newest := map[string]Rollout{}
	for _, v := range seen {
		if !earlier[v.service] || v.before > 0 || v.current < minRolloutSpans || v.first.Before(span.mid) || !v.first.Before(span.to) {
			continue
		}
		have, ok := newest[v.service]
		if !ok || v.first.After(have.At) || v.first.Equal(have.At) && v.version > have.Version {
			newest[v.service] = Rollout{Service: v.service, Version: v.version, At: v.first.UTC()}
		}
	}
	out := make([]Rollout, 0, len(newest))
	for _, r := range newest {
		out = append(out, r)
	}
	sortRollouts(out)
	return out
}

func sortRollouts(list []Rollout) {
	slices.SortFunc(list, func(a, b Rollout) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Service, b.Service))
	})
}

func rollouts(readings []Reading, services []string) []Rollout {
	seen := map[string]bool{}
	var out []Rollout
	for _, r := range readings {
		for _, rollout := range r.Rollouts {
			if seen[rollout.Service] || len(services) > 0 && !slices.Contains(services, rollout.Service) {
				continue
			}
			seen[rollout.Service] = true
			out = append(out, rollout)
		}
	}
	sortRollouts(out)
	return out
}

func spanMetricVersionsQuery(m spanMetrics, step time.Duration) string {
	return "sum by (" + serviceLabel + ", " + versionLabel + ") (increase(" + m.calls + "{" + serverSpans + "," + versionLabel + `!=""}[` + promSeconds(max(step, 2*minOnsetStep)) + "]))"
}

func spanMetricVersions(ctx context.Context, q querier, m spanMetrics, span readSpan) ([]Rollout, error) {
	ctx, cancel := context.WithTimeout(ctx, versionsDeadline)
	defer cancel()
	step := span.onsetStep()
	frames, err := q.series(ctx, spanMetricVersionsQuery(m, step), datasource.TimeRange{From: span.from, To: span.to}, step)
	if err != nil {
		return nil, err
	}
	return rolloutsOf(versionsOfSeries(frames, step, span), span), nil
}

func versionsOfSeries(frames []datasource.Frame, step time.Duration, span readSpan) []versionSeen {
	var seen []versionSeen
	for _, f := range frames {
		v := versionSeen{service: f.Labels[serviceLabel], version: f.Labels[versionLabel]}
		if v.service == "" || v.version == "" || len(f.Fields) < 2 {
			continue
		}
		for i, at := range f.Fields[0].Values {
			t, isTime := at.(time.Time)
			n, isNumber := datasource.Float(f.Fields[1].Values[i])
			if !isTime || !isNumber || !finite(n) || n <= 0 {
				continue
			}
			if !t.After(span.mid) {
				v.before += n
				continue
			}
			v.current += n
			start := t.Add(-step)
			if start.Before(span.mid) {
				start = span.mid
			}
			if v.first.IsZero() || start.Before(v.first) {
				v.first = start
			}
		}
		seen = append(seen, v)
	}
	return seen
}

func versionsQuery(span readSpan) string {
	mid := chTime(span.mid)
	version := "ResourceAttributes['" + versionAttribute + "']"
	return "SELECT toString(ServiceName) AS service, toString(" + version + ") AS version, " +
		"toFloat64(countIf(Timestamp < " + mid + ")) AS spans_previous, " +
		"toFloat64(countIf(Timestamp >= " + mid + ")) AS spans_current, " +
		"toFloat64(toUnixTimestamp(toDateTime(minIf(Timestamp, Timestamp >= " + mid + ")))) AS first_current\n" +
		"FROM " + spansTable + " WHERE Timestamp >= " + chTime(span.from) + " AND Timestamp < " + chTime(span.to) + " AND " + chServerSpans +
		" AND ServiceName != '' AND " + version + " != ''\n" +
		"GROUP BY service, version ORDER BY service, version LIMIT " + strconv.Itoa(maxVersionRows+1)
}

func otelTracesVersions(ctx context.Context, q querier, span readSpan) ([]Rollout, error) {
	ctx, cancel := context.WithTimeout(ctx, versionsDeadline)
	defer cancel()
	frames, err := q.instant(ctx, versionsQuery(span), datasource.TimeRange{From: span.from, To: span.to})
	if err != nil {
		return nil, err
	}
	return rolloutsOf(versionsOfTable(tableOf(frames)), span), nil
}

func versionsOfTable(t table) []versionSeen {
	if t.rows() > maxVersionRows {
		return nil
	}
	seen := make([]versionSeen, 0, t.rows())
	for i := range t.rows() {
		v := versionSeen{service: t.text("service", i), version: t.text("version", i), before: t.number("spans_previous", i), current: t.number("spans_current", i)}
		if v.current > 0 {
			v.first = time.Unix(int64(t.number("first_current", i)), 0).UTC()
		}
		seen = append(seen, v)
	}
	return seen
}
