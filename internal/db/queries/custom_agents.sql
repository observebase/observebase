-- name: InsertCustomAgent :one
INSERT INTO agents (name, owner_kind, owner_id, instructions, datasource_uids, folder_ids, tools, tell_user_ids, tell_team_ids,
  model, effort, cost_cap_usd, monthly_cap_usd, observation_id, builtin, kind)
VALUES (@name, @owner_kind, @owner_id, @instructions, @datasource_uids::text[], @folder_ids::uuid[], @tools::text[],
  @tell_user_ids::uuid[], @tell_team_ids::uuid[], sqlc.narg('model')::text, sqlc.narg('effort')::text, @cost_cap_usd, @monthly_cap_usd,
  sqlc.narg('observation_id')::uuid, true, 'custom')
RETURNING *;

-- name: GetCustomAgent :one
SELECT * FROM agents WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL;

-- name: GetCustomAgentOrDeleted :one
SELECT * FROM agents WHERE id = @id AND owner_id IS NOT NULL;

-- name: LockCustomAgent :one
SELECT * FROM agents WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL FOR NO KEY UPDATE;

-- name: CustomAgentNameTaken :one
SELECT EXISTS (SELECT 1 FROM agents WHERE lower(name) = lower(@name::text) AND id IS DISTINCT FROM sqlc.narg('except_id')::uuid AND deleted_at IS NULL);

-- name: ListCustomAgents :many
SELECT sqlc.embed(a),
  (@sees_all::boolean OR (a.owner_kind = @owner_kind::text AND a.owner_id = @owner_id::uuid)
    OR coalesce(o.folder_id = ANY(@folders::uuid[]), false))::boolean AS whole
