-- name: InsertSuggestion :one
INSERT INTO observation_suggestions (observation_id, block_id, base_version, kind, action, body, agent_text, run_id, thread_id,
  author_kind, author_id, author_name, origin, origin_client)
VALUES (@observation_id, @block_id, @base_version, @kind, @action, sqlc.narg('body')::jsonb, @agent_text, sqlc.narg('run_id')::uuid,
  (SELECT coalesce(m.thread_id, m.id) FROM runs r
    JOIN messages m ON m.id = run_thread_message_id(r.input)
    JOIN conversations c ON c.id = m.conversation_id AND c.visibility = 'shared' AND c.observation_id = @observation_id
    WHERE r.id = sqlc.narg('run_id')::uuid),
  @author_kind, @author_id, @author_name, sqlc.narg('origin')::text, sqlc.narg('origin_client')::text)
RETURNING *;

-- name: SuggestionByID :one
SELECT * FROM observation_suggestions WHERE id = @id;

-- name: OpenSuggestions :many
SELECT sqlc.embed(s), (b.id IS NOT NULL)::boolean AS up_to_date
FROM observation_suggestions s
LEFT JOIN observation_blocks b ON b.id = s.block_id AND b.version = s.base_version
WHERE s.observation_id = @observation_id AND s.state = 'open'
ORDER BY s.created_at, s.id;

-- name: CountOpenSuggestions :one
SELECT count(*)::integer FROM observation_suggestions WHERE observation_id = @observation_id AND state = 'open';

-- name: DecideSuggestion :one
UPDATE observation_suggestions
SET state = @state, decided_at = clock_timestamp(), decided_by_kind = @decided_by_kind::text, decided_by_id = @decided_by_id::uuid, decided_by_name = @decided_by_name::text,
  accepted_version = sqlc.narg('accepted_version')::integer
WHERE id = @id
RETURNING *;
