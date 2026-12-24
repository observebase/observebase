package loki

import (
	"context"
	"net/url"
	"strconv"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

const linesNeedLogQuery = `lines need a log query that starts with a stream selector, such as {service_name="checkout"}`

var _ datasource.LineSource = (*Datasource)(nil)

func (d *Datasource) Lines(ctx context.Context, req datasource.LinesRequest) ([]datasource.Frame, error) {
	frames, _, err := d.lines(ctx, req)
	return frames, err
}

func (d *Datasource) lines(ctx context.Context, req datasource.LinesRequest) (frames []datasource.Frame, fetched int, err error) {
	if err := req.Range.Validate(); err != nil {
		return nil, 0, err
	}
	lim := d.opts.Limits.Tighten(req.Query.Limits)
	ctx, cancel := datasource.Bound(ctx, lim.Timeout)
	defer cancel()
	text, err := expand(req.Query, req.Range, datasource.InstantInterval(req.Range, req.Query.MinInterval))
	if err != nil {
		return nil, 0, err
	}
	if !spec.LogQLReturnsLines(text) {
		return nil, 0, datasource.Errorf(datasource.ErrInvalidQuery, "%s", linesNeedLogQuery)
	}
	limit := min(max(req.Limit, 1), maxLogLines)
	params := url.Values{
		"query":     {text},
		"start":     {lokiTime(req.Range.From)},
		"end":       {lokiTime(req.Range.To)},
		"limit":     {strconv.Itoa(limit)},
		"direction": {string(direction(req.Direction))},
	}
	frames, err = d.run(ctx, "/loki/api/v1/query_range", params, lim, limit)
	if err != nil {
		return nil, 0, err
	}
	for _, f := range frames {
		fetched += f.Rows()
	}
	return frames, fetched, nil
}

func direction(d datasource.LineDirection) datasource.LineDirection {
	if d == datasource.Forward {
		return datasource.Forward
	}
	return datasource.Backward
}
