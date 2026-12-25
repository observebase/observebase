-- name: ListKnowledge :many
SELECT * FROM knowledge
WHERE (sqlc.narg('kind')::text IS NULL OR kind = sqlc.narg('kind')::text)
  AND (sqlc.narg('service')::text IS NULL OR EXISTS (SELECT 1 FROM unnest(services) AS s(name) WHERE lower(s.name) = lower(sqlc.narg('service')::text)))
  AND (sqlc.narg('words')::text IS NULL OR search_vector(title, search_words(services), body, '') @@ search_query(sqlc.narg('words')::text, NULL))
  AND (sqlc.narg('cursor_time')::timestamptz IS NULL OR (updated_at, id) < (sqlc.narg('cursor_time')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY updated_at DESC, id DESC
LIMIT @row_limit;

-- name: RelevantKnowledge :many
WITH asked AS (SELECT replace(plainto_tsquery('english', @words::text)::text, ' & ', ' | ')::tsquery AS q),
candidates AS (
  SELECT k.id, k.kind, k.title, k.services, k.updated_at,
    EXISTS (SELECT 1 FROM unnest(k.services) AS s(name) WHERE lower(s.name) = ANY(@services::text[])) AS about,
    search_vector(k.title, search_words(k.services), '', '') AS heading
  FROM knowledge k
  WHERE NOT k.source_gone
)
SELECT c.id, c.kind, c.title, c.services
FROM candidates c, asked
WHERE c.about OR c.heading @@ asked.q
ORDER BY c.about DESC, ts_rank(c.heading, asked.q) DESC, c.updated_at DESC, c.id
LIMIT @row_limit;

-- name: GetKnowledge :one
SELECT * FROM knowledge WHERE id = @id;

-- name: LockKnowledge :one
SELECT * FROM knowledge WHERE id = @id FOR UPDATE;

-- name: LockKnowledgeFile :one
SELECT * FROM knowledge WHERE source_path = @source_path::text FOR UPDATE;

-- name: ListKnowledgeFiles :many
SELECT id, source_path::text AS source_path, source_gone, updated_at FROM knowledge WHERE source_path IS NOT NULL ORDER BY source_path COLLATE "C";

-- name: SetKnowledgeSourceGone :exec
UPDATE knowledge SET source_gone = @gone WHERE id = @id;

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

-- name: LockKnowledgeProposals :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountOpenKnowledgeProposals :one
SELECT count(*) FROM proposals WHERE subject_kind = 'knowledge' AND state = 'open';

-- name: InsertKnowledgeProposal :one
INSERT INTO proposals (subject_kind, knowledge_id, title, author_kind, author_id, author_name, origin, origin_client, run_id, awaits)
VALUES ('knowledge', sqlc.narg('knowledge_id')::uuid, @title, @author_kind, @author_id, @author_name,
  sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, sqlc.narg('run_id')::uuid, @awaits)
RETURNING *;

-- name: LockOpenKnowledgeProposal :one
SELECT id FROM proposals
WHERE knowledge_id = @knowledge_id AND state = 'open' AND author_kind = @author_kind AND author_id = @author_id
  AND run_id IS NOT DISTINCT FROM sqlc.narg('run_id')::uuid
ORDER BY created_at DESC, id
LIMIT 1
FOR UPDATE;

-- name: SetProposalKnowledge :exec
UPDATE proposals SET knowledge_id = @knowledge_id WHERE id = @id;

-- name: ListKnowledgeProposals :many
SELECT sqlc.embed(p), r.base_version, r.summary, r.spec, coalesce(k.version, 0)::integer AS latest_version
FROM proposals p
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.revision = p.revision
LEFT JOIN knowledge k ON k.id = p.knowledge_id
WHERE p.subject_kind = 'knowledge'
  AND (sqlc.narg('state')::text IS NULL OR p.state = sqlc.narg('state')::text)
  AND (sqlc.narg('knowledge_id')::uuid IS NULL OR p.knowledge_id = sqlc.narg('knowledge_id')::uuid)
  AND (sqlc.narg('before_at')::timestamptz IS NULL
    OR (p.created_at, p.id) < (sqlc.narg('before_at')::timestamptz, sqlc.narg('before_id')::uuid))
ORDER BY p.created_at DESC, p.id DESC
LIMIT @row_limit;
