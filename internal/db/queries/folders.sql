-- name: FolderFacts :many
SELECT f.id,
  (CASE WHEN f.personal AND f.owner_id IS DISTINCT FROM sqlc.narg('user_id')::uuid
    THEN f.title || ' - ' || coalesce((SELECT u.name FROM users u WHERE u.id = f.owner_id), '')
    ELSE f.title END)::text AS title,
  f.general, f.personal, f.admins_only,
  coalesce(f.owner_id = sqlc.narg('user_id')::uuid, false)::boolean AS owner,
  EXISTS (SELECT 1 FROM folder_permissions p WHERE p.folder_id = f.id)::boolean AS listed,
  ARRAY(
    SELECT p.level FROM folder_permissions p
    WHERE p.folder_id = f.id AND (p.user_id = sqlc.narg('user_id')::uuid OR p.group_name = ANY(@groups::text[])
      OR p.team_id IN (SELECT tm.team_id FROM team_members tm WHERE tm.user_id = sqlc.narg('user_id')::uuid))
  )::text[] AS grants,
  coalesce(f.created_by_kind = @kind::text AND f.created_by_id = @principal_id::uuid, false)::boolean AS creator
FROM folders f
WHERE NOT f.personal OR f.owner_id = sqlc.narg('user_id')::uuid OR @every_personal::boolean
ORDER BY NOT f.personal, NOT coalesce(f.owner_id = sqlc.narg('user_id')::uuid, false), f.general, lower(f.title), f.id;

-- name: DashboardFolder :one
SELECT folder_id FROM live_dashboards dashboards WHERE id = @id;

-- name: DashboardFolderFacts :one
SELECT
  (d.created_via = 'starter')::boolean AS provisioned,
  EXISTS (SELECT 1 FROM provisioned_files p WHERE p.dashboard_id = d.id AND p.kind = 'provisioned')::boolean AS from_file,
  EXISTS (SELECT 1 FROM provisioned_files a WHERE a.dashboard_id = d.id AND a.kind = 'applied')::boolean AS applied,
  f.id AS folder_id,
  (CASE WHEN f.personal AND f.owner_id IS DISTINCT FROM sqlc.narg('user_id')::uuid
    THEN f.title || ' - ' || coalesce((SELECT u.name FROM users u WHERE u.id = f.owner_id), '')
    ELSE f.title END)::text AS title,
  f.general, f.personal, f.admins_only,
  coalesce(f.owner_id = sqlc.narg('user_id')::uuid, false)::boolean AS owner,
  EXISTS (SELECT 1 FROM folder_permissions p WHERE p.folder_id = f.id)::boolean AS listed,
  ARRAY(
    SELECT p.level FROM folder_permissions p
    WHERE p.folder_id = f.id AND (p.user_id = sqlc.narg('user_id')::uuid OR p.group_name = ANY(@groups::text[])
      OR p.team_id IN (SELECT tm.team_id FROM team_members tm WHERE tm.user_id = sqlc.narg('user_id')::uuid))
  )::text[] AS grants,
  coalesce(f.created_by_kind = @kind::text AND f.created_by_id = @principal_id::uuid, false)::boolean AS creator
FROM dashboards d
JOIN folders f ON f.id = d.folder_id
WHERE d.id = @dashboard_id AND (d.deleted_at IS NOT NULL) = @trashed::boolean;

-- name: DashboardManagersAmong :many
SELECT d.id,
  (d.created_via = 'starter')::boolean AS provisioned,
  EXISTS (SELECT 1 FROM provisioned_files p WHERE p.dashboard_id = d.id AND p.kind = 'provisioned')::boolean AS from_file,
  EXISTS (SELECT 1 FROM provisioned_files a WHERE a.dashboard_id = d.id AND a.kind = 'applied')::boolean AS applied
FROM live_dashboards d WHERE d.id = ANY(@ids::uuid[]);

-- name: ListFolderDetails :many
SELECT f.id, f.title, f.general, f.created_by_kind, f.created_by_id, f.created_by_name,
  (SELECT count(*) FROM live_dashboards d WHERE d.folder_id = f.id)::integer AS dashboard_count,
  (SELECT count(*) FROM folder_permissions p WHERE p.folder_id = f.id)::integer AS grantee_count,
  ARRAY(
    SELECT g.name FROM (
      SELECT 0 AS kind, coalesce(nullif(u.name, ''), u.email) AS name
      FROM folder_permissions p JOIN users u ON u.id = p.user_id
      WHERE p.folder_id = f.id
      UNION ALL
      SELECT 1, coalesce(t.name, p.group_name) FROM folder_permissions p LEFT JOIN teams t ON t.id = p.team_id
      WHERE p.folder_id = f.id AND p.user_id IS NULL
    ) g
    ORDER BY g.kind, lower(g.name), g.name
    LIMIT 5
  )::text[] AS grantees
FROM folders f
WHERE f.id = ANY(@ids::uuid[])
ORDER BY NOT f.personal, f.general, lower(f.title), f.id;

-- name: GetFolder :one
SELECT * FROM folders WHERE id = @id;

-- name: LockFolder :one
SELECT * FROM folders WHERE id = @id FOR UPDATE;

-- name: CreateFolder :one
INSERT INTO folders (title, created_by_kind, created_by_id, created_by_name)
VALUES (@title, @created_by_kind, @created_by_id, @created_by_name)
RETURNING *;

