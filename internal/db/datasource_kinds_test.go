package db_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/datasourceadmin"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func refused(t *testing.T, raw *dbtest.Database, constraint, sql string, args ...any) {
	t.Helper()
	_, err := raw.SQLDB(t).ExecContext(t.Context(), sql, args...)
	if err == nil || !strings.Contains(err.Error(), constraint) {
		t.Errorf("%s: err = %v, want it to violate %s", sql, err, constraint)
	}
}

func datasourceOf(t *testing.T, raw *dbtest.Database, uid, kind, typ string) string {
	t.Helper()
	return rawScalar[string](t, raw, `INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES ($1, $2, $3, $4, $2, '{}') RETURNING id::text`, workspace.DefaultID, uid, kind, typ)
}

func dashboardOf(t *testing.T, raw *dbtest.Database, title string) string {
	t.Helper()
	return rawScalar[string](t, raw, `WITH f AS (INSERT INTO folders (workspace_id, title) VALUES ($1, $2) RETURNING id)
		INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
		SELECT $1, f.id, $2, 1, 'user', gen_random_uuid(), 'Seed', 'direct' FROM f RETURNING id::text`, workspace.DefaultID, title)
}

func TestADatasourceKindIsOneOfThree(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	datasourceOf(t, raw, "prom", "query", "prometheus")
	datasourceOf(t, raw, "graf", "import", "grafana")
	datasourceOf(t, raw, "code", "tools", "mcp")
	if kind := rawScalar[string](t, raw, `INSERT INTO datasources (workspace_id, uid, type, name, config) VALUES ($1, 'old', 'loki', 'Old', '{}') RETURNING kind`, workspace.DefaultID); kind != "query" {
		t.Errorf("a datasource written without a kind has kind %q, want query", kind)
	}
	const insert = `INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES ($1, $2, $3, $4, $2, '{}')`
	refused(t, raw, "datasources_kind_check", insert, workspace.DefaultID, "d", "other", "prometheus")
	refused(t, raw, "datasources_type_check", insert, workspace.DefaultID, "e", "query", "other")
}

func TestEveryTypeADatasourceCanBeAddedAsIsStored(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	for _, typ := range []string{
		datasourceadmin.TypePrometheus, datasourceadmin.TypeClickHouse, datasourceadmin.TypeLoki, datasourceadmin.TypeTempo,
		datasourceadmin.TypeJaeger, datasourceadmin.TypeElasticsearch, datasourceadmin.TypeOpenSearch,
	} {
		datasourceOf(t, raw, typ, "query", typ)
	}
}

