package clickhouse

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	discoverTimeout    = 10 * time.Second
	recentWindow       = "now() - INTERVAL 1 HOUR"
	defaultSampleRows  = 5
	maxSampleRows      = 20
	maxListedTables    = 10000
	metricTablePattern = `otel\_metrics\_%`
)

var (
	mapLabelPattern = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\['([^'\\]*)'\]$`)
	metricsSuffixes = []string{"gauge", "sum", "histogram", "exponential_histogram", "summary"}
)

func (d *Datasource) Discover(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	if err := d.readOnly(ctx); err != nil {
		return nil, err
	}
	budget := d.clampTimeout(discoverTimeout)
	timeout := effectiveTimeout(ctx, budget)
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var (
		cat *datasource.Catalog
		err error
	)
	switch req.Kind {
	case datasource.DiscoverTables:
		cat, err = d.discoverTables(ctx, req)
	case datasource.DiscoverColumns:
		cat, err = d.discoverColumns(ctx, req)
	case datasource.DiscoverMetrics:
		cat, err = d.discoverMetrics(ctx, req)
	case datasource.DiscoverLabels:
		cat, err = d.discoverLabels(ctx, req)
	case datasource.DiscoverLabelValues:
		cat, err = d.discoverLabelValues(ctx, req)
	case datasource.DiscoverSampleRows:
		cat, err = d.discoverSampleRows(ctx, req)
	case datasource.DiscoverInventory:
		cat, err = d.discoverInventory(ctx, req)
	default:
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "unsupported discover kind %q", req.Kind)
	}
	if err != nil {
		return nil, mapError(ctx, err, timeout)
	}
	return cat, nil
}

func (d *Datasource) discoverQuery(ctx context.Context, sql string, params ch.Parameters) (*resultSet, error) {
	lim := d.limits
	lim.Timeout = d.clampTimeout(discoverTimeout)
	return d.fetch(ctx, sql, lim, params)
}

func tableKind(name string) string {
	switch name {
	case "otel_logs":
		return "logs"
	case "otel_traces":
		return "traces"
	}
	if suffix, ok := strings.CutPrefix(name, "otel_metrics_"); ok && slices.Contains(metricsSuffixes, suffix) {
		return "metrics_" + suffix
	}
	return "table"
}

func preferredTimeColumn(kind string) string {
	switch {
	case strings.HasPrefix(kind, "metrics_"):
		return "TimeUnix"
	case kind == "logs" || kind == "traces":
		return "Timestamp"
	}
	return ""
}

func timeColumn(kind string, columns []datasource.Column) string {
	preferred := preferredTimeColumn(kind)
	if preferred != "" && slices.ContainsFunc(columns, func(c datasource.Column) bool { return c.Name == preferred }) {
		return preferred
	}
	for _, c := range columns {
		if fieldType(c.Type) == datasource.FieldTime {
			return c.Name
		}
	}
	return ""
}

func where(predicates ...string) string {
	predicates = slices.DeleteFunc(predicates, func(p string) bool { return p == "" })
	if len(predicates) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(predicates, " AND ")
}

func recentPredicate(timeCol string) string {
	if timeCol == "" {
		return ""
	}
	return quoteIdent(timeCol) + " >= " + recentWindow
}

func searchPredicate(req datasource.DiscoverRequest, expr string) string {
	if req.Search == "" {
		return ""
	}
	return "positionCaseInsensitive(" + expr + ", {search:String}) > 0"
}

func baseParams(req datasource.DiscoverRequest) ch.Parameters {
	params := ch.Parameters{"limit": strconv.Itoa(req.EffectiveLimit())}
	if req.Search != "" {
		params["search"] = req.Search
	}
	return params
}

func (d *Datasource) listTables(ctx context.Context, search string, limit int) ([]string, error) {
	sql := "SELECT name FROM system.tables WHERE database = currentDatabase() AND NOT is_temporary"
	params := ch.Parameters{"limit": strconv.Itoa(limit)}
	if search != "" {
		sql += " AND positionCaseInsensitive(name, {search:String}) > 0"
		params["search"] = search
	}
	rs, err := d.discoverQuery(ctx, sql+" ORDER BY name LIMIT {limit:UInt32}", params)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(rs.rows))
	for i, row := range rs.rows {
		names[i] = stringOf(row[0])
	}
	return names, nil
}

