package db_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestEverySearchVectorFunctionDeclaresCost1000(t *testing.T) {
	d := dbtest.New(t)
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `
		SELECT p.proname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public' AND p.proname LIKE '%\_search\_vector' AND p.procost <> 1000
		ORDER BY p.proname`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var wrong []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		wrong = append(wrong, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(wrong) > 0 {
		t.Fatalf("these search functions lack COST 1000, so the planner evaluates them on every version before joining to the latest: %s", strings.Join(wrong, ", "))
	}
}

func TestEveryFunctionAnIndexReachesThatCallsAnotherDeclaresItsSearchPath(t *testing.T) {
	d := dbtest.New(t)
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `
		SELECT DISTINCT p.proname FROM pg_depend dep
		JOIN pg_class i ON i.oid = dep.objid AND dep.classid = 'pg_class'::regclass AND i.relkind = 'i'
		JOIN pg_proc p ON p.oid = dep.refobjid AND dep.refclassid = 'pg_proc'::regclass
		JOIN pg_namespace n ON n.oid = p.pronamespace AND n.nspname = 'public'
		WHERE NOT EXISTS (SELECT 1 FROM unnest(coalesce(p.proconfig, '{}')) c WHERE c LIKE 'search_path=%')
		  AND EXISTS (SELECT 1 FROM pg_proc q JOIN pg_namespace qn ON qn.oid = q.pronamespace AND qn.nspname = 'public'
		              WHERE q.oid <> p.oid AND p.prosrc LIKE '%' || q.proname || '(%')
		ORDER BY p.proname`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var wrong []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		wrong = append(wrong, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(wrong) > 0 {
		t.Fatalf("index maintenance and pg_restore run with a pg_catalog-only path, so a function that calls another function of the schema needs SET search_path: %s", strings.Join(wrong, ", "))
	}
}
