-- name: GetActiveWorkspace :one
SELECT id FROM workspaces WHERE id = @id AND state = 'active';

-- name: GetOwnWorkspace :one
SELECT slug, name FROM workspaces WHERE id = current_setting('observebase.workspace_id')::uuid;

-- name: RenameOwnWorkspace :execrows
UPDATE workspaces SET name = @name, updated_at = now() WHERE id = current_setting('observebase.workspace_id')::uuid;

-- name: GetWorkspaceSlug :one
SELECT slug FROM workspaces WHERE id = @id AND state = 'active';

-- name: ListWorkspaces :many
SELECT id, slug, state FROM workspaces ORDER BY created_at, id;

-- name: LockOwnWorkspace :one
SELECT slug, state FROM workspaces WHERE id = current_setting('observebase.workspace_id')::uuid FOR SHARE;
