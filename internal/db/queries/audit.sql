-- name: InsertAuditEvent :exec
INSERT INTO audit_events (id, occurred_at, category, action, outcome, reason, status, duration_ms, actor_kind, actor_id, actor_name, actor_role, initiator, agent_id, agent_name, run_id, auth_method, credential_id, origin, origin_client,
  tool, client_ip, user_agent, request_id, trace_id, http_method, route, target_kind, target_id, target_name, folder_id, dashboard_id, observation_id, thread_id, chat_id, datasource_uid, data, activity_seq, server_id, server_version, workspace_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
  $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, $39, $40, $41);

-- name: InsertAuditEvents :exec
WITH u AS (
SELECT
  unnest(@workspace_ids::uuid[]) AS workspace_id, unnest(@ids::uuid[]) AS id, unnest(@occurred_ats::timestamptz[]) AS occurred_at,
  unnest(@categories::text[]) AS category, unnest(@actions::text[]) AS action, unnest(@outcomes::text[]) AS outcome,
  unnest(@reasons::text[]) AS reason, unnest(@statuses::int4[]) AS status, unnest(@duration_mss::int4[]) AS duration_ms,
  unnest(@actor_kinds::text[]) AS actor_kind, unnest(@actor_ids::uuid[]) AS actor_id, unnest(@actor_names::text[]) AS actor_name,
  unnest(@actor_roles::text[]) AS actor_role, unnest(@initiators::text[]) AS initiator, unnest(@agent_ids::uuid[]) AS agent_id,
  unnest(@agent_names::text[]) AS agent_name, unnest(@run_ids::uuid[]) AS run_id, unnest(@auth_methods::text[]) AS auth_method,
  unnest(@credential_ids::text[]) AS credential_id, unnest(@origins::text[]) AS origin, unnest(@origin_clients::text[]) AS origin_client,
  unnest(@tools::text[]) AS tool, unnest(@client_ips::text[]) AS client_ip, unnest(@user_agents::text[]) AS user_agent,
  unnest(@request_ids::uuid[]) AS request_id, unnest(@trace_ids::text[]) AS trace_id, unnest(@http_methods::text[]) AS http_method,
  unnest(@routes::text[]) AS route, unnest(@target_kinds::text[]) AS target_kind, unnest(@target_ids::text[]) AS target_id,
  unnest(@target_names::text[]) AS target_name, unnest(@folder_ids::uuid[]) AS folder_id, unnest(@dashboard_ids::uuid[]) AS dashboard_id,
  unnest(@observation_ids::uuid[]) AS observation_id, unnest(@thread_ids::uuid[]) AS thread_id, unnest(@chat_ids::uuid[]) AS chat_id,
  unnest(@datasource_uids::text[]) AS datasource_uid, unnest(@data::jsonb[]) AS data, unnest(@activity_seqs::bigint[]) AS activity_seq,
  unnest(@server_ids::text[]) AS server_id, unnest(@server_versions::text[]) AS server_version
)
INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, reason, status, duration_ms, actor_kind, actor_id, actor_name, actor_role, initiator, agent_id, agent_name, run_id, auth_method, credential_id, origin,
  origin_client, tool, client_ip, user_agent, request_id, trace_id, http_method, route, target_kind, target_id, target_name, folder_id, dashboard_id, observation_id, thread_id, chat_id, datasource_uid, data, activity_seq, server_id, server_version)
SELECT u.workspace_id, CASE WHEN u.workspace_id IS NULL THEN 'install' ELSE 'workspace' END, u.id, u.occurred_at, u.category, u.action, u.outcome, NULLIF(u.reason, ''),
  NULLIF(u.status, -1), NULLIF(u.duration_ms, -1), u.actor_kind, u.actor_id, NULLIF(u.actor_name, ''), NULLIF(u.actor_role, ''), u.initiator, u.agent_id, NULLIF(u.agent_name, ''), u.run_id, NULLIF(u.auth_method, ''), NULLIF(u.credential_id, ''), u.origin, NULLIF(u.origin_client, ''),
  NULLIF(u.tool, ''), NULLIF(u.client_ip, '')::inet, NULLIF(u.user_agent, ''), u.request_id, NULLIF(u.trace_id, ''), NULLIF(u.http_method, ''), NULLIF(u.route, ''), NULLIF(u.target_kind, ''), NULLIF(u.target_id, ''), NULLIF(u.target_name, ''), u.folder_id, u.dashboard_id, u.observation_id, u.thread_id, u.chat_id, NULLIF(u.datasource_uid, ''), u.data, NULLIF(u.activity_seq, -1), u.server_id, u.server_version
FROM u;

-- name: CountCommittedAuditEvents :one
SELECT count(*)::bigint AS committed FROM audit_events a WHERE a.occurred_at = ANY(@occurred_at::timestamptz[]) AND a.id = ANY(@ids::uuid[]);

-- name: SetAuditLockTimeout :exec
SELECT set_config('lock_timeout', @timeout::text, true);

-- name: AddAuditPartition :one
SELECT audit_events_add_partition(@day::date);

-- name: ListAuditPartitions :many
SELECT c.relname::text AS name, i.inhdetachpending AS detach_pending
FROM pg_catalog.pg_inherits i JOIN pg_catalog.pg_class c ON c.oid = i.inhrelid
WHERE i.inhparent = 'audit_events'::regclass
ORDER BY c.relname;

-- name: ListDetachedAuditPartitions :many
SELECT c.relname::text AS name
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND n.nspname = current_schema() AND c.relname ~ '^audit_events_([0-9]{4}|[0-9]{6}|[0-9]{8})$'
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhrelid = c.oid)
ORDER BY c.relname;

-- name: GetAuditExportCursor :one
SELECT (state->>'xid')::xid8 AS xid, (state->>'seq')::bigint AS seq, (state->>'occurred_at')::timestamptz AS occurred_at
FROM jobs
WHERE name = @name AND state->>'xid' IS NOT NULL;

-- name: AdvanceAuditExportCursor :exec
INSERT INTO jobs (name, every_seconds, next_run_at, state)
VALUES (@name, @every_seconds, now(), jsonb_build_object('xid', CAST(@xid::xid8 AS text), 'seq', @seq::bigint, 'occurred_at', @occurred_at::timestamptz, 'updated_at', now()))
ON CONFLICT (name) DO UPDATE SET state = jobs.state || jsonb_build_object(
  'xid', EXCLUDED.state->>'xid',
  'seq', (EXCLUDED.state->>'seq')::bigint,
  'occurred_at', GREATEST((jobs.state->>'occurred_at')::timestamptz, (EXCLUDED.state->>'occurred_at')::timestamptz),
  'updated_at', now())
WHERE jobs.state->>'xid' IS NULL
  OR ((jobs.state->>'xid')::xid8, (jobs.state->>'seq')::bigint) < ((EXCLUDED.state->>'xid')::xid8, (EXCLUDED.state->>'seq')::bigint);

-- name: GetAuditExportLag :one
SELECT COALESCE(GREATEST(EXTRACT(EPOCH FROM edge.newest - edge.exported), 0), 0)::float8 AS lag_seconds
FROM (
  SELECT (SELECT max(occurred_at) FROM audit_events WHERE scope = 'workspace') AS newest,
         COALESCE((SELECT (state->>'occurred_at')::timestamptz FROM jobs WHERE name = @name), (SELECT min(occurred_at) FROM audit_events WHERE scope = 'workspace')) AS exported
) AS edge;

-- name: GetOldestAuditEventAt :one
SELECT min(occurred_at)::timestamptz AS oldest FROM audit_events WHERE scope = 'workspace';
