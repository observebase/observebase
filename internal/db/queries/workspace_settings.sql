-- name: ListWorkspaceSettings :many
SELECT key, value, source FROM workspace_settings ORDER BY key;

-- name: LockWorkspaceSettings :exec
SELECT pg_advisory_xact_lock(hashtextextended('workspace_settings:' || current_setting('observebase.workspace_id'), 0));

-- name: UpsertWorkspaceSetting :exec
INSERT INTO workspace_settings (workspace_id, key, value, source)
VALUES (current_setting('observebase.workspace_id')::uuid, @key, @value, @source)
ON CONFLICT (workspace_id, key) DO UPDATE SET value = EXCLUDED.value, source = EXCLUDED.source, updated_at = now();

-- name: DeleteWorkspaceSettingsFromEnvironmentExcept :exec
DELETE FROM workspace_settings WHERE source = 'environment' AND NOT (key = ANY(@keys::text[]));

-- name: DeleteWorkspaceSetting :exec
DELETE FROM workspace_settings WHERE key = @key;
