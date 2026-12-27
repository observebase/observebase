-- name: GetOwnChatForQueue :one
SELECT c.id, c.dashboard_id, c.observation_id,
  EXISTS (SELECT 1 FROM runs r WHERE r.conversation_id = c.id AND (r.thread_id IS NOT DISTINCT FROM sqlc.narg('thread_id')::uuid OR r.id = sqlc.narg('thread_id')::uuid) AND r.state IN ('queued', 'running', 'canceling') AND NOT run_waits(r)) AS active,
  (c.archived_at IS NOT NULL
    OR EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = c.id AND ab.user_id = c.owner_id AND ab.kind = 'archive'))::boolean AS archived
FROM conversations c
WHERE c.id = @id AND c.visibility = 'private' AND CASE @owner_kind::text
    WHEN 'user' THEN c.owner_kind = 'user' AND c.owner_id = @owner_id
    WHEN 'service_account' THEN c.owner_kind = 'agent' AND c.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
    ELSE false
  END
  AND (c.agent_id IS NOT NULL OR c.archived_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = c.id AND ab.user_id = c.owner_id AND ab.kind = 'archive'));

-- name: UpsertChatQueuedTurn :one
INSERT INTO messages (conversation_id, thread_id, kind, state, author_kind, author_id, author_name, origin, body, refs, model, effort, client_id)
SELECT c.id, sqlc.narg('thread_id')::uuid, 'message', 'queued', CASE WHEN oa.id IS NULL THEN 'user' ELSE 'service_account' END, coalesce(oa.service_account_id, c.owner_id), @requested_by_name::text, sqlc.narg('origin')::text, @prompt::text,
  jsonb_build_object('run_kind', @kind::text) || CASE WHEN sqlc.narg('context')::jsonb IS NOT NULL THEN jsonb_build_object('objects', sqlc.narg('context')::jsonb) ELSE '{}'::jsonb END,
  sqlc.narg('model')::text, sqlc.narg('effort')::text, gen_random_uuid()::text
FROM conversations c
LEFT JOIN agents oa ON c.owner_kind = 'agent' AND oa.id = c.owner_id AND NOT oa.builtin AND oa.service_account_id IS NOT NULL
WHERE c.id = @chat_id AND c.visibility = 'private' AND (c.owner_kind = 'user' OR oa.id IS NOT NULL)
ON CONFLICT (conversation_id, (COALESCE(thread_id, conversation_id))) WHERE state = 'queued' DO UPDATE
SET body = EXCLUDED.body, refs = EXCLUDED.refs, author_name = EXCLUDED.author_name, origin = EXCLUDED.origin, model = EXCLUDED.model, effort = EXCLUDED.effort, edited_at = clock_timestamp()
WHERE messages.due_at IS NULL AND messages.starting_until IS NULL
RETURNING id;

-- name: RemoveChatQueuedTurn :one
DELETE FROM messages
WHERE conversation_id = @chat_id AND state = 'queued' AND thread_id IS NOT DISTINCT FROM sqlc.narg('thread_id')::uuid AND due_at IS NULL AND starting_until IS NULL
RETURNING conversation_id;

-- name: ReadChatQueuedTurns :many
SELECT m.id AS message_id, m.conversation_id AS chat_id, m.thread_id, m.body AS prompt, COALESCE(m.refs ->> 'run_kind', '')::text AS kind, m.author_name AS requested_by_name, m.origin,
  m.model, m.effort, (m.refs -> 'objects')::jsonb AS context, m.due_at, m.start_attempts, m.starting_until, m.client_id::uuid AS client_id,
  m.created_at, COALESCE(m.edited_at, m.created_at)::timestamptz AS updated_at
FROM messages m
WHERE m.state = 'queued'
  AND ((m.conversation_id = ANY(@chat_ids::uuid[]) AND m.thread_id IS NULL) OR m.thread_id = ANY(@thread_ids::uuid[]) OR m.id = ANY(@message_ids::uuid[]))
ORDER BY m.created_at, m.id;

-- name: HasQueuedChatTurn :one
SELECT EXISTS (SELECT 1 FROM messages WHERE conversation_id = @chat_id AND state = 'queued' AND client_id = @client_id::text FOR UPDATE)::boolean AS queued;

-- name: MarkChatQueuedTurnDue :execrows
UPDATE messages m SET due_at = clock_timestamp()
WHERE m.conversation_id = @chat_id AND m.state = 'queued' AND m.thread_id IS NOT DISTINCT FROM sqlc.narg('thread_id')::uuid AND m.due_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.conversation_id = m.conversation_id AND (r.thread_id IS NOT DISTINCT FROM m.thread_id OR r.id = m.thread_id) AND r.state IN ('queued', 'running', 'canceling', 'input_required') AND NOT run_waits(r));

