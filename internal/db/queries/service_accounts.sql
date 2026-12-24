-- name: CreateServiceAccount :one
INSERT INTO service_accounts (name, description, created_by, role) VALUES (@name, @description, @created_by, @role)
RETURNING id, name, description, created_by, created_at, role, provisioned, takes_runs, workspace_id, takes_a2a_tasks;

-- name: ListServiceAccounts :many
SELECT id, name, description, created_by, created_at, role, provisioned, takes_runs, workspace_id, takes_a2a_tasks FROM service_accounts ORDER BY name LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: CountServiceAccounts :one
SELECT count(*) FROM service_accounts;

-- name: GetServiceAccount :one
SELECT id, name, description, created_by, created_at, role, provisioned, takes_runs, workspace_id, takes_a2a_tasks FROM service_accounts WHERE id = $1;

-- name: UpdateServiceAccount :one
UPDATE service_accounts
SET name = COALESCE(sqlc.narg('name')::text, name),
    description = COALESCE(sqlc.narg('description')::text, description),
    role = COALESCE(sqlc.narg('role')::text, role),
    takes_runs = COALESCE(sqlc.narg('takes_runs')::boolean, takes_runs),
    takes_a2a_tasks = COALESCE(sqlc.narg('takes_a2a_tasks')::boolean, takes_a2a_tasks)
WHERE id = @id
RETURNING id, name, description, created_by, created_at, role, provisioned, takes_runs, workspace_id, takes_a2a_tasks;

-- name: ListServiceAccountPresence :many
SELECT s.id, w.seen_at AS worker_seen_at,
       EXISTS (
         SELECT 1 FROM runs r JOIN agents ra ON ra.id = r.agent_id
         WHERE r.state IN ('running', 'canceling') AND ra.service_account_id = s.id AND r.lease_until > clock_timestamp()
       ) AS worker_working,
       clock_timestamp()::timestamptz AS checked_at
FROM service_accounts s
LEFT JOIN presence w ON w.kind = 'worker' AND w.id = 'service_account:' || s.id::text
WHERE s.id = ANY(@ids::uuid[]);

-- name: CreateServiceAccountKey :one
INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, service_account_id, name, display_prefix, created_by, created_at, expires_at, last_used_at, revoked_at;

-- name: ListServiceAccountKeys :many
SELECT id, service_account_id, name, display_prefix, created_by, created_at, expires_at, last_used_at, revoked_at
FROM service_account_keys WHERE service_account_id = @service_account_id ORDER BY created_at DESC, id
LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: CountServiceAccountKeys :one
SELECT count(*) FROM service_account_keys WHERE service_account_id = @service_account_id;

-- name: HasUsableServiceAccountKey :one
SELECT EXISTS (
  SELECT 1 FROM service_account_keys
  WHERE service_account_id = @service_account_id AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
)::boolean;

-- name: GetServiceAccountKeyForUpdate :one
SELECT id, service_account_id, name, display_prefix, created_by, created_at, expires_at, last_used_at, revoked_at
FROM service_account_keys WHERE id = @id AND service_account_id = @service_account_id FOR UPDATE;

-- name: UpdateServiceAccountKey :one
UPDATE service_account_keys
SET name = COALESCE(sqlc.narg('name')::text, name),
    expires_at = CASE WHEN @set_expires_at::boolean THEN sqlc.narg('expires_at')::timestamptz ELSE expires_at END
WHERE id = @id AND service_account_id = @service_account_id
RETURNING id, service_account_id, name, display_prefix, created_by, created_at, expires_at, last_used_at, revoked_at;

-- name: RevokeServiceAccountKey :one
WITH old AS (
  SELECT k.id, k.name, k.revoked_at FROM service_account_keys k
  WHERE k.id = $1 AND k.service_account_id = $2
  FOR UPDATE
), revoked AS (
  UPDATE service_account_keys SET revoked_at = COALESCE(revoked_at, now())
  WHERE id IN (SELECT old.id FROM old)
)
SELECT old.name, (old.revoked_at IS NULL)::boolean AS newly_revoked FROM old;

-- name: GetKeyPrincipal :one
SELECT k.id AS key_id, sa.id AS service_account_id, sa.name, sa.role, k.last_used_at
FROM service_account_keys k JOIN service_accounts sa ON sa.id = k.service_account_id
WHERE k.token_hash = $1 AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at > now());

-- name: GetKeyWorkspace :one
SELECT workspace_id FROM service_account_keys
WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now());

-- name: TouchServiceAccountKey :exec
UPDATE service_account_keys SET last_used_at = now()
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '5 minutes');

-- name: GetServiceAccountPrincipal :one
SELECT id, name, role FROM service_accounts WHERE id = $1;

-- name: GetServiceAccountByName :one
SELECT id, name, description, created_by, created_at, role, provisioned, takes_runs, workspace_id, takes_a2a_tasks FROM service_accounts WHERE name = $1;

-- name: UpsertProvisionedServiceAccount :one
INSERT INTO service_accounts (name, description, role, takes_runs, takes_a2a_tasks, provisioned) VALUES (@name, @description, @role, @takes_runs, @takes_a2a_tasks, true)
ON CONFLICT (workspace_id, name) DO UPDATE SET role = EXCLUDED.role, description = EXCLUDED.description, takes_runs = EXCLUDED.takes_runs, takes_a2a_tasks = EXCLUDED.takes_a2a_tasks
WHERE service_accounts.provisioned
RETURNING id, name, description, created_by, created_at, role, provisioned, takes_runs, workspace_id, takes_a2a_tasks;

-- name: ActiveKeyByName :one
SELECT id, token_hash FROM service_account_keys
WHERE service_account_id = @service_account_id AND name = @name
  AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
ORDER BY created_at DESC
LIMIT 1;

-- name: ReplaceProvisionedKey :exec
WITH revoked AS (
  UPDATE service_account_keys SET revoked_at = now()
  WHERE service_account_id = @service_account_id AND name = @name AND revoked_at IS NULL
)
INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash)
VALUES (@service_account_id, @name, @display_prefix, @token_hash);

-- name: DeleteServiceAccount :execrows
DELETE FROM service_accounts WHERE id = @id AND NOT provisioned;

-- name: DeleteUnlistedProvisionedServiceAccounts :many
DELETE FROM service_accounts WHERE provisioned AND name <> ALL(@listed::text[]) RETURNING id, name;
