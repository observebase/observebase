-- name: GetDefinitionAgent :one
SELECT a.name, coalesce(a.instructions, '')::text AS instructions, a.folder_ids, a.datasource_uids,
       a.kind
FROM agents a WHERE a.id = @id AND a.deleted_at IS NULL;

-- name: ListFolderNamesByID :many
SELECT f.id, f.title, f.admins_only FROM folders f WHERE f.id = ANY(@ids::uuid[]) ORDER BY f.title, f.id;

-- name: GetCauseMessage :one
SELECT m.id, m.kind, m.author_name, m.created_at, m.body, m.refs
FROM messages m WHERE m.id = @id;

-- name: GetWakeFiring :one
SELECT f.trigger_kind, f.fired_at, f.summary, f.hop
FROM agent_trigger_firings f WHERE f.id = @id;

-- name: ListThreadLayerMessages :many
SELECT m.id, (CASE WHEN m.run_id IS NULL THEN m.kind ELSE 'run' END)::text AS kind, m.author_name, m.created_at, m.body,
       coalesce((SELECT string_agg(r.emoji || ' ' || r.n, ', ' ORDER BY r.n DESC, r.emoji)
                 FROM (SELECT x.emoji, count(*) AS n FROM message_reactions x WHERE x.message_id = m.id GROUP BY x.emoji) r), '')::text AS reactions,
       CASE WHEN m.kind = 'run' AND m.run_id IS NOT NULL AND NOT run_answer_kept_with_admins(m.run_id, '{}')
            THEN coalesce((SELECT a.markdown FROM answers a WHERE a.run_id = m.run_id), '')
            ELSE '' END::text AS answer,
       (count(*) OVER ())::int AS total
FROM messages m
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id = @thread_id::uuid AND m.state = 'sent'
  AND m.id IS DISTINCT FROM sqlc.narg('cause_id')::uuid AND m.created_at <= @before::timestamptz
ORDER BY m.created_at DESC, m.id DESC
LIMIT @most::int;

-- name: GetChatLayerRoot :one
SELECT m.id, m.kind, m.author_name, m.created_at, m.body,
       coalesce((SELECT string_agg(r.emoji || ' ' || r.n, ', ' ORDER BY r.n DESC, r.emoji)
                 FROM (SELECT x.emoji, count(*) AS n FROM message_reactions x WHERE x.message_id = m.id GROUP BY x.emoji) r), '')::text AS reactions,
       CASE WHEN m.kind = 'run' AND m.run_id IS NOT NULL AND NOT run_answer_kept_with_admins(m.run_id, '{}')
            THEN coalesce((SELECT a.markdown FROM answers a WHERE a.run_id = m.run_id), '')
            ELSE '' END::text AS answer
FROM messages m
WHERE m.conversation_id = @conversation_id::uuid AND m.id = @id::uuid AND m.thread_id IS NULL AND m.state = 'sent';

-- name: ListChatLayerDigests :many
SELECT m.id, m.body, m.digest, m.created_at
FROM messages m
JOIN conversations c ON c.id = m.conversation_id
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.state = 'sent'
  AND (m.digest IS NOT NULL OR (m.kind = 'message' AND c.subject_kind = 'observation' AND c.visibility = 'shared'))
  AND m.id <> @thread_id::uuid AND m.created_at <= @before::timestamptz
ORDER BY m.created_at DESC, m.id DESC
LIMIT @most::int;

-- name: GetChatLayerResult :one
SELECT f.markdown AS answer, x.result_version, coalesce(v.summary, '')::text AS version_summary,
       run_answer_kept_with_admins(x.id, '{}')::boolean AS kept_with_admins
FROM runs x
LEFT JOIN answers f ON f.run_id = x.id
LEFT JOIN LATERAL (SELECT d.summary FROM dashboard_versions d WHERE d.run_id = x.id ORDER BY d.version DESC LIMIT 1) v ON true
WHERE x.id = @run_id::uuid AND x.conversation_id = @conversation_id::uuid AND x.state = 'succeeded';

-- name: GetLastInlineTurn :one
SELECT x.id AS run_id, m.id AS message_id, coalesce(x.finished_at, m.created_at)::timestamptz AS finished_at,
       (SELECT rm.id FROM messages rm WHERE rm.run_id = x.id AND rm.kind = 'run' AND rm.thread_id IS NULL LIMIT 1) AS run_message_id
