-- name: ListInbox :many
SELECT sqlc.embed(a),
       coalesce(n.reason, '')::text AS reason,
       coalesce(st.unread, ic.user_id IS NULL OR (a.xid, a.seq) > (ic.read_xid, ic.read_seq))::boolean AS unread,
       coalesce(st.done, false)::boolean AS done
FROM activity a
CROSS JOIN LATERAL (SELECT inbox_reason(a, @reader_id::uuid, @editable::uuid[], @repair_prefix::text) AS reason OFFSET 0) n
LEFT JOIN user_inbox_cursors ic ON ic.user_id = @reader_id::uuid
LEFT JOIN user_inbox_items st ON st.user_id = @reader_id::uuid AND st.seq = a.seq
WHERE NOT inbox_superseded(a, @reader_id::uuid)
  AND (a.type NOT IN ('thread.mentioned', 'thread.replied') OR a.data->>'message_id' IS NULL
    OR EXISTS (SELECT 1 FROM messages m WHERE m.id = (a.data->>'message_id')::uuid AND m.kind IN ('message', 'run') AND m.state = 'sent'))
  AND a.xid < log_position(pg_snapshot_xmin(pg_current_snapshot()))
  AND a.created_at >= now() - interval '30 days'
  AND (a.folder_id = ANY(@folders::uuid[])
    OR (a.folder_id IS NULL AND (@admin::boolean OR (a.actor_kind = @reader_kind::text AND a.actor_id = @reader_id::uuid))))
  AND (@everything::boolean OR a.type IN ('proposal.opened', 'observation.block_added', 'observation.change_suggested', 'thread.mentioned', 'thread.replied', 'run.failed', 'run.succeeded', 'proposal.merged', 'proposal.discarded', 'access_request.opened', 'datasource_access.requested', 'custom_agent.woke', 'custom_agent.wake_refused', 'custom_agent.found', 'run.input_requested'))
  AND (CASE WHEN @everything::boolean
         THEN n.reason IS NOT NULL OR NOT (a.actor_kind = @reader_kind::text AND a.actor_id = @reader_id::uuid)
         ELSE n.reason = ANY(@reasons::text[])
       END)
  AND coalesce(st.done, false) = @done::boolean
  AND (NOT @unread_only::boolean OR coalesce(st.unread, ic.user_id IS NULL OR (a.xid, a.seq) > (ic.read_xid, ic.read_seq)))
  AND (NOT @has_cursor::boolean OR (a.xid, a.seq) < (@cursor_xid::xid8, @cursor_seq::bigint))
ORDER BY a.xid DESC, a.seq DESC
LIMIT @row_limit;

-- name: InboxUnreadCount :one
SELECT count(*)::int
FROM (
  SELECT 1
  FROM activity a
  CROSS JOIN LATERAL (SELECT inbox_reason(a, @reader_id::uuid, @editable::uuid[], @repair_prefix::text) AS reason) n
  LEFT JOIN user_inbox_cursors ic ON ic.user_id = @reader_id::uuid
  LEFT JOIN user_inbox_items st ON st.user_id = @reader_id::uuid AND st.seq = a.seq
  WHERE NOT inbox_superseded(a, @reader_id::uuid)
    AND (a.type NOT IN ('thread.mentioned', 'thread.replied') OR a.data->>'message_id' IS NULL
      OR EXISTS (SELECT 1 FROM messages m WHERE m.id = (a.data->>'message_id')::uuid AND m.kind IN ('message', 'run') AND m.state = 'sent'))
    AND a.xid < log_position(pg_snapshot_xmin(pg_current_snapshot()))
    AND a.created_at >= now() - interval '30 days'
    AND (a.folder_id = ANY(@folders::uuid[])
      OR (a.folder_id IS NULL AND (@admin::boolean OR (a.actor_kind = @reader_kind::text AND a.actor_id = @reader_id::uuid))))
    AND a.type IN ('proposal.opened', 'observation.block_added', 'observation.change_suggested', 'thread.mentioned', 'thread.replied', 'run.failed', 'run.succeeded', 'proposal.merged', 'proposal.discarded', 'access_request.opened', 'datasource_access.requested', 'custom_agent.woke', 'custom_agent.wake_refused', 'custom_agent.found', 'run.input_requested')
    AND n.reason IS NOT NULL
    AND NOT coalesce(st.done, false)
    AND coalesce(st.unread, ic.user_id IS NULL OR (a.xid, a.seq) > (ic.read_xid, ic.read_seq))
  LIMIT 101
) unread;

