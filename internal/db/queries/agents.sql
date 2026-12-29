-- name: AgentRunStats :one
SELECT count(*)::int AS runs,
       (count(*) FILTER (WHERE r.state = 'failed'))::int AS failed,
       coalesce(sum((r.usage->>'cost_usd')::float8), 0)::float8 AS cost_usd,
       (count(*) FILTER (WHERE r.state IN ('succeeded', 'failed', 'canceled') AND r.usage IS NOT NULL AND (r.usage->>'cost_usd') IS NULL AND coalesce((r.usage->>'model_calls')::int, 0) > 0))::int AS unpriced,
       (count(*) FILTER (WHERE (r.usage->>'cost_usd') IS NOT NULL))::int AS priced,
       (count(*) FILTER (WHERE r.started_at IS NOT NULL))::int AS started,
       coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM r.started_at - r.created_at)) FILTER (WHERE r.started_at IS NOT NULL), 0)::float8 AS median_queue_wait_seconds
FROM runs r
LEFT JOIN agents ag ON ag.id = r.agent_id
WHERE assignee_kind(coalesce(ag.kind, r.agent_kind)) = @assigned_kind::text AND r.origin <> 'system'
  AND assignee_id(coalesce(ag.kind, r.agent_kind), r.agent_id, ag.grant_id, ag.service_account_id) IS NOT DISTINCT FROM sqlc.narg('assigned_id')::uuid
  AND (sqlc.narg('requested_by')::uuid IS NULL OR (r.requested_by_kind = 'user' AND r.requested_by_id = sqlc.narg('requested_by')::uuid))
  AND (assignee_kind(coalesce(ag.kind, r.agent_kind)) <> 'builtin' OR r.origin IN ('user', 'mention'))
  AND r.created_at >= now() - interval '7 days';

-- name: AgentRunStatsByAssignee :many
SELECT assignee_id(coalesce(ag.kind, r.agent_kind), r.agent_id, ag.grant_id, ag.service_account_id)::uuid AS assigned_id,
       count(*)::int AS runs,
       (count(*) FILTER (WHERE r.state = 'failed'))::int AS failed,
       coalesce(sum((r.usage->>'cost_usd')::float8), 0)::float8 AS cost_usd,
       (count(*) FILTER (WHERE r.state IN ('succeeded', 'failed', 'canceled') AND r.usage IS NOT NULL AND (r.usage->>'cost_usd') IS NULL AND coalesce((r.usage->>'model_calls')::int, 0) > 0))::int AS unpriced,
       (count(*) FILTER (WHERE (r.usage->>'cost_usd') IS NOT NULL))::int AS priced,
       (count(*) FILTER (WHERE r.started_at IS NOT NULL))::int AS started,
       coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM r.started_at - r.created_at)) FILTER (WHERE r.started_at IS NOT NULL), 0)::float8 AS median_queue_wait_seconds
FROM runs r
JOIN agents ag ON ag.id = r.agent_id
WHERE assignee_kind(coalesce(ag.kind, r.agent_kind)) = @assigned_kind::text AND r.origin <> 'system'
  AND assignee_id(coalesce(ag.kind, r.agent_kind), r.agent_id, ag.grant_id, ag.service_account_id) = ANY(@assigned_ids::uuid[])
  AND r.created_at >= now() - interval '7 days'
GROUP BY 1;