func (d *Datasource) tableColumns(ctx context.Context, table string) ([]datasource.Column, error) {
	if table == "" {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "table is required")
	}
	rs, err := d.discoverQuery(ctx,
		"SELECT name, type FROM system.columns WHERE database = currentDatabase() AND table = {table:String} ORDER BY position",
		ch.Parameters{"table": table})
	if err != nil {
		return nil, err
	}
	if len(rs.rows) == 0 {
		return nil, datasource.Errorf(datasource.ErrNotFound, "table %q not found", table)
	}
	columns := make([]datasource.Column, len(rs.rows))
	for i, row := range rs.rows {
		columns[i] = datasource.Column{Name: stringOf(row[0]), Type: stringOf(row[1])}
	}
	return columns, nil
}

func (d *Datasource) discoverTables(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	names, err := d.listTables(ctx, req.Search, req.EffectiveLimit())
	if err != nil {
		return nil, err
	}
	tables := make([]datasource.Table, len(names))
	for i, name := range names {
		tables[i] = datasource.Table{Name: name, Kind: tableKind(name)}
	}
	return &datasource.Catalog{Tables: tables}, nil
}

func (d *Datasource) discoverColumns(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	columns, err := d.tableColumns(ctx, req.Table)
	if err != nil {
		return nil, err
	}
	if req.Search != "" {
		needle := strings.ToLower(req.Search)
		columns = slices.DeleteFunc(columns, func(c datasource.Column) bool {
			return !strings.Contains(strings.ToLower(c.Name), needle)
		})
	}
	return &datasource.Catalog{Columns: columns[:min(len(columns), req.EffectiveLimit())]}, nil
}

func (d *Datasource) metricTables(ctx context.Context) ([]string, error) {
	sql := "SELECT table FROM system.columns WHERE database = currentDatabase() AND table LIKE {prefix:String}" +
		" AND name IN ('MetricName', 'MetricDescription', 'MetricUnit', 'TimeUnix')" +
		" GROUP BY table HAVING count() = 4 ORDER BY table LIMIT {limit:UInt32}"
	rs, err := d.discoverQuery(ctx, sql, ch.Parameters{"prefix": metricTablePattern, "limit": strconv.Itoa(maxListedTables)})
	if err != nil {
		return nil, err
	}
	names := make([]string, len(rs.rows))
	for i, row := range rs.rows {
		names[i] = stringOf(row[0])
	}
	return names, nil
}

func (d *Datasource) metricTable(ctx context.Context, metric string) (string, error) {
	tables, err := d.metricTables(ctx)
	if err != nil {
		return "", err
	}
	for _, table := range tables {
		rs, err := d.discoverQuery(ctx, "SELECT 1 FROM "+quoteIdent(table)+" WHERE MetricName = {metric:String} LIMIT 1", ch.Parameters{"metric": metric})
		if err != nil {
			return "", err
		}
		if len(rs.rows) > 0 {
			return table, nil
		}
	}
	return "", datasource.Errorf(datasource.ErrNotFound, "metric %q not found", metric)
}

func (d *Datasource) resolveTable(ctx context.Context, req datasource.DiscoverRequest) (datasource.DiscoverRequest, error) {
	if req.Table != "" || req.Metric == "" {
		return req, nil
	}
	table, err := d.metricTable(ctx, req.Metric)
	if err != nil {
		return req, err
	}
	req.Table = table
	return req, nil
}