-- name: InboxObjectTitles :many
SELECT 'dashboard'::text AS kind, d.id AS id, d.title AS title FROM live_dashboards d
WHERE d.id = ANY(@dashboard_ids::uuid[]) AND (@reads_private::boolean OR d.folder_id = ANY(@folders::uuid[]))
UNION ALL
SELECT 'observation', o.id, o.title FROM live_observations o
WHERE o.id = ANY(@observation_ids::uuid[]) AND (@reads_private::boolean OR o.folder_id = ANY(@folders::uuid[]))
UNION ALL
SELECT 'proposal', p.id, p.title FROM proposals p JOIN live_dashboards d ON d.id = p.dashboard_id
WHERE p.id = ANY(@proposal_ids::uuid[]) AND (@reads_private::boolean OR d.folder_id = ANY(@folders::uuid[]))
UNION ALL
SELECT 'proposal', p.id, p.title FROM proposals p
WHERE p.id = ANY(@proposal_ids::uuid[]) AND p.subject_kind = 'knowledge' AND (@reads_private::boolean OR general_folder_id() = ANY(@folders::uuid[]));

-- name: InboxThreadTexts :many
SELECT m.id, m.body, q.body AS question, a.markdown AS answer
FROM messages m
JOIN conversations c ON c.id = m.conversation_id
LEFT JOIN messages root ON root.id = coalesce(m.thread_id, m.id)
LEFT JOIN runs r ON r.id = m.run_id
LEFT JOIN answers a ON a.run_id = r.id AND m.body = 'Answered.'
LEFT JOIN messages q ON q.id = run_thread_message_id(r.input) AND q.conversation_id = m.conversation_id
  AND (q.thread_id IS NOT DISTINCT FROM m.thread_id OR q.id = m.thread_id OR q.thread_id = m.id)
WHERE m.id = ANY(@ids::uuid[])
  AND m.kind IN ('message', 'run') AND m.state = 'sent'
  AND (m.thread_id IS NOT NULL OR (m.kind = 'message' AND c.visibility = 'shared' AND c.subject_kind <> 'agent'
    AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL)))
  AND (@reads_private::boolean OR (c.visibility = 'shared'
    AND coalesce(root.refs #>> '{anchor,kind}', '') <> 'answer' AND root.refs #> '{anchor,finding_id}' IS NULL
    AND coalesce(
    (SELECT d.folder_id FROM live_dashboards d WHERE d.id = c.dashboard_id),
    (SELECT o.folder_id FROM live_observations o WHERE o.id = c.observation_id),
    (SELECT d.folder_id FROM proposals p JOIN live_dashboards d ON d.id = p.dashboard_id WHERE p.id = c.proposal_id),
    (SELECT f.id FROM folders f WHERE f.general AND c.subject_kind = 'home')
  ) = ANY(@folders::uuid[])));

-- name: InboxPlaces :many
SELECT m.id, m.conversation_id, m.id AS thread_id
FROM messages m
JOIN conversations c ON c.id = m.conversation_id
WHERE m.id = ANY(@thread_ids::uuid[]) AND m.thread_id IS NULL AND m.kind IN ('message', 'page')
  AND c.visibility = 'shared' AND c.subject_kind <> 'agent'
  AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL)
UNION ALL
SELECT r.id, r.conversation_id, r.thread_id
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
WHERE r.id = ANY(@run_ids::uuid[])
  AND (c.visibility = 'shared' OR (c.owner_kind = 'user' AND c.owner_id = @reader_id::uuid));

-- name: InboxRunTexts :many
SELECT r.id, coalesce(r.error, '')::text AS error, run_prompt(r.input, r.message_id)::text AS prompt, r.dashboard_id, r.subject_observation_id, r.observation_id,
  run_thread_message_id(r.input)::uuid AS thread_message_id, run_trigger(r.id, r.origin)::text AS trigger
FROM runs r WHERE r.id = ANY(@ids::uuid[]);

-- name: InboxAgentQuestions :many
SELECT q.run_id, m.body
FROM run_questions q
JOIN messages m ON m.id = q.message_id AND m.state = 'sent'
JOIN conversations c ON c.id = m.conversation_id
LEFT JOIN messages root ON root.id = coalesce(m.thread_id, m.id)
WHERE q.run_id = ANY(@run_ids::uuid[]) AND q.state = 'open'
  AND ((c.visibility = 'private' AND c.owner_kind = 'user' AND c.owner_id = @reader_id::uuid)
    OR (c.visibility = 'shared' AND (@reads_private::boolean OR (
      coalesce(root.refs #>> '{anchor,kind}', '') <> 'answer' AND root.refs #> '{anchor,finding_id}' IS NULL
      AND coalesce(
        (SELECT d.folder_id FROM live_dashboards d WHERE d.id = c.dashboard_id),
        (SELECT o.folder_id FROM live_observations o WHERE o.id = c.observation_id),
        (SELECT d.folder_id FROM proposals p JOIN live_dashboards d ON d.id = p.dashboard_id WHERE p.id = c.proposal_id),
        (SELECT f.id FROM folders f WHERE f.general AND c.subject_kind = 'home')
      ) = ANY(@folders::uuid[])))));

-- name: InboxProposalCloseReasons :many
SELECT p.id, p.close_reason::text AS close_reason FROM proposals p WHERE p.id = ANY(@ids::uuid[]) AND p.close_reason IS NOT NULL;

-- name: InboxAccessRequestNotes :many
SELECT r.id, r.note FROM access_requests r WHERE r.id = ANY(@ids::uuid[]);