-- name: ListAgents :many
WITH listed AS (
  SELECT a.id, a.name, a.kind, (CASE WHEN @module_off::boolean AND a.kind = 'custom' AND a.state IN ('active', 'paused_budget', 'paused_admin') THEN 'paused_admin' ELSE a.state END)::text AS state, a.updated_at, a.grant_id, a.service_account_id,
         a.monthly_cap_usd, a.write_mode, a.run_wait_hours, a.endpoint_url, coalesce(sa.role, a.role, '')::text AS role, g.created_at AS connected_at,
         coalesce(a.owner_id, g.user_id, sa.created_by) AS owner_id,
         (CASE WHEN a.owner_id IS NOT NULL THEN a.owner_kind WHEN g.user_id IS NOT NULL OR sa.created_by IS NOT NULL THEN 'user' END)::text AS owner_kind,
         (a.kind <> 'custom' OR @sees_all::boolean OR (a.owner_kind = @caller_kind::text AND a.owner_id = @caller_id::uuid)
           OR coalesce(o.folder_id = ANY(@folders::uuid[]), false))::boolean AS whole
  FROM agents a
  LEFT JOIN live_observations o ON o.id = a.observation_id
  LEFT JOIN oauth_grants g ON g.id = a.grant_id
  LEFT JOIN service_accounts sa ON sa.id = a.service_account_id
  WHERE a.deleted_at IS NULL AND (a.kind = 'builtin'
      OR (a.kind = 'service_account' AND sa.takes_runs)
      OR (a.kind = 'mcp' AND g.user_id = @caller_id::uuid AND oauth_grant_live(g))
      OR a.kind = 'custom'
      OR (a.kind = 'a2a' AND (@sees_all::boolean
        OR (a.owner_kind = @caller_kind::text AND a.owner_id = @caller_id::uuid)
        OR o.folder_id = ANY(@folders::uuid[]))))
    AND (sqlc.narg('kind')::text IS NULL OR a.kind = sqlc.narg('kind')::text)
    AND (sqlc.narg('state')::text IS NULL OR (CASE WHEN @module_off::boolean AND a.kind = 'custom' AND a.state IN ('active', 'paused_budget', 'paused_admin') THEN 'paused_admin' ELSE a.state END) = sqlc.narg('state')::text)
    AND (sqlc.narg('owner')::uuid IS NULL OR coalesce(a.owner_id, g.user_id, sa.created_by) = sqlc.narg('owner')::uuid)
    AND (sqlc.narg('q')::text IS NULL OR strpos(lower(a.name), lower(sqlc.narg('q')::text)) > 0)
    AND (sqlc.narg('kinds')::text[] IS NULL OR a.kind = ANY(sqlc.narg('kinds')::text[]))
    AND (sqlc.narg('kinds')::text[] IS NULL OR a.kind <> 'a2a' OR a.state IN ('active', 'paused_admin'))
    AND (sqlc.narg('kinds')::text[] IS NULL OR a.kind <> 'custom' OR a.state = 'active')
    AND (sqlc.narg('agent_id')::uuid IS NULL OR a.id = sqlc.narg('agent_id')::uuid)
  ORDER BY (a.kind = 'builtin') DESC, a.updated_at DESC, a.id DESC
  LIMIT @row_limit OFFSET @row_offset
)
SELECT l.id, l.name, l.kind, l.state, l.updated_at, l.owner_id, coalesce(l.owner_kind, '')::text AS owner_kind,
       coalesce(nullif(ou.name, ''), ou.email, osa.name, '')::text AS owner_name,
       lr.id AS last_run_id, coalesce(lr.state, '')::text AS last_run_state, lr.created_at AS last_run_created_at,
       coalesce(lr.result_kind, '')::text AS last_run_result_kind, coalesce(lr.investigation, false)::boolean AS last_run_investigation,
       lr.observation_id AS last_run_observation_id, lr.committed_kind AS last_run_committed_kind,
       lr.committed_version AS last_run_committed_version, lr.committed_dashboard_id AS last_run_committed_dashboard_id,
       l.monthly_cap_usd, l.write_mode, l.run_wait_hours, l.endpoint_url, l.role,
       l.connected_at, l.grant_id, l.service_account_id, l.whole,
       coalesce(tr.triggers, '[]'::jsonb)::jsonb AS triggers,
       coalesce(tr.trigger_count, 0)::int AS trigger_count,
       coalesce(sp.cost_usd, 0)::float8 AS month_cost_usd,
       coalesce(sp.unpriced, 0)::int AS month_unpriced,
       coalesce(sp.priced, 0)::int AS month_priced,
       w.seen_at AS worker_seen_at,
       EXISTS (
         SELECT 1 FROM runs r
         WHERE r.state IN ('running', 'canceling') AND r.agent_id = l.id AND r.lease_until > clock_timestamp()
       ) AS worker_working,
       clock_timestamp()::timestamptz AS checked_at
FROM listed l
LEFT JOIN users ou ON ou.id = l.owner_id AND l.owner_kind = 'user'
LEFT JOIN service_accounts osa ON osa.id = l.owner_id AND l.owner_kind = 'service_account'
LEFT JOIN presence w ON w.kind = 'worker' AND w.id = CASE l.kind
  WHEN 'mcp' THEN 'mcp:' || l.grant_id::text
  WHEN 'service_account' THEN 'service_account:' || l.service_account_id::text END
