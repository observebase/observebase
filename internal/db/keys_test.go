package db_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

var pinnedKeys = map[string]string{}

type keyFacts struct {
	plain  bool
	pinned bool
}

func TestEveryKeyBetweenTablesInAWorkspaceNamesTheWorkspaceOrIsListed(t *testing.T) {
	d := dbtest.New(t)
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `
		SELECT k.conname,
		       NOT EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = k.conrelid AND a.attname = 'workspace_id' AND a.attnum = ANY (k.conkey)),
		       EXISTS (SELECT 1 FROM pg_constraint c
		               JOIN pg_attribute w ON w.attrelid = c.conrelid AND w.attname = 'workspace_id' AND NOT w.attisdropped
		               WHERE c.conrelid = k.conrelid AND c.contype = 'f' AND c.oid <> k.oid
		                 AND w.attnum = ANY (c.conkey) AND k.conkey[1] = ANY (c.conkey))
		FROM pg_constraint k
		WHERE k.contype = 'f' AND k.connamespace = 'public'::regnamespace
		  AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = k.conrelid AND a.attname = 'workspace_id' AND NOT a.attisdropped)
		  AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = k.confrelid AND a.attname = 'workspace_id' AND NOT a.attisdropped)
		ORDER BY k.conname`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	keys := map[string]keyFacts{}
	for rows.Next() {
		var name string
		var facts keyFacts
		if err := rows.Scan(&name, &facts.plain, &facts.pinned); err != nil {
			t.Fatal(err)
		}
		keys[name] = facts
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(keys)) {
		_, pinnedListed := pinnedKeys[name]
		if keys[name].plain && !pinnedListed {
			t.Errorf("%s is a key between two tables in a workspace without workspace_id; make it composite on (workspace_id, id) or pin it and list it in pinnedKeys", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(pinnedKeys)) {
		facts, found := keys[name]
		switch {
		case !found || !facts.plain:
			t.Errorf("%s is listed as a plain key but is no longer one; take it off the list", name)
		case !facts.pinned:
			t.Errorf("%s is listed as pinned, but its table holds no composite key on (workspace_id, the key's first column), so a row can name another workspace's parent", name)
		}
	}
}
