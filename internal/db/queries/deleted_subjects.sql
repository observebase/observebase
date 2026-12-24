-- name: DeleteSharedConversationsOfSubject :execrows
DELETE FROM conversations c
WHERE c.visibility = 'shared' AND (
  (c.subject_kind = @subject_kind::text AND COALESCE(c.dashboard_id, c.observation_id, c.proposal_id, c.agent_id) = @subject_id::uuid)
  OR (@subject_kind::text = 'dashboard' AND c.subject_kind = 'proposal'
    AND c.proposal_id IN (SELECT p.id FROM proposals p WHERE p.dashboard_id = @subject_id::uuid))
);

-- name: DeleteMessagesOfDeletedThreads :exec
WITH roots AS (
  SELECT m.id FROM messages m
  WHERE m.conversation_id = @conversation_id::uuid AND m.thread_id IS NULL AND m.refs #>> '{anchor,annotation_id}' IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM annotations a WHERE a.id = (m.refs #>> '{anchor,annotation_id}')::uuid)
), orphaned AS (
  SELECT m.id FROM messages m
  WHERE m.conversation_id = @conversation_id::uuid AND m.kind IN ('message', 'run') AND m.state = 'sent'
    AND (m.id IN (SELECT r.id FROM roots r) OR m.thread_id IN (SELECT r.id FROM roots r))
)
DELETE FROM messages m USING orphaned o WHERE m.id = o.id;