func (d *Datasource) discoverMetrics(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	names, err := d.metricTables(ctx)
	if err != nil {
		return nil, err
	}
	var metrics []datasource.Metric
	for _, name := range names {
		kind := tableKind(name)
		suffix, ok := strings.CutPrefix(kind, "metrics_")
		if !ok {
			continue
		}
		sql := "SELECT MetricName, any(MetricDescription), any(MetricUnit) FROM " + quoteIdent(name) +
			where(recentPredicate("TimeUnix"), searchPredicate(req, "MetricName")) +
			" GROUP BY MetricName ORDER BY MetricName LIMIT {limit:UInt32}"
		rs, err := d.discoverQuery(ctx, sql, baseParams(req))
		if err != nil {
			return nil, err
		}
		for _, row := range rs.rows {
			metrics = append(metrics, datasource.Metric{
				Name:  stringOf(row[0]),
				Type:  suffix,
				Help:  stringOf(row[1]),
				Unit:  stringOf(row[2]),
				Table: name,
			})
		}
	}
	slices.SortStableFunc(metrics, func(a, b datasource.Metric) int { return strings.Compare(a.Name, b.Name) })
	return &datasource.Catalog{Metrics: metrics[:min(len(metrics), req.EffectiveLimit())]}, nil
}

func isMapWithStringKey(typeName string) bool {
	inner, ok := strings.CutPrefix(typeName, "Map(")
	if !ok || !strings.HasSuffix(inner, ")") {
		return false
	}
	inner = inner[:len(inner)-1]
	depth := 0
	for i, r := range inner {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				return unwrapType(strings.TrimSpace(inner[:i])) == "String"
			}
		}
	}
	return false
}

func isMap(typeName string) bool { return strings.HasPrefix(typeName, "Map(") }

func metricPredicate(req datasource.DiscoverRequest, kind string, columns []datasource.Column) string {
	if req.Metric == "" || !strings.HasPrefix(kind, "metrics_") {
		return ""
	}
	if !slices.ContainsFunc(columns, func(c datasource.Column) bool { return c.Name == "MetricName" }) {
		return ""
	}
	return "MetricName = {metric:String}"
}

