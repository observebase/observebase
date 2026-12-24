package tempo

import (
	"context"
	"slices"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/otlphttp"
)

const pagingNeedsSearch = "paging needs a TraceQL search"

var _ datasource.PageSource = (*Datasource)(nil)

func (d *Datasource) PagesByOffset() bool { return false }

func (d *Datasource) QueryPage(ctx context.Context, req datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error) {
	if err := req.Range.Validate(); err != nil {
		return nil, datasource.PageInfo{}, err
	}
	lim := d.opts.Limits.Tighten(req.Query.Limits)
	ctx, cancel := datasource.Bound(ctx, lim.Timeout)
	defer cancel()
	text, err := expandQuery(req.Query, req.Range)
	if err != nil {
		return nil, datasource.PageInfo{}, err
	}
	if _, ok := otlphttp.TraceIDOf(text); ok {
		return nil, datasource.PageInfo{}, datasource.Errorf(datasource.ErrInvalidQuery, "%s", pagingNeedsSearch)
	}
	page, limit, rng := max(req.Page, 1), req.PageSize+1, req.Range
	shown := func(otlphttp.Row) bool { return false }
	if c := req.Cursor; c != nil {
		page, limit, rng.To = c.Page, limit+len(c.Seen), time.Unix(0, c.EndNs)
		shown = func(r otlphttp.Row) bool { return r.Start.UnixNano() >= c.EndNs || slices.Contains(c.Seen, r.TraceID) }
	}
	rows, metrics, err := d.searchRows(ctx, text, rng, limit)
	if err != nil {
		return nil, datasource.PageInfo{}, err
	}
	fetched := len(rows)
	rows = slices.DeleteFunc(rows, shown)
	hasNext := len(rows) > req.PageSize || fetched >= limit || metrics.cut && len(rows) > 0
	rows = rows[:min(len(rows), req.PageSize)]
	info := datasource.PageInfo{Page: page, PageSize: req.PageSize, HasNext: hasNext, TotalRelation: datasource.TotalUnknown}
	if !metrics.partial() {
		info.Total, info.TotalRelation = datasource.PageTotal(page, req.PageSize, len(rows), hasNext)
	}
	if hasNext && len(rows) > 0 {
		if info.Next, err = nextCursor(rows, page, req.PageSize); err != nil {
			return nil, datasource.PageInfo{}, err
		}
	}
	return pageFrames(rows, metrics), info, nil
}

func pageFrames(rows []otlphttp.Row, metrics searchMetrics) []datasource.Frame {
	if len(rows) == 0 && metrics.partial() {
		return []datasource.Frame{{Fields: []datasource.Field{}, Meta: searchMeta(metrics, false)}}
	}
	if len(rows) == 0 {
		return []datasource.Frame{}
	}
	var meta *datasource.FrameMeta
	if metrics.partial() || metrics.TotalJobs > 0 {
		meta = searchMeta(metrics, false)
	}
	return []datasource.Frame{traceFrame(rows, meta)}
}

func nextCursor(rows []otlphttp.Row, page, pageSize int) (*datasource.PageCursor, error) {
	oldest := rows[len(rows)-1].Start
	var boundary []string
	for _, r := range rows {
		if r.Start.Truncate(time.Second).Equal(oldest.Truncate(time.Second)) {
			boundary = append(boundary, r.TraceID)
		}
	}
	if len(boundary) == pageSize {
		return nil, datasource.Errorf(datasource.ErrLimitExceeded, "%s", datasource.PageTimestampShared)
	}
	return &datasource.PageCursor{Page: page + 1, EndNs: oldest.UnixNano() + 1, Seen: boundary}, nil
}
