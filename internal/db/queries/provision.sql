-- name: UpsertProvisionedDashboard :exec
INSERT INTO provisioned_files (path, kind, dashboard_id, content_sha256, folder_title)
VALUES (@path, 'provisioned', @dashboard_id, @content_sha256, @folder_title)
ON CONFLICT (workspace_id, path, kind) DO UPDATE SET
  dashboard_id = EXCLUDED.dashboard_id,
  content_sha256 = EXCLUDED.content_sha256,
  folder_title = EXCLUDED.folder_title,
  last_error = '',
  updated_at = now();

-- name: ListProvisionedDashboards :many
SELECT path, dashboard_id, coalesce(content_sha256, '')::text AS content_sha256, coalesce(folder_title, '')::text AS folder_title, last_error, updated_at
FROM provisioned_files
WHERE kind = 'provisioned'
ORDER BY path COLLATE "C";

-- name: SetProvisionedDashboardError :exec
UPDATE provisioned_files SET last_error = @last_error WHERE path = @path AND kind = 'provisioned';

-- name: UpsertProvisionError :exec
INSERT INTO provisioned_files (path, kind, last_error, updated_at)
VALUES (@path, 'error', @message, now())
ON CONFLICT (workspace_id, path, kind) DO UPDATE SET last_error = EXCLUDED.last_error, updated_at = EXCLUDED.updated_at;

-- name: ListProvisionErrors :many
SELECT path, last_error AS message, updated_at AS seen_at
FROM provisioned_files
WHERE kind = 'error'
ORDER BY path COLLATE "C";

-- name: DeleteProvisionError :exec
DELETE FROM provisioned_files WHERE path = @path AND kind = 'error';