func (d *Datasource) discoverLabels(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	req, err := d.resolveTable(ctx, req)
	if err != nil {
		return nil, err
	}
	columns, err := d.tableColumns(ctx, req.Table)
	if err != nil {
		return nil, err
	}
	kind := tableKind(req.Table)
	metric := metricPredicate(req, kind, columns)
	filters := where(recentPredicate(timeColumn(kind, columns)), metric)
	needle := strings.ToLower(req.Search)
	var labels []string
	for _, c := range columns {
		if unwrapType(c.Type) == "String" && strings.Contains(strings.ToLower(c.Name), needle) {
			labels = append(labels, c.Name)
		}
	}
	for _, c := range columns {
		if !isMapWithStringKey(c.Type) {
			continue
		}
		sql := "SELECT k FROM (SELECT DISTINCT arrayJoin(mapKeys(" + quoteIdent(c.Name) + ")) AS k FROM " + quoteIdent(req.Table) + filters + ")" +
			where(searchPredicate(req, "k")) + " ORDER BY k LIMIT {limit:UInt32}"
		params := baseParams(req)
		if metric != "" {
			params["metric"] = req.Metric
		}
		rs, err := d.discoverQuery(ctx, sql, params)
		if err != nil {
			return nil, err
		}
		for _, row := range rs.rows {
			key := stringOf(row[0])
			if strings.ContainsAny(key, `'\`) {
				continue
			}
			labels = append(labels, c.Name+"['"+key+"']")
		}
	}
	return &datasource.Catalog{Labels: labels[:min(len(labels), req.EffectiveLimit())]}, nil
}

func (d *Datasource) discoverLabelValues(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	if req.Label == "" {
		return nil, datasource.Errorf(datasource.ErrInvalidQuery, "label is required")
	}
	req, err := d.resolveTable(ctx, req)
	if err != nil {
		return nil, err
	}
	columns, err := d.tableColumns(ctx, req.Table)
	if err != nil {
		return nil, err
	}
	params := baseParams(req)
	var expr string
	if m := mapLabelPattern.FindStringSubmatch(req.Label); m != nil {
		i := slices.IndexFunc(columns, func(c datasource.Column) bool { return c.Name == m[1] })
		if i < 0 || !isMap(columns[i].Type) {
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "label %q is not a map column of table %q", req.Label, req.Table)
		}
		expr = quoteIdent(m[1]) + "[{key:String}]"
		params["key"] = m[2]
	} else {
		if !slices.ContainsFunc(columns, func(c datasource.Column) bool { return c.Name == req.Label }) {
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "label %q is not a column of table %q", req.Label, req.Table)
		}
		expr = quoteIdent(req.Label)
	}
	kind := tableKind(req.Table)
	metric := metricPredicate(req, kind, columns)
	if metric != "" {
		params["metric"] = req.Metric
	}
	sql := "SELECT v FROM (SELECT DISTINCT toString(" + expr + ") AS v FROM " + quoteIdent(req.Table) +
		where(recentPredicate(timeColumn(kind, columns)), metric) + ")" +
		where(searchPredicate(req, "v")) + " ORDER BY v LIMIT {limit:UInt32}"
	rs, err := d.discoverQuery(ctx, sql, params)
	if err != nil {
		return nil, err
	}
	values := make([]string, len(rs.rows))
	for i, row := range rs.rows {
		values[i] = stringOf(row[0])
	}
	return &datasource.Catalog{Values: values}, nil
}

func (d *Datasource) discoverSampleRows(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	columns, err := d.tableColumns(ctx, req.Table)
	if err != nil {
		return nil, err
	}
	n := req.Limit
	if n <= 0 {
		n = defaultSampleRows
	}
	n = min(n, maxSampleRows)
	sql := "SELECT * FROM " + quoteIdent(req.Table) + where(recentPredicate(timeColumn(tableKind(req.Table), columns))) + " LIMIT {n:UInt32}"
	rs, err := d.discoverQuery(ctx, sql, ch.Parameters{"n": strconv.Itoa(n)})
	if err != nil {
		return nil, err
	}
	frame := rs.tableFrame()
	return &datasource.Catalog{Sample: &frame}, nil
}

func (d *Datasource) discoverInventory(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	params := ch.Parameters{"limit": strconv.Itoa(maxListedTables)}
	if req.Scope != "" {
		params["scope"] = req.Scope
	}
	rs, err := d.discoverQuery(ctx,
		"SELECT table, arraySort(groupArray(name)) FROM system.columns WHERE database = currentDatabase()"+scopePredicate(req, "table")+
			" GROUP BY table ORDER BY table LIMIT {limit:UInt32}", params)
	if err != nil {
		return nil, err
	}
	if len(rs.rows) == 0 && req.Scope != "" {
		return nil, datasource.Errorf(datasource.ErrNotFound, "table %q not found", req.Scope)
	}
	rows, err := d.tableRows(ctx, req, params)
	if err != nil {
		return nil, err
	}
	families := make([]datasource.Family, 0, len(rs.rows))
	for _, row := range rs.rows {
		name := stringOf(row[0])
		columns, _ := row[1].([]string)
		families = append(families, datasource.Family{Name: name, Type: tableKind(name), Labels: columns, Series: rows[name], Table: name})
	}
	total := len(families)
	return &datasource.Catalog{
		Families:      families[:min(total, datasource.MaxDiscoverLimit)],
		FamiliesTotal: total,
		Truncated:     total > datasource.MaxDiscoverLimit,
	}, nil
}

func scopePredicate(req datasource.DiscoverRequest, column string) string {
	if req.Scope == "" {
		return ""
	}
	return " AND " + column + " = {scope:String}"
}

func (d *Datasource) tableRows(ctx context.Context, req datasource.DiscoverRequest, params ch.Parameters) (map[string]int, error) {
	rs, err := d.discoverQuery(ctx,
		"SELECT name, total_rows FROM system.tables WHERE database = currentDatabase() AND NOT is_temporary"+scopePredicate(req, "name")+
			" ORDER BY name LIMIT {limit:UInt32}", params)
	if err != nil {
		return nil, err
	}
	rows := make(map[string]int, len(rs.rows))
	for _, row := range rs.rows {
		if n, ok := toFloat(row[1]); ok {
			rows[stringOf(row[0])] = int(n)
		}
	}
	return rows, nil
}
