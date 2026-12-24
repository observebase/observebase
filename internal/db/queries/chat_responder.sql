-- name: GetResponderAgent :one
SELECT a.id, a.name, a.kind
FROM agents a WHERE a.id = @id AND a.deleted_at IS NULL;

-- name: SetChatResponder :exec
UPDATE conversations SET responder_id = sqlc.narg('responder_id')::uuid
WHERE id = @id;
