-- name: ChatReadableBy :one
SELECT EXISTS (
  SELECT 1 FROM conversations c
  LEFT JOIN agents oa ON c.owner_kind = 'agent' AND oa.id = c.owner_id AND NOT oa.builtin AND oa.service_account_id IS NOT NULL
  WHERE c.id = @chat_id AND c.visibility = 'private' AND (c.owner_kind = 'user' OR oa.id IS NOT NULL)
    AND (c.agent_id IS NOT NULL AND c.owner_kind = 'user' AND c.owner_id = @user_id
      OR c.archived_at IS NULL
        AND NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = c.id AND ab.user_id = c.owner_id AND ab.kind = 'archive'))
    AND (@reads_all::bool OR (c.owner_kind = 'user' AND c.owner_id = @user_id))
)::bool;

-- name: PinnableEvidence :one
SELECT EXISTS (
  SELECT 1 FROM runs r
  JOIN conversations c ON c.id = r.conversation_id
  JOIN answers f ON f.run_id = r.id
  WHERE r.id = @agent_request_id AND c.id = @chat_id
    AND (c.agent_id IS NOT NULL
      OR NOT EXISTS (SELECT 1 FROM user_bookmarks ab WHERE ab.conversation_id = c.id AND ab.user_id = c.owner_id AND ab.kind = 'archive'))
    AND (sqlc.narg('thread_id')::uuid IS NULL OR r.thread_id = sqlc.narg('thread_id')::uuid OR r.id = sqlc.narg('thread_id')::uuid)
    AND c.visibility = 'private' AND c.owner_kind = 'user' AND c.owner_id = @user_id
    AND r.requested_by_kind = 'user' AND r.requested_by_id = @user_id
    AND EXISTS (SELECT 1 FROM jsonb_array_elements(f.evidence) e WHERE e->>'id' = @evidence_id::text)
)::bool;

-- name: PinnableDashboardVersion :one
SELECT d.title
FROM dashboard_versions v
JOIN live_dashboards d ON d.id = v.dashboard_id
WHERE v.dashboard_id = @dashboard_id AND v.version = @version
  AND v.author_kind = 'user' AND v.author_id = @user_id
  AND d.folder_id = ANY(@folders::uuid[])
FOR KEY SHARE OF v;

-- name: PinnableObservationBlock :one
SELECT o.title
FROM observation_blocks b
JOIN live_observations o ON o.id = b.observation_id
WHERE b.id = @block_id AND b.observation_id = @observation_id AND b.kind = 'panel'
  AND b.created_by_kind = 'user' AND b.created_by_id = @user_id
  AND o.folder_id = ANY(@folders::uuid[])
FOR KEY SHARE OF b;

-- name: InsertPlacementPin :one
WITH next AS (
  UPDATE runs SET last_output_seq = last_output_seq + 1
  WHERE id = @run_id
  RETURNING id, last_output_seq
)
INSERT INTO run_outputs (run_id, seq, kind, ref_kind, ref_id, ref_version, body, placed_by_id)
SELECT n.id, n.last_output_seq, 'placement', @ref_kind::text, @ref_id::uuid, sqlc.narg('ref_version')::integer,
  jsonb_strip_nulls(jsonb_build_object('pin_id', gen_random_uuid(), 'evidence_id', @evidence_id::text, 'block_id', sqlc.narg('block_id')::uuid)), @placed_by_id::uuid
FROM next n
RETURNING (body ->> 'pin_id')::uuid AS id, created_at AS pinned_at;

-- name: ListChatPins :many
SELECT (o.body ->> 'pin_id')::uuid AS id, o.run_id, (o.body ->> 'evidence_id')::text AS evidence_id,
  (CASE WHEN o.ref_kind = 'dashboard' THEN o.ref_id END)::uuid AS dashboard_id,
  o.ref_version AS dashboard_version,
  (CASE WHEN o.ref_kind = 'observation' THEN o.ref_id END)::uuid AS observation_id,
  (o.body ->> 'block_id')::uuid AS block_id,
  o.placed_by_id AS pinned_by_id, u.name AS pinned_by_name, o.created_at AS pinned_at,
  coalesce(d.title, ob.title)::text AS target_title
FROM run_outputs o
JOIN runs r ON r.id = o.run_id
JOIN conversations cv ON cv.id = r.conversation_id AND cv.visibility = 'private'
JOIN users u ON u.id = o.placed_by_id
LEFT JOIN live_dashboards d ON o.ref_kind = 'dashboard' AND d.id = o.ref_id AND d.folder_id = ANY(@folders::uuid[])
LEFT JOIN live_observations ob ON o.ref_kind = 'observation' AND ob.id = o.ref_id AND ob.folder_id = ANY(@folders::uuid[])
LEFT JOIN observation_blocks b ON b.id = (o.body ->> 'block_id')::uuid
WHERE o.kind = 'placement' AND r.conversation_id = @chat_id
  AND (sqlc.narg('thread_id')::uuid IS NULL OR r.thread_id = sqlc.narg('thread_id')::uuid OR r.id = sqlc.narg('thread_id')::uuid)
  AND (
    d.id IS NOT NULL
    OR (ob.id IS NOT NULL AND b.id IS NOT NULL AND b.observation_id = ob.id AND (b.state = 'live' OR (b.created_by_kind = 'user' AND b.created_by_id = @user_id) OR ob.folder_id = ANY(@editable::uuid[])))
  )
ORDER BY o.created_at, o.run_id, o.seq
LIMIT @row_limit;
