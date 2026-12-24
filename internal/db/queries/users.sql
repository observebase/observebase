-- name: ListUsers :many
SELECT u.id, u.email, u.name, u.created_at, u.last_login_at, u.last_seen_at,
  m.role, m.role_source, m.role_group, m.manual_role_by_name,
  u.deactivated_at, u.deactivated_by_name, u.install_admin_source AS install_superuser_source,
  coalesce(dc.n, 0)::integer AS dashboard_count,
  coalesce(kc.n, 0)::integer AS key_count,
  coalesce(sc.n, 0)::integer AS session_count,
  coalesce(pc.dashboards, 0)::integer AS personal_dashboard_count,
  coalesce(pc.observations, 0)::integer AS personal_observation_count,
  coalesce(pc.saved_searches, 0)::integer AS personal_saved_search_count
FROM workspace_members m
JOIN users u ON u.id = m.user_id AND m.state = 'active'
LEFT JOIN (SELECT v.author_id, count(*) AS n FROM dashboard_versions v
  JOIN live_dashboards d ON d.id = v.dashboard_id
  WHERE v.version = 1 AND v.author_kind = 'user' AND d.folder_id = ANY(@folders::uuid[])
  GROUP BY v.author_id) dc ON dc.author_id = u.id
LEFT JOIN (SELECT created_by, count(*) AS n FROM service_account_keys
  WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now()) GROUP BY created_by) kc ON kc.created_by = u.id
LEFT JOIN (SELECT user_id, count(*) AS n FROM sessions WHERE expires_at > now() GROUP BY user_id) sc ON sc.user_id = u.id
LEFT JOIN LATERAL (SELECT
    (SELECT count(*) FROM live_dashboards d JOIN folders f ON f.id = d.folder_id WHERE f.personal AND f.owner_id = u.id) AS dashboards,
    (SELECT count(*) FROM live_observations o JOIN folders f ON f.id = o.folder_id WHERE f.personal AND f.owner_id = u.id) AS observations,
    (SELECT count(*) FROM saved_searches s JOIN folders f ON f.id = s.folder_id WHERE f.personal AND f.owner_id = u.id) AS saved_searches
  WHERE u.deactivated_at IS NOT NULL) pc ON true
WHERE m.workspace_id = current_setting('observebase.workspace_id')::uuid AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
  OR (u.created_at, u.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY CASE WHEN @by_last_sign_in::boolean THEN u.deactivated_at IS NOT NULL END,
  CASE WHEN @by_last_sign_in::boolean THEN u.last_login_at END,
  u.created_at DESC, u.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountUsers :one
SELECT count(*)::integer FROM workspace_members m JOIN users u ON u.id = m.user_id AND m.state = 'active'
WHERE m.workspace_id = current_setting('observebase.workspace_id')::uuid;

-- name: GetUser :one
SELECT u.id, u.email, u.name, u.created_at, u.last_login_at, u.last_seen_at,
  m.role, m.role_source, m.role_group, m.manual_role_by_name,
  u.deactivated_at, u.deactivated_by_name, u.install_admin_source AS install_superuser_source,
  coalesce(dc.n, 0)::integer AS dashboard_count,
  coalesce(kc.n, 0)::integer AS key_count,
  coalesce(sc.n, 0)::integer AS session_count,
  coalesce(pc.dashboards, 0)::integer AS personal_dashboard_count,
  coalesce(pc.observations, 0)::integer AS personal_observation_count,
  coalesce(pc.saved_searches, 0)::integer AS personal_saved_search_count
FROM workspace_members m
JOIN users u ON u.id = m.user_id AND m.state = 'active'
LEFT JOIN (SELECT v.author_id, count(*) AS n FROM dashboard_versions v
  JOIN live_dashboards d ON d.id = v.dashboard_id
  WHERE v.version = 1 AND v.author_kind = 'user' AND d.folder_id = ANY(@folders::uuid[])
  GROUP BY v.author_id) dc ON dc.author_id = u.id
LEFT JOIN (SELECT created_by, count(*) AS n FROM service_account_keys
  WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now()) GROUP BY created_by) kc ON kc.created_by = u.id
LEFT JOIN (SELECT user_id, count(*) AS n FROM sessions WHERE expires_at > now() GROUP BY user_id) sc ON sc.user_id = u.id
LEFT JOIN LATERAL (SELECT
    (SELECT count(*) FROM live_dashboards d JOIN folders f ON f.id = d.folder_id WHERE f.personal AND f.owner_id = u.id) AS dashboards,
    (SELECT count(*) FROM live_observations o JOIN folders f ON f.id = o.folder_id WHERE f.personal AND f.owner_id = u.id) AS observations,
    (SELECT count(*) FROM saved_searches s JOIN folders f ON f.id = s.folder_id WHERE f.personal AND f.owner_id = u.id) AS saved_searches
  WHERE u.deactivated_at IS NOT NULL) pc ON true
WHERE m.workspace_id = current_setting('observebase.workspace_id')::uuid AND u.id = @id;

