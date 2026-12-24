-- name: GetConversationCard :one
SELECT c.id, c.subject_kind, c.dashboard_id, c.observation_id, c.proposal_id, c.agent_id, c.visibility, c.owner_kind, c.owner_id,
  c.title, c.last_message_at, c.responder_id,
  (SELECT count(*) FROM messages r
    WHERE r.conversation_id = c.id AND r.thread_id IS NULL AND r.state = 'sent' AND r.resolved_at IS NULL
      AND r.kind = 'message' AND c.visibility = 'shared' AND c.subject_kind <> 'agent' AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL))::integer AS open_threads
FROM conversations c
WHERE c.id = @id;

-- name: ListConversationThreadCards :many
SELECT m.id, m.body, m.digest, m.resolved_at
FROM messages m
JOIN conversations c ON c.workspace_id = m.workspace_id AND c.id = m.conversation_id
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.state = 'sent'
  AND m.kind = 'message' AND c.visibility = 'shared' AND c.subject_kind <> 'agent' AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL)
ORDER BY coalesce(m.last_reply_at, m.created_at) DESC, m.id DESC
LIMIT @row_limit::int;

-- name: GetThreadCard :one
SELECT m.id, m.conversation_id, m.body, m.refs, m.digest, m.resolved_at,
  m.dashboard_id, m.dashboard_version,
  (SELECT count(*) FROM messages x WHERE x.thread_id = m.id AND x.state = 'sent')::integer AS replies
FROM messages m
JOIN conversations c ON c.workspace_id = m.workspace_id AND c.id = m.conversation_id
WHERE m.id = @id AND m.thread_id IS NULL AND m.state = 'sent'
  AND m.kind = 'message' AND c.visibility = 'shared' AND c.subject_kind <> 'agent' AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL);
