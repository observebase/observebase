-- name: LockAccessRequestDashboard :one
SELECT d.id, d.folder_id, d.title FROM live_dashboards d WHERE d.id = @id FOR KEY SHARE;

-- name: LockAccessRequestObservation :one
SELECT o.id, o.folder_id, o.title FROM live_observations o WHERE o.id = @id FOR KEY SHARE;

-- name: LockAccessRequestSlot :exec
SELECT pg_advisory_xact_lock(hashtextextended('access_request:' || @target_kind::text || ':' || CAST(@target_id::uuid AS text) || ':' || @requester_kind::text || ':' || CAST(@requester_id::uuid AS text), 0));

-- name: ExpireAccessRequests :exec
UPDATE access_requests r
SET decision = 'expired', decided_at = clock_timestamp()
WHERE r.target_kind = @target_kind::text AND r.target_id = @target_id::uuid
  AND r.requester_kind = @requester_kind::text AND r.requester_id = @requester_id::uuid
  AND r.decision IS NULL AND NOT access_request_open(r);

-- name: OpenAccessRequestFor :one
SELECT r.id, r.created_at, r.note
FROM access_requests r
WHERE r.target_kind = @target_kind::text AND r.target_id = @target_id::uuid
  AND r.requester_kind = @requester_kind::text AND r.requester_id = @requester_id::uuid
  AND access_request_open(r)
ORDER BY r.created_at DESC
LIMIT 1;

-- name: AccessGranterCandidates :many
SELECT u.id, m.role, f.admins_only,
  EXISTS (SELECT 1 FROM folder_permissions p WHERE p.folder_id = f.id)::boolean AS listed,
  ARRAY(
    SELECT p.level FROM folder_permissions p
    WHERE p.folder_id = f.id AND (p.user_id = u.id OR p.group_name = ANY(u.groups || ARRAY(SELECT t.name FROM team_members tm JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = u.id ORDER BY t.name)))
  )::text[] AS grants,
  coalesce(f.created_by_kind = 'user' AND f.created_by_id = u.id, false)::boolean AS creator
FROM folders f
JOIN users u ON u.deactivated_at IS NULL AND (
  (f.created_by_kind = 'user' AND f.created_by_id = u.id)
  OR EXISTS (
    SELECT 1 FROM folder_permissions p
    WHERE p.folder_id = f.id AND p.level = 'admin' AND (p.user_id = u.id OR p.group_name = ANY(u.groups || ARRAY(SELECT t.name FROM team_members tm JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = u.id ORDER BY t.name)))
  )
)
JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE f.id = @folder_id AND NOT f.personal
ORDER BY u.id;

-- name: ActiveAdminIDs :many
SELECT m.user_id FROM workspace_members m JOIN users u ON u.id = m.user_id AND m.state = 'active'
WHERE m.workspace_id = current_setting('observebase.workspace_id')::uuid AND m.role = 'admin' AND u.deactivated_at IS NULL ORDER BY m.user_id;

-- name: InsertAccessRequest :one
INSERT INTO access_requests (id, dashboard_id, observation_id, datasource_id, requester_kind, requester_id, requester_name, note, granters, activity_seq)
VALUES (@id, sqlc.narg('dashboard_id')::uuid, sqlc.narg('observation_id')::uuid, sqlc.narg('datasource_id')::uuid,
  @requester_kind::text, @requester_id::uuid, @requester_name::text, @note::text, @granters::uuid[], @activity_seq::bigint)
RETURNING created_at;

-- name: ListOpenAccessRequests :many
SELECT r.id, r.target_kind::text AS target_kind, r.target_id::uuid AS target_id, coalesce(d.title, o.title)::text AS title,
  coalesce(d.folder_id, o.folder_id)::uuid AS folder_id,
  r.requester_kind, r.requester_id, r.requester_name, r.note, r.created_at
FROM access_requests r
LEFT JOIN live_dashboards d ON r.target_kind = 'dashboard' AND d.id = r.target_id
LEFT JOIN live_observations o ON r.target_kind = 'observation' AND o.id = r.target_id
WHERE access_request_open(r) AND coalesce(d.folder_id, o.folder_id) = ANY(@folders::uuid[])
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: AccessRequestsToSettle :many
SELECT r.id, r.target_kind::text AS target_kind, r.target_id::uuid AS target_id, coalesce(d.title, o.title)::text AS title,
  r.requester_kind, r.requester_id, r.requester_name,
  coalesce(um.role, sa.role, '')::text AS role,
  f.personal, f.admins_only,
  coalesce(f.owner_id = u.id, false)::boolean AS owner,
  EXISTS (SELECT 1 FROM folder_permissions p WHERE p.folder_id = f.id)::boolean AS listed,
  ARRAY(
    SELECT p.level FROM folder_permissions p
    WHERE p.folder_id = f.id AND (p.user_id = u.id OR p.group_name = ANY(coalesce(u.groups, '{}'::text[]) || ARRAY(SELECT t.name FROM team_members tm JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = u.id ORDER BY t.name)))
  )::text[] AS grants,
  coalesce(f.created_by_kind = r.requester_kind AND f.created_by_id = r.requester_id, false)::boolean AS creator
