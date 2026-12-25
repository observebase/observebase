-- name: ListServices :many
SELECT s.id, s.name, s.links,
  u.id AS owner_user_id, coalesce(nullif(u.name, ''), u.email, '')::text AS owner_user_name,
  s.owner_team_id, coalesce(t.name, '')::text AS owner_team_name
FROM services s
LEFT JOIN workspace_members m ON m.user_id = s.owner_user_id AND m.state = 'active' AND m.workspace_id = s.workspace_id
LEFT JOIN users u ON u.id = m.user_id AND u.deactivated_at IS NULL
LEFT JOIN teams t ON t.id = s.owner_team_id
WHERE (s.declared OR EXISTS (SELECT 1 FROM service_sources x WHERE x.workspace_id = s.workspace_id AND x.service_id = s.id AND x.datasource_uid = ANY(@datasources::text[])))
  AND (@search::text = '' OR position(lower(@search::text) IN lower(s.name)) > 0)
  AND (sqlc.narg('name')::text IS NULL OR lower(s.name) = lower(sqlc.narg('name')::text))
  AND (@linked::text = '' OR position(@linked::text IN lower(s.links::text)) > 0)
  AND (sqlc.narg('ids')::uuid[] IS NULL OR s.id = ANY(sqlc.narg('ids')::uuid[]))
  AND (sqlc.narg('owner_user_id')::uuid IS NULL OR u.id = sqlc.narg('owner_user_id')::uuid)
  AND (sqlc.narg('owner_group_id')::uuid IS NULL OR s.owner_team_id = sqlc.narg('owner_group_id')::uuid)
ORDER BY lower(s.name), s.id
LIMIT @row_limit OFFSET @row_offset;

-- name: CountServices :one
SELECT count(*)::integer
FROM services s
LEFT JOIN workspace_members m ON m.user_id = s.owner_user_id AND m.state = 'active' AND m.workspace_id = s.workspace_id
LEFT JOIN users u ON u.id = m.user_id AND u.deactivated_at IS NULL
WHERE (s.declared OR EXISTS (SELECT 1 FROM service_sources x WHERE x.workspace_id = s.workspace_id AND x.service_id = s.id AND x.datasource_uid = ANY(@datasources::text[])))
  AND (@search::text = '' OR position(lower(@search::text) IN lower(s.name)) > 0)
  AND (sqlc.narg('owner_user_id')::uuid IS NULL OR u.id = sqlc.narg('owner_user_id')::uuid)
  AND (sqlc.narg('owner_group_id')::uuid IS NULL OR s.owner_team_id = sqlc.narg('owner_group_id')::uuid);

-- name: ListServiceSources :many
SELECT service_id, datasource_uid, signal, first_seen_at, last_seen_at
FROM service_sources
WHERE service_id = ANY(@service_ids::uuid[]) AND datasource_uid = ANY(@datasources::text[])
ORDER BY service_id, datasource_uid, signal;

-- name: ListServiceDependencies :many
SELECT caller_id, callee_id, min(first_seen_at)::timestamptz AS first_seen_at, max(last_seen_at)::timestamptz AS last_seen_at,
  array_agg(datasource_uid ORDER BY datasource_uid)::text[] AS datasources
FROM service_dependencies
WHERE datasource_uid = ANY(@datasources::text[])
  AND (sqlc.narg('service_id')::uuid IS NULL OR caller_id = sqlc.narg('service_id')::uuid OR callee_id = sqlc.narg('service_id')::uuid)
GROUP BY caller_id, callee_id
ORDER BY max(last_seen_at) DESC, caller_id, callee_id
LIMIT @row_limit;

-- name: LockService :one
SELECT * FROM services WHERE id = @id FOR UPDATE;

-- name: DeclareService :one
INSERT INTO services (name, declared, owner_user_id, owner_team_id, links)
VALUES (@name, true, sqlc.narg('owner_user_id')::uuid, sqlc.narg('owner_team_id')::uuid, @links::jsonb)
ON CONFLICT (workspace_id, lower(name)) DO UPDATE
SET name = excluded.name, declared = true, owner_user_id = excluded.owner_user_id, owner_team_id = excluded.owner_team_id, links = excluded.links, updated_at = clock_timestamp()
WHERE NOT services.declared AND NOT EXISTS (
  SELECT 1 FROM service_sources x WHERE x.workspace_id = services.workspace_id AND x.service_id = services.id AND x.datasource_uid = ANY(@datasources::text[]))
