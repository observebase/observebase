-- name: RunObservation :one
SELECT observation_id FROM runs WHERE id = @id;

-- name: ObservationRunIsAskedIn :one
SELECT c.observation_id::uuid FROM runs r
JOIN conversations c ON c.id = r.conversation_id
WHERE r.id = @run_id AND c.subject_kind = 'observation' AND c.observation_id IS NOT NULL;

-- name: ObservationHasActiveRun :one
SELECT EXISTS (
  SELECT 1 FROM runs r
  WHERE r.state IN ('queued', 'running', 'canceling')
    AND (EXISTS (SELECT 1 FROM run_outputs b WHERE b.run_id = r.id AND b.kind = 'block' AND b.ref_id = @observation_id)
      OR r.id = (SELECT run_id FROM live_observations observations WHERE id = @observation_id))
);

-- name: RunHasTextBlock :one
SELECT EXISTS (
  SELECT 1 FROM observation_blocks
  WHERE observation_id = @observation_id AND run_id = @run_id AND kind = 'text'
);

-- name: HeldAnswerEvidence :many
SELECT a.evidence
FROM answers a
JOIN observation_blocks b ON b.observation_id = a.observation_id AND (b.body ->> 'run_id')::uuid = a.answer_id
  AND b.kind = 'run' AND b.state = 'live' AND coalesce(b.body -> 'cites', '[]'::jsonb) IN ('[]'::jsonb, 'null'::jsonb)
WHERE a.observation_id = @observation_id
  AND NOT EXISTS (
    SELECT 1 FROM observation_blocks t
    WHERE t.observation_id = a.observation_id AND t.run_id = a.run_id AND t.kind = 'text'
  )
ORDER BY b.position;

-- name: RunBlockOfRun :one
SELECT * FROM observation_blocks
WHERE observation_id = @observation_id AND run_id = @run_id AND kind = 'run'
ORDER BY position
LIMIT 1;

-- name: ProposedRunBlocks :many
SELECT r.id AS run_id, o.folder_id, (b.state = 'live')::boolean AS kept
FROM observation_blocks b
JOIN live_observations o ON o.id = b.observation_id
JOIN runs r ON r.id = b.run_id AND r.requested_by_kind = b.created_by_kind AND r.requested_by_id = b.created_by_id
WHERE b.kind = 'run' AND b.run_id = ANY(@run_ids::uuid[]) AND r.observation_id IS DISTINCT FROM b.observation_id
  AND NOT EXISTS (SELECT 1 FROM answers f WHERE f.run_id = r.id AND f.observation_id = b.observation_id);

-- name: ChatObservations :many
SELECT chat.id AS chat_id, chat.requested_by_kind, chat.requested_by_id, o.id AS observation_id
FROM runs chat
JOIN conversations cv ON cv.id = chat.conversation_id AND cv.visibility = 'private'
JOIN runs turn ON turn.id = chat.id OR turn.conversation_id = chat.id
JOIN live_observations o ON o.run_id = turn.id
WHERE chat.conversation_id = chat.id AND chat.dashboard_id IS NULL AND NOT EXISTS (SELECT 1 FROM user_bookmarks x WHERE chat.requested_by_kind = 'user' AND x.run_id = chat.id AND x.user_id = chat.requested_by_id AND x.kind = 'archive')
  AND chat.id = coalesce(sqlc.narg('chat_id')::uuid, (
    SELECT r.conversation_id FROM live_observations so JOIN runs r ON r.id = so.run_id
    JOIN conversations rc ON rc.id = r.conversation_id AND rc.visibility = 'private'
    WHERE so.id = sqlc.narg('observation_id')::uuid))
LIMIT 2;
