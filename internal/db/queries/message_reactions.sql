-- name: GetMessageForReaction :one
SELECT m.id, m.conversation_id, m.thread_id,
  (m.kind IN ('message', 'run') AND (m.thread_id IS NOT NULL OR (m.kind = 'message' AND mc.visibility = 'shared' AND mc.subject_kind <> 'agent'
    AND (mc.subject_kind = 'home' OR COALESCE(mc.dashboard_id, mc.observation_id, mc.proposal_id) IS NOT NULL))))::boolean AS in_thread,
  (m.thread_id IS NULL AND m.kind = 'message' AND mc.visibility = 'shared' AND mc.subject_kind <> 'agent'
    AND (mc.subject_kind = 'home' OR COALESCE(mc.dashboard_id, mc.observation_id, mc.proposal_id) IS NOT NULL))::boolean AS is_root,
  coalesce(CASE WHEN oa.id IS NOT NULL THEN 'service_account' WHEN mc.visibility = 'private' AND mc.owner_kind = 'user' THEN 'user' END, '')::text AS chat_owner_kind,
  (CASE WHEN oa.id IS NOT NULL THEN oa.service_account_id WHEN mc.visibility = 'private' AND mc.owner_kind = 'user' THEN mc.owner_id END)::uuid AS chat_owner_id,
  ((oa.id IS NOT NULL OR mc.visibility = 'private' AND mc.owner_kind = 'user') AND mc.archived_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = mc.id AND ab.user_id = mc.owner_id AND ab.kind = 'archive'))::boolean AS open_chat,
  (ag.id IS NOT NULL)::boolean AS in_agent_chat,
  ag.owner_kind AS agent_owner_kind, ag.owner_id AS agent_owner_id, ag.observation_id AS agent_observation_id
FROM messages m
JOIN conversations mc ON mc.workspace_id = m.workspace_id AND mc.id = m.conversation_id
LEFT JOIN agents oa ON mc.visibility = 'private' AND mc.owner_kind = 'agent' AND oa.id = mc.owner_id AND NOT oa.builtin AND oa.service_account_id IS NOT NULL
LEFT JOIN conversations c ON c.id = m.conversation_id AND c.subject_kind = 'agent'
LEFT JOIN agents ag ON ag.id = c.agent_id AND ag.deleted_at IS NULL
WHERE m.id = @id AND m.state = 'sent';

-- name: LockReactedMessage :one
SELECT id FROM messages WHERE id = @id AND state = 'sent' FOR NO KEY UPDATE;

-- name: ReactingAgentOfRun :one
SELECT a.id, a.name,
  coalesce(r.conversation_id, (SELECT m.conversation_id FROM messages m
    WHERE m.id = coalesce((r.input ->> 'thread_message_id')::uuid, (r.input ->> 'comment_id')::uuid)))::uuid AS conversation_id,
  coalesce(r.message_id, (r.input ->> 'thread_message_id')::uuid, (r.input ->> 'comment_id')::uuid)::uuid AS asked_message_id
FROM runs r
JOIN agents a ON a.id = coalesce(r.agent_id, (SELECT b.id FROM agents b WHERE b.builtin AND b.owner_id IS NULL))
WHERE r.id = @id;

-- name: AgentName :one
SELECT name FROM agents WHERE id = @id;

-- name: MessageEmojis :many
SELECT DISTINCT emoji FROM message_reactions WHERE message_id = @message_id;

-- name: InsertReaction :execrows
INSERT INTO message_reactions (message_id, actor_kind, actor_id, actor_name, emoji)
VALUES (@message_id, @actor_kind, @actor_id, @actor_name, @emoji)
ON CONFLICT (message_id, actor_kind, actor_id, emoji) DO NOTHING;

-- name: DeleteReaction :execrows
DELETE FROM message_reactions
WHERE message_id = @message_id AND actor_kind = @actor_kind AND actor_id = @actor_id AND emoji = @emoji;

-- name: ListReactions :many
SELECT message_id, emoji, actor_kind, actor_id, actor_name, created_at
FROM message_reactions
WHERE message_id = ANY(@message_ids::uuid[])
ORDER BY message_id, created_at, emoji, actor_kind, actor_id;
