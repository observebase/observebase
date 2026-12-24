package datasourceadmin_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func mergedRowsOf(t *testing.T, d *dbtest.Database) {
	t.Helper()
	for _, c := range []struct{ uid, kind, typ string }{{"graf", "import", "grafana"}, {"code", "tools", "mcp"}} {
		d.Exec(t, `INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3, $1, '{}')`, c.uid, c.kind, c.typ)
	}
}

func TestACreateWithTheUidOfAMergedSourceIsRefusedAsTaken(t *testing.T) {
	e := newEnv(t, options{})
	mergedRowsOf(t, e.db)
	for _, uid := range []string{"graf", "code"} {
		wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody(uid, "http://10.0.0.1:9090")), http.StatusConflict, "uid_taken", "a datasource with this uid already exists")
	}
}

func TestDeletingTheUidOfAMergedSourceDeletesNothing(t *testing.T) {
	e := newEnv(t, options{})
	mergedRowsOf(t, e.db)
	for _, uid := range []string{"graf", "code"} {
		wantError(t, e.do(t, admin, http.MethodDelete, "/datasources/"+uid, nil), http.StatusNotFound, "not_found", "datasource not found")
	}
	if n := rawCount(t, e.db, `SELECT count(*) FROM datasources`); n != 2 {
		t.Errorf("%d datasources remain, want the 2 merged rows", n)
	}
	if err := e.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"graf", "code"} {
		if _, err := e.registry.For(t.Context(), uid); err == nil {
			t.Errorf("the registry loaded the merged source %s as a datasource", uid)
		}
	}
}

func TestAMergedSourceIsInNoPickerPlacementOrQueryTool(t *testing.T) {
	e := newEnv(t, options{})
	mergedRowsOf(t, e.db)
	e.db.Exec(t, `UPDATE datasources SET audience = 'admins'`)
	if rec := e.do(t, admin, http.MethodPost, "/datasources", promBody("metrics", "http://10.0.0.1:9090")); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if err := e.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx := admins(t.Context())
	var picked []string
	for _, in := range e.registry.Visible(ctx) {
		picked = append(picked, in.UID)
	}
	if !slices.Equal(picked, []string{"metrics"}) {
		t.Errorf("the picker and the query tools offer %v, want only metrics", picked)
	}
	for _, uid := range []string{"graf", "code"} {
		if _, err := e.registry.Describe(ctx, uid); err == nil {
			t.Errorf("the registry describes the merged source %s", uid)
		}
		wantError(t, e.do(t, admin, http.MethodGet, "/datasources/"+uid+"/config", nil), http.StatusNotFound, "not_found", "datasource not found")
	}
	if uids, err := e.db.Queries().AdminsOnlyDatasourceUIDs(t.Context()); err != nil || len(uids) != 0 {
		t.Errorf("the placement rule counts %v, %v as admin-only datasources, want none", uids, err)
	}
	if audiences, err := e.db.Queries().ShareDatasourceAudiences(t.Context(), []string{"graf", "code", "metrics"}); err != nil || len(audiences) != 1 {
		t.Errorf("the placement rule reads %d datasources of three uids, %v, want only the query one", len(audiences), err)
	}
}

func rawCount(t *testing.T, d *dbtest.Database, query string) int {
	t.Helper()
	var n int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