FROM agents a
LEFT JOIN live_observations o ON o.id = a.observation_id
WHERE a.owner_id IS NOT NULL AND a.deleted_at IS NULL
  AND (a.kind = 'custom' OR @sees_all::boolean
    OR (a.owner_kind = @owner_kind::text AND a.owner_id = @owner_id::uuid)
    OR o.folder_id = ANY(@folders::uuid[]))
  AND (sqlc.narg('state')::text IS NULL OR (CASE WHEN @module_off::boolean AND a.protocol <> 'a2a' AND a.state IN ('active', 'paused_budget', 'paused_admin') THEN 'paused_admin' ELSE a.state END) = sqlc.narg('state')::text)
  AND (sqlc.narg('cursor_updated_at')::timestamptz IS NULL
    OR (a.updated_at, a.id) < (sqlc.narg('cursor_updated_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY a.updated_at DESC, a.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountCustomAgents :one
SELECT count(*)::integer FROM agents a
LEFT JOIN live_observations o ON o.id = a.observation_id
WHERE a.owner_id IS NOT NULL AND a.deleted_at IS NULL
  AND (a.kind = 'custom' OR @sees_all::boolean
    OR (a.owner_kind = @owner_kind::text AND a.owner_id = @owner_id::uuid)
    OR o.folder_id = ANY(@folders::uuid[]))
  AND (sqlc.narg('state')::text IS NULL OR (CASE WHEN @module_off::boolean AND a.protocol <> 'a2a' AND a.state IN ('active', 'paused_budget', 'paused_admin') THEN 'paused_admin' ELSE a.state END) = sqlc.narg('state')::text);

-- name: UpdateCustomAgent :one
UPDATE agents
SET name = @name, instructions = @instructions, datasource_uids = @datasource_uids::text[], folder_ids = @folder_ids::uuid[],
    tools = @tools::text[], tell_user_ids = @tell_user_ids::uuid[], tell_team_ids = @tell_team_ids::uuid[],
    model = sqlc.narg('model')::text, effort = sqlc.narg('effort')::text, cost_cap_usd = @cost_cap_usd, monthly_cap_usd = @monthly_cap_usd,
    version = version + 1, updated_at = clock_timestamp()
WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL
RETURNING *;

-- name: BumpCustomAgentVersion :one
UPDATE agents SET version = version + 1, updated_at = clock_timestamp() WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL RETURNING *;

-- name: SetCustomAgentState :one
UPDATE agents SET state = @state, state_changed_at = clock_timestamp(), updated_at = clock_timestamp() WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL RETURNING *;

-- name: SetCustomAgentObservation :one
UPDATE agents SET observation_id = @observation_id WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL RETURNING *;

-- name: DeleteCustomAgent :execrows
UPDATE agents SET deleted_at = clock_timestamp(), secret = NULL, updated_at = clock_timestamp()
WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL;

-- name: DeleteTriggersOfDeletedAgent :exec
DELETE FROM agent_triggers WHERE agent_id = @agent_id;

-- name: DeleteDraftsOfDeletedAgent :exec
DELETE FROM run_drafts WHERE agent_id = @agent_id;

-- name: UnlinkChatsOfDeletedAgent :exec
UPDATE conversations
SET responder_id = CASE WHEN responder_id = @agent_id THEN NULL ELSE responder_id END,
    agent_id = CASE WHEN agent_id = @agent_id AND visibility = 'private' THEN NULL ELSE agent_id END
WHERE responder_id = @agent_id OR (agent_id = @agent_id AND visibility = 'private');

-- name: UnlinkThreadsOfDeletedAgent :exec
UPDATE messages SET agent_id = NULL WHERE agent_id = @agent_id;

-- name: CustomAgentOwnerNames :many
SELECT 'user'::text AS kind, u.id, COALESCE(NULLIF(u.name, ''), u.email)::text AS name FROM users u WHERE u.id = ANY(@ids::uuid[])
UNION ALL
SELECT 'service_account'::text AS kind, s.id, s.name::text AS name FROM service_accounts s WHERE s.id = ANY(@ids::uuid[]);

-- name: CustomAgentTellUsers :many
SELECT u.id, COALESCE(NULLIF(u.name, ''), u.email)::text AS name FROM users u WHERE u.id = ANY(@ids::uuid[]) AND u.deactivated_at IS NULL;

-- name: CustomAgentTellTeams :many
SELECT t.id, t.name FROM teams t WHERE t.id = ANY(@ids::uuid[]);

-- name: ListCustomAgentsInStates :many
SELECT * FROM agents WHERE owner_id IS NOT NULL AND deleted_at IS NULL AND state = ANY(@states::text[]) ORDER BY id;

-- name: MoveCustomAgentsState :many
UPDATE agents SET state = @to_state, state_changed_at = clock_timestamp(), updated_at = clock_timestamp()
WHERE owner_id IS NOT NULL AND deleted_at IS NULL AND state = ANY(@from_states::text[])
RETURNING *;

-- name: CustomAgentSpendSince :many
SELECT a.id AS agent_id,
  coalesce(sum(CASE
    WHEN r.usage IS NOT NULL THEN
      CASE WHEN r.finished_at >= @since THEN coalesce((r.usage->>'cost_usd')::float8,
        CASE WHEN coalesce((r.usage->>'model_calls')::int, 0) > 0 THEN coalesce(((r.input #>> '{scope,agent,cost_cap_usd}'))::float8, a.cost_cap_usd) END, 0)
      ELSE 0 END
    WHEN r.state IN ('queued', 'running', 'canceling', 'input_required') THEN coalesce((s.state->'live'->>'cost_usd')::float8,
      CASE WHEN coalesce((s.state->'live'->>'model_calls')::int, 0) > 0 THEN coalesce(((r.input #>> '{scope,agent,cost_cap_usd}'))::float8, a.cost_cap_usd) END, 0)
    ELSE 0 END), 0)::float8 AS cost_usd,
  coalesce(sum(CASE
    WHEN r.usage IS NULL AND r.state IN ('queued', 'running', 'canceling')
      AND (s.state->'live'->>'cost_usd') IS NULL AND coalesce((s.state->'live'->>'model_calls')::int, 0) = 0
    THEN coalesce(((r.input #>> '{scope,agent,cost_cap_usd}'))::float8, a.cost_cap_usd)
    ELSE 0 END), 0)::float8 AS held_usd
FROM agents a
LEFT JOIN runs r ON r.agent_id = a.id AND r.created_at >= @created_since
LEFT JOIN LATERAL (SELECT q.session AS state FROM runs q
  WHERE q.id = r.id AND (q.session ->> 'attempt')::integer = q.attempt AND q.usage IS NULL AND q.state IN ('running', 'canceling', 'input_required')) s ON true
WHERE a.id = ANY(@agent_ids::uuid[])
GROUP BY a.id;

-- name: InsertA2AAgent :one
INSERT INTO agents (id, name, owner_kind, owner_id, datasource_uids, folder_ids, tell_user_ids, tell_team_ids,
  cost_cap_usd, monthly_cap_usd, observation_id, protocol, builtin, role, write_mode, allow_private, private_granted,
  card_url, card, card_fetched_at, skills, binding, endpoint_url, auth_kind, secret, kind)
VALUES (@id, @name, @owner_kind, @owner_id, @datasource_uids::text[], @folder_ids::uuid[], @tell_user_ids::uuid[], @tell_team_ids::uuid[],
  @cost_cap_usd, @monthly_cap_usd, sqlc.narg('observation_id')::uuid, 'a2a', false, @role, @write_mode, @allow_private, @private_granted,
  @card_url, @card, clock_timestamp(), @skills, @binding, @endpoint_url, sqlc.narg('auth_kind')::text, sqlc.narg('secret')::bytea, 'a2a')
RETURNING *;

-- name: UpdateA2AAgent :one
UPDATE agents
SET name = @name, datasource_uids = @datasource_uids::text[], folder_ids = @folder_ids::uuid[],
    tell_user_ids = @tell_user_ids::uuid[], tell_team_ids = @tell_team_ids::uuid[],
    role = @role, write_mode = @write_mode, allow_private = @allow_private, private_granted = @private_granted,
    card_url = @card_url, card = @card, card_fetched_at = @card_fetched_at, skills = @skills, binding = @binding, endpoint_url = @endpoint_url,
    auth_kind = sqlc.narg('auth_kind')::text, secret = sqlc.narg('secret')::bytea,
    version = version + 1, updated_at = clock_timestamp()
WHERE id = @id AND protocol = 'a2a' AND owner_id IS NOT NULL AND deleted_at IS NULL
RETURNING *;

-- name: CountA2AAgents :one
SELECT count(*)::integer FROM agents WHERE protocol = 'a2a' AND deleted_at IS NULL;

-- name: LockA2AAgents :exec
SELECT pg_advisory_xact_lock(hashtextextended('a2a_agents:' || current_setting('observebase.workspace_id'), 0));

-- name: InsertCustomAgentVersion :exec
INSERT INTO custom_agent_versions (agent_id, version, definition, changed, how, restored_from, run_id, author_kind, author_id, author_name)
VALUES (@agent_id, @version, @definition, @changed::text[], sqlc.narg('how'), sqlc.narg('restored_from'), sqlc.narg('run_id'), @author_kind, @author_id, @author_name);

-- name: ListCustomAgentVersions :many
SELECT v.version, v.definition, v.before_definition, v.changed, v.how, v.restored_from, v.run_id, v.author_kind, v.author_id, v.author_name, v.created_at
FROM (
  SELECT version, definition, (lag(definition) OVER (ORDER BY version))::jsonb AS before_definition, changed, how, restored_from, run_id, author_kind, author_id, author_name, created_at
  FROM custom_agent_versions
  WHERE agent_id = @agent_id
) v
ORDER BY v.version DESC
LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: GetCustomAgentVersion :one
SELECT v.version, v.definition, v.before_definition, v.changed, v.how, v.restored_from, v.run_id, v.author_kind, v.author_id, v.author_name, v.created_at
FROM (
  SELECT version, definition, (lag(definition) OVER (ORDER BY version))::jsonb AS before_definition, changed, how, restored_from, run_id, author_kind, author_id, author_name, created_at
  FROM custom_agent_versions
  WHERE agent_id = @agent_id
) v
WHERE version = @version;

-- name: CountCustomAgentVersions :one
SELECT count(*)::integer FROM custom_agent_versions WHERE agent_id = @agent_id;

-- name: ListA2AAgents :many
SELECT * FROM agents WHERE protocol = 'a2a' AND deleted_at IS NULL ORDER BY id;

-- name: LockCustomAgentAgainstNewRuns :exec
SELECT id FROM agents WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL FOR UPDATE;

-- name: LiveCustomAgentObservations :many
SELECT id FROM live_observations WHERE id = ANY(@ids::uuid[]);
