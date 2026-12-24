package clickhouse

import (
	"context"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/observebase/observebase/internal/datasource"
)

var (
	_ datasource.PageSource    = (*Datasource)(nil)
	_ datasource.SortablePages = (*Datasource)(nil)
)

func (d *Datasource) PagesByOffset() bool { return true }

func (d *Datasource) SortsPages() bool { return true }

func (d *Datasource) QueryPage(ctx context.Context, req datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error) {
	page := max(req.Page, 1)
	offset := (page - 1) * req.PageSize
	var (
		frames []datasource.Frame
		info   datasource.PageInfo
	)
	unapplied, err := d.readLines(ctx, req.Query, req.Range, pageMode(req), func(ctx context.Context, inner string, lim datasource.Limits, extra ch.Settings, timed bool) error {
		lim.MaxRows = min(req.PageSize, lim.MaxRows)
		sort := pageSort(req, timed)
		pageSQL, params := plainQuery(inner, sort), plainParameters(lim.MaxRows, offset)
		countSQL, countParams := plainCountQuery(inner), ch.Parameters(nil)
		if timed {
			pageSQL, params = pageQuery(inner, sort), linesParameters(req.Range, lim.MaxRows, offset)
			countSQL, countParams = countQuery(inner), rangeParameters(req.Range)
		}
		if sort != nil {
			if err := d.requireSortColumn(ctx, inner, lim, countParams, extra, sort.Column); err != nil {
				return err
			}
		}
		rs, err := d.fetchWith(ctx, pageSQL, lim, params, extra)
		if err != nil {
			return err
		}
		lim.MaxRows = 1
		counted, err := d.fetchWith(ctx, countSQL, lim, countParams, extra)
		if err != nil {
			return err
		}
		total, ok := countOf(counted)
		if !ok {
			return datasource.Errorf(datasource.ErrUnavailable, "the count query returned no number")
		}
		frame := rs.columnsFrame()
		if timed {
			frame = rs.tableFrame()
		}
		frames = []datasource.Frame{frame}
		info = pageInfo(page, req.PageSize, offset, len(rs.rows), total)
		info.Plain = !timed
		return nil
	})
	if err != nil {
		return nil, datasource.PageInfo{}, err
	}
	return datasource.MarkUnapplied(frames, unapplied), info, nil
}

func pageSort(req datasource.PageRequest, timed bool) *datasource.PageSort {
	if !timed && !req.AsWritten && req.Sort != nil && req.Sort.Column == timestampColumn {
		return nil
	}
	return req.Sort
}

func pageMode(req datasource.PageRequest) readMode {
	if req.AsWritten {
		return readAsWritten
	}
	return readPaged
}

func pageInfo(page, pageSize, offset, rows, total int) datasource.PageInfo {
	info := datasource.PageInfo{Page: page, PageSize: pageSize, Total: int64(total), TotalRelation: datasource.TotalExact, HasNext: offset+rows < total}
	if info.HasNext {
		info.Next = &datasource.PageCursor{Page: page + 1}
	}
	return info
}
