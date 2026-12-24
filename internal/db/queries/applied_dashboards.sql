-- name: GetAppliedDashboard :one
SELECT dashboard_id, coalesce(content_sha256, '')::text AS content_sha256
FROM provisioned_files
WHERE path = @path AND kind = 'applied';

-- name: DeleteAppliedDashboardElsewhere :exec
DELETE FROM provisioned_files WHERE kind = 'applied' AND dashboard_id = @dashboard_id AND path <> @path;

-- name: UpsertAppliedDashboard :exec
INSERT INTO provisioned_files (path, kind, dashboard_id, content_sha256, applied_by_id)
VALUES (@path, 'applied', @dashboard_id, @content_sha256, @applied_by_id)
ON CONFLICT (workspace_id, path, kind) DO UPDATE SET
  dashboard_id = EXCLUDED.dashboard_id,
  content_sha256 = EXCLUDED.content_sha256,
  applied_by_id = EXCLUDED.applied_by_id,
  updated_at = now();

-- name: ApplyCandidates :many
SELECT id FROM live_dashboards dashboards
WHERE folder_id = @folder_id AND lower(title) = lower(@title::text)
ORDER BY id
LIMIT 2;

-- name: ListAppliedInFolder :many
SELECT a.path, a.dashboard_id
FROM provisioned_files a
JOIN live_dashboards d ON d.id = a.dashboard_id
WHERE a.kind = 'applied' AND d.folder_id = @folder_id
ORDER BY a.path COLLATE "C";