-- name: RenameFolder :one
UPDATE folders SET title = @title, updated_at = now()
WHERE id = @id AND NOT general AND NOT personal
RETURNING *;

-- name: DeleteFolderIfEmpty :execrows
DELETE FROM folders
WHERE folders.id = @id AND NOT folders.general
  AND NOT EXISTS (SELECT 1 FROM dashboards d WHERE d.folder_id = folders.id)
  AND NOT EXISTS (SELECT 1 FROM saved_searches s WHERE s.folder_id = folders.id)
  AND NOT EXISTS (SELECT 1 FROM observations o WHERE o.folder_id = folders.id);

-- name: FolderHasContents :one
SELECT (EXISTS (SELECT 1 FROM dashboards d WHERE d.folder_id = @id)
  OR EXISTS (SELECT 1 FROM saved_searches s WHERE s.folder_id = @id)
  OR EXISTS (SELECT 1 FROM observations o WHERE o.folder_id = @id))::boolean;

-- name: ListFolderPermissions :many
SELECT p.user_id, p.group_name, p.team_id, p.level,
  coalesce(t.name, '')::text AS team_name,
  coalesce(nullif(u.name, ''), u.email, '')::text AS user_name,
  coalesce(u.email, '')::text AS user_email,
  coalesce(wm.role, '')::text AS user_role,
  CASE WHEN p.team_id IS NOT NULL THEN (SELECT count(*) FROM team_members tm WHERE tm.team_id = p.team_id)
    WHEN p.group_name IS NOT NULL THEN (SELECT count(*) FROM users m WHERE p.group_name = ANY(m.groups))
    ELSE 0
  END::integer AS member_count
FROM folder_permissions p
LEFT JOIN users u ON u.id = p.user_id
LEFT JOIN teams t ON t.id = p.team_id
LEFT JOIN workspace_members wm ON wm.user_id = u.id AND wm.state = 'active' AND wm.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE p.folder_id = @folder_id
ORDER BY (p.user_id IS NULL), lower(coalesce(nullif(u.name, ''), u.email, t.name, p.group_name)), p.created_at;

-- name: SetFolderAdminsOnly :exec
UPDATE folders SET admins_only = @admins_only, updated_at = now() WHERE id = @id;

-- name: ListFolderGrantsForAudit :many
SELECT p.user_id, p.group_name, p.team_id, p.level, coalesce(u.name, '')::text AS user_name, coalesce(t.name, '')::text AS team_name
FROM folder_permissions p
LEFT JOIN users u ON u.id = p.user_id
LEFT JOIN teams t ON t.id = p.team_id
WHERE p.folder_id = @folder_id
ORDER BY (p.user_id IS NULL), coalesce(t.name, p.group_name), p.team_id, p.user_id;

-- name: LockFoldersListing :exec
SELECT f.id FROM folders f
WHERE EXISTS (SELECT 1 FROM folder_permissions p WHERE p.folder_id = f.id AND p.user_id = @user_id)
ORDER BY f.id
FOR UPDATE;

-- name: CloseFoldersListingOnly :many
UPDATE folders f SET admins_only = true, updated_at = now()
FROM folder_permissions p JOIN users u ON u.id = p.user_id
WHERE p.folder_id = f.id AND p.user_id = @user_id AND NOT f.admins_only
  AND NOT EXISTS (SELECT 1 FROM folder_permissions o WHERE o.folder_id = f.id AND o.user_id IS DISTINCT FROM @user_id)
RETURNING f.id, f.workspace_id, f.title, p.level, u.name AS user_name;

-- name: LockFoldersListingTeam :exec
SELECT f.id FROM folders f
WHERE EXISTS (SELECT 1 FROM folder_permissions p WHERE p.folder_id = f.id AND p.team_id = @team_id)
ORDER BY f.id
FOR UPDATE;

-- name: CloseFoldersListingOnlyTeam :many
UPDATE folders f SET admins_only = true, updated_at = now()
FROM folder_permissions p JOIN teams t ON t.id = p.team_id
WHERE p.folder_id = f.id AND p.team_id = @team_id AND NOT f.admins_only
  AND NOT EXISTS (SELECT 1 FROM folder_permissions o WHERE o.folder_id = f.id AND o.team_id IS DISTINCT FROM @team_id)
RETURNING f.id, f.title, p.level, t.name AS team_name;

-- name: TeamForGroupName :one
SELECT t.id FROM teams t
WHERE t.name = @name AND NOT EXISTS (SELECT 1 FROM users u WHERE @name = ANY(u.groups));

-- name: DeleteFolderPermissions :exec
DELETE FROM folder_permissions WHERE folder_id = @folder_id;

-- name: InsertFolderPermission :exec
INSERT INTO folder_permissions (folder_id, user_id, group_name, team_id, level, created_by_id)
VALUES (@folder_id, sqlc.narg('user_id'), sqlc.narg('group_name'), sqlc.narg('team_id'), @level, sqlc.narg('created_by_id'));

-- name: UsersByEmail :many
SELECT id FROM users WHERE lower(email) = lower(@email::text);

-- name: FolderByTitle :one
SELECT id FROM folders WHERE lower(title) = lower(@title) AND NOT personal;
