-- name: LockModelProviders :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: InsertModelProvider :one
INSERT INTO model_providers (id, uid, kind, label, base_url, key_ciphertext, models, default_effort, provisioned, private_granted)
VALUES (@id, @uid, @kind, @label, sqlc.narg('base_url'), sqlc.narg('key_ciphertext'), @models, sqlc.narg('default_effort'), @provisioned, @private_granted)
RETURNING *;

-- name: ListModelProviders :many
SELECT * FROM model_providers ORDER BY created_at, id;

-- name: GetModelProvider :one
SELECT * FROM model_providers WHERE id = @id;

-- name: GetModelProviderByUID :one
SELECT * FROM model_providers WHERE uid = @uid;

-- name: GetModelProviderForUpdate :one
SELECT * FROM model_providers WHERE id = @id FOR UPDATE;

-- name: UpdateModelProvider :one
UPDATE model_providers
SET label = @label,
  base_url = sqlc.narg('base_url'),
  models = @models,
  default_effort = sqlc.narg('default_effort'),
  key_ciphertext = CASE WHEN @replaces_key::boolean THEN sqlc.narg('key_ciphertext') ELSE key_ciphertext END,
  private_granted = @private_granted,
  updated_at = now()
WHERE id = @id
RETURNING *;

-- name: UpdateProvisionedModelProvider :one
UPDATE model_providers
SET kind = @kind,
  label = @label,
  base_url = sqlc.narg('base_url'),
  models = @models,
  default_effort = sqlc.narg('default_effort'),
  key_ciphertext = sqlc.narg('key_ciphertext'),
  updated_at = now()
WHERE id = @id AND provisioned
RETURNING *;

-- name: DeleteModelProvider :execrows
DELETE FROM model_providers WHERE id = @id;

-- name: ModelProviderInUse :one
SELECT (
  EXISTS (SELECT 1 FROM runs WHERE starts_with(model, @prefix::text) AND state IN ('queued', 'running', 'canceling', 'input_required'))
  OR EXISTS (SELECT 1 FROM messages WHERE state = 'queued' AND starts_with(model, @prefix::text))
  OR EXISTS (SELECT 1 FROM agents WHERE starts_with(model, @prefix::text) AND deleted_at IS NULL)
)::boolean AS in_use;

-- name: StoredModelInUse :one
SELECT (
  EXISTS (SELECT 1 FROM runs WHERE model = @model::text AND state IN ('queued', 'running', 'canceling', 'input_required'))
  OR EXISTS (SELECT 1 FROM messages WHERE state = 'queued' AND model = @model::text)
  OR EXISTS (SELECT 1 FROM agents WHERE model = @model::text AND deleted_at IS NULL)
)::boolean AS in_use;

-- name: CountStoredModelNames :one
SELECT
  (SELECT count(*) FROM agents WHERE model = @model::text AND deleted_at IS NULL)::bigint AS agents,
  (SELECT count(*) FROM agent_triggers WHERE agent_id IN (SELECT id FROM agents WHERE model = @model::text AND deleted_at IS NULL))::bigint AS triggers;

-- name: ListSealedModelProviderKeys :many
SELECT id, key_ciphertext FROM model_providers WHERE key_ciphertext IS NOT NULL ORDER BY id FOR UPDATE;

-- name: ResealModelProviderKey :exec
UPDATE model_providers SET key_ciphertext = @key_ciphertext WHERE id = @id;

-- name: SaveFetchedModels :execrows
UPDATE model_providers
SET listed_models = @models, listed_at = @fetched_at, list_failure = NULL
WHERE uid = @uid;

-- name: SaveModelListFailure :execrows
UPDATE model_providers SET list_failure = @failure WHERE uid = @uid;

-- name: SaveHiddenModels :execrows
UPDATE model_providers SET hidden_models = @hidden WHERE uid = @uid;

-- name: GetModelProviderByUIDForUpdate :one
SELECT * FROM model_providers WHERE uid = @uid FOR UPDATE;

-- name: ClearModelList :exec
UPDATE model_providers SET listed_models = '[]'::jsonb, listed_at = NULL, list_failure = NULL WHERE uid = @uid;

-- name: LockEnvironmentModelList :exec
SELECT pg_advisory_xact_lock(hashtextextended('model_list:environment:' || current_setting('observebase.workspace_id'), 0));

-- name: GetEnvironmentModelList :one
SELECT value FROM workspace_settings WHERE key = @key::text;

-- name: SaveEnvironmentModelList :exec
INSERT INTO workspace_settings (workspace_id, key, value, source)
VALUES (current_setting('observebase.workspace_id')::uuid, @key::text, @value::text, 'workspace')
ON CONFLICT (workspace_id, key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();
