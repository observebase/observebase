-- name: LockInviteRole :one
SELECT role FROM workspace_members WHERE state = 'invited' AND lower(email) = lower(@email::text) FOR UPDATE;

-- name: UpsertInvite :one
INSERT INTO workspace_members (state, email, role, invited_by_kind, invited_by_id, invited_by_name)
VALUES ('invited', @email::text, @role::text, @invited_by_kind::text, @invited_by_id::uuid, @invited_by_name::text)
ON CONFLICT (workspace_id, (lower(email))) WHERE state = 'invited' DO UPDATE SET role = EXCLUDED.role
RETURNING id, email::text AS email, role, coalesce(invited_by_name, '')::text AS invited_by_name, created_at, (xmax = 0)::boolean AS inserted;

-- name: ListInvites :many
SELECT i.id, i.email::text AS email, i.role, coalesce(i.invited_by_name, '')::text AS invited_by_name, i.created_at,
  EXISTS (SELECT 1 FROM users u JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = i.workspace_id WHERE lower(u.email) = lower(i.email))::boolean AS member
FROM workspace_members i
WHERE i.state = 'invited' AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
  OR (i.created_at, i.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY i.created_at DESC, i.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountInvites :one
SELECT count(*)::integer FROM workspace_members WHERE state = 'invited';

-- name: DeleteInvite :one
DELETE FROM workspace_members WHERE id = @id AND state = 'invited' RETURNING email::text AS email;

-- name: EmailIsMember :one
SELECT EXISTS (SELECT 1 FROM users u JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active'
  AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
  WHERE lower(u.email) = lower(@email::text));

-- name: AcceptInvite :one
UPDATE workspace_members m SET user_id = @id, state = 'active', role_source = 'manual', manual_role = m.role, created_at = now(),
  manual_role_by_id = CASE WHEN m.invited_by_kind = 'user' AND EXISTS (SELECT 1 FROM users b WHERE b.id = m.invited_by_id) THEN m.invited_by_id END,
  manual_role_by_name = nullif(m.invited_by_name, '')
WHERE m.state = 'invited' AND lower(m.email) = lower(@email::text)
  AND NOT EXISTS (SELECT 1 FROM workspace_members x WHERE x.user_id = @id AND x.workspace_id = m.workspace_id)
RETURNING m.manual_role;

-- name: AcceptInviteOfMember :one
WITH invite AS (
  DELETE FROM workspace_members WHERE state = 'invited' AND lower(email) = lower(@email::text)
  RETURNING role, invited_by_kind, invited_by_id, invited_by_name
)
UPDATE workspace_members m SET manual_role = invite.role,
  manual_role_by_id = CASE WHEN invite.invited_by_kind = 'user' AND EXISTS (SELECT 1 FROM users b WHERE b.id = invite.invited_by_id) THEN invite.invited_by_id END,
  manual_role_by_name = nullif(invite.invited_by_name, '')
FROM invite
WHERE m.user_id = @id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
RETURNING m.manual_role;
