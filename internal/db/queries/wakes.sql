-- name: AddAgentConversation :exec
INSERT INTO conversations (subject_kind, agent_id, visibility, responder_id)
VALUES ('agent', @agent_id::uuid, 'shared', @agent_id::uuid)
ON CONFLICT (subject_kind, (COALESCE(dashboard_id, observation_id, proposal_id, agent_id)))
  WHERE visibility = 'shared' AND COALESCE(dashboard_id, observation_id, proposal_id, agent_id) IS NOT NULL DO NOTHING;

-- name: GetAgentConversation :one
SELECT c.id FROM conversations c WHERE c.subject_kind = 'agent' AND c.agent_id = @agent_id::uuid AND c.visibility = 'shared';

-- name: CustomAgentChatIDs :many
SELECT c.agent_id::uuid AS agent_id, c.id FROM conversations c
WHERE c.subject_kind = 'agent' AND c.visibility = 'shared' AND c.agent_id = ANY(@agent_ids::uuid[]);

-- name: InsertRunPost :exec
INSERT INTO messages (id, conversation_id, kind, state, author_kind, author_id, author_name, body, refs)
VALUES (@id::uuid, @conversation_id::uuid, @kind::text, 'sent', @author_kind::text, @author_id::uuid, @author_name::text, @body::text, @refs::jsonb);

-- name: TouchConversation :exec
UPDATE conversations SET last_message_at = greatest(last_message_at, clock_timestamp()) WHERE id = @id::uuid;

-- name: LinkFiringToItsMessage :exec
WITH firing AS (
  UPDATE agent_trigger_firings SET message_id = @message_id::uuid WHERE id = @firing_id::uuid RETURNING id
)
UPDATE messages m SET refs = jsonb_set(m.refs, '{wake,firing_id}', to_jsonb(@firing_id::uuid))
WHERE m.id = @message_id::uuid AND m.kind = 'wake' AND m.refs ? 'wake' AND EXISTS (SELECT 1 FROM firing);

-- name: RunReportedFinding :one
SELECT f.title FROM answers f
WHERE f.run_id = @run_id::uuid AND f.no_incident IS NOT TRUE
ORDER BY f.created_at DESC, f.id DESC
LIMIT 1;

-- name: ListCustomAgentRunThreads :many
WITH chat AS (
  SELECT c.id, a.observation_id FROM conversations c JOIN agents a ON a.id = c.agent_id
  WHERE c.subject_kind = 'agent' AND c.agent_id = @agent_id::uuid AND c.visibility = 'shared'
), items AS (
  SELECT m.id, m.created_at AS at, 'thread'::text AS item_kind, m.kind AS root_kind, m.body AS text, m.author_name,
         coalesce(m.refs #>> '{wake,trigger_id}', '')::text AS trigger_id, coalesce(m.refs #>> '{wake,trigger_kind}', '')::text AS trigger_kind,
         ''::text AS reason, r.id AS run_id, coalesce(r.state, '')::text AS run_state,
         coalesce(f.title, '')::text AS finding_title, (f.title IS NOT NULL)::boolean AS has_finding, coalesce(f.no_incident, false)::boolean AS no_incident,
         (SELECT count(*) FROM messages x WHERE x.thread_id = m.id AND x.state = 'sent')::int AS replies,
         coalesce((SELECT x.body FROM messages x
           WHERE r.state = 'input_required' AND x.thread_id = m.id AND x.state = 'sent' AND x.author_kind = 'agent'
           ORDER BY x.created_at DESC, x.id DESC LIMIT 1), '')::text AS question
  FROM messages m
  JOIN chat ON m.conversation_id = chat.id
  LEFT JOIN LATERAL (
    SELECT r.id, r.state FROM runs r
    WHERE r.message_id = m.id
      AND ((r.requested_by_kind = @caller_kind AND r.requested_by_id = @caller_id) OR @caller_admin::boolean
        OR NOT run_answer_kept_with_admins(r.id, '{}'))
    ORDER BY r.created_at DESC, r.id DESC LIMIT 1
  ) r ON true
  LEFT JOIN answers f ON f.run_id = r.id AND f.observation_id = chat.observation_id
  WHERE sqlc.narg('show')::text IS DISTINCT FROM 'not_woken'
    AND m.thread_id IS NULL AND m.kind IN ('wake', 'system') AND m.state = 'sent'
  UNION ALL
  SELECT f.id, f.fired_at, 'not_woken', 'wake', coalesce(nullif(f.summary, ''), f.reason, '')::text, '', f.trigger_id::text, f.trigger_kind, coalesce(f.reason, '')::text,
         NULL::uuid, '', '', false, false, 0, ''
  FROM agent_trigger_firings f
  WHERE (sqlc.narg('show')::text IS NULL OR sqlc.narg('show')::text = 'not_woken')
    AND f.agent_id = @agent_id::uuid AND f.outcome <> 'woke'
)
SELECT i.id, i.at, i.item_kind, i.root_kind, i.text, i.author_name, i.trigger_id, i.trigger_kind, i.reason,
       i.run_id, i.run_state, i.finding_title, i.has_finding, i.no_incident, i.replies, i.question
FROM items i
WHERE (sqlc.narg('show')::text IS NULL OR sqlc.narg('show')::text = 'not_woken'
    OR (sqlc.narg('show')::text = 'findings' AND i.has_finding AND NOT i.no_incident)
    OR (sqlc.narg('show')::text = 'quiet' AND i.run_state = 'succeeded' AND (NOT i.has_finding OR i.no_incident)))
  AND (sqlc.narg('cursor_at')::timestamptz IS NULL OR (i.at, i.id) < (sqlc.narg('cursor_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY i.at DESC, i.id DESC
LIMIT @row_limit::int;
