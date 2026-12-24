-- name: ListA2ARuns :many
SELECT r.id FROM runs r
WHERE r.requested_by_kind = @requested_by_kind AND r.requested_by_id = @requested_by_id AND r.origin = 'a2a'
  AND (sqlc.narg('thread_id')::uuid IS NULL OR r.thread_id = sqlc.narg('thread_id')::uuid)
  AND (sqlc.narg('states')::text[] IS NULL OR r.state = ANY(sqlc.narg('states')::text[]))
  AND (sqlc.narg('after')::timestamptz IS NULL OR COALESCE(r.finished_at, r.started_at, r.created_at) > sqlc.narg('after')::timestamptz)
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (r.created_at, r.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: CountA2ARuns :one
SELECT count(*)::int FROM runs r
WHERE r.requested_by_kind = @requested_by_kind AND r.requested_by_id = @requested_by_id AND r.origin = 'a2a'
  AND (sqlc.narg('thread_id')::uuid IS NULL OR r.thread_id = sqlc.narg('thread_id')::uuid)
  AND (sqlc.narg('states')::text[] IS NULL OR r.state = ANY(sqlc.narg('states')::text[]))
  AND (sqlc.narg('after')::timestamptz IS NULL OR COALESCE(r.finished_at, r.started_at, r.created_at) > sqlc.narg('after')::timestamptz);

-- name: SetA2ARunPush :execrows
UPDATE runs SET push_config = sqlc.narg('push_config')
WHERE id = @id AND origin = 'a2a';

-- name: GetA2ARunPush :one
SELECT push_config FROM runs WHERE id = @id AND origin = 'a2a';

-- name: ListDueA2APushes :many
SELECT id, push_config, finished_at, requested_by_kind, requested_by_id FROM runs
WHERE finished_at > @since AND origin = 'a2a' AND push_config IS NOT NULL AND state IN ('succeeded', 'failed', 'canceled')
ORDER BY finished_at, id
LIMIT @row_limit;

-- name: ClearA2ARunPush :execrows
UPDATE runs SET push_config = NULL WHERE id = @id AND push_config = @push_config;

-- name: ClearExpiredA2APushes :execrows
UPDATE runs SET push_config = NULL
WHERE origin = 'a2a' AND push_config IS NOT NULL AND finished_at <= @since;
