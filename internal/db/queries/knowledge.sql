-- name: ListKnowledge :many
SELECT * FROM knowledge
WHERE (sqlc.narg('kind')::text IS NULL OR kind = sqlc.narg('kind')::text)
  AND (sqlc.narg('service')::text IS NULL OR EXISTS (SELECT 1 FROM unnest(services) AS s(name) WHERE lower(s.name) = lower(sqlc.narg('service')::text)))
  AND (sqlc.narg('words')::text IS NULL OR search_vector(title, search_words(services), body, '') @@ search_query(sqlc.narg('words')::text, NULL))
  AND (sqlc.narg('cursor_time')::timestamptz IS NULL OR (updated_at, id) < (sqlc.narg('cursor_time')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY updated_at DESC, id DESC
LIMIT @row_limit;

-- name: GetKnowledge :one
SELECT * FROM knowledge WHERE id = @id;

-- name: LockKnowledge :one
SELECT * FROM knowledge WHERE id = @id FOR UPDATE;

-- name: InsertKnowledge :one
INSERT INTO knowledge (kind, title, body, services, created_by_kind, created_by_id, created_by_name, origin, origin_client, run_id, approved_by_id, approved_by_name, source_path)
VALUES (@kind, @title, @body, @services::text[], @created_by_kind, @created_by_id, @created_by_name, sqlc.narg('origin')::text, sqlc.narg('origin_client')::text,
  sqlc.narg('run_id')::uuid, sqlc.narg('approved_by_id')::uuid, sqlc.narg('approved_by_name')::text, sqlc.narg('source_path')::text)
RETURNING *;

-- name: UpdateKnowledge :one
UPDATE knowledge
SET kind = @kind, title = @title, body = @body, services = @services::text[], version = version + 1,
  approved_by_id = sqlc.narg('approved_by_id')::uuid, approved_by_name = sqlc.narg('approved_by_name')::text, source_gone = false,
  source_path = sqlc.narg('source_path')::text, updated_at = clock_timestamp()
WHERE id = @id
RETURNING *;

-- name: DeleteKnowledge :exec
DELETE FROM knowledge WHERE id = @id;
