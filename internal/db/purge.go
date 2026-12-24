package db

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const workspaceTables = `SELECT c.relname::text FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid
WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p') AND NOT c.relispartition
  AND a.attname = 'workspace_id' AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY c.relname`

const restrictingKeys = `SELECT child.relname::text, parent.relname::text
FROM pg_constraint k JOIN pg_class child ON child.oid = k.conrelid JOIN pg_class parent ON parent.oid = k.confrelid
WHERE k.contype = 'f' AND k.confdeltype IN ('a', 'r') AND child.oid <> parent.oid
  AND child.relnamespace = 'public'::regnamespace AND parent.relnamespace = 'public'::regnamespace`

type key struct{ child, parent string }

func (d *DB) WorkspaceTables(ctx context.Context) ([]string, error) {
	rows, err := d.direct.Query(ctx, workspaceTables)
	if err != nil {
		return nil, err
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	rows, err = d.direct.Query(ctx, restrictingKeys)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (key, error) {
		var k key
		return k, row.Scan(&k.child, &k.parent)
	})
	if err != nil {
		return nil, err
	}
	return leavesFirst(tables, keys), nil
}

func tableGraph(tables []string, keys []key) (children map[string]map[string]bool, parents map[string][]string) {
	member := map[string]bool{}
	for _, table := range tables {
		member[table] = true
	}
	children, parents = map[string]map[string]bool{}, map[string][]string{}
	for _, k := range keys {
		if !member[k.child] || !member[k.parent] || children[k.parent][k.child] {
			continue
		}
		if children[k.parent] == nil {
			children[k.parent] = map[string]bool{}
		}
		children[k.parent][k.child] = true
		parents[k.child] = append(parents[k.child], k.parent)
	}
	return children, parents
}

func leavesFirst(tables []string, keys []key) []string {
	children, parents := tableGraph(tables, keys)
	ordered := make([]string, 0, len(tables))
	placed := map[string]bool{}
	for len(ordered) < len(tables) {
		var ready []string
		for _, table := range tables {
			if !placed[table] && len(children[table]) == 0 {
				ready = append(ready, table)
			}
		}
		if len(ready) == 0 {
			for _, table := range tables {
				if !placed[table] {
					ordered = append(ordered, table)
				}
			}
			break
		}
		slices.Sort(ready)
		for _, table := range ready {
			placed[table] = true
			ordered = append(ordered, table)
			for _, parent := range parents[table] {
				delete(children[parent], table)
			}
		}
	}
	return ordered
}

func (d *DB) DeleteWorkspaceRows(ctx context.Context, table string, w uuid.UUID, limit int) (int64, error) {
	t := pgx.Identifier{table}.Sanitize()
	tag, err := d.direct.Exec(ctx, "DELETE FROM "+t+" WHERE workspace_id = $1 AND ctid = ANY(ARRAY(SELECT ctid FROM "+t+" WHERE workspace_id = $1 LIMIT $2))", w, limit)
	return tag.RowsAffected(), err
}
