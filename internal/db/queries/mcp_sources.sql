-- name: ListMCPSources :many
SELECT * FROM datasources WHERE kind = 'tools' ORDER BY uid LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: GetMCPSource :one
SELECT * FROM datasources WHERE uid = @uid AND kind = 'tools';

-- name: LockMCPSource :one
SELECT * FROM datasources WHERE uid = @uid AND kind = 'tools' FOR UPDATE;

-- name: LockMCPSourceUID :exec
SELECT pg_advisory_xact_lock(hashtextextended('mcp_source:' || @uid::text, 0));

-- name: LockMCPSourceCount :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: GetMCPSourceTool :one
SELECT * FROM mcp_source_tools WHERE datasource_id = @datasource_id AND name = @name FOR UPDATE;

-- name: CountMCPSources :one
SELECT count(*) FROM datasources WHERE kind = 'tools';

-- name: InsertMCPSource :one
INSERT INTO datasources (id, uid, kind, type, name, description, config, secrets, secret_names, audience, provisioned, created_by)
VALUES (
  @id, @uid, 'tools', 'mcp', @name, sqlc.narg('description'),
  jsonb_strip_nulls(jsonb_build_object('url', @url::text, 'secret_header', sqlc.narg('secret_header')::text, 'allow_private', @allow_private::boolean, 'discoveries', 0)),
  @secret, CASE WHEN @secret::bytea IS NULL THEN '{}'::text[] ELSE ARRAY[sqlc.narg('secret_header')::text] END,
  @audience, @provisioned, @created_by)
RETURNING *;

-- name: UpdateMCPSource :one
UPDATE datasources
SET name = @name, description = sqlc.narg('description'), audience = @audience, secrets = @secret,
    secret_names = CASE WHEN @secret::bytea IS NULL THEN '{}'::text[] ELSE ARRAY[sqlc.narg('secret_header')::text] END,
    config = jsonb_strip_nulls(jsonb_build_object('url', @url::text, 'secret_header', sqlc.narg('secret_header')::text, 'allow_private', @allow_private::boolean, 'discoveries', coalesce((config->>'discoveries')::int, 0))),
    provisioned = @provisioned,
    checked_at = CASE WHEN @reset_check::boolean THEN NULL ELSE checked_at END,
    check_ok = CASE WHEN @reset_check::boolean THEN NULL ELSE check_ok END,
    check_message = CASE WHEN @reset_check::boolean THEN NULL ELSE check_message END,
    updated_at = clock_timestamp()
WHERE uid = @uid AND kind = 'tools'
RETURNING *;

-- name: DeleteMCPSource :execrows
DELETE FROM datasources WHERE uid = @uid AND kind = 'tools';

-- name: MarkMCPSourceChecked :exec
UPDATE datasources
SET checked_at = clock_timestamp(), check_ok = sqlc.narg('failure')::text IS NULL, check_message = sqlc.narg('failure')::text,
    config = jsonb_set(config, '{discoveries}', to_jsonb(coalesce((config->>'discoveries')::int, 0) + 1))
WHERE id = @id AND kind = 'tools';

-- name: NoteMCPSourceReachability :exec
UPDATE datasources
SET checked_at = clock_timestamp(), check_ok = sqlc.narg('failure')::text IS NULL, check_message = sqlc.narg('failure')::text
WHERE id = @id AND kind = 'tools' AND checked_at IS NOT NULL AND check_message IS DISTINCT FROM sqlc.narg('failure')::text;

-- name: ListMCPSourceTools :many
SELECT * FROM mcp_source_tools WHERE datasource_id = @datasource_id ORDER BY name COLLATE "C";

-- name: ListMCPSourceToolCounts :many
SELECT datasource_id, state, count(*) AS n FROM mcp_source_tools GROUP BY datasource_id, state;

-- name: PutMCPSourceTool :exec
INSERT INTO mcp_source_tools (datasource_id, name, state, refusal, description, input_schema, read_only, destructive, hash, seen_description, seen_input_schema, seen_read_only, seen_destructive, seen_hash, approved_by, approved_at)
VALUES (@datasource_id, @name, @state, @refusal, @description, @input_schema, @read_only, @destructive, @hash, @seen_description, @seen_input_schema, @seen_read_only, @seen_destructive, @seen_hash, @approved_by, @approved_at)
ON CONFLICT (datasource_id, name) DO UPDATE SET
  state = EXCLUDED.state, refusal = EXCLUDED.refusal, description = EXCLUDED.description, input_schema = EXCLUDED.input_schema,
  read_only = EXCLUDED.read_only, destructive = EXCLUDED.destructive, hash = EXCLUDED.hash, seen_description = EXCLUDED.seen_description, seen_input_schema = EXCLUDED.seen_input_schema,
  seen_read_only = EXCLUDED.seen_read_only, seen_destructive = EXCLUDED.seen_destructive, seen_hash = EXCLUDED.seen_hash, approved_by = EXCLUDED.approved_by, approved_at = EXCLUDED.approved_at,
  updated_at = clock_timestamp();

-- name: DeleteMCPSourceTool :exec
DELETE FROM mcp_source_tools WHERE datasource_id = @datasource_id AND name = @name;

-- name: DeleteMCPSourceTools :exec
DELETE FROM mcp_source_tools WHERE datasource_id = @datasource_id;
