-- name: LockWebhooks :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountWebhooks :one
SELECT count(*) FROM webhooks;

-- name: InsertWebhook :one
INSERT INTO webhooks (id, name, url, format, secret_ciphertext, event_types, assigned_to, allow_private, private_granted, owner_kind, owner_id, cursor_xid, cursor_seq)
VALUES (@id, @name, @url, @format, @secret_ciphertext, @event_types, sqlc.narg('assigned_to'), @allow_private, @private_granted, @owner_kind, @owner_id, @cursor_xid, @cursor_seq)
RETURNING *;

-- name: ListWebhooks :many
SELECT w.*, coalesce(u.name, sa.name, '')::text AS owner_name
FROM webhooks w
LEFT JOIN users u ON w.owner_kind = 'user' AND u.id = w.owner_id
LEFT JOIN service_accounts sa ON w.owner_kind = 'service_account' AND sa.id = w.owner_id
ORDER BY w.created_at, w.id
LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: GetWebhook :one
SELECT w.*, coalesce(u.name, sa.name, '')::text AS owner_name
FROM webhooks w
LEFT JOIN users u ON w.owner_kind = 'user' AND u.id = w.owner_id
LEFT JOIN service_accounts sa ON w.owner_kind = 'service_account' AND sa.id = w.owner_id
WHERE w.id = @id;

-- name: GetWebhookForUpdate :one
SELECT * FROM webhooks WHERE id = @id FOR UPDATE;

-- name: GetWebhookForSkip :one
SELECT sqlc.embed(w), coalesce(w.lease_until >= clock_timestamp(), false)::boolean AS leased
FROM webhooks w
WHERE w.id = @id
FOR UPDATE;

-- name: UpdateWebhook :one
UPDATE webhooks
SET name = @name,
  url = @url,
  format = @format,
  event_types = @event_types,
  assigned_to = sqlc.narg('assigned_to'),
  allow_private = @allow_private,
  private_granted = @private_granted,
  owner_kind = @owner_kind,
  owner_id = @owner_id,
  consecutive_failures = @consecutive_failures,
  next_attempt_at = CASE WHEN @due_now::boolean THEN clock_timestamp() ELSE next_attempt_at END,
  disabled_at = sqlc.narg('disabled_at'),
  disabled_reason = sqlc.narg('disabled_reason'),
  lease_id = CASE WHEN @drops_lease::boolean THEN NULL ELSE lease_id END,
  leased_by = CASE WHEN @drops_lease::boolean THEN NULL ELSE leased_by END,
  lease_until = CASE WHEN @drops_lease::boolean THEN NULL ELSE lease_until END,
  updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetWebhookSecret :one
UPDATE webhooks
SET secret_ciphertext = @secret_ciphertext,
  updated_at = now()
WHERE id = @id
RETURNING *;

-- name: DeleteWebhook :execrows
DELETE FROM webhooks WHERE id = @id;

-- name: ClaimWebhook :one
UPDATE webhooks
SET lease_id = gen_random_uuid(),
  leased_by = @instance_id,
  lease_until = clock_timestamp() + make_interval(secs => @lease_seconds::double precision)
WHERE id = (
  SELECT w.id FROM webhooks w
  WHERE w.disabled_at IS NULL
    AND w.next_attempt_at <= clock_timestamp()
    AND (w.lease_until IS NULL OR w.lease_until < clock_timestamp())
    AND NOT (w.id = ANY(@done::uuid[]))
  ORDER BY w.next_attempt_at, w.id
  FOR UPDATE SKIP LOCKED
  LIMIT 1
)
RETURNING *;

-- name: RenewWebhookLease :one
UPDATE webhooks
SET lease_until = clock_timestamp() + make_interval(secs => @lease_seconds::double precision)
WHERE id = @id AND lease_id = @lease_id AND disabled_at IS NULL
RETURNING url, allow_private, private_granted, format, event_types, assigned_to, secret_ciphertext, owner_kind, owner_id;

-- name: AdvanceWebhook :execrows
UPDATE webhooks
SET cursor_xid = @cursor_xid,
  cursor_seq = @cursor_seq,
  consecutive_failures = 0,
  next_attempt_at = clock_timestamp()
WHERE id = @id AND lease_id = @lease_id;

-- name: FailWebhook :execrows
UPDATE webhooks
SET consecutive_failures = @consecutive_failures,
  next_attempt_at = clock_timestamp() + make_interval(secs => @retry_in_seconds::double precision),
  disabled_at = coalesce(disabled_at, sqlc.narg('disabled_at')),
  disabled_reason = coalesce(disabled_reason, sqlc.narg('disabled_reason'))
WHERE id = @id AND lease_id = @lease_id;

-- name: SkipWebhookEvent :execrows
UPDATE webhooks
SET cursor_xid = @cursor_xid,
  cursor_seq = @cursor_seq,
  consecutive_failures = 0,
  next_attempt_at = clock_timestamp(),
  lease_id = NULL,
  leased_by = NULL,
  lease_until = NULL,
  updated_at = now()
WHERE id = @id;

-- name: DisableLeasedWebhook :execrows
UPDATE webhooks
SET disabled_at = now(),
  disabled_reason = @reason,
  lease_id = NULL,
  leased_by = NULL,
  lease_until = NULL
WHERE id = @id AND lease_id = @lease_id;

-- name: ReleaseWebhook :execrows
UPDATE webhooks
SET lease_id = NULL, leased_by = NULL, lease_until = NULL
WHERE id = @id AND lease_id = @lease_id;

-- name: RunsAssignedTo :many
SELECT r.id
FROM runs r
JOIN agents a ON a.id = coalesce(r.agent_id, (SELECT o.id FROM agents o WHERE o.builtin AND o.owner_id IS NULL))
WHERE r.id = ANY(@run_ids::uuid[])
  AND CASE @kind::text
    WHEN 'agent' THEN a.id = @agent_id::uuid
    WHEN 'mcp' THEN a.grant_id = @agent_id::uuid
    WHEN 'service_account' THEN a.service_account_id = @agent_id::uuid
  END;

-- name: AssignedAgentExists :one
SELECT CASE @kind::text
  WHEN 'agent' THEN EXISTS (SELECT 1 FROM agents WHERE id = @agent_id::uuid AND deleted_at IS NULL)
  WHEN 'mcp' THEN EXISTS (SELECT 1 FROM oauth_grants WHERE id = @agent_id::uuid)
  WHEN 'service_account' THEN EXISTS (SELECT 1 FROM service_accounts WHERE id = @agent_id::uuid)
  ELSE false
END::boolean AS found;

-- name: InsertWebhookDelivery :one
INSERT INTO webhook_deliveries (webhook_id, delivery_id, event_type, activity_seq, duration_ms, status_code, outcome, error_code)
VALUES (@webhook_id, @delivery_id, @event_type, sqlc.narg('activity_seq'), @duration_ms, sqlc.narg('status_code'), @outcome, sqlc.narg('error_code'))
RETURNING *;

-- name: ListWebhookDeliveries :many
SELECT * FROM webhook_deliveries
WHERE webhook_id = @webhook_id
  AND (sqlc.narg('before_id')::bigint IS NULL OR id < sqlc.narg('before_id')::bigint)
ORDER BY id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountWebhookDeliveries :one
SELECT count(*)::integer FROM webhook_deliveries WHERE webhook_id = @webhook_id;

-- name: PruneWebhookDeliveries :execrows
DELETE FROM webhook_deliveries
WHERE id IN (SELECT old.id FROM webhook_deliveries old WHERE old.attempted_at < @cutoff ORDER BY old.attempted_at, old.id LIMIT @batch);
