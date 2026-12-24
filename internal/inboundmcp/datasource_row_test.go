package inboundmcp

import (
	"net/http"
	"testing"
)

func TestASourceIsAToolsDatasourceThatKeepsItsCheckOnTheRow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.addTools()
	const shape = `SELECT kind || ' ' || type || ' ' || audience || ' ' || (config->>'url') || ' ' || (config->>'secret_header') || ' ' || secret_names[1] || ' ' || (config->>'allow_private') FROM datasources WHERE uid = 'tools'`
	if got, want := e.scalar(shape), "tools mcp everyone "+toolsURL+" X-Api-Key X-Api-Key false"; got != want {
		t.Errorf("the source is stored as %q, want %q", got, want)
	}
	const check = `SELECT coalesce(check_ok::text, '-') || '|' || coalesce(check_message, '-') || '|' || coalesce(check_failure_kind, '-') || '|' || (config->>'discoveries') FROM datasources WHERE uid = 'tools'`
	if got := e.scalar(check); got != "-|-|-|0" {
		t.Errorf("a new source carries the check %q", got)
	}
	e.discover("tools")
	if got := e.scalar(check); got != "true|-|-|1" {
		t.Errorf("a passed discovery is stored as %q", got)
	}
	e.up.answer(http.StatusBadGateway)
	e.discover("tools")
	if got := e.scalar(check); got != "false|"+FailureUnreachable+"|-|2" {
		t.Errorf("a failed discovery is stored as %q", got)
	}
}

func TestADatasourceOfAnotherKindIsNoMCPSource(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.d.Exec(t, `INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES ('00000000-0000-0000-0000-000000000001', 'prom-row', 'query', 'prometheus', 'Prom', '{}')`)
	e.d.Exec(t, `INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES ('00000000-0000-0000-0000-000000000001', 'graf', 'import', 'grafana', 'Graf', '{}')`)
	if rec := e.api("Root", http.MethodGet, "", ""); rec.Code != http.StatusOK || rec.Body.String() != `{"mcp_sources":[],"next_cursor":null,"total_count":0}` {
		t.Errorf("the source list shows %d %s", rec.Code, rec.Body)
	}
	for _, uid := range []string{"prom-row", "graf"} {
		wantBody(t, e.api("Root", http.MethodGet, "/"+uid, ""), http.StatusNotFound, `{"error":"MCP source not found","code":"not_found"}`)
	}
}
