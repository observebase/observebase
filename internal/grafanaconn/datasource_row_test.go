package grafanaconn

import (
	"net/http"
	"strings"
	"testing"
)

func TestAConnectionIsAnImportDatasourceThatKeepsItsTestOnTheRow(t *testing.T) {
	e := newEnv(t)
	id := e.connect(e.svc, "Prod")
	const shape = `SELECT kind || ' ' || type || ' ' || uid || ' ' || audience || ' ' || (config->>'url') || ' ' || secret_names[1] || ' ' || provisioned::text FROM datasources WHERE id = $1`
	if got, want := e.one(shape, id), "import grafana grafana-"+strings.ReplaceAll(id, "-", "")+" admins "+base+" token false"; got != want {
		t.Errorf("the connection is stored as %q, want %q", got, want)
	}
	const check = `SELECT coalesce(check_ok::text, '-') || '|' || coalesce(check_message, '-') || '|' || coalesce(check_failure_kind, '-') || '|' || (checked_at IS NOT NULL)::text FROM datasources WHERE id = $1`
	if got := e.one(check, id); got != "-|-|-|false" {
		t.Errorf("a new connection carries the check %q", got)
	}
	if r := e.do(e.svc, http.MethodPost, "/"+id+"/test", ""); r.status != http.StatusOK {
		t.Fatalf("test = %d %s", r.status, r.raw)
	}
	if got := e.one(check, id); got != "true|Connected: 2 top-level folders, 5 dashboards.|-|true" {
		t.Errorf("a passed test is stored as %q", got)
	}
	if r := e.do(e.svc, http.MethodPatch, "/"+id, `{"token":"glsa_rotated"}`); r.status != http.StatusOK {
		t.Fatalf("rotate = %d %s", r.status, r.raw)
	}
	if got := e.one(check, id); got != "-|-|-|false" {
		t.Errorf("a new token leaves the check %q, want it reset", got)
	}
	if r := e.do(e.svc, http.MethodPost, "/"+id+"/test", ""); r.status != http.StatusOK {
		t.Fatalf("test = %d %s", r.status, r.raw)
	}
	if got := e.one(check, id); got != "false|Grafana refused the token (status 401).|credentials|true" {
		t.Errorf("a refused test is stored as %q", got)
	}
}

func TestADatasourceOfAnotherKindIsNoGrafanaConnection(t *testing.T) {
	e := newEnv(t)
	e.d.Exec(t, `INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES ('00000000-0000-0000-0000-000000000001', 'prom-row', 'query', 'prometheus', 'Prom', '{}')`)
	e.d.Exec(t, `INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES ('00000000-0000-0000-0000-000000000001', 'code', 'tools', 'mcp', 'Code', '{}')`)
	if list := e.do(e.svc, http.MethodGet, "", ""); list.status != http.StatusOK || len(at(list.body, "connections").([]any)) != 0 {
		t.Errorf("the connections list shows %s", list.raw)
	}
	id := e.one(`SELECT id::text FROM datasources WHERE uid = 'prom-row'`)
	for _, target := range []struct{ method, path string }{{http.MethodGet, "/" + id}, {http.MethodPost, "/" + id + "/test"}, {http.MethodDelete, "/" + id}} {
		if r := e.do(e.svc, target.method, target.path, ""); r.status != http.StatusNotFound {
			t.Errorf("%s %s = %d %s, want 404", target.method, target.path, r.status, r.raw)
		}
	}
	if n := e.one(`SELECT count(*)::text FROM datasources`); n != "2" {
		t.Errorf("%s datasources remain, want the 2 other rows", n)
	}
}