func TestToolsAndSyncsPointOnlyAtTheirKindOfDatasource(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	query := datasourceOf(t, raw, "prom", "query", "prometheus")
	tools := datasourceOf(t, raw, "code", "tools", "mcp")
	grafana := datasourceOf(t, raw, "graf", "import", "grafana")

	const tool = `INSERT INTO mcp_source_tools (workspace_id, datasource_id, name, state, description, input_schema, hash)
		VALUES ($1, $2, 'echo', 'offered', 'd', '{}', repeat('a', 64))`
	refused(t, raw, "mcp_source_tools_datasource_id_fkey", tool, workspace.DefaultID, query)
	refused(t, raw, "mcp_source_tools_datasource_id_fkey", tool, workspace.DefaultID, grafana)
	raw.Exec(t, tool, workspace.DefaultID, tools)
	refused(t, raw, "mcp_source_tools_pkey", tool, workspace.DefaultID, tools)
	refused(t, raw, "null value in column \"datasource_id\"", `INSERT INTO mcp_source_tools (workspace_id, name, state, description, input_schema, hash) VALUES ($1, 'echo', 'offered', 'd', '{}', repeat('a', 64))`, workspace.DefaultID)

	const sync = `INSERT INTO grafana_syncs (workspace_id, datasource_id, state, request, started_by_kind, started_by_id)
		VALUES ($1, $2, 'running', '{}', 'user', gen_random_uuid())`
	refused(t, raw, "grafana_syncs_datasource_id_fkey", sync, workspace.DefaultID, query)
	refused(t, raw, "grafana_syncs_datasource_id_fkey", sync, workspace.DefaultID, tools)
	raw.Exec(t, `INSERT INTO grafana_syncs (workspace_id, datasource_id, state, finished_at) VALUES ($1, $2, 'finished', now())`, workspace.DefaultID, grafana)
	raw.Exec(t, sync, workspace.DefaultID, grafana)
	refused(t, raw, "grafana_syncs_datasource_running_idx", sync, workspace.DefaultID, grafana)

	if items := rawScalar[string](t, raw, `SELECT items::text FROM grafana_syncs WHERE datasource_id = $1 AND state = 'finished'`, grafana); items != "[]" {
		t.Errorf("a sync written without items holds %s, want []", items)
	}

	raw.Exec(t, `DELETE FROM datasources WHERE id = $1`, tools)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM mcp_source_tools WHERE datasource_id IS NOT NULL`); n != 0 {
		t.Errorf("%d tools outlived the datasource they point at", n)
	}
}

func TestAModelProviderCarriesItsFetchedModelList(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	raw.Exec(t, `INSERT INTO model_providers (workspace_id, id, uid, kind, label, models) VALUES ($1, gen_random_uuid(), 'p', 'anthropic', 'P', ARRAY['m'])`, workspace.DefaultID)
	if got := rawScalar[string](t, raw, `SELECT listed_models::text || hidden_models::text || (listed_at IS NULL)::text || (list_failure IS NULL)::text FROM model_providers`); got != "[]{}truetrue" {
		t.Errorf("a provider written without a list reads %s, want an empty list, no hidden models and no fetch", got)
	}
}

func TestProvisionedFilesKeepOneRowPerPathAndKind(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	dash := dashboardOf(t, raw, "One")
	const insert = `INSERT INTO provisioned_files (workspace_id, path, kind, dashboard_id, content_sha256, folder_title, applied_by_id) VALUES ($1, $2, $3, $4, 'x', $5, $6)`
	raw.Exec(t, insert, workspace.DefaultID, "a.json", "provisioned", dash, "Ops", nil)
	raw.Exec(t, `INSERT INTO provisioned_files (workspace_id, path, kind, last_error) VALUES ($1, 'a.json', 'error', 'bad json')`, workspace.DefaultID)
	raw.Exec(t, insert, workspace.DefaultID, "a.json", "applied", dash, nil, dash)

	refused(t, raw, "provisioned_files_pkey", insert, workspace.DefaultID, "a.json", "provisioned", dash, "Ops", nil)
	refused(t, raw, "provisioned_files_dashboard_key", insert, workspace.DefaultID, "b.json", "provisioned", dash, "Ops", nil)

	raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, dash)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM provisioned_files`); n != 1 {
		t.Errorf("%d provisioned files remain after their dashboard went, want only the error row", n)
	}
}

func TestTheDatasourceQueriesReadOnlyQueryDatasources(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	datasourceOf(t, raw, "prom", "query", "prometheus")
	raw.Exec(t, `UPDATE datasources SET config = '{"address": "http://prom.test"}' WHERE uid = 'prom'`)
	datasourceOf(t, raw, "code", "tools", "mcp")
	datasourceOf(t, raw, "graf", "import", "grafana")
	raw.Exec(t, `UPDATE datasources SET audience = 'admins', config = jsonb_build_object('url', 'https://' || uid || '.test') WHERE uid IN ('code', 'graf')`)
	ctx := workspace.With(t.Context(), workspace.Default())
	q := raw.Queries()

	rows, err := q.ListDatasources(ctx)
	if err != nil || len(rows) != 1 || rows[0].Uid != "prom" {
		t.Errorf("ListDatasources = %v, %v, want only prom", rows, err)
	}
	if n, err := q.CountDatasources(ctx); err != nil || n != 1 {
		t.Errorf("CountDatasources = %d, %v, want 1", n, err)
	}
	for _, uid := range []string{"code", "graf"} {
		if _, err := q.GetDatasource(ctx, uid); err == nil {
			t.Errorf("GetDatasource(%s) found a row that is not a query datasource", uid)
		}
		if n, err := q.DeleteDatasource(ctx, uid); err != nil || n != 0 {
			t.Errorf("DeleteDatasource(%s) = %d, %v, want nothing deleted", uid, n, err)
		}
	}
	if got := rawScalar[int](t, raw, `SELECT count(*)::int FROM datasources`); got != 3 {
		t.Errorf("%d datasources remain, want 3", got)
	}
	if uids, err := q.AdminsOnlyDatasourceUIDs(ctx); err != nil || len(uids) != 0 {
		t.Errorf("AdminsOnlyDatasourceUIDs = %v, %v, want none although the other rows are for Admins", uids, err)
	}
	users, err := q.ListOutboundUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.Kind == "datasource" && u.Name != "prom" {
			t.Errorf("the outbound users list the %s datasource", u.Name)
		}
	}
}
