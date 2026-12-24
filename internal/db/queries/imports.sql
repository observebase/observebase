-- name: LockImportGrafanaUID :exec
SELECT pg_advisory_xact_lock(hashtextextended('imports_grafana_uid:' || @grafana_uid::text, 0));

-- name: InsertImport :one
UPDATE dashboards d
SET import = jsonb_build_object(
    'id', gen_random_uuid(),
    'version', @version::integer,
    'source', @source::text,
    'importer_version', @importer_version::integer,
    'mapping', @mapping::jsonb,
    'summary', @summary::jsonb,
    'datasources', @datasources::jsonb,
    'report', @report::jsonb,
    'title', @title::text,
    'created_by_kind', @created_by_kind::text,
    'created_by_id', @created_by_id::uuid,
    'created_by_name', @created_by_name::text,
    'created_by_email', sqlc.narg('created_by_email')::text,
    'created_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
  || CASE WHEN @grafana_uid::text ~ '^[A-Za-z0-9_-]{1,40}$'
    AND NOT EXISTS (SELECT 1 FROM dashboards claimed WHERE claimed.import->>'grafana_uid' = @grafana_uid::text)
  THEN jsonb_build_object('grafana_uid', @grafana_uid::text) ELSE '{}'::jsonb END
WHERE d.id = @dashboard_id AND d.import IS NULL
RETURNING (d.import->>'id')::uuid AS id, (d.import->>'created_at')::timestamptz AS created_at, coalesce(d.import->>'grafana_uid', '')::text AS grafana_uid;

-- name: UpdateImport :execrows
UPDATE dashboards
SET import = import || jsonb_build_object(
    'version', @version::integer,
    'importer_version', @importer_version::integer,
    'mapping', @mapping::jsonb,
    'summary', @summary::jsonb,
    'datasources', @datasources::jsonb,
    'report', @report::jsonb,
    'title', @title::text)
WHERE id = @dashboard_id AND import IS NOT NULL;

-- name: DashboardByGrafanaUID :one
SELECT d.id AS dashboard_id,
  CASE WHEN jsonb_typeof(d.import->'summary'->'grafana_version') = 'number'
    THEN (d.import->'summary'->>'grafana_version')::numeric::bigint ELSE 0 END::bigint AS grafana_version
FROM live_dashboards d
WHERE d.import->>'grafana_uid' = @grafana_uid::text AND @grafana_uid::text <> '';

-- name: ListImports :many
SELECT i.id, d.id AS dashboard_id, (d.import->>'version')::integer AS version, (d.import->>'importer_version')::integer AS importer_version,
  (d.import->>'title')::text AS title, (d.import->'report'->'counts')::text AS counts,
  (d.import->>'created_by_kind')::text AS created_by_kind, (d.import->>'created_by_id')::uuid AS created_by_id,
  (d.import->>'created_by_name')::text AS created_by_name, coalesce(d.import->>'created_by_email', '')::text AS created_by_email, i.created_at
FROM live_dashboards d
CROSS JOIN LATERAL (SELECT (d.import->>'id')::uuid AS id, (d.import->>'created_at')::timestamptz AS created_at) i
WHERE d.import IS NOT NULL
  AND d.folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (i.created_at, i.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
  AND (sqlc.narg('made_by_kind')::text IS NULL
    OR (d.import->>'created_by_kind' = sqlc.narg('made_by_kind')::text AND (d.import->>'created_by_id')::uuid = sqlc.narg('made_by_id')::uuid))
  AND (sqlc.narg('dashboard_id')::uuid IS NULL OR d.id = sqlc.narg('dashboard_id')::uuid)
ORDER BY i.created_at DESC, i.id DESC
LIMIT @row_limit;

-- name: GetImportByDashboard :one
SELECT (d.import->>'id')::uuid AS id, d.id AS dashboard_id, (d.import->>'version')::integer AS version, (d.import->>'source')::text AS source,
  (d.import->>'importer_version')::integer AS importer_version, (d.import->'mapping')::jsonb AS mapping, (d.import->'summary')::jsonb AS summary,
  (d.import->'datasources')::jsonb AS datasources, (d.import->'report')::jsonb AS report, (d.import->>'title')::text AS title,
  (d.import->>'created_by_kind')::text AS created_by_kind, (d.import->>'created_by_id')::uuid AS created_by_id,
  (d.import->>'created_by_name')::text AS created_by_name, coalesce(d.import->>'created_by_email', '')::text AS created_by_email,
  (d.import->>'created_at')::timestamptz AS created_at, coalesce(d.import->>'grafana_uid', '')::text AS grafana_uid,
  v.origin, v.origin_client, v.run_id
FROM live_dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = (d.import->>'version')::integer
WHERE d.id = @dashboard_id AND d.import IS NOT NULL;
