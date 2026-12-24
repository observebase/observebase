package clickhouse

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/macros"
)

const (
	linesNeedTimestamp  = "the query must select Timestamp"
	parameterTimeFormat = "2006-01-02 15:04:05.000000000"
)

var _ datasource.LineSource = (*Datasource)(nil)

func (d *Datasource) Lines(ctx context.Context, req datasource.LinesRequest) ([]datasource.Frame, error) {
	var frames []datasource.Frame
	unapplied, err := d.readLines(ctx, req.Query, req.Range, readTimeLines, func(ctx context.Context, inner string, lim datasource.Limits, extra ch.Settings, _ bool) error {
		n := min(max(req.Limit, 1), lim.MaxRows)
		lim.MaxRows = n + 1
		rs, err := d.fetchWith(ctx, linesQuery(inner, req.Direction), lim, linesParameters(req.Range, n+1, 0), extra)
		if err != nil {
			return err
		}
		frames = []datasource.Frame{cutFrame(rs, n)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return datasource.MarkUnapplied(frames, unapplied), nil
}

type linesReader func(ctx context.Context, inner string, lim datasource.Limits, extra ch.Settings, timed bool) error

type readMode int

const (
	readPaged readMode = iota
	readTimeLines
	readAsWritten
)

func (d *Datasource) readLines(ctx context.Context, q datasource.Query, r datasource.TimeRange, mode readMode, read linesReader) ([]string, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if err := d.readOnly(ctx); err != nil {
		return nil, err
	}
	lim := d.limits.Tighten(q.Limits)
	exp, err := macros.Expand(macros.ClickHouse, q.Text, macros.Env{Range: wholeMilliseconds(r), Interval: instantInterval(r), Variables: q.Variables, Dashboard: q.Dashboard, User: q.User})
	if err != nil {
		return nil, err
	}
	text, err := d.guard(exp.Text)
	if err != nil {
		return nil, err
	}
	inner, ordered, limitTail, err := splitOrdering(text)
	if err != nil {
		return nil, err
	}
	lim.Timeout = d.clampTimeout(lim.Timeout)
	timeout := effectiveTimeout(ctx, lim.Timeout)
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()
	extra, unapplied, err := d.tableFilters(ctx, text, q.Filters)
	if err != nil {
		return nil, err
	}
	timed, err := d.selectsTimestamp(ctx, inner, lim, extra)
	if err != nil {
		return nil, mapError(ctx, inUsersText(d.parsedAlone(ctx, err, inner, lim, extra), q.Text, exp), timeout)
	}
	timed = timed && mode != readAsWritten
	if !timed && mode == readTimeLines {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "%s", linesNeedTimestamp)
	}
	if !timed {
		if err := requireRange(q.Text, false); err != nil {
			return nil, err
		}
		inner = plainSource(text, ordered)
	} else if limitTail != "" {
		inner = d.limitedInner(ctx, q.Text, text, inner, limitTail, ordered, r, lim, extra)
	}
	if err := read(ctx, inner, lim, extra, timed); err != nil {
		return nil, mapError(ctx, inUsersText(d.parsedAlone(ctx, err, inner, lim, extra), q.Text, exp), timeout)
	}
	return unapplied, nil
}

func (d *Datasource) parsedAlone(ctx context.Context, err error, inner string, lim datasource.Limits, extra ch.Settings) error {
	if _, _, ok := syntaxFailure(err); !ok {
		return err
	}
	_, alone := d.fetchWith(ctx, "EXPLAIN AST "+inner, lim, nil, extra)
	if _, _, ok := syntaxFailure(alone); ok {
		return alone
	}
	return err
}

func wholeMilliseconds(r datasource.TimeRange) datasource.TimeRange {
	from := r.From.Truncate(time.Millisecond)
	to := r.To.Truncate(time.Millisecond)
	if to.Before(r.To) {
		to = to.Add(time.Millisecond)
	}
	return datasource.TimeRange{From: from, To: to}
}

func (d *Datasource) selectsTimestamp(ctx context.Context, inner string, lim datasource.Limits, extra ch.Settings) (bool, error) {
	rs, err := d.fetchWith(ctx, "SELECT * FROM (\n"+inner+"\n) LIMIT 0", lim, nil, extra)
	if err != nil {
		return false, err
	}
	for _, c := range rs.columns {
		if c.name == timestampColumn {
			return true, nil
		}
	}
	return false, nil
}

func plainSource(text string, ordered bool) string {
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), ";"))
	if ordered {
		return text
	}
	return "SELECT * FROM (\n" + text + "\n)\nORDER BY ALL"
}

