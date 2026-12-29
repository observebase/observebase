-- name: GetChatThreadRoot :one
SELECT m.conversation_id::uuid AS chat_id
FROM messages m JOIN conversations c ON c.id = m.conversation_id AND c.visibility = 'private'
WHERE m.id = @id AND m.thread_id IS NULL AND m.state = 'sent';

-- name: LockOwnChatThread :one
SELECT t.id, t.conversation_id,
  (CASE WHEN t.resolved_at IS NULL THEN 'open' ELSE 'resolved' END)::text AS status,
  t.resolved_at, t.resolved_by_kind, t.resolved_by_id, t.resolved_by_name,
  COALESCE(t.refs #>> '{resolution,origin}', '')::text AS resolved_origin, COALESCE(t.refs #>> '{resolution,client}', '')::text AS resolved_origin_client
FROM messages m
JOIN messages t ON t.workspace_id = m.workspace_id AND t.id = COALESCE(m.thread_id, m.id)
JOIN conversations v ON v.workspace_id = t.workspace_id AND v.id = t.conversation_id
WHERE m.id = @id AND m.kind IN ('message', 'run') AND m.state = 'sent'
  AND t.thread_id IS NULL AND t.kind IN ('message', 'run') AND t.state = 'sent'
  AND (EXISTS (SELECT 1 FROM messages x WHERE x.conversation_id = t.conversation_id AND x.thread_id = t.id AND x.state = 'sent' AND x.kind IN ('message', 'run'))
    OR EXISTS (SELECT 1 FROM runs r WHERE r.conversation_id = t.conversation_id AND r.thread_id = t.id)
    OR t.kind = 'run' AND t.refs ? 'thread_title')
  AND v.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @owner_id
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END
  AND (v.agent_id IS NOT NULL OR v.archived_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = v.id AND ab.user_id = v.owner_id AND ab.kind = 'archive'))
FOR NO KEY UPDATE OF t;
