package clickhouse

import (
	"context"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/observebase/observebase/internal/datasource"
)

const dependencyQuery = "SELECT p.ServiceName AS Parent, c.ServiceName AS Child, count() AS Calls\n" +
	"FROM (SELECT TraceId, ParentSpanId, ServiceName FROM otel_traces WHERE Timestamp >= {from:DateTime64(9, 'UTC')} AND Timestamp <= {to:DateTime64(9, 'UTC')} AND ParentSpanId != '' AND ServiceName != '') AS c\n" +
	"INNER JOIN (SELECT TraceId, SpanId, ServiceName FROM otel_traces WHERE Timestamp >= {from:DateTime64(9, 'UTC')} AND Timestamp <= {to:DateTime64(9, 'UTC')} AND ServiceName != '') AS p ON c.TraceId = p.TraceId AND c.ParentSpanId = p.SpanId\n" +
	"WHERE p.ServiceName != c.ServiceName GROUP BY Parent, Child ORDER BY Calls DESC, Parent, Child LIMIT 1000"

var _ datasource.DependencySource = (*Datasource)(nil)

func (d *Datasource) Dependencies(ctx context.Context, r datasource.TimeRange) ([]datasource.ServiceDependency, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	var out []datasource.ServiceDependency
	err := d.read(ctx, d.limits, func(ctx context.Context) error {
		rs, err := d.fetch(ctx, dependencyQuery, d.limits, ch.Parameters{"from": parameterTime(r.From), "to": parameterTime(r.To)})
		if err != nil {
			return err
		}
		for _, row := range rs.rows {
			calls, _ := toFloat(row[2])
			out = append(out, datasource.ServiceDependency{Parent: stringOf(row[0]), Child: stringOf(row[1]), Calls: int64(calls)})
		}
		return nil
	})
	return out, err
}