func plainQuery(inner string, sort *datasource.PageSort) string {
	order := ""
	if sort != nil {
		direction := "ASC"
		if sort.Descending {
			direction = "DESC"
		}
		order = "ORDER BY " + quoteIdent(sort.Column) + " " + direction + "\n"
	}
	return "SELECT * FROM (\n" + inner + "\n)\n" + order + "LIMIT {limit:UInt64}\nOFFSET {offset:UInt64}"
}

func plainCountQuery(inner string) string {
	return "SELECT count() FROM (\n" + inner + "\n)"
}

func plainParameters(limit, offset int) ch.Parameters {
	return ch.Parameters{"limit": strconv.Itoa(limit), "offset": strconv.Itoa(offset)}
}

func (d *Datasource) requireSortColumn(ctx context.Context, inner string, lim datasource.Limits, params ch.Parameters, extra ch.Settings, column string) error {
	rs, err := d.fetchWith(ctx, "SELECT * FROM (\n"+inner+"\n) LIMIT 0", lim, params, extra)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(rs.columns))
	for _, c := range rs.columns {
		if c.name == column {
			return nil
		}
		names = append(names, c.name)
	}
	return datasource.Errorf(datasource.ErrInvalidQuery, "sort column %s is not in the result; the columns are %s", column, strings.Join(names, ", "))
}

func limitedSource(inner, tail string, ordered bool) string {
	if !ordered {
		tail = "ORDER BY " + quoteIdent(timestampColumn) + " DESC\n" + tail
	}
	return "SELECT * FROM (\n" + inner + "\n)\n" + rangeFilter() + strings.TrimSpace(tail)
}

var sourceOnlyCodes = map[int32]bool{47: true, 184: true, 215: true}

func (d *Datasource) limitedInner(ctx context.Context, users, text, inner, tail string, ordered bool, r datasource.TimeRange, lim datasource.Limits, extra ch.Settings) string {
	limited := limitedSource(inner, tail, ordered)
	_, err := d.fetchWith(ctx, "SELECT * FROM (\n"+limited+"\n) LIMIT 0", lim, rangeParameters(r), extra)
	if !tailNeedsTheSource(err) {
		return limited
	}
	return unlimitedSource(users, text, inner)
}

func tailNeedsTheSource(err error) bool {
	var ex *ch.Exception
	return errors.As(err, &ex) && sourceOnlyCodes[ex.Code]
}

func unlimitedSource(users, text, inner string) string {
	if readsRange(users) {
		return plainSource(text, true)
	}
	return inner
}

func linesQuery(inner string, direction datasource.LineDirection) string {
	order := "DESC"
	if direction == datasource.Forward {
		order = "ASC"
	}
	return orderedQuery(inner, quoteIdent(timestampColumn)+" "+order)
}

func pageQuery(inner string, sort *datasource.PageSort) string {
	if sort == nil {
		return linesQuery(inner, datasource.Backward)
	}
	direction := "ASC"
	if sort.Descending {
		direction = "DESC"
	}
	return orderedQuery(inner, quoteIdent(sort.Column)+" "+direction+", "+quoteIdent(timestampColumn)+" DESC")
}

func orderedQuery(inner, order string) string {
	return "SELECT * FROM (\n" + inner + "\n)\n" + rangeFilter() +
		"ORDER BY " + order + "\nLIMIT {limit:UInt64}\nOFFSET {offset:UInt64}"
}

func countQuery(inner string) string {
	return "SELECT count() FROM (\n" + inner + "\n)\n" + rangeFilter()
}

func rangeFilter() string {
	ts := quoteIdent(timestampColumn)
	return "WHERE " + ts + " >= {from:DateTime64(9, 'UTC')} AND " + ts + " < {to:DateTime64(9, 'UTC')}\n"
}

func linesParameters(r datasource.TimeRange, limit, offset int) ch.Parameters {
	params := rangeParameters(r)
	params["limit"] = strconv.Itoa(limit)
	params["offset"] = strconv.Itoa(offset)
	return params
}

func rangeParameters(r datasource.TimeRange) ch.Parameters {
	return ch.Parameters{
		"from": parameterTime(r.From),
		"to":   parameterTime(r.To),
	}
}

func parameterTime(t time.Time) string {
	return t.UTC().Format(parameterTimeFormat)
}
