package elasticsearch

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	discoverTimeout    = 10 * time.Second
	discoverWindow     = 24 * time.Hour
	sampleWindow       = 15 * time.Minute
	defaultSampleRows  = 5
	maxSampleRows      = 20
	maxVariableValues  = 10_000
	variableQueryUsage = "unsupported variable query; use label_values(field)"
)

var labelValuesQuery = regexp.MustCompile(`(?s)^label_values\s*\((.*)\)$`)

func (d *Datasource) Discover(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	switch req.Kind {
	case datasource.DiscoverMetrics, datasource.DiscoverInventory:
		return &datasource.Catalog{}, nil
	case datasource.DiscoverLabels, datasource.DiscoverLabelValues, datasource.DiscoverTables, datasource.DiscoverColumns, datasource.DiscoverSampleRows:
	default:
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "discover kind %q is not supported by %s", datasource.TruncateText(string(req.Kind)), d.opts.Flavor)
	}
	ctx, cancel := datasource.Bound(ctx, discoverTimeout)
	defer cancel()
	switch req.Kind {
	case datasource.DiscoverTables:
		return d.discoverTables(ctx, req)
	case datasource.DiscoverSampleRows:
		return d.discoverSample(ctx, req)
	}
	m, err := d.Mapping(ctx)
	if err != nil {
		return nil, err
	}
	switch req.Kind {
	case datasource.DiscoverLabels:
		var names []string
		for name, f := range m.Fields {
			if f.Aggregatable || f.Keyword != "" {
				names = append(names, name)
			}
		}
		kept, _ := datasource.FilterSortLimit(names, req.Search, req.EffectiveLimit())
		return &datasource.Catalog{Labels: kept}, nil
	case datasource.DiscoverColumns:
		names, _ := datasource.FilterSortLimit(m.Names(), req.Search, req.EffectiveLimit())
		columns := make([]datasource.Column, len(names))
		for i, name := range names {
			columns[i] = datasource.Column{Name: name, Type: string(m.Fields[name].Kind)}
		}
		return &datasource.Catalog{Columns: columns}, nil
	}
	return d.discoverLabelValues(ctx, req, m)
}

func (d *Datasource) discoverLabelValues(ctx context.Context, req datasource.DiscoverRequest, m *Mapping) (*datasource.Catalog, error) {
	field, err := m.termsField(req.Label)
	if err != nil {
		return nil, err
	}
	r := req.Range
	if r.From.IsZero() {
		r.To = datasource.Now(ctx)
		r.From = r.To.Add(-discoverWindow)
	}
	limit := req.EffectiveLimit()
	size := limit
	if req.Search != "" {
		size = datasource.MaxDiscoverLimit
	}
	values, _, err := d.termsValues(ctx, field, r, size, nil)
	if err != nil {
		return nil, err
	}
	kept, _ := datasource.FilterSortLimit(values, req.Search, limit)
	return &datasource.Catalog{Values: kept}, nil
}

func (d *Datasource) discoverTables(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	tables, err := d.resolveIndex(ctx)
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(req.Search)
	tables = slices.DeleteFunc(tables, func(t datasource.Table) bool { return !strings.Contains(strings.ToLower(t.Name), search) })
	return &datasource.Catalog{Tables: tables[:min(len(tables), req.EffectiveLimit())]}, nil
}

func (d *Datasource) discoverSample(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	n := req.Limit
	if n <= 0 {
		n = defaultSampleRows
	}
	n = min(n, maxSampleRows)
	roles, err := d.Roles(ctx)
	if err != nil {
		return nil, err
	}
	end := datasource.Now(ctx)
	raw, err := d.search(ctx, map[string]any{
		"size":             n,
		"track_total_hits": false,
		"query":            d.rangeQuery(datasource.TimeRange{From: end.Add(-sampleWindow), To: end}),
		"sort":             []map[string]any{{d.opts.TimeField: map[string]any{"order": "desc", "unmapped_type": "date"}}},
	})
	if err != nil {
		return nil, err
	}
	hits, err := parseHits(raw)
	if err != nil {
		return nil, err
	}
	frame := hitsFrame(hits, roles)
	return &datasource.Catalog{Sample: &frame}, nil
}

func (d *Datasource) termsValues(ctx context.Context, field string, r datasource.TimeRange, size int, filters []any) ([]string, bool, error) {
	query := d.rangeQuery(r)
	if len(filters) > 0 {
		query = map[string]any{"bool": map[string]any{"filter": append([]any{query}, filters...)}}
	}
	raw, err := d.search(ctx, map[string]any{
		"size":             0,
		"track_total_hits": false,
		"query":            query,
		"aggs":             map[string]any{"values": map[string]any{"terms": map[string]any{"field": field, "size": size}}},
	})
	if err != nil {
		return nil, false, err
	}
	var resp struct {
		Aggregations struct {
			Values struct {
				Buckets []struct {
					Key         json.RawMessage `json:"key"`
					KeyAsString string          `json:"key_as_string"`
				} `json:"buckets"`
				SumOtherDocCount int64 `json:"sum_other_doc_count"`
			} `json:"values"`
		} `json:"aggregations"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, false, datasource.Unreadable()
	}
	values := make([]string, 0, len(resp.Aggregations.Values.Buckets))
	for _, b := range resp.Aggregations.Values.Buckets {
		values = append(values, bucketKey(b.Key, b.KeyAsString))
	}
	return values, resp.Aggregations.Values.SumOtherDocCount > 0, nil
}

func bucketKey(key json.RawMessage, asString string) string {
	if asString != "" {
		return asString
	}
	var s string
	if json.Unmarshal(key, &s) == nil {
		return s
	}
	return string(key)
}

func (d *Datasource) VariableValues(ctx context.Context, q datasource.Query, r datasource.TimeRange) ([]string, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	lim := d.opts.Limits.Tighten(q.Limits)
	ctx, cancel := datasource.Bound(ctx, lim.Timeout)
	defer cancel()
	text, err := d.expand(q, r, datasource.InstantInterval(r, q.MinInterval))
	if err != nil {
		return nil, err
	}
	match := labelValuesQuery.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "%s", variableQueryUsage)
	}
	filterText, name := splitLabelValues(match[1])
	if name == "" || strings.ContainsAny(name, ", \t\n\"()") {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "%s", variableQueryUsage)
	}
	m, err := d.Mapping(ctx)
	if err != nil {
		return nil, err
	}
	field, err := m.termsField(name)
	if err != nil {
		return nil, err
	}
	filters, err := d.variableFilters(filterText, q.Filters, m)
	if err != nil {
		return nil, err
	}
	values, more, err := d.termsValues(ctx, field, r, maxVariableValues, filters)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, datasource.Errorf(datasource.ErrLimitExceeded, "variable returned more than %d values", maxVariableValues)
	}
	slices.Sort(values)
	return slices.Compact(values), nil
}

func splitLabelValues(args string) (query, field string) {
	at := strings.LastIndex(args, ",")
	if at < 0 {
		return "", strings.TrimSpace(args)
	}
	return args[:at], strings.TrimSpace(args[at+1:])
}

func (d *Datasource) variableFilters(queryText string, adhoc []datasource.AdhocFilter, m *Mapping) ([]any, error) {
	clauses, err := adhocClauses(m, adhoc)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(queryText) == "" {
		return clauses, nil
	}
	form, body := Classify(queryText, d.opts.QueryLanguage)
	user, err := compileUser(form, body, m)
	if err != nil {
		return nil, err
	}
	return append([]any{user.clause}, clauses...), nil
}
