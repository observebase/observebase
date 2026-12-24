-- name: ListDatasources :many
SELECT * FROM datasources WHERE kind = 'query' ORDER BY uid;

-- name: GetDatasource :one
SELECT * FROM datasources WHERE uid = @uid AND kind = 'query';

-- name: LockDatasource :one
SELECT * FROM datasources WHERE uid = @uid AND kind = 'query' FOR UPDATE;

-- name: LockDatasourceCount :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountDatasources :one
SELECT count(*) FROM datasources WHERE kind = 'query';

-- name: InsertDatasource :one
INSERT INTO datasources (id, uid, kind, type, name, audience, config, secrets, secret_names, created_by, private_granted)
VALUES (@id, @uid, 'query', @type, @name, @audience, @config, @secrets, @secret_names, @created_by, @private_granted)
RETURNING *;

-- name: UpdateDatasource :one
UPDATE datasources
SET name = @name, audience = @audience, config = @config, secrets = @secrets, secret_names = @secret_names, private_granted = @private_granted, updated_at = clock_timestamp()
WHERE uid = @uid AND kind = 'query'
RETURNING *;

-- name: DeleteDatasource :execrows
DELETE FROM datasources WHERE uid = @uid AND kind = 'query';

-- name: ListDatasourceDashboards :many
SELECT d.id, d.title, (d.folder_id = ANY(@visible::uuid[]))::boolean AS visible
FROM live_dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
WHERE v.datasource_uids @> ARRAY[@uid::text]
ORDER BY d.title, d.id
LIMIT 200;

-- name: ListDatasourceSavedSearches :many
SELECT id, title, kind, (folder_id = ANY(@visible::uuid[]))::boolean AS visible
FROM saved_searches
WHERE datasource_uid = @uid
ORDER BY title, id
LIMIT 200;
