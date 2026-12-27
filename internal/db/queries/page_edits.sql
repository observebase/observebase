-- name: RunWasAskedOnThePageOf :one
SELECT EXISTS (
  SELECT 1 FROM runs r
  JOIN messages m ON m.id = r.message_id AND m.kind = 'message' AND m.author_kind = 'user' AND m.author_id = r.requested_by_id
  JOIN conversations c ON c.id = m.conversation_id AND c.visibility = 'shared' AND c.observation_id = r.subject_observation_id
  JOIN observation_blocks b ON b.observation_id = c.observation_id AND b.id = @block_id AND b.state = 'live'
  WHERE r.id = @run_id AND r.requested_by_kind = 'user' AND r.origin IN ('user', 'mention') AND r.input ->> 'origin' IN ('web', 'cli')
    AND (r.input #> '{scope,agent}' IS NULL OR r.input #>> '{scope,agent,asked}' = 'true')
    AND NOT EXISTS (SELECT 1 FROM messages a WHERE a.id IN (m.id, m.thread_id)
      AND coalesce(a.refs -> 'anchor', '{}') <> '{}'
      AND (a.refs #>> '{anchor,kind}' IS DISTINCT FROM 'answer' OR a.refs #>> '{anchor,block_id}' IS NOT NULL))
)::boolean;