FROM runs x
JOIN messages m ON m.id = x.message_id
WHERE x.conversation_id = @conversation_id::uuid AND x.thread_id IS NULL AND x.state = 'succeeded'
  AND m.id IS DISTINCT FROM sqlc.narg('cause_id')::uuid AND m.created_at <= @before::timestamptz
ORDER BY m.created_at DESC, m.id DESC
LIMIT 1;

-- name: GetLastShownCards :one
SELECT x.id AS run_id, coalesce(x.finished_at, m.created_at)::timestamptz AS finished_at,
       (SELECT jsonb_agg(o.body - 'snapshot' ORDER BY o.seq) FROM run_outputs o WHERE o.run_id = x.id AND o.kind = 'result')::jsonb AS cards,
       run_answer_kept_with_admins(x.id, '{}')::boolean AS kept_with_admins
FROM runs x
JOIN messages m ON m.id = x.message_id
WHERE x.conversation_id = @conversation_id::uuid AND x.state = 'succeeded'
  AND (sqlc.narg('thread_id')::uuid IS NULL OR x.thread_id = sqlc.narg('thread_id')::uuid
       OR m.created_at <= (SELECT root.created_at FROM messages root WHERE root.id = sqlc.narg('thread_id')::uuid))
  AND m.id IS DISTINCT FROM sqlc.narg('cause_id')::uuid AND m.created_at <= @before::timestamptz
  AND EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = x.id AND o.kind = 'result')
ORDER BY coalesce(x.thread_id = sqlc.narg('thread_id')::uuid, false) DESC, x.created_at DESC, x.id DESC
LIMIT 1;

-- name: ListChatLayerMessages :many
SELECT m.id, (CASE WHEN m.run_id IS NULL THEN m.kind ELSE 'run' END)::text AS kind, m.author_name, m.created_at, m.body,
       coalesce((SELECT string_agg(r.emoji || ' ' || r.n, ', ' ORDER BY r.n DESC, r.emoji)
                 FROM (SELECT x.emoji, count(*) AS n FROM message_reactions x WHERE x.message_id = m.id GROUP BY x.emoji) r), '')::text AS reactions,
       CASE WHEN m.kind = 'run' AND m.run_id IS NOT NULL AND NOT run_answer_kept_with_admins(m.run_id, '{}')
            THEN coalesce((SELECT a.markdown FROM answers a WHERE a.run_id = m.run_id), '')
            ELSE '' END::text AS answer
FROM messages m
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.state = 'sent' AND m.kind IN ('message', 'run')
  AND NOT m.refs ? 'started' AND NOT m.refs ? 'result'
  AND m.id IS DISTINCT FROM sqlc.narg('cause_id')::uuid AND m.created_at <= @before::timestamptz
ORDER BY m.created_at DESC, m.id DESC
LIMIT @most::int;

