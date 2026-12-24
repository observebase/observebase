package prometheus

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/macros"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	discoverTimeout     = 10 * time.Second
	maxVariableValues   = 10_000
	maxMetadataMetrics  = 2000
	maxTargetedMetadata = 10
	metricNameLabel     = "__name__"
	variableQueryUsage  = "unsupported variable query; use label_values(...)"
	everySeries         = `{__name__=~".+"}`
	maxInventorySeries  = datasource.MaxDiscoverLimit * 50
)

var (
	labelValuesQuery = regexp.MustCompile(`(?s)^label_values\s*\((.*)\)$`)
)

type metricMetadata struct {
	Type string `json:"type"`
	Help string `json:"help"`
	Unit string `json:"unit"`
}

func (d *Datasource) Discover(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	switch req.Kind {
	case datasource.DiscoverMetrics, datasource.DiscoverLabels, datasource.DiscoverLabelValues, datasource.DiscoverInventory:
	default:
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "discover kind %q is not supported by prometheus", datasource.TruncateText(string(req.Kind)))
	}
	if req.Kind == datasource.DiscoverLabelValues {
		if err := validateLabel(req.Label); err != nil {
			return nil, err
		}
	}
	ctx, cancel := datasource.Bound(ctx, discoverTimeout)
	defer cancel()
	end := datasource.Now(ctx)
	start := end.Add(-lookback)
	if !req.Range.From.IsZero() {
		start, end = req.Range.From, req.Range.To
	}
	form := url.Values{
		"start": {unixSeconds(start)},
		"end":   {unixSeconds(end)},
	}
	if req.Metric != "" && req.Kind != datasource.DiscoverMetrics {
		form.Set("match[]", metricMatcher(req.Metric))
	}
	limit := req.EffectiveLimit()
	switch req.Kind {
	case datasource.DiscoverInventory:
		return d.discoverInventory(ctx, form, req.Scope)
	case datasource.DiscoverMetrics:
		return d.discoverMetrics(ctx, form, req.Search, limit)
	case datasource.DiscoverLabels:
		names, err := d.getStrings(ctx, "/api/v1/labels", form)
		if err != nil {
			return nil, err
		}
		names = slices.DeleteFunc(names, func(n string) bool { return n == metricNameLabel })
		labels, cut := datasource.FilterSortLimit(names, req.Search, limit)
		return &datasource.Catalog{Labels: labels, Truncated: cut}, nil
	}
	values, err := d.getStrings(ctx, "/api/v1/label/"+url.PathEscape(req.Label)+"/values", form)
	if err != nil {
		return nil, err
	}
	shown, cut := datasource.FilterSortLimit(values, req.Search, limit)
	return &datasource.Catalog{Values: shown, Truncated: cut}, nil
}

func (d *Datasource) discoverMetrics(ctx context.Context, form url.Values, search string, limit int) (*datasource.Catalog, error) {
	metaCtx, cancelMeta := context.WithCancel(ctx)
	defer cancelMeta()
	var (
		wg       sync.WaitGroup
		metadata map[string][]metricMetadata
	)
	wg.Go(func() {
		metadata = d.metadata(metaCtx, url.Values{"limit": {strconv.Itoa(maxMetadataMetrics)}})
	})
	names, err := d.getStrings(ctx, "/api/v1/label/__name__/values", form)
	if err != nil {
		cancelMeta()
		wg.Wait()
		return nil, err
	}
	names, cut := datasource.FilterSortLimit(names, search, limit)
	wg.Wait()
	if metadata == nil {
		metadata = map[string][]metricMetadata{}
	}
	d.completeMetadata(ctx, metadata, names)
	metrics := make([]datasource.Metric, len(names))
	for i, name := range names {
		metrics[i] = datasource.Metric{Name: name}
		if md, ok := metadata[name]; ok && len(md) > 0 {
			metrics[i].Type, metrics[i].Help, metrics[i].Unit = md[0].Type, md[0].Help, md[0].Unit
		}
	}
	return &datasource.Catalog{Metrics: metrics, Truncated: cut}, nil
}

func (d *Datasource) discoverInventory(ctx context.Context, form url.Values, scope string) (*datasource.Catalog, error) {
	selector := cmp.Or(strings.TrimSpace(scope), everySeries)
	matchers, err := promParser.ParseMetricSelector(selector)
	if err != nil {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "scope must be a series selector such as {job=\"checkout\"}: %s", datasource.TruncateText(err.Error()))
	}
	form.Set("match[]", selector)
	form.Set("limit", strconv.Itoa(maxInventorySeries+1))
	metaCtx, cancelMeta := context.WithCancel(ctx)
	defer cancelMeta()
	var (
		wg       sync.WaitGroup
		metadata map[string][]metricMetadata
	)
	wg.Go(func() {
		metadata = d.metadata(metaCtx, url.Values{"limit": {strconv.Itoa(maxMetadataMetrics)}})
	})
	raw, err := d.do(ctx, http.MethodGet, "/api/v1/series", form)
	if err != nil {
		cancelMeta()
		wg.Wait()
		return nil, err
	}
	var series []map[string]string
	if err := json.Unmarshal(raw, &series); err != nil {
		cancelMeta()
		wg.Wait()
		return nil, datasource.Unreadable()
	}
	wg.Wait()
	truncated := len(series) > maxInventorySeries
	families := familiesOf(series[:min(len(series), maxInventorySeries)], metadata)
	runtime := 0
	if scope == "" || !slices.ContainsFunc(matchers, func(m *labels.Matcher) bool { return m.Name == metricNameLabel }) {
		kept := slices.DeleteFunc(slices.Clone(families), func(f datasource.Family) bool { return datasource.IsRuntimeFamily(f.Name) })
		families, runtime = kept, len(families)-len(kept)
	}
	return &datasource.Catalog{
		Families:        families[:min(len(families), datasource.MaxDiscoverLimit)],
		FamiliesTotal:   len(families),
		RuntimeFamilies: runtime,
		Truncated:       truncated || len(families) > datasource.MaxDiscoverLimit,
	}, nil
}