LEFT JOIN LATERAL (
  SELECT r.id, r.state, r.created_at, r.result_kind, (r.kind = 'investigate') AS investigation, r.observation_id,
    r.committed_kind, r.committed_version, r.committed_dashboard_id
  FROM runs r
  WHERE r.origin <> 'system'
      AND ((l.kind = 'builtin' AND (r.agent_id IS NULL OR r.agent_id = l.id) AND r.origin IN ('user', 'mention')
          AND (@reads_every_run::boolean OR (r.requested_by_kind = @caller_kind::text AND r.requested_by_id = @caller_id::uuid)))
        OR (l.kind = 'service_account' AND @sees_all::boolean AND r.agent_id = l.id)
        OR (l.kind IN ('custom', 'mcp', 'a2a') AND r.agent_id = l.id AND r.input #> '{scope,agent,asked}' IS NULL))
  ORDER BY r.created_at DESC, r.id DESC LIMIT 1
) lr ON true
LEFT JOIN LATERAL (
  SELECT (SELECT jsonb_agg(jsonb_build_object('kind', f.kind, 'filter', f.filter) ORDER BY f.created_at, f.id)
          FROM (SELECT t.kind, t.filter, t.created_at, t.id FROM agent_triggers t
                WHERE t.agent_id = l.id AND t.state = 'active' ORDER BY t.created_at, t.id LIMIT 3) f) AS triggers,
         (SELECT count(*) FROM agent_triggers t WHERE t.agent_id = l.id AND t.state = 'active') AS trigger_count
  WHERE l.kind IN ('custom', 'a2a')
) tr ON true
LEFT JOIN LATERAL (
  SELECT sum((r.usage->>'cost_usd')::float8) AS cost_usd,
         (count(*) FILTER (WHERE r.state IN ('succeeded', 'failed', 'canceled') AND r.usage IS NOT NULL AND (r.usage->>'cost_usd') IS NULL AND coalesce((r.usage->>'model_calls')::int, 0) > 0)) AS unpriced,
         (count(*) FILTER (WHERE (r.usage->>'cost_usd') IS NOT NULL)) AS priced
  FROM runs r
  WHERE (r.origin <> 'system' OR r.kind = 'draft')
      AND ((l.kind = 'builtin' AND (r.agent_id IS NULL OR r.agent_id = l.id) AND (r.origin IN ('user', 'mention') OR r.kind = 'draft')
          AND (@sees_all::boolean OR (r.requested_by_kind = @caller_kind::text AND r.requested_by_id = @caller_id::uuid)))
        OR (l.kind = 'service_account' AND @sees_all::boolean AND r.agent_id = l.id)
        OR (l.kind IN ('custom', 'mcp', 'a2a') AND r.agent_id = l.id))
    AND coalesce(r.finished_at, r.created_at) >= @month_start::timestamptz
) sp ON true
ORDER BY (l.kind = 'builtin') DESC, l.updated_at DESC, l.id DESC;

-- name: CountAgents :one
SELECT count(*)::int
FROM agents a
  LEFT JOIN live_observations o ON o.id = a.observation_id
  LEFT JOIN oauth_grants g ON g.id = a.grant_id
  LEFT JOIN service_accounts sa ON sa.id = a.service_account_id
  WHERE a.deleted_at IS NULL AND (a.kind = 'builtin'
      OR (a.kind = 'service_account' AND sa.takes_runs)
      OR (a.kind = 'mcp' AND g.user_id = @caller_id::uuid AND oauth_grant_live(g))
      OR a.kind = 'custom'
      OR (a.kind = 'a2a' AND (@sees_all::boolean
        OR (a.owner_kind = @caller_kind::text AND a.owner_id = @caller_id::uuid)
        OR o.folder_id = ANY(@folders::uuid[]))))
    AND (sqlc.narg('kind')::text IS NULL OR a.kind = sqlc.narg('kind')::text)
    AND (sqlc.narg('state')::text IS NULL OR (CASE WHEN @module_off::boolean AND a.kind = 'custom' AND a.state IN ('active', 'paused_budget', 'paused_admin') THEN 'paused_admin' ELSE a.state END) = sqlc.narg('state')::text)
    AND (sqlc.narg('owner')::uuid IS NULL OR coalesce(a.owner_id, g.user_id, sa.created_by) = sqlc.narg('owner')::uuid)
    AND (sqlc.narg('q')::text IS NULL OR strpos(lower(a.name), lower(sqlc.narg('q')::text)) > 0)
    AND (sqlc.narg('kinds')::text[] IS NULL OR a.kind = ANY(sqlc.narg('kinds')::text[]))
    AND (sqlc.narg('kinds')::text[] IS NULL OR a.kind <> 'a2a' OR a.state IN ('active', 'paused_admin'))
    AND (sqlc.narg('kinds')::text[] IS NULL OR a.kind <> 'custom' OR a.state = 'active')
    AND (sqlc.narg('agent_id')::uuid IS NULL OR a.id = sqlc.narg('agent_id')::uuid);

-- name: ConnectedGrantsOf :many
SELECT g.id, c.name AS client_name, g.mode, g.created_at,
       w.seen_at AS worker_seen_at,
       EXISTS (
         SELECT 1 FROM runs r JOIN agents ra ON ra.id = r.agent_id
         WHERE r.state IN ('running', 'canceling') AND ra.grant_id = g.id AND r.lease_until > clock_timestamp()
       ) AS worker_working,
       (SELECT count(*) FROM activity a
        WHERE a.actor_kind = 'user' AND a.actor_id = g.user_id
          AND a.origin = 'mcp' AND a.origin_client IS NOT DISTINCT FROM c.name
          AND a.created_at >= now() - interval '7 days')::int AS writes_7d,
       clock_timestamp()::timestamptz AS checked_at
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
LEFT JOIN presence w ON w.kind = 'worker' AND w.id = 'mcp:' || g.id::text
WHERE g.user_id = @user_id
  AND oauth_grant_live(g)
ORDER BY g.created_at DESC, g.id DESC
LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: RunTakingServiceAccounts :many
SELECT s.id, s.name,
       w.seen_at AS worker_seen_at,
       EXISTS (
         SELECT 1 FROM runs r JOIN agents ra ON ra.id = r.agent_id
         WHERE r.state IN ('running', 'canceling') AND ra.service_account_id = s.id AND r.lease_until > clock_timestamp()
       ) AS worker_working,
       clock_timestamp()::timestamptz AS checked_at
FROM service_accounts s
LEFT JOIN presence w ON w.kind = 'worker' AND w.id = 'service_account:' || s.id::text
WHERE s.takes_runs
ORDER BY s.name, s.id
LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: CountRunTakingServiceAccounts :one
SELECT count(*) FROM service_accounts WHERE takes_runs;

-- name: ListAgentRuns :many
SELECT r.id, r.intent, (r.kind = 'investigate')::boolean AS investigation, r.title, COALESCE(r.input ->> 'prompt', t.body, '')::text AS prompt, r.state, r.result_kind, r.failure_code,
       r.base_version, run_comment_id(r.input)::uuid AS comment_id, run_thread_message_id(r.input)::uuid AS thread_message_id, r.dashboard_id, r.subject_observation_id,
       r.created_at, r.started_at, r.finished_at,
       ((r.usage->>'cost_usd') IS NOT NULL)::boolean AS priced,
       coalesce((r.usage->>'cost_usd')::float8, 0)::float8 AS cost_usd,
       r.requested_by_kind, r.requested_by_id, r.requested_by_name,
       r.observation_id, r.committed_kind, r.committed_version, r.committed_dashboard_id,
       d.id AS visible_dashboard_id, d.title AS dashboard_title,
       cd.id AS visible_committed_dashboard_id, cd.title AS committed_dashboard_title,
       o.id AS visible_observation_id, o.title AS observation_title
FROM runs r
LEFT JOIN agents ag ON ag.id = r.agent_id
LEFT JOIN conversations cv ON cv.id = r.conversation_id
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN live_dashboards d ON d.id = r.dashboard_id AND d.folder_id = ANY(@folders::uuid[])
LEFT JOIN live_dashboards cd ON cd.id = r.committed_dashboard_id AND cd.folder_id = ANY(@folders::uuid[])
LEFT JOIN live_observations o ON o.id = coalesce(r.observation_id, CASE WHEN cv.visibility IS DISTINCT FROM 'private' THEN r.subject_observation_id END) AND o.folder_id = ANY(@folders::uuid[])
WHERE assignee_kind(coalesce(ag.kind, r.agent_kind)) = @assigned_kind::text AND r.origin <> 'system'
  AND (sqlc.narg('assigned_id')::uuid IS NULL OR assignee_id(coalesce(ag.kind, r.agent_kind), r.agent_id, ag.grant_id, ag.service_account_id) = sqlc.narg('assigned_id')::uuid)
  AND r.intent <> 'suggest'
  AND (assignee_kind(coalesce(ag.kind, r.agent_kind)) <> 'builtin' OR r.origin <> 'agent')
  AND (sqlc.narg('requested_by')::uuid IS NULL OR (r.requested_by_kind = 'user' AND r.requested_by_id = sqlc.narg('requested_by')::uuid))
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (r.created_at, r.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: ListWorkingRuns :many
SELECT r.id, r.intent, (r.kind = 'investigate')::boolean AS investigation, r.title, COALESCE(r.input ->> 'prompt', t.body, '')::text AS prompt, r.state, r.created_at, r.started_at,
       r.base_version, run_comment_id(r.input)::uuid AS comment_id, run_thread_message_id(r.input)::uuid AS thread_message_id, r.dashboard_id, r.observation_id, r.subject_observation_id,
       assignee_kind(coalesce(ag.kind, r.agent_kind))::text AS assigned_kind, assignee_id(coalesce(ag.kind, r.agent_kind), r.agent_id, ag.grant_id, ag.service_account_id)::uuid AS assigned_id, r.origin AS run_origin,
       r.requested_by_kind, r.requested_by_id, r.requested_by_name,
       d.id AS visible_dashboard_id, d.title AS dashboard_title,
       o.id AS visible_observation_id, o.title AS observation_title
FROM runs r
LEFT JOIN agents ag ON ag.id = r.agent_id
LEFT JOIN conversations cv ON cv.id = r.conversation_id
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN live_dashboards d ON d.id = r.dashboard_id AND d.folder_id = ANY(@folders::uuid[])
LEFT JOIN live_observations o ON o.id = coalesce(r.observation_id, CASE WHEN cv.visibility IS DISTINCT FROM 'private' THEN r.subject_observation_id END) AND o.folder_id = ANY(@folders::uuid[])
WHERE r.state IN ('queued', 'running', 'canceling')
  AND r.intent <> 'suggest' AND NOT EXISTS (SELECT 1 FROM user_bookmarks x WHERE r.requested_by_kind = 'user' AND x.run_id = r.id AND x.user_id = r.requested_by_id AND x.kind = 'archive') AND r.origin <> 'system'
  AND (
    (r.requested_by_kind = @caller_kind AND r.requested_by_id = @caller_id)
    OR (d.id IS NOT NULL AND d.created_by_kind = @caller_kind AND d.created_by_id = @caller_id
      AND NOT (r.intent = 'ask' AND cv.visibility = 'private' AND r.observation_id IS NULL))
    OR (o.id IS NOT NULL AND o.created_by_kind = @caller_kind AND o.created_by_id = @caller_id)
  )
  AND ((r.requested_by_kind = @caller_kind AND r.requested_by_id = @caller_id) OR @caller_admin::boolean
    OR NOT run_answer_kept_with_admins(r.id, '{}'))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: GrantOwnedBy :one
SELECT EXISTS (SELECT 1 FROM oauth_grants WHERE id = @id AND user_id = @user_id);

-- name: ServiceAccountExists :one
SELECT EXISTS (SELECT 1 FROM service_accounts WHERE id = @id);

-- name: SetAgentRunWait :execrows
UPDATE agents a SET run_wait_hours = @run_wait_hours
WHERE a.id = @id AND a.deleted_at IS NULL
  AND ((a.kind = 'service_account' AND @caller_admin::boolean)
    OR (a.kind = 'a2a' AND @caller_admin::boolean AND NOT @over_mcp::boolean)
    OR (a.kind = 'mcp' AND EXISTS (SELECT 1 FROM oauth_grants g WHERE g.id = a.grant_id AND g.user_id = @caller_id::uuid AND oauth_grant_live(g))));
