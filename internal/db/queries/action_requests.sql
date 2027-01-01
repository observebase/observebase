-- name: LockActionRequester :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: WaitingActionRequestsOf :many
SELECT * FROM action_requests
WHERE state = 'waiting' AND expires_at > clock_timestamp() AND requested_by_kind = @requested_by_kind AND requested_by_id = @requested_by_id
ORDER BY created_at, id;

-- name: InsertActionRequest :one
INSERT INTO action_requests (source_id, source_uid, source_name, source_url, source_audience, tool, tool_hash, destructive, arguments, digest, reason,
  requested_by_kind, requested_by_id, requested_by_name, origin, origin_client, run_id, expires_at)
VALUES (@source_id, @source_uid, @source_name, @source_url, @source_audience, @tool, @tool_hash, @destructive, @arguments, @digest, @reason,
  @requested_by_kind, @requested_by_id, @requested_by_name, sqlc.narg('origin'), sqlc.narg('origin_client'), sqlc.narg('run_id'), clock_timestamp() + make_interval(secs => @open_seconds::int))
RETURNING *;

-- name: GetActionRequest :one
SELECT sqlc.embed(r), (r.state = 'waiting' AND r.expires_at <= clock_timestamp())::boolean AS lapsed, COALESCE(d.audience, r.source_audience)::text AS audience
FROM action_requests r LEFT JOIN datasources d ON d.id = r.source_id
WHERE r.id = @id;

-- name: ListActionRequestKeys :many
SELECT r.id, r.created_at, r.run_id, r.requested_by_kind, r.requested_by_id, r.source_audience, COALESCE(d.audience, r.source_audience)::text AS audience
FROM action_requests r LEFT JOIN datasources d ON d.id = r.source_id
WHERE (@anyone::boolean OR (r.requested_by_kind = @requested_by_kind AND r.requested_by_id = @requested_by_id::uuid))
  AND (NOT @only_waiting::boolean OR (r.state = 'waiting' AND r.expires_at > clock_timestamp()))
  AND (sqlc.narg('run_id')::uuid IS NULL OR r.run_id = sqlc.narg('run_id')::uuid)
ORDER BY r.created_at DESC, r.id DESC;

-- name: ListActionRequestsByID :many
SELECT sqlc.embed(r), (r.state = 'waiting' AND r.expires_at <= clock_timestamp())::boolean AS lapsed
FROM action_requests r
WHERE r.id = ANY(@ids::uuid[])
ORDER BY r.created_at DESC, r.id DESC;

-- name: LockActionRequest :one
SELECT sqlc.embed(r), (r.state = 'waiting' AND r.expires_at <= clock_timestamp())::boolean AS lapsed
FROM action_requests r
WHERE r.id = @id FOR UPDATE;

-- name: DecideActionRequest :one
UPDATE action_requests
SET state = @state, decided_at = clock_timestamp(), decided_by_id = @decided_by_id::uuid, decided_by_name = @decided_by_name::text
WHERE id = @id AND state = 'waiting'
RETURNING *;

-- name: FinishActionRequest :one
UPDATE action_requests
SET state = @state, finished_at = clock_timestamp(), failure = sqlc.narg('failure'), result = sqlc.narg('result'), result_cut = @result_cut
WHERE id = @id AND state = 'running'
RETURNING *;

-- name: ExpireActionRequests :many
UPDATE action_requests SET state = 'expired'
WHERE state = 'waiting' AND expires_at <= clock_timestamp()
RETURNING *;

-- name: AbandonActionRequests :many
UPDATE action_requests SET state = 'unknown', finished_at = clock_timestamp(), failure = @failure::text
WHERE state = 'running' AND decided_at < clock_timestamp() - make_interval(secs => @running_seconds::int)
RETURNING *;

-- name: PruneActionRequests :execrows
DELETE FROM action_requests
WHERE id IN (SELECT old.id FROM action_requests old
  WHERE old.created_at < clock_timestamp() - make_interval(secs => @kept_seconds::int) AND old.state NOT IN ('waiting', 'running')
  ORDER BY old.created_at, old.id LIMIT @batch);

-- name: ApproveActionRequest :execrows
INSERT INTO action_request_approvals (action_request_id, user_id, user_name) VALUES (@action_request_id, @user_id, @user_name)
ON CONFLICT DO NOTHING;

-- name: ListActionApprovals :many
SELECT a.action_request_id, a.user_id, a.user_name, a.approved_at,
  (u.deactivated_at IS NULL AND (u.install_admin_source IS NOT NULL OR EXISTS (
    SELECT 1 FROM workspace_members m WHERE m.workspace_id = a.workspace_id AND m.user_id = a.user_id
      AND (m.role = 'admin' OR (m.role = 'editor' AND r.source_audience = 'everyone' AND coalesce(d.audience, 'everyone') = 'everyone')))))::boolean AS counts,
  ARRAY(SELECT tm.team_id FROM team_members tm WHERE tm.workspace_id = a.workspace_id AND tm.user_id = a.user_id)::uuid[] AS user_group_ids
FROM action_request_approvals a
JOIN users u ON u.id = a.user_id
JOIN action_requests r ON r.workspace_id = a.workspace_id AND r.id = a.action_request_id
LEFT JOIN datasources d ON d.id = r.source_id
WHERE a.action_request_id = ANY(@action_request_ids::uuid[])
ORDER BY a.approved_at, a.user_id;

-- name: ListUserGroupsOf :many
SELECT team_id FROM team_members WHERE user_id = @user_id;

-- name: ListUserGroupNames :many
SELECT id, name FROM teams WHERE id = ANY(@ids::uuid[]) ORDER BY lower(name), id;
