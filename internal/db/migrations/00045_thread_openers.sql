-- +goose Up
INSERT INTO messages (id, workspace_id, conversation_id, kind, state, author_kind, author_id, author_name, body, refs, created_at)
SELECT gen_random_uuid(), m.workspace_id, m.conversation_id, 'message', 'sent', 'agent', first.agent_id, COALESCE(a.name, 'Observer'),
  'I worked on this in a thread.', jsonb_build_object('opens_thread', m.id), m.created_at + interval '1 microsecond'
FROM messages m
JOIN conversations c ON c.id = m.conversation_id AND c.visibility = 'private'
JOIN LATERAL (SELECT r.agent_id FROM runs r WHERE r.thread_id = m.id AND r.message_id = m.id ORDER BY r.created_at, r.id LIMIT 1) first ON true
LEFT JOIN agents a ON a.id = first.agent_id
WHERE m.thread_id IS NULL AND m.kind = 'message' AND m.state = 'sent' AND NOT m.refs ? 'started';
