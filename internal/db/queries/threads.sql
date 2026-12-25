-- name: ThreadRoots :many
WITH x AS (
  SELECT y.id,
    (y.refs #>> '{anchor,panel_id}')::text AS panel_id,
    (y.refs #>> '{resolution,origin}')::text AS resolved_origin,
    (y.refs #>> '{resolution,client}')::text AS resolved_origin_client,
    COALESCE(a.kind, CASE WHEN y.refs #>> '{agent,kind}' = 'a2a' THEN 'a2a' END)::text AS agent_kind,
    COALESCE(a.grant_id, a.service_account_id, CASE WHEN a.protocol = 'a2a' OR a.owner_id IS NOT NULL THEN a.id WHEN a.id IS NULL AND y.refs #>> '{agent,kind}' = 'a2a' THEN (y.refs #>> '{agent,id}')::uuid END)::uuid AS agent_id
  FROM messages y
  LEFT JOIN agents a ON a.workspace_id = y.workspace_id AND a.id = y.agent_id
  WHERE y.id = ANY(@ids::uuid[])
)
SELECT m.id,
  (CASE WHEN m.refs #>> '{anchor,kind}' IS DISTINCT FROM 'answer' THEN m.dashboard_id END)::uuid AS dashboard_id,
  m.dashboard_version,
  x.panel_id,
  (CASE WHEN m.refs #>> '{anchor,kind}' = 'answer' THEN m.refs #>> '{anchor,finding_id}' END)::uuid AS finding_id,
  (CASE WHEN m.refs #>> '{anchor,kind}' IS DISTINCT FROM 'answer' THEN m.refs #>> '{anchor,annotation_id}' END)::uuid AS annotation_id,
  (CASE WHEN m.resolved_at IS NULL THEN 'open' ELSE 'resolved' END)::text AS status,
  m.resolved_at,
  m.resolved_by_kind,
  m.resolved_by_id,
  m.resolved_by_name,
  x.resolved_origin,
  x.resolved_origin_client,
  m.resolved_run_id,
  m.resolved_by_version,
  m.created_at,
  greatest(m.created_at, m.resolved_at, m.last_reply_at)::timestamptz AS updated_at,
  (CASE WHEN m.dashboard_id IS NULL AND m.refs #>> '{anchor,kind}' IS DISTINCT FROM 'answer' AND m.refs #>> '{anchor,annotation_id}' IS NULL THEN v.observation_id END)::uuid AS observation_id,
  (CASE WHEN m.dashboard_id IS NULL AND m.refs #>> '{anchor,kind}' IS DISTINCT FROM 'answer' AND m.refs #>> '{anchor,annotation_id}' IS NULL THEN v.proposal_id END)::uuid AS proposal_id,
  x.agent_kind,
  x.agent_id,
  m.agent_off,
  (CASE WHEN m.refs #>> '{anchor,kind}' IS DISTINCT FROM 'answer'
    THEN NULLIF((m.refs -> 'anchor') - 'panel_id' - 'block_id' - 'annotation_id', '{}'::jsonb) END)::jsonb AS anchor,
  b.id AS block_id,
  (m.kind = 'page')::boolean AS page
FROM messages m
JOIN conversations v ON v.workspace_id = m.workspace_id AND v.id = m.conversation_id
LEFT JOIN observation_blocks b ON b.workspace_id = m.workspace_id AND b.id = (m.refs #>> '{anchor,block_id}')::uuid
LEFT JOIN x ON x.id = m.id
WHERE m.id = ANY(@ids::uuid[]) AND m.thread_id IS NULL AND m.kind IN ('message', 'page')
  AND v.visibility = 'shared' AND v.subject_kind <> 'agent'
  AND (v.subject_kind = 'home' OR COALESCE(v.dashboard_id, v.observation_id, v.proposal_id) IS NOT NULL);

-- name: LockThreadRootMessage :one
SELECT id FROM messages WHERE id = @id FOR NO KEY UPDATE;

-- name: GetThreadOfMessage :one
SELECT t.id FROM messages a
JOIN messages t ON t.workspace_id = a.workspace_id AND t.id = COALESCE(a.thread_id, a.id)
JOIN conversations v ON v.workspace_id = t.workspace_id AND v.id = t.conversation_id
WHERE a.id = @id AND a.kind IN ('message', 'run', 'page') AND a.state = 'sent'
  AND t.thread_id IS NULL AND t.kind IN ('message', 'page')
  AND v.visibility = 'shared' AND v.subject_kind <> 'agent'
  AND (v.subject_kind = 'home' OR COALESCE(v.dashboard_id, v.observation_id, v.proposal_id) IS NOT NULL);

-- name: LockDashboardKeyShare :one
SELECT id FROM live_dashboards dashboards WHERE id = @id FOR KEY SHARE;

-- name: LockDashboardKeyShareSkipLocked :one
SELECT folder_id FROM live_dashboards dashboards WHERE id = @id FOR KEY SHARE SKIP LOCKED;

-- name: LockObservationKeyShare :one
SELECT id FROM live_observations observations WHERE id = @id FOR KEY SHARE;

-- name: LockObservationKeyShareSkipLocked :one
SELECT folder_id FROM live_observations observations WHERE id = @id FOR KEY SHARE SKIP LOCKED;

-- name: LockProposalKeyShare :one
SELECT id FROM proposals WHERE id = @id FOR KEY SHARE;

-- name: LockAnnotationKeyShare :one
SELECT id FROM annotations WHERE id = @id FOR KEY SHARE;

-- name: GetRunProposalTitle :one
SELECT title FROM proposals WHERE run_id = @run_id AND subject_kind = 'dashboard' ORDER BY created_at DESC, id LIMIT 1;

-- name: GetRunVersionSummary :one
SELECT summary FROM dashboard_versions WHERE run_id = @run_id;

-- name: LockObservationBlock :one
SELECT id FROM observation_blocks WHERE id = @id AND observation_id = @observation_id FOR KEY SHARE;

-- name: UserMentionNames :many
SELECT u.id, u.name, u.email, coalesce(m.role, '')::text AS role, (u.groups || ARRAY(SELECT t.name FROM team_members tm JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = u.id ORDER BY t.name))::text[] AS groups FROM users u
LEFT JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id = ANY(@ids::uuid[]);

-- name: MentionCandidates :many
SELECT u.id, u.name, u.email, m.role, (u.groups || ARRAY(SELECT t.name FROM team_members tm JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = u.id ORDER BY t.name))::text[] AS groups, lower(coalesce(nullif(u.name, ''), u.email))::text AS sort_key FROM users u
JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id <> @self::uuid
  AND (u.name ILIKE @pattern::text ESCAPE '\' OR u.email ILIKE @pattern::text ESCAPE '\')
  AND (lower(coalesce(nullif(u.name, ''), u.email)), u.id) > (@after_key::text, @after_id::uuid)
ORDER BY lower(coalesce(nullif(u.name, ''), u.email)), u.id
LIMIT @row_limit;

-- name: MentionableGrant :one
SELECT coalesce(c.name, '')::text AS name
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
WHERE g.id = @id AND g.user_id = @user_id AND oauth_grant_live(g);

-- name: MentionableServiceAccount :one
SELECT name FROM service_accounts WHERE id = @id AND takes_runs;

-- name: MentionableAgentRow :one
SELECT a.name, (a.builtin AND a.owner_id IS NULL)::boolean AS observer, a.grant_id, a.service_account_id, (a.protocol = 'a2a')::boolean AS a2a,
  (a.owner_id IS NOT NULL AND a.grant_id IS NULL AND a.service_account_id IS NULL AND a.protocol <> 'a2a')::boolean AS saved
FROM agents a WHERE a.id = @id AND a.deleted_at IS NULL;

-- name: LockMentionableAgentRow :one
SELECT a.name, (a.protocol = 'a2a')::boolean AS a2a,
  (a.owner_id IS NOT NULL AND a.grant_id IS NULL AND a.service_account_id IS NULL AND a.protocol <> 'a2a')::boolean AS saved
FROM agents a WHERE a.id = @id AND a.deleted_at IS NULL FOR KEY SHARE;

-- name: CountObservationMessages :many
SELECT c.observation_id, count(m.id)::int AS messages
FROM conversations c
JOIN messages m ON m.conversation_id = c.id AND m.kind IN ('message', 'run') AND m.state = 'sent'
WHERE c.observation_id = ANY(@observation_ids::uuid[]) AND c.visibility = 'shared'
GROUP BY c.observation_id;

-- name: RunsOfMessages :many
SELECT DISTINCT ON (r.input ->> 'thread_message_id') (r.input ->> 'thread_message_id')::uuid AS thread_message_id, r.id,
  (CASE r.state WHEN 'canceling' THEN 'running' WHEN 'canceled' THEN 'failed' ELSE r.state END)::text AS status,
  assignee_kind(coalesce(a.kind, r.agent_kind))::text AS assigned_kind
FROM runs r
LEFT JOIN agents a ON a.id = r.agent_id
WHERE r.input ? 'thread_message_id' AND r.input ->> 'thread_message_id' = ANY(ARRAY(SELECT unnest(@message_ids::uuid[])::text))
ORDER BY r.input ->> 'thread_message_id', r.created_at DESC, r.id DESC;

-- name: AgentGrantIsLive :one
SELECT EXISTS (SELECT 1 FROM oauth_grants WHERE id = @id AND oauth_grant_live(oauth_grants))::boolean AS live;

-- name: ListAnsweredRuns :many
SELECT run_id::uuid FROM answers WHERE run_id = ANY(@run_ids::uuid[]);

-- name: ThreadsWithAWaitingRun :many
SELECT t.id AS thread_id, t.agent_id AS agent_id
FROM messages t
JOIN runs r ON r.conversation_id = t.conversation_id AND r.thread_id = t.id AND r.agent_id = t.agent_id
WHERE t.id = ANY(@thread_ids::uuid[]) AND t.thread_id IS NULL AND t.kind = 'message' AND t.agent_id IS NOT NULL AND r.state = 'input_required';

-- name: RunThreadIsPageDiscussion :one
SELECT EXISTS (
  SELECT 1 FROM messages m
  WHERE m.id = @thread_id::uuid AND m.conversation_id = @conversation_id::uuid AND m.kind = 'page'
)::boolean;

-- name: GetConversationSubject :one
SELECT dashboard_id, observation_id FROM conversations WHERE id = @id;

-- name: GetMessageThread :one
SELECT conversation_id, thread_id FROM messages WHERE id = @id;
