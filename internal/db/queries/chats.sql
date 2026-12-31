-- name: InsertChatConversation :exec
INSERT INTO conversations (id, subject_kind, dashboard_id, observation_id, proposal_id, agent_id, visibility, owner_kind, owner_id, title, responder_id, scope)
VALUES (@id,
  CASE WHEN sqlc.narg('dashboard_id')::uuid IS NOT NULL THEN 'dashboard' WHEN sqlc.narg('observation_id')::uuid IS NOT NULL THEN 'observation'
    WHEN sqlc.narg('proposal_id')::uuid IS NOT NULL THEN 'proposal' WHEN sqlc.narg('agent_id')::uuid IS NOT NULL THEN 'agent' ELSE 'home' END,
  sqlc.narg('dashboard_id')::uuid, sqlc.narg('observation_id')::uuid, sqlc.narg('proposal_id')::uuid, sqlc.narg('agent_id')::uuid, 'private',
  CASE WHEN @owner_kind::text = 'user' THEN 'user' ELSE 'agent' END,
  CASE WHEN @owner_kind::text = 'user' THEN @owner_id::uuid ELSE (SELECT a.id FROM agents a WHERE a.service_account_id = @owner_id::uuid) END,
  sqlc.narg('title')::text,
  coalesce(sqlc.narg('agent_id')::uuid, (SELECT a.id FROM agents a WHERE a.builtin AND a.owner_id IS NULL)),
  sqlc.narg('scope')::jsonb)
ON CONFLICT DO NOTHING;

-- name: GetPrivateAgentChat :one
SELECT v.id FROM conversations v
WHERE v.agent_id = @agent_id::uuid AND v.subject_kind = 'agent' AND v.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @owner_id
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END;

-- name: GetAgentFeed :one
SELECT feed.id, a.id AS agent_id, a.name AS agent_name, a.observation_id
FROM conversations v
JOIN agents a ON a.id = v.agent_id
JOIN conversations feed ON feed.subject_kind = 'agent' AND feed.agent_id = v.agent_id AND feed.visibility = 'shared'
WHERE v.id = @chat_id::uuid AND v.subject_kind = 'agent' AND v.visibility = 'private';

-- name: ChatSubjectViewable :one
SELECT CASE @kind::text
  WHEN 'dashboard' THEN EXISTS (SELECT 1 FROM live_dashboards d WHERE d.id = @id::uuid AND d.folder_id = ANY(sqlc.arg('folders')::uuid[]))
  WHEN 'observation' THEN EXISTS (SELECT 1 FROM live_observations o WHERE o.id = @id::uuid AND o.folder_id = ANY(sqlc.arg('folders')::uuid[]))
  WHEN 'proposal' THEN EXISTS (SELECT 1 FROM proposals p JOIN live_dashboards d ON d.id = p.dashboard_id WHERE p.id = @id::uuid AND d.folder_id = ANY(sqlc.arg('folders')::uuid[]))
  WHEN 'agent' THEN EXISTS (SELECT 1 FROM agents a WHERE a.id = @id::uuid AND a.owner_id IS NOT NULL AND a.deleted_at IS NULL AND (a.kind = 'custom' OR @reader_admin::boolean OR (a.owner_kind = @reader_kind::text AND a.owner_id = @reader_id::uuid) OR EXISTS (SELECT 1 FROM live_observations ao WHERE ao.id = a.observation_id AND ao.folder_id = ANY(sqlc.arg('folders')::uuid[]))))
  ELSE false
END::boolean AS viewable;

-- name: KeyShareChatProposal :one
SELECT id FROM proposals WHERE id = @id FOR KEY SHARE;

-- name: KeyShareChatAgent :one
SELECT id FROM agents WHERE id = @id AND owner_id IS NOT NULL AND deleted_at IS NULL FOR KEY SHARE;

-- name: GetChat :one
SELECT v.id, (CASE WHEN oa.id IS NULL THEN 'user' ELSE 'service_account' END)::text AS owner_kind, coalesce(oa.service_account_id, v.owner_id)::uuid AS owner_id,
  v.title, v.dashboard_id, v.observation_id,
  (CASE WHEN oa.id IS NULL THEN pin.marked_at ELSE v.pinned_at END)::timestamptz AS pinned_at,
  (CASE WHEN oa.id IS NULL THEN archive.marked_at ELSE v.archived_at END)::timestamptz AS archived_at,
  v.created_at, v.last_message_at AS last_turn_at, v.scope, v.workspace_id,
  v.subject_kind, v.proposal_id, v.agent_id, v.visibility, coalesce(owner.requested_by_name, '')::text AS owner_name, d.title AS dashboard_title
