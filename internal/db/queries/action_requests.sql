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

-- name: ListActionRequests :many
SELECT sqlc.embed(r), (r.state = 'waiting' AND r.expires_at <= clock_timestamp())::boolean AS lapsed, COALESCE(d.audience, r.source_audience)::text AS audience
FROM action_requests r LEFT JOIN datasources d ON d.id = r.source_id
WHERE (@anyone::boolean OR (r.requested_by_kind = @requested_by_kind AND r.requested_by_id = @requested_by_id::uuid))
  AND (NOT @only_waiting::boolean OR (r.state = 'waiting' AND r.expires_at > clock_timestamp()))
  AND (sqlc.narg('run_id')::uuid IS NULL OR r.run_id = sqlc.narg('run_id')::uuid)
  AND (sqlc.narg('cursor_time')::timestamptz IS NULL
    OR (r.created_at, r.id) < (sqlc.narg('cursor_time')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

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
