package prometheus

import (
	"context"
	"fmt"

	"github.com/observebase/observebase/internal/datasource"
)

const dependencyQuery = `sum by (client, server) (increase(traces_service_graph_request_total{client!="",server!="",connection_type!="virtual_node"}[%s])) > 0`

var _ datasource.DependencySource = (*Datasource)(nil)

func (d *Datasource) Dependencies(ctx context.Context, r datasource.TimeRange) ([]datasource.ServiceDependency, error) {
	frames, err := d.QueryInstant(ctx, datasource.Query{Text: fmt.Sprintf(dependencyQuery, promDuration(r.To.Sub(r.From)))}, r)
	if err != nil {
		return nil, err
	}
	var out []datasource.ServiceDependency
	for _, frame := range frames {
		for _, field := range frame.Fields {
			if field.Type != datasource.FieldNumber || len(field.Values) == 0 {
				continue
			}
			calls, _ := field.Values[0].(float64)
			out = append(out, datasource.ServiceDependency{Parent: frame.Labels["client"], Child: frame.Labels["server"], Calls: int64(calls)})
		}
	}
	return out, nil
}