FROM conversations v
LEFT JOIN agents oa ON v.owner_kind = 'agent' AND oa.id = v.owner_id AND NOT oa.builtin AND oa.service_account_id IS NOT NULL
LEFT JOIN user_bookmarks pin ON pin.conversation_id = v.id AND pin.user_id = v.owner_id AND pin.kind = 'pin'
LEFT JOIN user_bookmarks archive ON archive.conversation_id = v.id AND archive.user_id = v.owner_id AND archive.kind = 'archive'
LEFT JOIN LATERAL (
  SELECT t.requested_by_name FROM runs t WHERE t.conversation_id = v.id ORDER BY t.created_at, t.id LIMIT 1
) owner ON true
LEFT JOIN live_dashboards d ON d.id = v.dashboard_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[])
WHERE v.id = @id AND v.visibility = 'private' AND (v.owner_kind = 'user' OR oa.id IS NOT NULL)
  AND (sqlc.narg('owner_id')::uuid IS NULL OR (sqlc.narg('owner_kind')::text = (CASE WHEN oa.id IS NULL THEN 'user' ELSE 'service_account' END)
    AND sqlc.narg('owner_id')::uuid = coalesce(oa.service_account_id, v.owner_id)));

-- name: TouchChat :one
UPDATE conversations v SET last_message_at = clock_timestamp()
WHERE v.id = @id AND v.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @owner_id
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END
  AND (v.agent_id IS NOT NULL OR v.archived_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = v.id AND ab.user_id = v.owner_id AND ab.kind = 'archive'))
RETURNING v.id, v.dashboard_id, v.observation_id,
  (v.archived_at IS NOT NULL
    OR EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = v.id AND ab.user_id = v.owner_id AND ab.kind = 'archive'))::boolean AS archived;

-- name: TouchLatestDashboardChat :one
WITH latest AS (
  SELECT l.id FROM conversations l
  WHERE l.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN l.owner_kind = 'user' AND l.owner_id = @owner_id
      WHEN 'service_account' THEN l.owner_kind = 'agent' AND l.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END
    AND l.dashboard_id = @dashboard_id
    AND l.archived_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = l.id AND ab.user_id = l.owner_id AND ab.kind = 'archive')
  ORDER BY l.last_message_at DESC, l.id DESC
  LIMIT 1
)
UPDATE conversations SET last_message_at = clock_timestamp()
WHERE id = (SELECT id FROM latest)
RETURNING id, dashboard_id, observation_id;

-- name: LockConversation :one
SELECT id FROM conversations WHERE id = @id FOR NO KEY UPDATE;

-- name: ArchiveChat :one
WITH chat AS (
  SELECT v.id, v.owner_kind, v.owner_id, v.dashboard_id, v.observation_id FROM conversations v
  WHERE v.id = @id AND v.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @owner_id
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END
), unqueued_messages AS (
  DELETE FROM messages m
  USING chat c
  WHERE m.conversation_id = c.id AND m.state = 'queued'
), archived_for_agent AS (
  UPDATE conversations v SET archived_at = coalesce(v.archived_at, clock_timestamp())
  FROM chat c
  WHERE v.id = c.id AND c.owner_kind = 'agent'
), archived_for_owner AS (
  INSERT INTO user_bookmarks (user_id, kind, conversation_id)
  SELECT c.owner_id, 'archive', c.id FROM chat c
  WHERE c.owner_kind = 'user'
  ON CONFLICT (conversation_id, user_id, kind) WHERE conversation_id IS NOT NULL DO NOTHING
), turns AS (
  INSERT INTO user_bookmarks (user_id, kind, run_id)
  SELECT r.requested_by_id, 'archive', r.id
  FROM chat c JOIN runs r ON r.conversation_id = c.id
  WHERE r.requested_by_kind = 'user'
  ON CONFLICT (run_id, user_id, kind) WHERE run_id IS NOT NULL DO NOTHING
)
SELECT c.id, c.dashboard_id, c.observation_id FROM chat c;

