-- name: LockDraftAsker :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountUnfinishedDraftJobs :one
SELECT count(*)::int FROM draft_jobs
WHERE state IN ('queued', 'running') AND requested_by_kind = @requested_by_kind AND requested_by_id = @requested_by_id;

-- name: InsertDraftJob :one
INSERT INTO draft_jobs (kind, request, requested_by_kind, requested_by_id, requested_by_name, requested_role, origin, origin_client)
VALUES (@kind, @request, @requested_by_kind, @requested_by_id, @requested_by_name, @requested_role, @origin, @origin_client)
RETURNING *;

-- name: GetDraftJob :one
SELECT * FROM draft_jobs
WHERE id = @id AND requested_by_kind = @requested_by_kind AND requested_by_id = @requested_by_id;

-- name: CancelDraftJob :execrows
UPDATE draft_jobs SET state = 'canceled', lease_until = NULL, finished_at = clock_timestamp()
WHERE id = @id AND requested_by_kind = @requested_by_kind AND requested_by_id = @requested_by_id AND state IN ('queued', 'running');

-- name: ClaimDraftJob :one
UPDATE draft_jobs SET state = 'running', attempt = attempt + 1, claim_epoch = claim_epoch + 1, lease_until = clock_timestamp() + @lease::interval
WHERE id = (
  SELECT d.id FROM draft_jobs d
  WHERE (d.state = 'queued' OR (d.state = 'running' AND d.lease_until < clock_timestamp()))
    AND d.attempt < @max_attempts::int AND d.created_at > clock_timestamp() - @lifetime::interval
  ORDER BY d.created_at, d.id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: RenewDraftJob :execrows
UPDATE draft_jobs SET lease_until = clock_timestamp() + @lease::interval
WHERE id = @id AND claim_epoch = @claim_epoch AND state = 'running';

-- name: ReleaseDraftJob :exec
UPDATE draft_jobs SET state = 'queued', lease_until = NULL, attempt = attempt - @handed_back::int
WHERE id = @id AND claim_epoch = @claim_epoch AND state = 'running';

-- name: LockDraftJob :one
SELECT * FROM draft_jobs WHERE id = @id FOR UPDATE;

-- name: LockHeldDraftJob :one
SELECT * FROM draft_jobs WHERE id = @id AND claim_epoch = @claim_epoch AND state = 'running' FOR UPDATE;

-- name: SucceedDraftJob :exec
UPDATE draft_jobs SET state = 'succeeded', lease_until = NULL, result = @result::jsonb, finished_at = clock_timestamp()
WHERE id = @id;

-- name: FailDraftJob :execrows
UPDATE draft_jobs SET state = 'failed', lease_until = NULL, failure_code = @failure_code::text, failure_message = @failure_message::text, finished_at = clock_timestamp()
WHERE id = @id AND claim_epoch = @claim_epoch AND state = 'running';

-- name: FailDeadDraftJobs :many
UPDATE draft_jobs SET state = 'failed', lease_until = NULL, failure_code = @failure_code::text, failure_message = @failure_message::text, finished_at = clock_timestamp()
WHERE (state = 'queued' OR (state = 'running' AND lease_until < clock_timestamp()))
  AND (attempt >= @max_attempts::int OR created_at <= clock_timestamp() - @lifetime::interval)
RETURNING id, requested_by_id;

-- name: DeleteFinishedDraftJobs :execrows
DELETE FROM draft_jobs WHERE finished_at < clock_timestamp() - @kept::interval;

-- name: InsertDraftRun :one
WITH made AS (
  INSERT INTO runs (kind, intent, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin, state, started_at, finished_at, usage, last_output_seq)
  SELECT 'draft', 'ask', (SELECT a.id FROM agents a WHERE a.builtin AND a.owner_id IS NULL), d.requested_by_kind, d.requested_by_id, d.requested_by_name,
    'system', 'succeeded', clock_timestamp(), clock_timestamp(), '{}'::jsonb, 0
  FROM draft_jobs d WHERE d.id = @draft_id
  RETURNING id
)
UPDATE draft_jobs SET run_id = made.id FROM made WHERE draft_jobs.id = @draft_id
RETURNING made.id;

-- name: ChargeDraftRun :exec
UPDATE runs SET finished_at = clock_timestamp(), usage = usage || jsonb_build_object(
  'model_calls', coalesce((usage ->> 'model_calls')::int, 0) + 1,
  'input_tokens', coalesce((usage ->> 'input_tokens')::bigint, 0) + @input_tokens::bigint,
  'output_tokens', coalesce((usage ->> 'output_tokens')::bigint, 0) + @output_tokens::bigint,
  'cache_read_tokens', coalesce((usage ->> 'cache_read_tokens')::bigint, 0) + @cache_read_tokens::bigint,
  'cache_write_tokens', coalesce((usage ->> 'cache_write_tokens')::bigint, 0) + @cache_write_tokens::bigint,
  'cost_usd', CASE WHEN NOT usage ? 'model_calls' THEN 0 ELSE (usage ->> 'cost_usd')::float8 END + sqlc.narg('cost_usd')::float8)
WHERE id = @id AND kind = 'draft';

-- name: InsertDraftOfRun :exec
INSERT INTO run_drafts (run_id, kind, agent_id, base_version, body)
VALUES (@run_id, 'agent', sqlc.narg('agent_id')::uuid, sqlc.narg('base_version')::integer, @body::jsonb);
