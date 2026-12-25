-- name: LockWorkspaceSecretKeys :exec
SELECT pg_advisory_xact_lock(hashtextextended('workspace_secret_keys:' || current_setting('observebase.workspace_id'), 0));

-- name: CurrentSecretKeyWorkspace :one
SELECT current_setting('observebase.workspace_id')::uuid;

-- name: ListWorkspaceSecretKeys :many
SELECT workspace_id, version, sealed_key, state FROM workspace_secret_keys ORDER BY version;

-- name: GetWorkspaceSecretKey :one
SELECT workspace_id, version, sealed_key FROM workspace_secret_keys WHERE version = @version;

-- name: InsertActiveWorkspaceSecretKey :exec
INSERT INTO workspace_secret_keys (workspace_id, version, sealed_key)
VALUES (current_setting('observebase.workspace_id')::uuid, @version, @sealed_key);

-- name: NextWorkspaceSecretKeyVersion :one
SELECT (COALESCE(max(version), 0) + 1)::int FROM workspace_secret_keys;

-- name: RetireActiveWorkspaceSecretKey :exec
UPDATE workspace_secret_keys SET state = 'retired', retired_at = now() WHERE state = 'active';

-- name: DeleteWorkspaceSecretKeys :exec
DELETE FROM workspace_secret_keys;

-- name: ListSealedDatasourceSecrets :many
SELECT id, secrets FROM datasources WHERE secrets IS NOT NULL AND kind = @kind ORDER BY id FOR UPDATE;

-- name: ListDatasourceSecretsToCheck :many
SELECT id, uid, kind, secrets FROM datasources WHERE secrets IS NOT NULL ORDER BY id;

-- name: ResealDatasourceSecrets :exec
UPDATE datasources SET secrets = @secrets WHERE id = @id;

-- name: ListSealedWebhookSecrets :many
SELECT id, secret_ciphertext FROM webhooks ORDER BY id FOR UPDATE;

-- name: ResealWebhookSecret :exec
UPDATE webhooks SET secret_ciphertext = @secret_ciphertext WHERE id = @id;

-- name: ListSealedMailPasswords :many
SELECT id, password_ciphertext FROM mail_servers WHERE password_ciphertext IS NOT NULL ORDER BY id FOR UPDATE;

-- name: ResealMailPassword :exec
UPDATE mail_servers SET password_ciphertext = @password_ciphertext WHERE id = @id;

-- name: ListSealedA2AAgentSecrets :many
SELECT id, secret FROM agents WHERE secret IS NOT NULL ORDER BY id FOR UPDATE;

-- name: ResealA2AAgentSecret :exec
UPDATE agents SET secret = @secret WHERE id = @id;

-- name: ListSealedA2APushConfigs :many
SELECT id, push_config FROM runs WHERE push_config IS NOT NULL ORDER BY id FOR UPDATE;

-- name: ResealA2APushConfig :exec
UPDATE runs SET push_config = @push_config WHERE id = @id;