-- name: SetChatSubjectDashboard :exec
UPDATE conversations SET subject_kind = 'dashboard', dashboard_id = @dashboard_id, was_home_chat = was_home_chat OR subject_kind = 'home'
WHERE conversations.id = @id AND conversations.visibility = 'private' AND conversations.dashboard_id IS NULL AND conversations.observation_id IS NULL
  AND conversations.proposal_id IS NULL AND conversations.agent_id IS NULL
  AND EXISTS (SELECT 1 FROM dashboards d WHERE d.id = @dashboard_id);

-- name: AttachRunChatToDashboard :exec
UPDATE conversations SET subject_kind = 'dashboard', dashboard_id = @dashboard_id, was_home_chat = was_home_chat OR subject_kind = 'home'
FROM runs r
WHERE r.id = @run_id AND conversations.id = r.conversation_id AND conversations.visibility = 'private'
  AND conversations.dashboard_id IS NULL AND conversations.observation_id IS NULL
  AND conversations.proposal_id IS NULL AND conversations.agent_id IS NULL
  AND conversations.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN conversations.owner_kind = 'user' AND conversations.owner_id = @owner_id
      WHEN 'service_account' THEN conversations.owner_kind = 'agent' AND conversations.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END;

-- name: ListChats :many
WITH c AS (
  SELECT v.id, (CASE WHEN oa.id IS NULL THEN 'user' ELSE 'service_account' END)::text AS owner_kind, coalesce(oa.service_account_id, v.owner_id)::uuid AS owner_id,
    v.title, v.dashboard_id, v.observation_id, v.proposal_id, v.agent_id, v.subject_kind, v.was_home_chat, v.responder_id, v.visibility,
    (CASE WHEN oa.id IS NULL THEN pin.marked_at ELSE v.pinned_at END)::timestamptz AS pinned_at,
    v.created_at, v.last_message_at AS last_turn_at, v.scope
  FROM conversations v
  LEFT JOIN agents oa ON v.owner_kind = 'agent' AND oa.id = v.owner_id AND NOT oa.builtin AND oa.service_account_id IS NOT NULL
  LEFT JOIN user_bookmarks pin ON pin.conversation_id = v.id AND pin.user_id = v.owner_id AND pin.kind = 'pin'
  WHERE v.visibility = 'private' AND (v.owner_kind = 'user' OR oa.id IS NOT NULL)
    AND (v.archived_at IS NOT NULL
      OR EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = v.id AND ab.user_id = v.owner_id AND ab.kind = 'archive')) = @archived::boolean
    AND (sqlc.narg('owner_id')::uuid IS NULL OR CASE sqlc.narg('owner_kind')::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = sqlc.narg('owner_id')::uuid
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND oa.service_account_id = sqlc.narg('owner_id')::uuid
      ELSE false
    END)
  UNION ALL
  SELECT v.id, ''::text, NULL::uuid, v.title, v.dashboard_id, v.observation_id, v.proposal_id, v.agent_id, v.subject_kind, v.was_home_chat, v.responder_id, v.visibility,
    pin.marked_at AS pinned_at, v.created_at, v.last_message_at, v.scope
  FROM conversations v
  LEFT JOIN user_bookmarks pin ON pin.conversation_id = v.id AND pin.user_id = @reader_id::uuid AND pin.kind = 'pin'
  WHERE v.visibility = 'shared'
    AND EXISTS (SELECT 1 FROM user_bookmarks a WHERE a.conversation_id = v.id AND a.user_id = @reader_id::uuid AND a.kind = 'archive') = @archived::boolean
    AND CASE v.subject_kind
      WHEN 'dashboard' THEN EXISTS (SELECT 1 FROM live_dashboards d WHERE d.id = v.dashboard_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      WHEN 'observation' THEN EXISTS (SELECT 1 FROM live_observations o WHERE o.id = v.observation_id AND o.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      ELSE false
    END
    AND (
      EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = v.id AND m.state = 'sent' AND m.author_kind = @reader_kind::text AND m.author_id = @reader_id::uuid)
      OR (@reader_kind::text = 'user' AND EXISTS (
        SELECT 1 FROM messages m CROSS JOIN LATERAL jsonb_array_elements(COALESCE(m.refs -> 'mentions', '[]'::jsonb)) AS e(mention)
        WHERE m.conversation_id = v.id AND m.state = 'sent' AND e.mention ->> 'kind' = 'user' AND e.mention ->> 'id' = @reader_id::text))
      OR EXISTS (SELECT 1 FROM runs t WHERE t.conversation_id = v.id AND t.requested_by_kind = @reader_kind::text AND t.requested_by_id = @reader_id::uuid))
)
SELECT c.*, turns.count AS turns, coalesce(first.prompt, '')::text AS first_prompt, coalesce(first.requested_by_name, '')::text AS owner_name,
  last.id AS last_turn_id, coalesce(last.state, '')::text AS last_turn_state, coalesce(last.prompt, '')::text AS last_turn_prompt,
  coalesce(last.investigation, false)::boolean AS last_turn_investigation, last.subject_observation_id AS last_turn_subject_observation_id,
  last.anchor AS last_turn_anchor, last.block_id AS last_turn_block_id,
  d.title AS dashboard_title,
  coalesce(CASE c.subject_kind WHEN 'dashboard' THEN d.title WHEN 'observation' THEN o.title WHEN 'proposal' THEN pr.title WHEN 'agent' THEN sa.name END, '')::text AS subject_title
