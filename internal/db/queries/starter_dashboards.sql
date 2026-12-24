-- name: AuditFolderID :one
SELECT id FROM folders
WHERE admins_only AND created_by_kind = 'service_account' AND created_by_id = @created_by_id
ORDER BY created_at, id
LIMIT 1;

-- name: GetStarterImport :one
SELECT value FROM workspace_settings WHERE key = @key::text;

-- name: AddStarterImportKey :exec
INSERT INTO workspace_settings (workspace_id, key, value, source)
VALUES (current_setting('observebase.workspace_id')::uuid, @key::text, @value::text, 'workspace')
ON CONFLICT (workspace_id, key) DO UPDATE SET value = jsonb_set(
  workspace_settings.value::jsonb, '{keys}',
  coalesce(workspace_settings.value::jsonb->'keys', '[]'::jsonb) || (EXCLUDED.value::jsonb->'keys'))::text;

-- name: ListStarterDashboardIDs :many
SELECT id FROM live_dashboards dashboards WHERE created_via = 'starter';

-- name: LatestVersionIsNotBy :one
SELECT EXISTS (
  SELECT 1 FROM dashboard_versions v JOIN live_dashboards d ON d.id = v.dashboard_id AND d.latest_version = v.version
  WHERE v.dashboard_id = @dashboard_id AND NOT (v.author_kind = @author_kind AND v.author_id = @author_id)
)::boolean;
