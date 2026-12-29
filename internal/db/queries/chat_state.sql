-- name: ChatForState :one
SELECT v.id, v.visibility, v.dashboard_id, v.observation_id
FROM conversations v
WHERE v.id = @id AND (
  (v.visibility = 'private' AND CASE @reader_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @reader_id::uuid
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @reader_id::uuid AND NOT oa.builtin)
      ELSE false
    END)
  OR (v.visibility = 'shared'
    AND CASE v.subject_kind
      WHEN 'dashboard' THEN EXISTS (SELECT 1 FROM live_dashboards d WHERE d.id = v.dashboard_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      WHEN 'observation' THEN EXISTS (SELECT 1 FROM live_observations o WHERE o.id = v.observation_id AND o.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      WHEN 'proposal' THEN EXISTS (SELECT 1 FROM proposals p JOIN live_dashboards d ON d.id = p.dashboard_id WHERE p.id = v.proposal_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      WHEN 'agent' THEN EXISTS (SELECT 1 FROM agents a WHERE a.id = v.agent_id AND a.owner_id IS NOT NULL AND (@reader_admin::boolean OR (a.owner_kind = @reader_kind::text AND a.owner_id = @reader_id::uuid) OR EXISTS (SELECT 1 FROM live_observations ao WHERE ao.id = a.observation_id AND ao.folder_id = ANY(sqlc.arg('folders')::uuid[]))))
      ELSE false
    END
    AND (
      EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = v.id AND m.state = 'sent' AND m.author_kind = @reader_kind::text AND m.author_id = @reader_id::uuid)
      OR (@reader_kind::text = 'user' AND EXISTS (
        SELECT 1 FROM messages m CROSS JOIN LATERAL jsonb_array_elements(COALESCE(m.refs -> 'mentions', '[]'::jsonb)) AS e(mention)
        WHERE m.conversation_id = v.id AND m.state = 'sent' AND e.mention ->> 'kind' = 'user' AND e.mention ->> 'id' = @reader_id::text))
      OR EXISTS (SELECT 1 FROM runs t WHERE t.conversation_id = v.id AND t.requested_by_kind = @reader_kind::text AND t.requested_by_id = @reader_id::uuid))));

-- name: ChatStateOf :one
SELECT v.id,
  CASE WHEN v.visibility = 'private' THEN coalesce(v.pinned_at, pin.marked_at) ELSE pin.marked_at END::timestamptz AS pinned_at,
  CASE WHEN v.visibility = 'private' THEN coalesce(v.archived_at, archive.marked_at) ELSE archive.marked_at END::timestamptz AS archived_at,
  seen.marked_at::timestamptz AS read_at,
  (mute.id IS NOT NULL)::boolean AS muted
FROM conversations v
LEFT JOIN user_bookmarks pin ON pin.conversation_id = v.id AND pin.user_id = @reader_id::uuid AND pin.kind = 'pin'
LEFT JOIN user_bookmarks archive ON archive.conversation_id = v.id AND archive.user_id = @reader_id::uuid AND archive.kind = 'archive'
LEFT JOIN user_bookmarks seen ON seen.conversation_id = v.id AND seen.user_id = @reader_id::uuid AND seen.kind = 'read'
LEFT JOIN user_bookmarks mute ON mute.conversation_id = v.id AND mute.user_id = @reader_id::uuid AND mute.kind = 'mute'
WHERE v.id = @id;

-- name: SetChatPinForUser :exec
WITH pinned AS (
  INSERT INTO user_bookmarks (user_id, kind, conversation_id)
  SELECT @user_id::uuid, 'pin', @id::uuid WHERE @pinned::boolean
  ON CONFLICT (conversation_id, user_id, kind) WHERE conversation_id IS NOT NULL DO NOTHING
)
DELETE FROM user_bookmarks
WHERE NOT @pinned::boolean AND user_id = @user_id::uuid AND kind = 'pin' AND conversation_id = @id::uuid;

-- name: SetChatPinForAgent :exec
UPDATE conversations
SET pinned_at = CASE WHEN @pinned::boolean THEN coalesce(pinned_at, clock_timestamp()) ELSE NULL END
WHERE id = @id;

-- name: SetChatReadForUser :exec
WITH marked AS (
  SELECT @id::uuid AS id
  UNION
  SELECT feed.id FROM conversations v
  JOIN conversations feed ON feed.subject_kind = 'agent' AND feed.agent_id = v.agent_id AND feed.visibility = 'shared'
  WHERE v.id = @id::uuid AND v.subject_kind = 'agent' AND v.visibility = 'private'
), seen AS (
  INSERT INTO user_bookmarks (user_id, kind, conversation_id)
  SELECT @user_id::uuid, 'read', c.id FROM marked c WHERE @read::boolean
  ON CONFLICT (conversation_id, user_id, kind) WHERE conversation_id IS NOT NULL DO UPDATE SET marked_at = EXCLUDED.marked_at
)
DELETE FROM user_bookmarks
WHERE NOT @read::boolean AND user_id = @user_id::uuid AND kind = 'read' AND conversation_id IN (SELECT c.id FROM marked c);

-- name: SetChatMuteForUser :exec
WITH muted AS (
  INSERT INTO user_bookmarks (user_id, kind, conversation_id)
  SELECT @user_id::uuid, 'mute', @id::uuid WHERE @muted::boolean
  ON CONFLICT (conversation_id, user_id, kind) WHERE conversation_id IS NOT NULL DO NOTHING
)
DELETE FROM user_bookmarks
WHERE NOT @muted::boolean AND user_id = @user_id::uuid AND kind = 'mute' AND conversation_id = @id::uuid;

-- name: SetSharedChatArchiveForUser :exec
WITH archived AS (
  INSERT INTO user_bookmarks (user_id, kind, conversation_id)
  SELECT @user_id::uuid, 'archive', @id::uuid WHERE @archived::boolean
  ON CONFLICT (conversation_id, user_id, kind) WHERE conversation_id IS NOT NULL DO NOTHING
)
DELETE FROM user_bookmarks
WHERE NOT @archived::boolean AND user_id = @user_id::uuid AND kind = 'archive' AND conversation_id = @id::uuid;

-- name: UnarchiveChat :one
WITH chat AS (
  SELECT v.id, v.owner_kind, v.owner_id FROM conversations v
  WHERE v.id = @id AND v.visibility = 'private' AND CASE @owner_kind::text
      WHEN 'user' THEN v.owner_kind = 'user' AND v.owner_id = @owner_id
      WHEN 'service_account' THEN v.owner_kind = 'agent' AND v.owner_id = (SELECT oa.id FROM agents oa WHERE oa.service_account_id = @owner_id AND NOT oa.builtin)
      ELSE false
    END
), restored_for_agent AS (
  UPDATE conversations v SET archived_at = NULL
  FROM chat c
  WHERE v.id = c.id AND c.owner_kind = 'agent'
), restored_for_owner AS (
  DELETE FROM user_bookmarks p
  USING chat c
  WHERE c.owner_kind = 'user' AND p.conversation_id = c.id AND p.user_id = c.owner_id AND p.kind = 'archive'
), turns AS (
  DELETE FROM user_bookmarks p
  USING runs r, chat c
  WHERE r.conversation_id = c.id AND r.requested_by_kind = 'user' AND p.run_id = r.id AND p.user_id = r.requested_by_id AND p.kind = 'archive'
)
SELECT c.id FROM chat c;
