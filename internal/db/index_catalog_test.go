package db_test

import (
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

var tablesWithAnUnindexedKey = map[string]string{
	"access_requests": "the keys to its dashboard, observation and datasource lead no index",
	"dashboards":      "the key to the run that created it leads no index",
}

type foreignKey struct {
	columns []string
	parent  string
}

func TestEveryWorkspaceTableIsIndexedByItsWorkspaceOrItsParent(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t).SQLDB(t)

	workspaceTable := map[string]bool{}
	var tables []string
	for _, row := range catalogRows(t, db, `
		SELECT c.relname FROM pg_class c
		WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p') AND NOT c.relispartition
		  AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'workspace_id' AND a.attnum > 0 AND NOT a.attisdropped)
		ORDER BY c.relname`, 1) {
		workspaceTable[row[0]] = true
		tables = append(tables, row[0])
	}
	if len(tables) == 0 {
		t.Fatal("no workspace tables found")
	}

	indexes := map[string][][]string{}
	for _, row := range catalogRows(t, db, `
		SELECT c.relname, (SELECT string_agg(coalesce(a.attname, ''), ',' ORDER BY k.ord) FROM unnest(i.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
		                    LEFT JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum WHERE k.ord <= i.indnkeyatts)
		FROM pg_index i JOIN pg_class c ON c.oid = i.indrelid
		WHERE c.relnamespace = 'public'::regnamespace AND i.indisvalid`, 2) {
		indexes[row[0]] = append(indexes[row[0]], strings.Split(row[1], ","))
	}

	keys := map[string][]foreignKey{}
	for _, row := range catalogRows(t, db, `
		SELECT c.relname, p.relname, (SELECT string_agg(a.attname, ',' ORDER BY k.ord) FROM unnest(f.conkey) WITH ORDINALITY AS k(attnum, ord)
		                               JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum)
		FROM pg_constraint f JOIN pg_class c ON c.oid = f.conrelid JOIN pg_class p ON p.oid = f.confrelid
		WHERE f.contype = 'f' AND c.relnamespace = 'public'::regnamespace AND NOT c.relispartition`, 3) {
		keys[row[0]] = append(keys[row[0]], foreignKey{columns: strings.Split(row[2], ","), parent: row[1]})
	}

	for _, table := range tables {
		if _, listed := tablesWithAnUnindexedKey[table]; listed {
			continue
		}
		if !slices.ContainsFunc(indexes[table], func(index []string) bool {
			return index[0] == "workspace_id" || leadsWithAWorkspaceParentKey(index[0], keys[table], workspaceTable)
		}) {
			t.Errorf("%s has no index leading with workspace_id or with a foreign key column to a workspace table", table)
		}
		for _, key := range keys[table] {
			if !slices.ContainsFunc(indexes[table], func(index []string) bool { return leadsKey(index, key.columns) }) {
				t.Errorf("%s: foreign key %v leads no index", table, key.columns)
			}
		}
	}
	for table := range tablesWithAnUnindexedKey {
		if !workspaceTable[table] {
			t.Errorf("%s is allowlisted but is not a workspace table", table)
		}
	}
}

func leadsWithAWorkspaceParentKey(column string, keys []foreignKey, workspaceTable map[string]bool) bool {
	return slices.ContainsFunc(keys, func(key foreignKey) bool {
		return workspaceTable[key.parent] && slices.Contains(key.columns, column)
	})
}

func leadsKey(index, key []string) bool {
	if len(key) == 1 && key[0] == "workspace_id" {
		return index[0] == "workspace_id"
	}
	if index[0] != "workspace_id" && slices.Contains(key, index[0]) {
		return true
	}
	return len(index) >= len(key) && sameSet(index[:len(key)], key)
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func catalogRows(t *testing.T, db *sql.DB, query string, width int) [][]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out [][]string
	for rows.Next() {
		row := make([]string, width)
		dest := make([]any, width)
		for i := range row {
			dest[i] = &row[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