FROM access_requests r
LEFT JOIN live_dashboards d ON r.target_kind = 'dashboard' AND d.id = r.target_id
LEFT JOIN live_observations o ON r.target_kind = 'observation' AND o.id = r.target_id
JOIN folders f ON f.id = coalesce(d.folder_id, o.folder_id)
LEFT JOIN users u ON r.requester_kind = 'user' AND u.id = r.requester_id AND u.deactivated_at IS NULL
LEFT JOIN workspace_members um ON um.user_id = u.id AND um.state = 'active' AND um.workspace_id = current_setting('observebase.workspace_id')::uuid
LEFT JOIN service_accounts sa ON r.requester_kind = 'service_account' AND sa.id = r.requester_id
WHERE access_request_open(r)
  AND (sqlc.narg('folder_id')::uuid IS NULL OR f.id = sqlc.narg('folder_id')::uuid)
  AND (sqlc.narg('requester_id')::uuid IS NULL OR (r.requester_kind = @requester_kind::text AND r.requester_id = sqlc.narg('requester_id')::uuid))
ORDER BY r.created_at, r.id;

-- name: DecideAccessRequest :one
UPDATE access_requests r
SET decision = @decision::text, decided_at = clock_timestamp(), decided_by_kind = @decided_by_kind::text, decided_by_id = sqlc.narg('decided_by_id')::uuid, decided_by_name = @decided_by_name::text
WHERE r.id = @id AND r.decision IS NULL
RETURNING r.id, r.requester_id, r.requester_name;

-- name: ListOwnAccessRequests :many
SELECT r.id, r.target_kind::text AS target_kind, r.target_id::uuid AS target_id, coalesce(d.title, o.title)::text AS title,
  coalesce(d.folder_id, o.folder_id)::uuid AS folder_id,
  r.requester_kind, r.requester_id, r.requester_name, r.note, r.created_at,
  (r.decision IS NOT DISTINCT FROM 'granted')::boolean AS granted,
  EXISTS (
    SELECT 1 FROM user_inbox_items s
    WHERE s.seq = r.activity_seq AND s.done AND s.user_id = ANY(r.granters)
  )::boolean AS dismissed,
  EXISTS (
    SELECT 1 FROM access_requests n
    WHERE n.target_kind = r.target_kind AND n.target_id = r.target_id
      AND n.requester_kind = r.requester_kind AND n.requester_id = r.requester_id
      AND (n.created_at, n.id) > (r.created_at, r.id)
  )::boolean AS superseded,
  now()::timestamptz AS read_at
FROM access_requests r
LEFT JOIN live_dashboards d ON r.target_kind = 'dashboard' AND d.id = r.target_id
LEFT JOIN live_observations o ON r.target_kind = 'observation' AND o.id = r.target_id
WHERE r.requester_kind = @requester_kind::text AND r.requester_id = @requester_id::uuid
  AND coalesce(d.folder_id, o.folder_id) = ANY(@visible::uuid[])
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: LockDatasourceForAccessRequest :one
SELECT d.id, d.uid, d.name, d.audience FROM datasources d WHERE d.uid = @uid AND d.kind = 'query' FOR KEY SHARE;

-- name: GetDatasourceAccessRequest :one
SELECT r.id, d.uid, d.name AS datasource_name, d.audience, r.requester_id, r.requester_name, r.note, r.created_at,
       access_request_open(r)::boolean AS open, r.decision
FROM access_requests r
JOIN datasources d ON d.id = r.target_id AND d.kind = 'query'
WHERE r.id = @id AND r.target_kind = 'datasource';

-- name: ListOpenDatasourceAccessRequests :many
SELECT r.id, d.uid, r.requester_id, r.requester_name, r.note, r.created_at
FROM access_requests r
JOIN datasources d ON d.id = r.target_id AND d.kind = 'query'
WHERE r.target_kind = 'datasource' AND d.uid = @uid AND access_request_open(r)
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: GrantDatasourceAccessRequests :many
UPDATE access_requests r
SET decision = 'granted', decided_at = clock_timestamp(), decided_by_kind = @decided_by_kind::text, decided_by_id = sqlc.narg('decided_by_id')::uuid, decided_by_name = @decided_by_name::text
WHERE r.target_kind = 'datasource' AND r.target_id = @datasource_id::uuid AND r.decision IS NULL
RETURNING r.id, r.requester_id, r.requester_name;

-- name: DeleteDatasourceAccessRequestsBy :exec
DELETE FROM access_requests WHERE target_kind = 'datasource' AND requester_kind = 'user' AND requester_id = @requester_id::uuid;

-- name: InboxDatasourceAccessTexts :many
SELECT r.id, r.note, d.name AS datasource_name
FROM access_requests r
JOIN datasources d ON d.id = r.target_id AND d.kind = 'query'
WHERE r.target_kind = 'datasource' AND r.id = ANY(@ids::uuid[]);

-- name: ListOwnDatasourceAccessRequests :many
SELECT r.id, d.uid, r.requester_id, r.requester_name, r.note, r.created_at, access_request_open(r)::boolean AS open, r.decision
FROM access_requests r
JOIN datasources d ON d.id = r.target_id AND d.kind = 'query'
WHERE r.target_kind = 'datasource' AND d.uid = @uid AND r.requester_kind = 'user' AND r.requester_id = @requester_id::uuid
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;
