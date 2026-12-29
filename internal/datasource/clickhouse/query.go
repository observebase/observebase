package clickhouse

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/macros"
)

const (
	variableMaxRows = 10000
	maxLogLines     = 5000
	maxResultBytes  = 32 << 20
)

func (d *Datasource) QueryRange(ctx context.Context, q datasource.Query, r datasource.TimeRange, step time.Duration) ([]datasource.Frame, error) {
	if step < time.Second {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "step must be at least 1s")
	}
	if q.Format == "table" || q.Format == datasource.FormatLogs {
		return d.rawQuery(ctx, q, r, step)
	}
	rs, lim, unapplied, err := d.run(ctx, q, r, step, d.limits.Tighten(q.Limits))
	if err != nil {
		return nil, err
	}
	frames := rs.seriesFrames()
	if len(frames) > lim.MaxSeries {
		return nil, datasource.Errorf(datasource.ErrLimitExceeded, "result exceeds %d series", lim.MaxSeries)
	}
	frames, err = checkPoints(frames, lim)
	if err != nil {
		return nil, err
	}
	return datasource.MarkUnapplied(frames, unapplied), nil
}

func (d *Datasource) QueryInstant(ctx context.Context, q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	return d.rawQuery(ctx, q, r, max(instantInterval(r), q.MinInterval))
}

func (d *Datasource) rawQuery(ctx context.Context, q datasource.Query, r datasource.TimeRange, interval time.Duration) ([]datasource.Frame, error) {
	rs, lim, unapplied, err := d.run(ctx, q, r, interval, d.limits.Tighten(q.Limits))
	var frames []datasource.Frame
	if err == nil {
		frames, err = rawFrames(rs, lim, unapplied)
	}
	if q.Format == datasource.FormatLogs && errors.Is(err, datasource.ErrLimitExceeded) {
		if newest, linesErr := d.Lines(ctx, datasource.LinesRequest{Query: q, Range: r, Limit: min(lim.MaxPoints, maxLogLines)}); linesErr == nil {
			return newest, nil
		}
	}
	return frames, err
}

func (d *Datasource) VariableValues(ctx context.Context, q datasource.Query, r datasource.TimeRange) ([]string, error) {
	lim := d.limits.Tighten(q.Limits).Tighten(datasource.Limits{MaxRows: variableMaxRows})
	rs, _, _, err := d.run(ctx, q, r, instantInterval(r), lim)
	if err != nil {
		return nil, err
	}
	if len(rs.columns) == 0 {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "variable query returned no columns")
	}
	var values []string
	for _, row := range rs.rows {
		if row[0] == nil {
			continue
		}
		v := variableString(row[0])
		if !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	return values, nil
}

func variableString(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return stringOf(v)
}

func checkPoints(frames []datasource.Frame, lim datasource.Limits) ([]datasource.Frame, error) {
	if datasource.Points(frames) > lim.MaxPoints {
		return nil, datasource.Errorf(datasource.ErrLimitExceeded, "result exceeds %d points", lim.MaxPoints)
	}
	return frames, nil
}

func rawFrames(rs *resultSet, lim datasource.Limits, unapplied []string) ([]datasource.Frame, error) {
	frame := rs.tableFrame()
	if frame.Rows() > lim.MaxPoints {
		return nil, datasource.Errorf(datasource.ErrLimitExceeded, "result exceeds %d points", lim.MaxPoints)
	}
	return datasource.MarkUnapplied([]datasource.Frame{frame}, unapplied), nil
}

func cutFrame(rs *resultSet, n int) datasource.Frame {
	if len(rs.rows) <= n {
		return rs.tableFrame()
	}
	rs.rows = rs.rows[:n]
	frame := rs.tableFrame()
	frame.Meta = &datasource.FrameMeta{Truncated: true}
	return frame
}

func instantInterval(r datasource.TimeRange) time.Duration {
	return max(time.Second, r.To.Sub(r.From)/1000)
}

func (d *Datasource) run(ctx context.Context, q datasource.Query, r datasource.TimeRange, interval time.Duration, lim datasource.Limits) (*resultSet, datasource.Limits, []string, error) {
	if err := r.Validate(); err != nil {
		return nil, lim, nil, err
	}
	if err := d.readOnly(ctx); err != nil {
		return nil, lim, nil, err
	}
	exp, err := macros.Expand(macros.ClickHouse, q.Text, macros.Env{Range: r, Interval: interval, Variables: q.Variables, Dashboard: q.Dashboard, User: q.User})
	if err != nil {
		return nil, lim, nil, err
	}
	text, err := d.guard(exp.Text)
	if err != nil {
		return nil, lim, nil, err
	}
	if q.Explore {
		if err := requireRange(q.Text, false); err != nil {
			return nil, lim, nil, err
		}
	}
	q.Expanded(text)
	lim.Timeout = d.clampTimeout(lim.Timeout)
	timeout := effectiveTimeout(ctx, lim.Timeout)
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()
	extra, unapplied, err := d.tableFilters(ctx, text, q.Filters)
	if err != nil {
		return nil, lim, nil, err
	}
	rs, err := d.fetchWith(ctx, text, lim, nil, extra)
	if err != nil {
		return nil, lim, nil, mapError(ctx, inUsersText(err, q.Text, exp), timeout)
	}
	return rs, lim, unapplied, nil
}

func (d *Datasource) fetch(ctx context.Context, text string, lim datasource.Limits, params ch.Parameters) (*resultSet, error) {
	return d.fetchWith(ctx, text, lim, params, nil)
}

func (d *Datasource) fetchWith(ctx context.Context, text string, lim datasource.Limits, params ch.Parameters, extra ch.Settings) (*resultSet, error) {
	ctx = ch.Context(ctx, queryOptions(lim, params, extra)...)
	rows, err := d.conn.Query(ctx, text)
	if err != nil {
		return nil, &sentError{err: err, statement: text}
	}
	return scanRows(rows, lim.MaxRows)
}

func queryOptions(lim datasource.Limits, params ch.Parameters, extra ch.Settings) []ch.QueryOption {
	settings := ch.Settings{
		"max_execution_time":   int(max(1, (lim.Timeout+time.Second-1)/time.Second)),
		"max_result_rows":      lim.MaxRows,
		"max_result_bytes":     maxResultBytes,
		"result_overflow_mode": "throw",
	}
	maps.Copy(settings, extra)
	opts := []ch.QueryOption{ch.WithSettings(settings)}
	if len(params) > 0 {
		opts = append(opts, ch.WithParameters(params))
	}
	return opts
}

func quoteIdent(name string) string {
	out := make([]byte, 0, len(name)+2)
	out = append(out, '`')
	for i := 0; i < len(name); i++ {
		if name[i] == '`' || name[i] == '\\' {
			out = append(out, '\\')
		}
		out = append(out, name[i])
	}
	return string(append(out, '`'))
}

func quoteString(value string) string {
	out := make([]byte, 0, len(value))
	out = append(out, '\'')
	for i := 0; i < len(value); i++ {
		if value[i] == '\'' || value[i] == '\\' {
			out = append(out, '\\')
		}
		out = append(out, value[i])
	}
	return string(append(out, '\''))
}
