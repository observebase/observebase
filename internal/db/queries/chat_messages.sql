-- name: ListChatMessages :many
WITH listed AS NOT MATERIALIZED (
  SELECT l.id, l.kind, l.conversation_id, l.thread_id, l.run_id, l.author_kind, l.author_id, l.author_name, l.origin, l.origin_client,
    l.body, l.refs, l.created_at, l.edited_at, l.digest, l.resolved_at, l.last_reply_at
  FROM messages l
  WHERE l.conversation_id = @conversation_id::uuid AND ((sqlc.narg('thread_id')::uuid IS NULL AND l.thread_id IS NULL) OR l.thread_id = sqlc.narg('thread_id')::uuid) AND l.state = 'sent'
    AND (l.thread_id IS NOT NULL OR NOT l.refs ? 'started')
    AND NOT EXISTS (
      SELECT 1 FROM runs again
      WHERE again.message_id = l.id AND again.rerun_of IS NOT NULL AND NOT again.input ? 'retry' AND l.thread_id IS NULL AND l.kind = 'message'
        AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.message_id = again.message_id AND (r.rerun_of IS NULL OR r.input ? 'retry'))
        AND NOT EXISTS (SELECT 1 FROM messages x WHERE x.thread_id = again.message_id)
    )
    AND NOT EXISTS (
      SELECT 1 FROM runs w
      JOIN messages f ON f.run_id = w.rerun_of
      WHERE w.id = l.run_id AND NOT w.input ? 'retry' AND l.thread_id IS NULL AND l.kind = 'run'
        AND f.conversation_id = l.conversation_id AND f.thread_id IS NULL AND f.kind = 'run' AND f.state = 'sent'
    )
  UNION ALL
  SELECT l.id, l.kind, l.conversation_id, l.thread_id, l.run_id, l.author_kind, l.author_id, l.author_name, l.origin, l.origin_client,
    l.body, l.refs, l.created_at, l.edited_at, l.digest, l.resolved_at, l.last_reply_at
  FROM messages l
  WHERE l.conversation_id = sqlc.narg('feed_id')::uuid AND l.thread_id IS NULL AND l.kind IN ('wake', 'system') AND l.state = 'sent'
)
SELECT m.id, m.conversation_id, m.kind, m.author_kind, m.author_id, m.author_name, m.origin, m.origin_client,
  m.body, m.refs, m.created_at, m.edited_at, m.digest, m.resolved_at, m.last_reply_at,
  (m.run_id IS NOT NULL)::boolean AS written_by_run,
  (SELECT count(*) FROM messages x WHERE x.thread_id = m.id AND x.state = 'sent')::integer AS replies,
  (CASE WHEN sqlc.narg('before_at')::timestamptz IS NULL THEN (SELECT count(*) FROM listed) ELSE 0 END)::integer AS first_page_total,
  run.id AS run_id, COALESCE(run.kind, '')::text AS run_kind, COALESCE(run.state, '')::text AS run_state
FROM listed m
LEFT JOIN LATERAL (
  SELECT CASE WHEN w.rerun_of IS NOT NULL AND NOT w.input ? 'retry' THEN w.rerun_of ELSE w.id END AS id
  FROM runs w WHERE w.id = m.run_id
) question ON true
LEFT JOIN LATERAL (
  SELECT r.id, r.kind, r.state
  FROM runs r
  WHERE (m.run_id IS NOT NULL AND m.thread_id IS NOT NULL AND r.id = m.run_id)
    OR (m.run_id IS NOT NULL AND m.thread_id IS NULL AND (r.id = question.id
      OR (r.rerun_of = question.id AND NOT r.input ? 'retry' AND r.conversation_id = m.conversation_id)))
    OR (m.run_id IS NULL AND r.message_id = m.id AND (r.rerun_of IS NULL OR r.input ? 'retry'))
  ORDER BY r.created_at DESC, r.id DESC
  LIMIT 1
) run ON true
WHERE (sqlc.narg('before_at')::timestamptz IS NULL OR (m.created_at, m.id) < (sqlc.narg('before_at')::timestamptz, sqlc.narg('before_id')::uuid))
ORDER BY m.created_at DESC, m.id DESC
LIMIT @row_limit::int;