-- name: ListPrivateChatThreads :many
SELECT m.id, m.body, m.digest, latest.id AS run_id, latest.state, latest.step, COALESCE(m.refs #>> '{started,title}', '')::text AS title
FROM messages m
JOIN conversations c ON c.id = m.conversation_id AND c.visibility = 'private'
JOIN LATERAL (
  SELECT r.id, r.state,
    COALESCE((SELECT e.data ->> 'message' FROM run_events e
      WHERE e.run_id = r.id AND e.kind = 'step' AND r.state IN ('queued', 'running', 'canceling')
      ORDER BY e.seq DESC LIMIT 1), '')::text AS step
  FROM runs r WHERE r.thread_id = m.id
  ORDER BY r.created_at DESC, r.id DESC LIMIT 1
) latest ON true
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.state = 'sent'
  AND m.id IS DISTINCT FROM sqlc.narg('cause_id')::uuid AND m.created_at <= @before::timestamptz
ORDER BY m.created_at DESC, m.id DESC
LIMIT @most::int;

-- name: GetSiblingChat :one
SELECT h.subject_kind, (h.visibility = 'private')::boolean AS private, h.agent_id, s.id AS shared_id
FROM conversations h
LEFT JOIN conversations s ON s.visibility = 'shared' AND s.subject_kind = h.subject_kind
  AND coalesce(s.dashboard_id, s.observation_id, s.proposal_id, s.agent_id) = coalesce(h.dashboard_id, h.observation_id, h.proposal_id, h.agent_id)
WHERE h.id = @id::uuid;

-- name: ListOpenThreadDigests :many
SELECT m.id, m.body, m.digest
FROM messages m
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.state = 'sent' AND m.resolved_at IS NULL
  AND (m.last_reply_at IS NOT NULL OR m.digest IS NOT NULL)
  AND m.id IS DISTINCT FROM sqlc.narg('thread_id')::uuid AND m.created_at <= @before::timestamptz
ORDER BY m.created_at DESC, m.id DESC
LIMIT @most::int;

-- name: ListWakeDigests :many
SELECT m.id, m.body, m.digest, m.created_at
FROM messages m
WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND (m.kind = 'wake' OR (@run_now::boolean AND m.kind = 'system')) AND m.state = 'sent'
  AND m.id IS DISTINCT FROM sqlc.narg('thread_id')::uuid AND m.created_at <= @before::timestamptz
ORDER BY m.created_at DESC, m.id DESC
LIMIT @most::int;

-- name: ListTriggerWakeDigests :many
SELECT m.id, m.body, m.digest
FROM agent_trigger_firings f
JOIN messages m ON m.id = f.message_id
WHERE f.trigger_id = @trigger_id::uuid AND f.message_id IS NOT NULL AND f.fired_at <= @before::timestamptz
  AND m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.state = 'sent'
  AND m.id IS DISTINCT FROM sqlc.narg('thread_id')::uuid AND (m.created_at, m.id) < (@before::timestamptz, @before_id::uuid)
ORDER BY m.created_at DESC, m.id DESC
LIMIT @most::int;

-- name: GetTranscriptSubject :one
SELECT c.subject_kind, c.visibility, coalesce(c.dashboard_id, c.observation_id, c.proposal_id, c.agent_id) AS subject_id
FROM conversations c WHERE c.id = @id::uuid;

-- name: GetAgentNotebook :one
SELECT o.id, o.folder_id, f.admins_only
FROM agents a
JOIN live_observations o ON o.id = a.observation_id
JOIN folders f ON f.id = o.folder_id
WHERE a.id = @agent_id::uuid AND a.deleted_at IS NULL;

-- name: ListAgentNotes :many
SELECT b.id, b.kind, b.body, b.updated_at, coalesce(s.panel, b.body -> 'panel', '{}'::jsonb)::jsonb AS panel,
  coalesce(f.title, '')::text AS answer_title, coalesce(f.markdown, '')::text AS answer_markdown
FROM observation_blocks b
LEFT JOIN snapshots s ON s.id = b.snapshot_id
LEFT JOIN answers f ON b.kind = 'run' AND f.run_id = b.run_id
WHERE b.observation_id = @observation_id::uuid AND b.state = 'live'
  AND (b.kind <> 'run' OR (f.id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM observation_blocks t WHERE t.observation_id = b.observation_id AND t.run_id = b.run_id AND t.kind = 'text')))
  AND (b.run_id IS NULL OR NOT coalesce(run_answer_kept_with_admins(b.run_id, ARRAY[@observation_id::uuid]), false)
    OR EXISTS (SELECT 1 FROM live_observations o JOIN folders d ON d.id = o.folder_id WHERE o.id = b.observation_id AND d.admins_only))
ORDER BY b.updated_at DESC, b.position DESC;

-- name: GetAgentBookmark :one
SELECT a.seen_xid, a.seen_seq, a.owner_id FROM agents a WHERE a.id = @id::uuid;

-- name: GetConversationBookmark :one
SELECT c.seen_xid, c.seen_seq, (c.visibility = 'private')::boolean AS private, c.owner_id FROM conversations c WHERE c.id = @id::uuid;

-- name: MoveAgentBookmark :exec
UPDATE agents SET seen_xid = @seen_xid::xid8, seen_seq = @seen_seq::bigint
WHERE id = @id::uuid AND (seen_xid IS NULL OR (seen_xid, seen_seq) < (@seen_xid::xid8, @seen_seq::bigint));

-- name: MoveConversationBookmark :exec
UPDATE conversations SET seen_xid = @seen_xid::xid8, seen_seq = @seen_seq::bigint
WHERE id = @id::uuid AND (seen_xid IS NULL OR (seen_xid, seen_seq) < (@seen_xid::xid8, @seen_seq::bigint));
