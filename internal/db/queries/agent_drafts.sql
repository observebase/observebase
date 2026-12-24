-- name: InsertAgentDraft :one
WITH made AS (
  INSERT INTO runs (kind, intent, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin, state, started_at, finished_at, usage, last_output_seq)
  VALUES ('draft', 'ask', (SELECT a.id FROM agents a WHERE a.builtin AND a.owner_id IS NULL), @requested_by_kind::text, @requested_by_id::uuid, @requested_by_name::text,
    'system', 'succeeded', clock_timestamp(), clock_timestamp(), '{}'::jsonb, 0)
  RETURNING id
)
INSERT INTO run_drafts (run_id, kind, agent_id, base_version, body)
SELECT made.id, 'agent', sqlc.narg('agent_id')::uuid, sqlc.narg('base_version')::integer, @body::jsonb
FROM made
RETURNING run_id;

-- name: GetAgentDraft :one
SELECT o.run_id, o.agent_id, o.base_version, o.body, o.created_at, o.updated_at
FROM run_drafts o
JOIN runs r ON r.id = o.run_id
WHERE o.run_id = @run_id AND o.kind = 'agent' AND r.kind = 'draft'
  AND r.requested_by_kind = @requested_by_kind::text AND r.requested_by_id = @requested_by_id::uuid;

-- name: UpdateAgentDraft :execrows
UPDATE run_drafts
SET body = @body::jsonb, updated_at = clock_timestamp()
WHERE run_id = @run_id AND kind = 'agent' AND updated_at = @expected_updated_at::timestamptz;