-- name: ListThreadsOfMessages :many
SELECT COALESCE((m.refs #>> '{started,message_id}')::uuid, m.id)::uuid AS message_id, m.id AS thread_id,
  COALESCE(m.refs #>> '{started,title}', m.refs ->> 'thread_title', m.digest #>> '{answer,title}', m.digest #>> '{proposal,title}', '')::text AS title, m.body AS request, m.resolved_at,
  latest.id AS run_id, latest.parent_id, latest.kind, latest.state, latest.started_at, latest.finished_at, latest.step,
  COALESCE((SELECT sum(COALESCE(r.usage ->> 'cost_usd', r.session #>> '{live,cost_usd}', r.session #>> '{before,cost_usd}')::float8) FROM runs r WHERE r.thread_id = m.id), 0)::float8 AS cost_usd,
  COALESCE((SELECT x.body FROM messages x
    WHERE x.conversation_id = m.conversation_id AND x.thread_id IS NULL AND x.kind = 'run' AND x.refs #>> '{result,thread_id}' = m.id::text
    LIMIT 1), '')::text AS result
FROM messages m
JOIN LATERAL (
  SELECT r.id, r.parent_id, r.kind, r.state, r.started_at, r.finished_at,
    COALESCE((SELECT e.data ->> 'message' FROM run_events e
      WHERE e.run_id = r.id AND e.kind = 'step' AND r.state IN ('queued', 'running', 'canceling')
      ORDER BY e.seq DESC LIMIT 1), '')::text AS step
  FROM runs r WHERE r.thread_id = m.id
  ORDER BY r.created_at DESC, r.id DESC LIMIT 1
) latest ON true
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.state = 'sent'
  AND (m.id = ANY(@message_ids::uuid[]) OR (m.refs #>> '{started,message_id}')::uuid = ANY(@message_ids::uuid[]))
  AND (m.kind = 'run' OR EXISTS (SELECT 1 FROM runs r WHERE r.thread_id = m.id AND r.message_id = m.id))
ORDER BY m.created_at, m.id;

-- name: GetPostConversation :one
SELECT id, visibility, subject_kind, dashboard_id, observation_id, proposal_id, agent_id, responder_id
FROM conversations
WHERE id = @id;

-- name: GetMessagePlace :one
SELECT conversation_id, thread_id FROM messages WHERE id = @id AND state = 'sent';

-- name: GetThreadRootInChat :one
SELECT COALESCE(m.thread_id, m.id)::uuid AS root_id FROM messages m
WHERE m.id = @message_id AND m.conversation_id = @conversation_id
  AND m.kind IN ('message', 'run') AND m.state = 'sent'
  AND EXISTS (
    SELECT 1 FROM messages r
    WHERE r.id = COALESCE(m.thread_id, m.id) AND r.conversation_id = m.conversation_id
      AND r.thread_id IS NULL AND r.state = 'sent'
  );

-- name: ChatMessageHasReplies :one
SELECT EXISTS (
  SELECT 1 FROM messages
  WHERE conversation_id = @conversation_id AND thread_id = @message_id
    AND kind IN ('message', 'run') AND state = 'sent'
)::boolean AS has_replies;

-- name: ListThreadStarters :many
SELECT id AS thread_id, author_kind, author_id, run_id FROM messages
WHERE id = ANY(@thread_ids::uuid[]) AND thread_id IS NULL AND kind IN ('message', 'page') AND state = 'sent';

-- name: ListOneThreadMessageIDs :many
SELECT m.id, m.created_at
FROM messages m
WHERE (m.id = @thread_id::uuid OR m.thread_id = @thread_id::uuid) AND m.kind IN ('message', 'run') AND m.state = 'sent'
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (m.created_at, m.id) > (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY m.created_at, m.id
LIMIT @row_limit::int;

-- name: ListThreadParticipants :many
SELECT p.root_id::uuid AS root_id, p.kind::text AS kind, p.id::uuid AS id, p.name::text AS name, p.agent_kind::text AS agent_kind, p.client::text AS client
FROM (
  SELECT g.root_id, g.kind, g.id, g.name, g.agent_kind, g.client,
    row_number() OVER (PARTITION BY g.root_id ORDER BY g.first_at, g.kind, g.id) AS position
  FROM (
    SELECT w.root_id, w.kind, w.id, min(w.created_at) AS first_at,
      (array_agg(w.name ORDER BY w.created_at DESC, w.message_id DESC))[1] AS name,
      coalesce(max(w.agent_kind), '')::text AS agent_kind,
      coalesce((array_agg(w.client ORDER BY w.created_at DESC, w.message_id DESC) FILTER (WHERE w.client IS NOT NULL))[1], '')::text AS client
    FROM unnest(@root_ids::uuid[]) AS r(id)
    CROSS JOIN LATERAL (
      SELECT COALESCE(m.thread_id, m.message_id) AS root_id, m.message_id, m.created_at,
        (CASE WHEN rr.id IS NOT NULL THEN 'agent' ELSE m.author_kind END)::text AS kind,
        (CASE WHEN rr.id IS NOT NULL THEN ra.id ELSE m.author_id END)::uuid AS id,
        (CASE WHEN rr.id IS NOT NULL THEN coalesce(ra.name, rr.agent_name, 'Observer') ELSE coalesce(ai.name, m.author_name) END)::text AS name,
        (CASE WHEN rr.id IS NOT NULL THEN coalesce(ra.kind, rr.agent_kind, 'builtin') ELSE ai.kind END)::text AS agent_kind,
        m.origin_client AS client
      FROM (
        SELECT x.id AS message_id, x.thread_id, x.created_at, x.author_kind, x.author_id, x.author_name, x.origin_client, x.run_id
        FROM messages x
        WHERE x.conversation_id = @conversation_id AND (x.id = r.id OR x.thread_id = r.id)
          AND x.state = 'sent' AND x.kind IN ('message', 'run')
        ORDER BY x.created_at DESC, x.id DESC
        LIMIT @recent_limit::int
      ) m
      LEFT JOIN runs rr ON rr.id = m.run_id
      LEFT JOIN agents ra ON ra.id = coalesce((rr.input ->> 'agent_id')::uuid, rr.agent_id)
      LEFT JOIN agents ai ON m.run_id IS NULL AND m.author_kind = 'agent' AND ai.id = m.author_id
    ) w
    GROUP BY w.root_id, w.kind, w.id
  ) g
) p
WHERE p.position <= @row_limit::int
ORDER BY p.root_id, p.position;

-- name: GetChatMessageByClient :one
SELECT id, thread_id, body, COALESCE(refs #>> '{run_refusal,code}', '')::text AS run_refusal_code, COALESCE(refs #>> '{run_refusal,message}', '')::text AS run_refusal_message
FROM messages
WHERE conversation_id = @conversation_id AND author_kind = @author_kind AND author_id = @author_id AND client_id = @client_id::text;

-- name: ReadWaitingQuestions :many
SELECT r.thread_id::uuid AS thread_id, a.id AS agent_id, a.name AS agent_name, a.kind AS agent_kind, r.requested_by_kind, r.requested_by_id, q.body AS text
FROM runs r
JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
JOIN LATERAL (
  SELECT m.body FROM messages m
  WHERE m.conversation_id = r.conversation_id AND m.thread_id = r.thread_id AND m.state = 'sent'
    AND CASE WHEN a.protocol = 'a2a' THEN m.author_kind = 'agent' AND m.author_id = a.id
      ELSE m.id = (SELECT w.message_id FROM run_questions w WHERE w.run_id = r.id AND w.state = 'open') END
  ORDER BY m.created_at DESC, m.id DESC
  LIMIT 1
) q ON true
WHERE r.state = 'input_required' AND r.thread_id = ANY(@thread_ids::uuid[])
ORDER BY r.created_at, r.id;