-- name: UserExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = @id);

-- name: DeleteUserSessions :execrows
DELETE FROM sessions WHERE user_id = @user_id;

-- name: IsFirstUser :one
SELECT first_user FROM users WHERE id = @id;

-- name: ListUsersForRoles :many
SELECT u.id, u.email, u.groups, m.manual_role, u.created_at, m.role, m.role_source, m.role_group, u.first_user
FROM workspace_members m JOIN users u ON u.id = m.user_id AND m.state = 'active'
WHERE m.workspace_id = current_setting('observebase.workspace_id')::uuid
ORDER BY u.created_at, u.id;

-- name: GetUserForSettle :one
SELECT u.id, u.email, u.name, coalesce(m.role, '')::text AS role, m.manual_role
FROM users u
LEFT JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id = @id
FOR UPDATE OF u;

-- name: DeleteMembership :exec
DELETE FROM workspace_members WHERE user_id = @user_id AND workspace_id = current_setting('observebase.workspace_id')::uuid;

-- name: SetMembershipRole :exec
INSERT INTO workspace_members (user_id, role, role_source, role_group)
VALUES (@id, @role, @role_source, sqlc.narg('role_group'))
ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role, role_source = EXCLUDED.role_source, role_group = EXCLUDED.role_group;

-- name: GetUserPrincipal :one
SELECT u.id, u.email, u.name, coalesce(m.role, '')::text AS role, u.install_admin_source AS install_superuser_source, (u.groups || ARRAY(SELECT t.name FROM team_members tm JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = u.id ORDER BY t.name))::text[] AS groups
FROM users u LEFT JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id = @id AND u.deactivated_at IS NULL AND (m.user_id IS NOT NULL OR u.install_admin_source IS NOT NULL);

-- name: SetManualRole :exec
UPDATE workspace_members SET manual_role = sqlc.narg('manual_role'), manual_role_by_id = sqlc.narg('by_id'), manual_role_by_name = sqlc.narg('by_name')
WHERE user_id = @id AND workspace_id = current_setting('observebase.workspace_id')::uuid;

-- name: LockAdmins :many
SELECT m.user_id FROM workspace_members m JOIN users u ON u.id = m.user_id AND m.state = 'active'
WHERE m.workspace_id = current_setting('observebase.workspace_id')::uuid AND m.role = 'admin' AND u.deactivated_at IS NULL
FOR UPDATE OF m;

-- name: LockAdminsBeside :many
SELECT m.workspace_id, m.user_id FROM workspace_members m JOIN users u ON u.id = m.user_id AND m.state = 'active'
WHERE m.role = 'admin' AND u.deactivated_at IS NULL
  AND m.workspace_id IN (SELECT t.workspace_id FROM workspace_members t JOIN workspaces w ON w.id = t.workspace_id
    WHERE t.user_id = @user_id AND t.state = 'active' AND t.role = 'admin' AND w.state <> 'deleting')
ORDER BY m.workspace_id, m.user_id
FOR UPDATE OF m;

-- name: LockInstallSuperusers :many
SELECT id FROM users WHERE install_admin_source IS NOT NULL AND deactivated_at IS NULL ORDER BY id FOR UPDATE;

-- name: GetMemberForDeactivation :one
SELECT u.id, u.name, u.deactivated_at FROM users u
WHERE u.id = @id AND EXISTS (SELECT 1 FROM workspace_members m WHERE m.user_id = u.id AND m.state = 'active' AND m.workspace_id = @workspace_id::uuid)
FOR UPDATE;

-- name: GetUserForDeactivation :one
SELECT id, name, deactivated_at FROM users WHERE id = @id FOR UPDATE;

-- name: GetUserStanding :one
SELECT name, deactivated_at, install_admin_source AS install_superuser_source FROM users WHERE id = @id;

-- name: GetUserForRole :one
SELECT u.id, u.email, u.name, u.groups, m.manual_role, m.role, m.role_source, u.deactivated_at
FROM users u JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id = @id FOR UPDATE OF u, m;

-- name: DeactivateUser :exec
UPDATE users SET deactivated_at = now(), deactivated_by_id = sqlc.narg('by_id'), deactivated_by_name = sqlc.narg('by_name')
WHERE id = @id AND deactivated_at IS NULL;

-- name: ReactivateUser :exec
UPDATE users SET deactivated_at = NULL, deactivated_by_id = NULL, deactivated_by_name = NULL
WHERE id = @id;

-- name: RemoveDeactivatedUser :one
DELETE FROM users WHERE id = @id AND deactivated_at IS NOT NULL RETURNING name;

-- name: SetInstallSuperuserSource :exec
UPDATE users SET install_admin_source = sqlc.narg('source') WHERE id = @id;

-- name: ListUsersForInstallSuperusers :many
SELECT id, email, first_user, install_admin_source AS install_superuser_source FROM users ORDER BY created_at, id;

-- name: CountActiveAccounts :one
SELECT count(*)::int FROM users WHERE deactivated_at IS NULL;