FROM c
LEFT JOIN live_dashboards d ON d.id = c.dashboard_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[])
LEFT JOIN live_observations o ON o.id = c.observation_id AND o.folder_id = ANY(sqlc.arg('folders')::uuid[])
LEFT JOIN LATERAL (
  SELECT p.title FROM proposals p JOIN live_dashboards pd ON pd.id = p.dashboard_id
  WHERE p.id = c.proposal_id AND pd.folder_id = ANY(sqlc.arg('folders')::uuid[])
) pr ON true
LEFT JOIN agents sa ON sa.id = c.agent_id AND sa.owner_id IS NOT NULL
  AND ((sa.kind = 'custom' AND sa.deleted_at IS NULL) OR @reader_admin::boolean OR (sa.owner_kind = @reader_kind::text AND sa.owner_id = @reader_id::uuid) OR EXISTS (SELECT 1 FROM live_observations so WHERE so.id = sa.observation_id AND so.folder_id = ANY(sqlc.arg('folders')::uuid[])))
CROSS JOIN LATERAL (SELECT count(*) AS count FROM runs t WHERE t.conversation_id = c.id) turns
LEFT JOIN LATERAL (
  SELECT run_prompt(t.input, t.message_id)::text AS prompt, t.requested_by_name FROM runs t WHERE t.conversation_id = c.id ORDER BY t.created_at, t.id LIMIT 1
) first ON true
LEFT JOIN LATERAL (
  SELECT t.id, t.state, run_prompt(t.input, t.message_id)::text AS prompt, (t.kind = 'investigate')::boolean AS investigation, t.subject_observation_id,
    (t.input -> 'anchor')::jsonb AS anchor, (t.input ->> 'block_id')::uuid AS block_id
  FROM runs t WHERE t.conversation_id = c.id ORDER BY t.created_at DESC, t.id DESC LIMIT 1
) last ON true
WHERE (sqlc.narg('dashboard_id')::uuid IS NULL OR c.dashboard_id = sqlc.narg('dashboard_id')::uuid)
  AND (c.subject_kind <> 'agent' OR EXISTS (
    SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author_kind = c.owner_kind AND m.author_id = c.owner_id))
  AND (sqlc.narg('observation_id')::uuid IS NULL OR c.observation_id = sqlc.narg('observation_id')::uuid)
  AND (sqlc.narg('subject_kind')::text IS NULL OR (c.subject_kind = sqlc.narg('subject_kind')::text
    AND (sqlc.narg('subject_id')::uuid IS NULL OR coalesce(c.dashboard_id, c.observation_id, c.proposal_id, c.agent_id) = sqlc.narg('subject_id')::uuid)))
  AND (sqlc.narg('visibility')::text IS NULL OR c.visibility = sqlc.narg('visibility')::text)
  AND (NOT @started_at_home::boolean OR (c.visibility = 'private' AND (c.subject_kind = 'home' OR c.was_home_chat)))
  AND (sqlc.narg('mine')::boolean IS NULL
    OR (c.visibility = 'shared' OR (c.owner_kind = @reader_kind::text AND c.owner_id = @reader_id::uuid)) = sqlc.narg('mine')::boolean)
  AND (sqlc.narg('custom_agent')::uuid IS NULL OR c.agent_id = sqlc.narg('custom_agent')::uuid OR c.responder_id = sqlc.narg('custom_agent')::uuid)
  AND (sqlc.narg('pinned')::boolean IS NULL OR (c.pinned_at IS NOT NULL) = sqlc.narg('pinned')::boolean)
  AND (sqlc.narg('pattern')::text IS NULL OR c.title ILIKE sqlc.narg('pattern')::text OR EXISTS (
    SELECT 1 FROM runs t WHERE t.conversation_id = c.id AND run_prompt(t.input, t.message_id) ILIKE sqlc.narg('pattern')::text))
  AND (sqlc.narg('cursor_at')::timestamptz IS NULL
    OR ((@pinned_first::boolean AND c.pinned_at IS NOT NULL) = @cursor_pinned::boolean
      AND (c.last_turn_at, c.id) < (sqlc.narg('cursor_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
    OR (@cursor_pinned::boolean AND NOT (@pinned_first::boolean AND c.pinned_at IS NOT NULL)))
ORDER BY (@pinned_first::boolean AND c.pinned_at IS NOT NULL) DESC, c.last_turn_at DESC, c.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountChats :one
WITH c AS (
  SELECT v.id, (CASE WHEN oa.id IS NULL THEN 'user' ELSE 'service_account' END)::text AS owner_kind, coalesce(oa.service_account_id, v.owner_id)::uuid AS owner_id,
    v.title, v.dashboard_id, v.observation_id, v.proposal_id, v.agent_id, v.subject_kind, v.was_home_chat, v.responder_id, v.visibility,
    (CASE WHEN oa.id IS NULL THEN pin.marked_at ELSE v.pinned_at END)::timestamptz AS pinned_at
  FROM conversations v
  LEFT JOIN agents oa ON v.owner_kind = 'agent' AND oa.id = v.owner_id AND NOT oa.builtin AND oa.service_account_id IS NOT NULL
  LEFT JOIN user_bookmarks pin ON pin.conversation_id = v.id AND pin.user_id = v.owner_id AND pin.kind = 'pin'
  WHERE v.visibility = 'private' AND (v.owner_kind = 'user' OR oa.id IS NOT NULL)
    AND (v.archived_at IS NOT NULL
      OR EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = v.id AND ab.user_id = v.owner_id AND ab.kind = 'archive')) = @archived::boolean
    AND (sqlc.narg('owner_id')::uuid IS NULL OR CASE sqlc.narg('owner_kind')::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = sqlc.narg('owner_id')::uuid
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND oa.service_account_id = sqlc.narg('owner_id')::uuid
      ELSE false
    END)
  UNION ALL
  SELECT v.id, ''::text, NULL::uuid, v.title, v.dashboard_id, v.observation_id, v.proposal_id, v.agent_id, v.subject_kind, v.was_home_chat, v.responder_id, v.visibility,
    pin.marked_at AS pinned_at
  FROM conversations v
  LEFT JOIN user_bookmarks pin ON pin.conversation_id = v.id AND pin.user_id = @reader_id::uuid AND pin.kind = 'pin'
  WHERE v.visibility = 'shared'
    AND EXISTS (SELECT 1 FROM user_bookmarks a WHERE a.conversation_id = v.id AND a.user_id = @reader_id::uuid AND a.kind = 'archive') = @archived::boolean
    AND CASE v.subject_kind
      WHEN 'dashboard' THEN EXISTS (SELECT 1 FROM live_dashboards d WHERE d.id = v.dashboard_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      WHEN 'observation' THEN EXISTS (SELECT 1 FROM live_observations o WHERE o.id = v.observation_id AND o.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      ELSE false
    END
    AND (
      EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = v.id AND m.state = 'sent' AND m.author_kind = @reader_kind::text AND m.author_id = @reader_id::uuid)
      OR (@reader_kind::text = 'user' AND EXISTS (
        SELECT 1 FROM messages m CROSS JOIN LATERAL jsonb_array_elements(COALESCE(m.refs -> 'mentions', '[]'::jsonb)) AS e(mention)
        WHERE m.conversation_id = v.id AND m.state = 'sent' AND e.mention ->> 'kind' = 'user' AND e.mention ->> 'id' = @reader_id::text))
      OR EXISTS (SELECT 1 FROM runs t WHERE t.conversation_id = v.id AND t.requested_by_kind = @reader_kind::text AND t.requested_by_id = @reader_id::uuid))
)
SELECT count(*) FROM c
WHERE (sqlc.narg('dashboard_id')::uuid IS NULL OR c.dashboard_id = sqlc.narg('dashboard_id')::uuid)
  AND (c.subject_kind <> 'agent' OR EXISTS (
    SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author_kind = c.owner_kind AND m.author_id = c.owner_id))
  AND (sqlc.narg('observation_id')::uuid IS NULL OR c.observation_id = sqlc.narg('observation_id')::uuid)
  AND (sqlc.narg('subject_kind')::text IS NULL OR (c.subject_kind = sqlc.narg('subject_kind')::text
    AND (sqlc.narg('subject_id')::uuid IS NULL OR coalesce(c.dashboard_id, c.observation_id, c.proposal_id, c.agent_id) = sqlc.narg('subject_id')::uuid)))
  AND (sqlc.narg('visibility')::text IS NULL OR c.visibility = sqlc.narg('visibility')::text)
  AND (NOT @started_at_home::boolean OR (c.visibility = 'private' AND (c.subject_kind = 'home' OR c.was_home_chat)))
  AND (sqlc.narg('mine')::boolean IS NULL
    OR (c.visibility = 'shared' OR (c.owner_kind = @reader_kind::text AND c.owner_id = @reader_id::uuid)) = sqlc.narg('mine')::boolean)
  AND (sqlc.narg('custom_agent')::uuid IS NULL OR c.agent_id = sqlc.narg('custom_agent')::uuid OR c.responder_id = sqlc.narg('custom_agent')::uuid)
  AND (sqlc.narg('pinned')::boolean IS NULL OR (c.pinned_at IS NOT NULL) = sqlc.narg('pinned')::boolean)
  AND (sqlc.narg('pattern')::text IS NULL OR c.title ILIKE sqlc.narg('pattern')::text OR EXISTS (
    SELECT 1 FROM runs t WHERE t.conversation_id = c.id AND run_prompt(t.input, t.message_id) ILIKE sqlc.narg('pattern')::text));

-- name: ListChatActivity :many
SELECT q.id::uuid AS chat_id, th.total, th.running, th.open, th.resolved, p.kinds, p.ids, p.names, p.agent_kinds, p.clients
FROM unnest(@chat_ids::uuid[]) AS q(id)
CROSS JOIN LATERAL (
  SELECT count(*)::integer AS total,
    count(*) FILTER (WHERE t.running)::integer AS running,
    count(*) FILTER (WHERE t.resolved_at IS NULL)::integer AS open,
    count(*) FILTER (WHERE t.resolved_at IS NOT NULL)::integer AS resolved
  FROM (
    SELECT m.resolved_at,
      EXISTS (SELECT 1 FROM runs r WHERE r.conversation_id = m.conversation_id AND r.thread_id = m.id AND r.state IN ('queued', 'running')) AS running
    FROM messages m
    WHERE m.conversation_id = q.id AND m.thread_id IS NULL AND m.state = 'sent' AND m.kind IN ('message', 'run')
      AND (EXISTS (SELECT 1 FROM conversations c WHERE c.id = m.conversation_id AND m.kind = 'message' AND c.visibility = 'shared' AND c.subject_kind <> 'agent' AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL))
        OR EXISTS (SELECT 1 FROM messages x WHERE x.conversation_id = m.conversation_id AND x.thread_id = m.id AND x.state = 'sent' AND x.kind IN ('message', 'run'))
        OR EXISTS (SELECT 1 FROM runs r WHERE r.conversation_id = m.conversation_id AND r.thread_id = m.id)
        OR m.kind = 'run' AND m.refs ? 'thread_title')
  ) t
) th
CROSS JOIN LATERAL (
  SELECT coalesce(array_agg(a.kind ORDER BY a.first_at, a.kind, a.id), '{}')::text[] AS kinds,
    coalesce(array_agg(a.id ORDER BY a.first_at, a.kind, a.id), '{}')::uuid[] AS ids,
    coalesce(array_agg(a.name ORDER BY a.first_at, a.kind, a.id), '{}')::text[] AS names,
    coalesce(array_agg(a.agent_kind ORDER BY a.first_at, a.kind, a.id), '{}')::text[] AS agent_kinds,
    coalesce(array_agg(a.client ORDER BY a.first_at, a.kind, a.id), '{}')::text[] AS clients
  FROM (
    SELECT w.kind, w.id, min(w.created_at) AS first_at,
      (array_agg(w.name ORDER BY w.created_at DESC, w.message_id DESC))[1] AS name,
      coalesce(max(w.agent_kind), '')::text AS agent_kind,
      coalesce((array_agg(w.client ORDER BY w.created_at DESC, w.message_id DESC) FILTER (WHERE w.client IS NOT NULL))[1], '')::text AS client
    FROM (
      SELECT m.id AS message_id, m.created_at,
        (CASE WHEN rr.id IS NOT NULL THEN 'agent' ELSE m.author_kind END)::text AS kind,
        (CASE WHEN rr.id IS NOT NULL THEN ra.id ELSE m.author_id END)::uuid AS id,
        (CASE WHEN rr.id IS NOT NULL THEN coalesce(ra.name, rr.agent_name, 'Observer') ELSE coalesce(ai.name, m.author_name) END)::text AS name,
        (CASE WHEN rr.id IS NOT NULL THEN coalesce(ra.kind, rr.agent_kind, 'builtin') ELSE ai.kind END)::text AS agent_kind,
        m.origin_client AS client
      FROM (
        SELECT x.id, x.created_at, x.run_id, x.author_kind, x.author_id, x.author_name, x.origin_client
        FROM messages x
        WHERE x.conversation_id = q.id AND x.state = 'sent' AND x.kind IN ('message', 'run')
        ORDER BY x.created_at DESC, x.id DESC
        LIMIT @recent_messages::integer
      ) m
      LEFT JOIN runs rr ON rr.id = m.run_id
      LEFT JOIN agents ra ON ra.id = coalesce((rr.input ->> 'agent_id')::uuid, rr.agent_id)
      LEFT JOIN agents ai ON m.run_id IS NULL AND m.author_kind = 'agent' AND ai.id = m.author_id
    ) w
    GROUP BY w.kind, w.id
    ORDER BY min(w.created_at), w.kind, w.id
    LIMIT @participant_limit::integer
  ) a
) p;

-- name: ListChatRequests :many
SELECT r.id FROM runs r
WHERE r.conversation_id = @chat_id::uuid AND (sqlc.narg('newest')::integer IS NULL OR r.state <> ALL(@ended_states::text[])
  OR r.id IN (SELECT n.id FROM runs n WHERE n.conversation_id = @chat_id::uuid ORDER BY n.created_at DESC, n.id DESC LIMIT sqlc.narg('newest')::integer))
ORDER BY r.created_at, r.id;

-- name: CountChatTurns :one
SELECT count(*)::integer AS turns, coalesce((
    SELECT coalesce(f.input ->> 'prompt', t.body) FROM runs f LEFT JOIN messages t ON t.id = f.message_id
    WHERE f.conversation_id = @chat_id::uuid ORDER BY f.created_at, f.id LIMIT 1
  ), '')::text AS first_prompt
FROM runs WHERE conversation_id = @chat_id::uuid;

-- name: GetOwnChatScope :one
SELECT v.scope, a.id AS agent_id, a.kind AS agent_kind FROM conversations v
LEFT JOIN agents a ON a.id = v.agent_id
WHERE v.id = @id AND v.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @owner_id
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END
  AND (v.agent_id IS NOT NULL OR v.archived_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = v.id AND ab.user_id = v.owner_id AND ab.kind = 'archive'));

-- name: SetChatScope :one
UPDATE conversations v SET scope = sqlc.narg('scope')::jsonb
WHERE v.id = @id AND v.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @owner_id
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END
  AND (v.agent_id IS NOT NULL OR v.archived_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = v.id AND ab.user_id = v.owner_id AND ab.kind = 'archive'))
RETURNING v.id, v.dashboard_id, v.observation_id;