func familiesOf(series []map[string]string, metadata map[string][]metricMetadata) []datasource.Family {
	keys := map[string]map[string]bool{}
	counts := map[string]int{}
	for _, s := range series {
		name := familyName(s[metricNameLabel], metadata)
		if name == "" {
			continue
		}
		if keys[name] == nil {
			keys[name] = map[string]bool{}
		}
		for key := range s {
			if key != metricNameLabel {
				keys[name][key] = true
			}
		}
		counts[name]++
	}
	families := make([]datasource.Family, 0, len(counts))
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		family := datasource.Family{Name: name, Labels: slices.Sorted(maps.Keys(keys[name])), Series: counts[name]}
		if md := metadata[name]; len(md) > 0 {
			family.Type, family.Help, family.Unit = md[0].Type, md[0].Help, md[0].Unit
		}
		families = append(families, family)
	}
	return families
}

func familyName(series string, metadata map[string][]metricMetadata) string {
	if len(metadata[series]) > 0 {
		return series
	}
	cut := strings.LastIndexByte(series, '_')
	if cut <= 0 {
		return series
	}
	base := series[:cut]
	if md := metadata[base]; len(md) > 0 && slices.Contains(datasource.Family{Name: base, Type: md[0].Type}.SeriesNames(), series) {
		return base
	}
	return series
}

func (d *Datasource) completeMetadata(ctx context.Context, metadata map[string][]metricMetadata, names []string) {
	var missing []string
	for _, name := range names {
		if len(metadata[name]) == 0 {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return
	}
	missing = missing[:min(len(missing), maxTargetedMetadata)]
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	for _, name := range missing {
		wg.Go(func() {
			found := d.metadata(ctx, url.Values{"metric": {name}})
			mu.Lock()
			defer mu.Unlock()
			if md := found[name]; len(md) > 0 {
				metadata[name] = md
			}
		})
	}
	wg.Wait()
}

func (d *Datasource) metadata(ctx context.Context, form url.Values) map[string][]metricMetadata {
	raw, err := d.do(ctx, http.MethodGet, "/api/v1/metadata", form)
	if err != nil {
		return nil
	}
	var out map[string][]metricMetadata
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func validateLabel(label string) error {
	if !spec.IsLabelName(label) {
		return datasource.Errorf(datasource.ErrInvalidQuery, "label must match [A-Za-z_][A-Za-z0-9_]*")
	}
	return nil
}

func (d *Datasource) VariableValues(ctx context.Context, q datasource.Query, r datasource.TimeRange) ([]string, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	lim := d.opts.Limits.Tighten(q.Limits)
	ctx, cancel := datasource.Bound(ctx, lim.Timeout)
	defer cancel()
	exp, err := macros.Expand(macros.PromQL, q.Text, macros.Env{
		Range:          r,
		Interval:       d.variableInterval(r),
		ScrapeInterval: d.opts.ScrapeInterval,
		Variables:      q.Variables,
		Dashboard:      q.Dashboard,
		User:           q.User,
	})
	if err != nil {
		return nil, err
	}
	match := labelValuesQuery.FindStringSubmatch(strings.TrimSpace(exp.Text))
	if match == nil {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "%s", variableQueryUsage)
	}
	selector, label := splitLabelValuesArgs(match[1])
	if err := validateLabel(label); err != nil {
		return nil, err
	}
	form := url.Values{
		"start": {unixSeconds(r.From)},
		"end":   {unixSeconds(r.To)},
	}
	if selector != "" {
		if _, err := promParser.ParseMetricSelector(selector); err != nil {
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "%s", datasource.TruncateText(err.Error()))
		}
		form.Set("match[]", selector)
	}
	values, err := d.getStrings(ctx, "/api/v1/label/"+url.PathEscape(label)+"/values", form)
	if err != nil {
		return nil, err
	}
	slices.Sort(values)
	values = slices.Compact(values)
	if len(values) > maxVariableValues {
		return nil, datasource.Errorf(datasource.ErrLimitExceeded, "variable returned %d values, max %d", len(values), maxVariableValues)
	}
	return values, nil
}

func splitLabelValuesArgs(args string) (selector, label string) {
	last := lastTopLevelComma(args)
	if last < 0 {
		return "", strings.TrimSpace(args)
	}
	return strings.TrimSpace(args[:last]), strings.TrimSpace(args[last+1:])
}

func lastTopLevelComma(s string) int {
	last := -1
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch {
			case c == '\\' && quote != '`':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '{', '(':
			depth++
		case '}', ')':
			depth--
		case ',':
			if depth == 0 {
				last = i
			}
		}
	}
	return last
}