-- name: ClaimChatQueuedTurn :one
UPDATE messages m
SET starting_until = clock_timestamp() + make_interval(secs => @lease_seconds::float8),
  start_attempts = m.start_attempts + 1
WHERE m.conversation_id = @chat_id AND m.state = 'queued' AND m.thread_id IS NOT DISTINCT FROM sqlc.narg('thread_id')::uuid
  AND m.due_at IS NOT NULL
  AND (m.starting_until IS NULL OR m.starting_until < clock_timestamp())
RETURNING m.id;

-- name: ClaimDueChatQueuedTurns :many
WITH due AS (
  SELECT d.id FROM messages d
  WHERE d.state = 'queued'
    AND (d.due_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM runs r WHERE r.conversation_id = d.conversation_id AND (r.thread_id IS NOT DISTINCT FROM d.thread_id OR r.id = d.thread_id) AND r.state IN ('queued', 'running', 'canceling', 'input_required') AND NOT run_waits(r)))
    AND (d.starting_until IS NULL OR d.starting_until < clock_timestamp())
  ORDER BY d.created_at, d.conversation_id
  LIMIT @row_limit
  FOR UPDATE OF d SKIP LOCKED
)
UPDATE messages m
SET due_at = coalesce(m.due_at, clock_timestamp()),
  starting_until = clock_timestamp() + make_interval(secs => @lease_seconds::float8),
  start_attempts = m.start_attempts + 1
FROM due
WHERE m.id = due.id
RETURNING m.id;

-- name: DeleteStartedChatQueuedTurn :execrows
DELETE FROM messages WHERE conversation_id = @chat_id AND state = 'queued' AND client_id = @client_id::text;

-- name: GetChatOfQueuedTurn :one
SELECT v.id, (CASE WHEN oa.id IS NULL THEN 'user' ELSE 'service_account' END)::text AS owner_kind, coalesce(oa.service_account_id, v.owner_id)::uuid AS owner_id,
  v.dashboard_id, v.observation_id, (CASE WHEN oa.id IS NULL THEN archive.marked_at ELSE v.archived_at END)::timestamptz AS archived_at
FROM conversations v
LEFT JOIN agents oa ON v.owner_kind = 'agent' AND oa.id = v.owner_id AND NOT oa.builtin AND oa.service_account_id IS NOT NULL
LEFT JOIN user_bookmarks archive ON archive.conversation_id = v.id AND archive.user_id = v.owner_id AND archive.kind = 'archive'
WHERE v.id = @id AND v.visibility = 'private' AND (v.owner_kind = 'user' OR oa.id IS NOT NULL);

-- name: InsertRefusedChatTurn :one
WITH turn AS (
  INSERT INTO messages (conversation_id, kind, state, author_kind, author_id, author_name, origin, body, client_id)
  VALUES (@chat_id, 'message', 'sent', @requested_by_kind::text, @requested_by_id::uuid, @requested_by_name::text, sqlc.narg('origin')::text, @prompt::text, @client_id::text)
  ON CONFLICT ON CONSTRAINT messages_client_key DO UPDATE SET state = 'sent', body = EXCLUDED.body, origin = EXCLUDED.origin, created_at = clock_timestamp(),
    refs = messages.refs - 'run_kind' - 'objects', edited_at = NULL, due_at = NULL, starting_until = NULL, start_attempts = 0, model = NULL, effort = NULL
  WHERE messages.state = 'queued'
  RETURNING id, thread_id
)
INSERT INTO runs (
  id, conversation_id, message_id, thread_id, kind, intent, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin,
  dashboard_id, subject_observation_id, input, state, failure_code, error, finished_at
)
SELECT turn.id, @chat_id, turn.id, turn.thread_id, @kind::text, @intent::text, (SELECT a.id FROM agents a WHERE a.builtin AND a.owner_id IS NULL),
  @requested_by_kind::text, @requested_by_id::uuid, @requested_by_name::text, 'user',
  sqlc.narg('dashboard_id')::uuid, sqlc.narg('subject_observation_id')::uuid, @input::jsonb, 'failed', @failure_code::text, @error::text, clock_timestamp()
FROM turn
RETURNING id;

-- name: TouchQueuedChat :exec
UPDATE conversations SET last_message_at = clock_timestamp() WHERE conversations.id = @id;
