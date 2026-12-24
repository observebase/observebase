-- name: InsertRunToken :exec
INSERT INTO run_tokens (token_hash, run_id, attempt, claim_epoch, expires_at, time_limited)
VALUES (@token_hash, @run_id::uuid, @attempt, @claim_epoch::integer, @expires_at, @time_limited);

-- name: GetRunTokenRun :one
SELECT r.id, t.expires_at AS token_expires_at, coalesce(a.write_mode, 'direct')::text AS grant_mode,
  coalesce(s.name, a.name, '')::text AS assignee_name, coalesce(a.role, '')::text AS agent_role
FROM run_tokens t
JOIN runs r ON r.id = t.run_id
LEFT JOIN agents ag ON ag.id = r.agent_id
LEFT JOIN service_accounts s ON s.id = ag.service_account_id
LEFT JOIN agents a ON ag.kind = 'a2a' AND a.id = ag.id
WHERE t.token_hash = @token_hash
  AND t.attempt = r.attempt
  AND t.claim_epoch = r.claim_epoch
  AND r.state = 'running'
  AND r.lease_until > clock_timestamp()
  AND t.expires_at > clock_timestamp();

-- name: GetRunTokenDeadline :one
SELECT max(expires_at)::timestamptz AS deadline, COALESCE(bool_or(time_limited), false)::boolean AS time_limited FROM run_tokens
WHERE run_id = @run_id::uuid AND attempt = @attempt AND claim_epoch = @claim_epoch::integer;

-- name: RenewRunTokens :exec
UPDATE run_tokens SET expires_at = @expires_at
WHERE run_id = @run_id::uuid AND attempt = @attempt AND claim_epoch = @claim_epoch::integer;

-- name: DeleteRunTokens :exec
DELETE FROM run_tokens WHERE run_id = @run_id::uuid;

-- name: PruneRunTokens :execrows
DELETE FROM run_tokens WHERE expires_at < clock_timestamp();

-- name: GetClaimedRun :one
SELECT r.id FROM runs r
WHERE r.id = @id AND r.attempt = @attempts AND r.state <> 'queued'
  AND (@claim_epoch::integer = 0 OR r.claim_epoch = @claim_epoch::integer)
  AND EXISTS (SELECT 1 FROM run_events e WHERE e.run_id = r.id AND e.kind = 'state' AND e.data ->> 'claimed_by' = @claimed_by::text AND (e.data ->> 'claim_epoch')::integer = r.claim_epoch);

-- name: ListHeldRuns :many
SELECT r.id FROM runs r
WHERE r.state IN ('running', 'canceling') AND EXISTS (SELECT 1 FROM run_events e WHERE e.run_id = r.id AND e.kind = 'state' AND e.data ->> 'claimed_by' = @claimed_by::text AND (e.data ->> 'claim_epoch')::integer = r.claim_epoch);

-- name: A2AAgentTakesRuns :one
SELECT EXISTS (SELECT 1 FROM agents WHERE id = @id AND protocol = 'a2a' AND state <> 'unreachable' AND deleted_at IS NULL)::boolean AS takes;
