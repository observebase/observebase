package clickhouse

import (
	"context"
	"strconv"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	traceLogsSelect = "SELECT Timestamp, SeverityText, Body, ServiceName, TraceId, SpanId, LogAttributes FROM otel_logs WHERE Timestamp >= {from:DateTime64(9, 'UTC')} AND Timestamp <= {to:DateTime64(9, 'UTC')} AND TraceId = {trace:String}"
	traceLogsSpan   = " AND SpanId = {span:String}"
	traceLogsOrder  = " ORDER BY Timestamp DESC LIMIT {n:UInt64}"
)

var _ datasource.TraceLogSource = (*Datasource)(nil)

func (d *Datasource) TraceLogs(ctx context.Context, req datasource.TraceLogsRequest) ([]datasource.Frame, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if err := d.readOnly(ctx); err != nil {
		return nil, err
	}
	lim := d.limits
	lim.MaxRows = req.Limit + 1
	lim.Timeout = d.clampTimeout(lim.Timeout)
	timeout := effectiveTimeout(ctx, lim.Timeout)
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()
	text, params := traceLogsQuery(req)
	rs, err := d.fetchWith(ctx, text, lim, params, nil)
	if err != nil {
		return nil, mapError(ctx, err, timeout)
	}
	return []datasource.Frame{cutFrame(rs, req.Limit)}, nil
}

func traceLogsQuery(req datasource.TraceLogsRequest) (string, ch.Parameters) {
	text := traceLogsSelect
	params := ch.Parameters{
		"from":  parameterTime(req.Range.From),
		"to":    parameterTime(req.Range.To),
		"trace": req.TraceID,
		"n":     strconv.Itoa(req.Limit + 1),
	}
	if req.SpanID != "" {
		text += traceLogsSpan
		params["span"] = req.SpanID
	}
	return text + traceLogsOrder, params
}
