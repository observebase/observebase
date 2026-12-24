-- name: GetUserForMembership :one
SELECT u.id, u.email, u.name, u.groups, u.first_user, coalesce(m.role, '')::text AS role, coalesce(m.role_source, '')::text AS role_source
FROM users u
LEFT JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id = @id
FOR UPDATE OF u;

-- name: DeleteMemberTeamMemberships :execrows
DELETE FROM team_members WHERE user_id = @user_id AND workspace_id = current_setting('observebase.workspace_id')::uuid;

-- name: DeleteMemberFolderPermissions :execrows
DELETE FROM folder_permissions WHERE user_id = @user_id AND workspace_id = current_setting('observebase.workspace_id')::uuid;

-- name: LockUserInstallSuperuser :one
SELECT id, name, install_admin_source AS install_superuser_source FROM users WHERE id = @id FOR UPDATE;
