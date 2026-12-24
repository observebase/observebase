-- name: GetChatThreadRoot :one
SELECT m.conversation_id::uuid AS chat_id
FROM messages m JOIN conversations c ON c.id = m.conversation_id AND c.visibility = 'private'
WHERE m.id = @id AND m.thread_id IS NULL AND m.state = 'sent';
