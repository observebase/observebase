-- name: InsertAgentTrigger :one
INSERT INTO agent_triggers (agent_id, kind, filter, cooldown_seconds, state, cursor_xid, cursor_seq, next_due_at, rule_state)
VALUES (@agent_id, @kind, @filter::jsonb, @cooldown_seconds, @state, sqlc.narg('cursor_xid')::xid8, sqlc.narg('cursor_seq')::bigint,
  sqlc.narg('next_due_at')::timestamptz, sqlc.narg('rule_state')::text)
RETURNING *;

-- name: GetAgentTrigger :one
SELECT * FROM agent_triggers WHERE id = @id AND agent_id = @agent_id;

-- name: LockAgentTrigger :one
SELECT * FROM agent_triggers WHERE id = @id FOR UPDATE;

-- name: ListAgentTriggers :many
SELECT * FROM agent_triggers WHERE agent_id = @agent_id ORDER BY created_at, id;

-- name: ListDueAgentTriggers :many
SELECT t.* FROM agent_triggers t
WHERE t.state = 'active' AND t.kind = ANY(@kinds::text[])
  AND (t.kind = 'event' OR t.next_due_at IS NULL OR t.next_due_at <= @now::timestamptz)
ORDER BY coalesce(t.rule_checked_at, t.next_due_at) NULLS FIRST, t.id;

-- name: CountRuleTriggers :one
SELECT count(*)::int FROM agent_triggers WHERE kind = 'rule';

-- name: UpdateAgentTrigger :one
UPDATE agent_triggers
SET filter = @filter::jsonb, cooldown_seconds = @cooldown_seconds, state = @state,
    next_due_at = sqlc.narg('next_due_at')::timestamptz,
    rule_state = sqlc.narg('rule_state')::text, rule_since = sqlc.narg('rule_since')::timestamptz,
    rule_firing_id = sqlc.narg('rule_firing_id')::uuid, rule_value = sqlc.narg('rule_value')::float8,
    updated_at = clock_timestamp()
WHERE id = @id AND agent_id = @agent_id
RETURNING *;

-- name: DeleteAgentTrigger :execrows
DELETE FROM agent_triggers WHERE id = @id AND agent_id = @agent_id;

-- name: SetAgentTriggerCursor :exec
UPDATE agent_triggers SET cursor_xid = @cursor_xid::xid8, cursor_seq = @cursor_seq::bigint WHERE id = @id;

-- name: AdvanceAgentTriggerCursor :execrows
UPDATE agent_triggers SET cursor_xid = @cursor_xid::xid8, cursor_seq = @cursor_seq::bigint
WHERE id = @id AND state = 'active' AND updated_at = @updated_at::timestamptz;

-- name: SetAgentTriggerDue :exec
UPDATE agent_triggers SET next_due_at = @next_due_at::timestamptz WHERE id = @id AND state = 'active';

-- name: SetAgentTriggerRule :exec
UPDATE agent_triggers
SET rule_state = @rule_state::text, rule_since = sqlc.narg('rule_since')::timestamptz, rule_value = sqlc.narg('rule_value')::float8,
    rule_checked_at = @checked_at::timestamptz, rule_firing_id = sqlc.narg('rule_firing_id')::uuid,
    next_due_at = @next_due_at::timestamptz
WHERE id = @id AND state = 'active' AND updated_at = @updated_at::timestamptz;

-- name: SetAgentTriggerWoke :exec
UPDATE agent_triggers SET last_woke_at = @woke_at::timestamptz WHERE id = @id;

-- name: InsertAgentTriggerFiring :one
INSERT INTO agent_trigger_firings (agent_id, trigger_id, trigger_kind, outcome, reason, summary, dedupe_key, hop, run_id, block_id, block_version)
VALUES (@agent_id, @trigger_id, @trigger_kind, @outcome, @reason, @summary, @dedupe_key, @hop, sqlc.narg('run_id')::uuid,
  sqlc.narg('block_id')::uuid, sqlc.narg('block_version')::int)
RETURNING *;

-- name: ResolveAgentTriggerFiring :exec
UPDATE agent_trigger_firings SET resolved_at = @resolved_at::timestamptz, block_version = sqlc.narg('block_version')::int
WHERE id = @id AND resolved_at IS NULL;

-- name: GetAgentTriggerFiring :one
SELECT * FROM agent_trigger_firings WHERE id = @id;

-- name: ListAgentTriggerFirings :many
SELECT * FROM agent_trigger_firings
WHERE agent_id = @agent_id
  AND (sqlc.narg('trigger_id')::uuid IS NULL OR trigger_id = sqlc.narg('trigger_id')::uuid)
  AND (sqlc.narg('cursor_fired_at')::timestamptz IS NULL
    OR (fired_at, id) < (sqlc.narg('cursor_fired_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY fired_at DESC, id DESC
LIMIT @row_limit;

-- name: LastAgentTriggerFirings :many
SELECT DISTINCT ON (trigger_id) * FROM agent_trigger_firings
WHERE trigger_id = ANY(@trigger_ids::uuid[])
ORDER BY trigger_id, fired_at DESC, id DESC;

-- name: AgentTriggerWokeSince :one
SELECT EXISTS (
  SELECT 1 FROM agent_trigger_firings
  WHERE trigger_id = @trigger_id AND outcome = 'woke' AND dedupe_key = @dedupe_key AND fired_at >= @since::timestamptz
)::boolean;

-- name: CountAlertWakesSince :one
SELECT count(*) FROM agent_trigger_firings
WHERE trigger_id = @trigger_id AND outcome = 'woke' AND fired_at >= @since::timestamptz AND starts_with(dedupe_key, 'alert.');

-- name: AgentOfRun :one
SELECT coalesce(r.input #>> '{scope,agent,id}', CASE WHEN a.owner_id IS NOT NULL THEN a.id::text END, '')::text AS agent_id,
  coalesce((r.input #>> '{scope,agent,hop}')::int, 0)::int AS hop
FROM runs r LEFT JOIN agents a ON a.id = r.agent_id WHERE r.id = @id;

-- name: AgentOfEpisodeBlock :one
SELECT agent_id::text AS agent_id, hop::int AS hop FROM agent_trigger_firings WHERE block_id = @block_id::uuid LIMIT 1;

-- name: AgentTriggerRecipients :many
SELECT id FROM (
  SELECT u.id FROM users u WHERE u.id = ANY(@user_ids::uuid[]) AND u.deactivated_at IS NULL
  UNION
  SELECT u.id FROM team_members m JOIN users u ON u.id = m.user_id WHERE m.team_id = ANY(@team_ids::uuid[]) AND u.deactivated_at IS NULL
) r
ORDER BY id
LIMIT 100;

-- name: AgentRunCosts :many
SELECT (r.usage->>'cost_usd')::float8 AS cost_usd
FROM runs r
WHERE r.agent_id = @agent_id::uuid AND r.usage->>'cost_usd' IS NOT NULL AND r.input #> '{scope,agent,asked}' IS NULL
ORDER BY r.created_at DESC
LIMIT 10;

-- name: LockAgentTriggers :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: AgentTriggerRefusedSince :one
SELECT EXISTS (
  SELECT 1 FROM agent_trigger_firings
  WHERE trigger_id = @trigger_id AND outcome = 'refused' AND fired_at >= @since::timestamptz
    AND (@reason::text = '' OR reason = @reason::text)
)::boolean;
