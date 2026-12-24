package clickhouse

import (
	"context"
	"slices"
	"strings"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/macros"
)

const (
	columnCacheTTL  = time.Minute
	columnCacheCost = 1 << 20
)

var settingLiteralEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`)

type tableName struct{ database, table string }

func (d *Datasource) qualify(ref string) tableName {
	if database, table, ok := strings.Cut(ref, "."); ok {
		return tableName{database, table}
	}
	return tableName{d.database, ref}
}

func (t tableName) key() string { return t.database + "." + t.table }

func (d *Datasource) tableFilters(ctx context.Context, text string, filters []datasource.AdhocFilter) (ch.Settings, []string, error) {
	if len(filters) == 0 {
		return nil, nil, nil
	}
	refs := macros.ClickHouseTables(text)
	var tables []tableColumns
	seen := map[tableName]bool{}
	for _, ref := range refs {
		name := d.qualify(ref)
		if seen[name] {
			continue
		}
		seen[name] = true
		columns, err := d.columnsOf(ctx, name)
		if err != nil {
			return nil, nil, err
		}
		tables = append(tables, tableColumns{name, columns})
	}
	return tableFilterSettings(tables, filters)
}

type tableColumns struct {
	name    tableName
	columns []string
}

func tableFilterSettings(tables []tableColumns, filters []datasource.AdhocFilter) (ch.Settings, []string, error) {
	var entries []string
	applied := map[datasource.AdhocFilter]bool{}
	for _, t := range tables {
		scopes := scopesFor(t.name, t.columns, filters, applied)
		if len(scopes) == 0 {
			continue
		}
		condition, ok := macros.ClickHouseAdhocScopes(scopes)
		if !ok {
			return nil, nil, datasource.Errorf(datasource.ErrInvalidQuery, "invalid ad hoc filter")
		}
		entries = append(entries, settingLiteral(t.name.key())+": "+settingLiteral(condition))
	}
	unapplied := unappliedKeys(filters, applied)
	if len(entries) == 0 {
		return nil, unapplied, nil
	}
	return ch.Settings{"additional_table_filters": "{" + strings.Join(entries, ", ") + "}"}, unapplied, nil
}

func unappliedKeys(filters []datasource.AdhocFilter, applied map[datasource.AdhocFilter]bool) []string {
	var keys []string
	for _, f := range filters {
		if !applied[f] && !slices.Contains(keys, f.Key) {
			keys = append(keys, f.Key)
		}
	}
	return keys
}

func settingLiteral(s string) string { return "'" + settingLiteralEscaper.Replace(s) + "'" }

func scopesFor(name tableName, columns []string, filters []datasource.AdhocFilter, applied map[datasource.AdhocFilter]bool) []datasource.AdhocGroups {
	var out []datasource.AdhocGroups
	for _, scope := range datasource.AdhocScopes(filters) {
		groups, used, ok := groupsFor(name, columns, scope)
		if !ok {
			continue
		}
		out = append(out, groups)
		for _, f := range used {
			applied[f] = true
		}
	}
	return out
}

func groupsFor(name tableName, columns []string, scope datasource.AdhocGroups) (datasource.AdhocGroups, []datasource.AdhocFilter, bool) {
	var (
		groups datasource.AdhocGroups
		used   []datasource.AdhocFilter
	)
	for _, group := range scope {
		applicable, originals := filtersFor(name, columns, group)
		if len(applicable) == 0 {
			return nil, nil, false
		}
		groups = append(groups, applicable)
		used = append(used, originals...)
	}
	return groups, used, true
}

func filtersFor(name tableName, columns []string, filters []datasource.AdhocFilter) (applicable, originals []datasource.AdhocFilter) {
	for _, f := range filters {
		for _, prefix := range []string{"", name.table + ".", name.key() + "."} {
			if column, ok := strings.CutPrefix(f.Key, prefix); ok && slices.Contains(columns, column) {
				originals = append(originals, f)
				f.Key = column
				applicable = append(applicable, f)
				break
			}
		}
	}
	return applicable, originals
}

func (d *Datasource) columnsOf(ctx context.Context, name tableName) ([]string, error) {
	if columns, _, ok := d.columns.Get(name); ok {
		return columns, nil
	}
	budget := d.clampTimeout(discoverTimeout)
	timeout := effectiveTimeout(ctx, budget)
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	rs, err := d.discoverQuery(ctx, "SELECT name FROM system.columns WHERE database = {database:String} AND table = {table:String}",
		ch.Parameters{"database": name.database, "table": name.table})
	if err != nil {
		return nil, mapError(ctx, err, timeout)
	}
	columns := make([]string, len(rs.rows))
	cost := int64(len(name.key()))
	for i, row := range rs.rows {
		columns[i] = stringOf(row[0])
		cost += int64(len(columns[i]))
	}
	d.columns.Put(name, columns, cost)
	return columns, nil
}