RETURNING id;

-- name: ChangeService :exec
UPDATE services
SET declared = true, owner_user_id = sqlc.narg('owner_user_id')::uuid, owner_team_id = sqlc.narg('owner_team_id')::uuid, links = @links::jsonb, updated_at = clock_timestamp()
WHERE id = @id;

-- name: DeleteService :one
DELETE FROM services WHERE id = @id RETURNING name, declared;

-- name: IsActiveMember :one
SELECT EXISTS (
  SELECT 1 FROM workspace_members m JOIN users u ON u.id = m.user_id
  WHERE m.user_id = @user_id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid AND u.deactivated_at IS NULL);

-- name: ListServiceOwnerUsers :many
SELECT u.id, coalesce(nullif(u.name, ''), u.email)::text AS name, u.email
FROM workspace_members m JOIN users u ON u.id = m.user_id
WHERE m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid AND u.deactivated_at IS NULL
  AND (@search::text = '' OR position(lower(@search::text) IN lower(u.name)) > 0 OR position(lower(@search::text) IN lower(u.email)) > 0)
ORDER BY lower(u.email) <> lower(@search::text), lower(coalesce(nullif(u.name, ''), u.email)), u.id
LIMIT @row_limit;

-- name: ListServiceOwnerGroups :many
SELECT id, name FROM teams
WHERE @search::text = '' OR position(lower(@search::text) IN lower(name)) > 0
ORDER BY lower(name) <> lower(@search::text), lower(name), id
LIMIT @row_limit;

-- name: AddSeenServices :exec
INSERT INTO services (name)
SELECT DISTINCT ON (lower(n.name)) n.name FROM unnest(@names::text[]) AS n(name)
WHERE NOT EXISTS (SELECT 1 FROM services s WHERE lower(s.name) = lower(n.name))
ORDER BY lower(n.name), n.name
LIMIT @most::integer
ON CONFLICT (workspace_id, lower(name)) DO NOTHING;

-- name: CountStoredServices :one
SELECT count(*)::integer FROM services;

-- name: CountDeclaredServices :one
SELECT count(*)::integer FROM services WHERE declared;

-- name: RecordServiceSources :exec
INSERT INTO service_sources (service_id, datasource_uid, signal, first_seen_at, last_seen_at)
SELECT s.id, @datasource_uid, @signal, @seen_at, @seen_at FROM services s
WHERE lower(s.name) IN (SELECT lower(n.name) FROM unnest(@names::text[]) AS n(name))
ORDER BY s.id
ON CONFLICT (workspace_id, service_id, datasource_uid, signal) DO UPDATE SET last_seen_at = greatest(service_sources.last_seen_at, excluded.last_seen_at);

-- name: RecordServiceDependencies :exec
INSERT INTO service_dependencies (caller_id, callee_id, datasource_uid, first_seen_at, last_seen_at)
SELECT DISTINCT a.id, b.id, @datasource_uid::text, @seen_at::timestamptz, @seen_at::timestamptz
FROM (SELECT unnest(@callers::text[]) AS caller, unnest(@callees::text[]) AS callee) AS e
JOIN services a ON lower(a.name) = lower(e.caller)
JOIN services b ON lower(b.name) = lower(e.callee)
WHERE a.id <> b.id
ORDER BY a.id, b.id
ON CONFLICT (workspace_id, caller_id, callee_id, datasource_uid) DO UPDATE SET last_seen_at = greatest(service_dependencies.last_seen_at, excluded.last_seen_at);

-- name: PruneServiceDependencies :exec
DELETE FROM service_dependencies WHERE last_seen_at < @before;

-- name: PruneServiceSources :exec
DELETE FROM service_sources WHERE last_seen_at < @before;

-- name: PruneSeenServices :exec
DELETE FROM services s WHERE NOT s.declared AND NOT EXISTS (SELECT 1 FROM service_sources x WHERE x.workspace_id = s.workspace_id AND x.service_id = s.id);
