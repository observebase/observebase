-- name: InsertGrafanaConnection :one
INSERT INTO datasources (id, uid, kind, type, name, config, secrets, secret_names, audience, created_by, private_granted)
VALUES (@id::uuid, 'grafana-' || replace((@id::uuid)::text, '-', ''), 'import', 'grafana', @name, jsonb_build_object('url', @url::text), @token_ciphertext, ARRAY['token'], 'admins', @created_by, @private_granted)
RETURNING *;

-- name: GetGrafanaConnection :one
SELECT * FROM datasources WHERE id = @id AND kind = 'import';

-- name: GetGrafanaConnectionForUpdate :one
SELECT * FROM datasources WHERE id = @id AND kind = 'import' FOR UPDATE;

-- name: ListGrafanaConnections :many
SELECT * FROM datasources WHERE kind = 'import' ORDER BY created_at, id LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: CountGrafanaConnections :one
SELECT count(*) FROM datasources WHERE kind = 'import';

-- name: UpdateGrafanaConnection :one
UPDATE datasources
SET name = @name, config = jsonb_set(config, '{url}', to_jsonb(@url::text)), secrets = @token_ciphertext, private_granted = @private_granted, updated_at = clock_timestamp(),
  checked_at = CASE WHEN @reset_test::boolean THEN NULL ELSE checked_at END,
  check_ok = CASE WHEN @reset_test::boolean THEN NULL ELSE check_ok END,
  check_message = CASE WHEN @reset_test::boolean THEN NULL ELSE check_message END,
  check_failure_kind = CASE WHEN @reset_test::boolean THEN NULL ELSE check_failure_kind END
WHERE id = @id AND kind = 'import'
RETURNING *;

-- name: DeleteGrafanaConnection :execrows
DELETE FROM datasources WHERE id = @id AND kind = 'import';

-- name: SetGrafanaConnectionTest :one
UPDATE datasources
SET checked_at = clock_timestamp(), check_ok = @ok::boolean, check_message = nullif(@message::text, ''), check_failure_kind = sqlc.narg('failure_kind')::text
WHERE id = @id AND kind = 'import'
RETURNING *;
