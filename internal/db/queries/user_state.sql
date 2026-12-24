-- name: StarDashboard :one
WITH d AS (SELECT x.id FROM live_dashboards x WHERE x.id = @dashboard_id FOR KEY SHARE),
ins AS (
  INSERT INTO user_bookmarks (user_id, kind, dashboard_id)
  SELECT @user_id, 'star', d.id FROM d
  ON CONFLICT (dashboard_id, user_id, kind) WHERE dashboard_id IS NOT NULL DO NOTHING
)
SELECT EXISTS (SELECT 1 FROM d)::boolean AS found;

-- name: UnstarDashboard :exec
DELETE FROM user_bookmarks
WHERE kind = 'star' AND user_id = @user_id AND dashboard_id = @dashboard_id;

-- name: ListStars :many
SELECT d.id, d.title, d.folder_id, f.title AS folder_title, s.marked_at AS starred_at
FROM user_bookmarks s
JOIN live_dashboards d ON d.id = s.dashboard_id
JOIN folders f ON f.id = d.folder_id
WHERE s.kind = 'star' AND s.user_id = @user_id
  AND d.folder_id = ANY(@folders::uuid[])
ORDER BY s.marked_at DESC, d.id
LIMIT 200;

-- name: GetHomeDashboard :one
SELECT h.dashboard_id::uuid AS dashboard_id, h.marked_at AS set_at, d.title AS dashboard_title
FROM user_bookmarks h
JOIN live_dashboards d ON d.id = h.dashboard_id
WHERE h.kind = 'home' AND h.user_id = @user_id;

-- name: SetHomeDashboard :exec
INSERT INTO user_bookmarks (user_id, kind, dashboard_id) VALUES (@user_id, 'home', @dashboard_id)
ON CONFLICT (workspace_id, user_id) WHERE kind = 'home' DO UPDATE
SET dashboard_id = EXCLUDED.dashboard_id, marked_at = EXCLUDED.marked_at;

-- name: ClearHomeDashboard :one
DELETE FROM user_bookmarks WHERE kind = 'home' AND user_id = @user_id
RETURNING dashboard_id;

-- name: MarkInboxRead :exec
WITH moved AS (
  INSERT INTO user_inbox_cursors (user_id, read_xid, read_seq)
  VALUES (@user_id::uuid, @read_xid::xid8, @read_seq::bigint)
  ON CONFLICT (workspace_id, user_id) DO UPDATE
  SET read_xid = EXCLUDED.read_xid, read_seq = EXCLUDED.read_seq
  WHERE (user_inbox_cursors.read_xid, user_inbox_cursors.read_seq) < (EXCLUDED.read_xid, EXCLUDED.read_seq)
  RETURNING read_xid, read_seq
)
DELETE FROM user_inbox_items s
USING activity a, moved
WHERE s.user_id = @user_id::uuid AND NOT s.done AND a.seq = s.seq AND (a.xid, a.seq) <= (moved.read_xid, moved.read_seq);

-- name: SetInboxItemUnread :exec
INSERT INTO user_inbox_items (user_id, seq, unread, done)
VALUES (@user_id::uuid, @seq::bigint, @unread::boolean, false)
ON CONFLICT (workspace_id, user_id, seq) DO UPDATE
SET unread = EXCLUDED.unread, done = user_inbox_items.done AND NOT EXCLUDED.unread;

-- name: SetInboxItemDone :exec
INSERT INTO user_inbox_items (user_id, seq, unread, done)
VALUES (@user_id::uuid, @seq::bigint, false, true)
ON CONFLICT (workspace_id, user_id, seq) DO UPDATE SET unread = false, done = true;

-- name: ReopenInboxItem :exec
UPDATE user_inbox_items SET done = false
WHERE user_id = @user_id::uuid AND seq = @seq::bigint;

-- name: MarkThreadRead :execrows
INSERT INTO user_bookmarks (user_id, kind, message_id)
SELECT u.id, 'read', t.id
FROM users u, messages t
WHERE u.id = @user_id::uuid AND t.id = @thread_id::uuid AND t.thread_id IS NULL AND t.kind IN ('message', 'page')
ON CONFLICT (message_id, user_id, kind) WHERE message_id IS NOT NULL DO UPDATE SET marked_at = EXCLUDED.marked_at;

-- name: UnreadThreads :many
SELECT t.id
FROM messages t
WHERE t.id = ANY(@thread_ids::uuid[]) AND t.thread_id IS NULL AND t.kind IN ('message', 'page')
  AND EXISTS (
    SELECT 1 FROM messages m
    WHERE (m.id = t.id OR m.thread_id = t.id) AND m.kind IN ('message', 'run') AND m.state = 'sent'
      AND NOT (m.run_id IS NULL AND m.author_kind = @reader_kind::text AND m.author_id = @reader_id::uuid)
      AND m.created_at > greatest(
        coalesce((SELECT r.marked_at FROM user_bookmarks r
          WHERE r.kind = 'read' AND r.user_id = @reader_id::uuid AND r.message_id = t.id), '-infinity'::timestamptz),
        (SELECT u.threads_seen_since FROM users u WHERE u.id = @reader_id::uuid)
      )
  );

-- name: RecordRecentSearch :exec
INSERT INTO user_recent_searches (user_id, signal, datasource_uid, language, query, question, time_from, time_to, conversation_id)
VALUES (@user_id::uuid, @signal::text, @datasource_uid::text, @language::text, @query::text, @question::text,
  sqlc.narg('time_from')::timestamptz, sqlc.narg('time_to')::timestamptz,
  (SELECT c.id FROM conversations c WHERE c.id = sqlc.narg('conversation_id')::uuid FOR KEY SHARE))
ON CONFLICT (workspace_id, user_id, signal, datasource_uid, md5(query))
DO UPDATE SET language = EXCLUDED.language, query = EXCLUDED.query, question = EXCLUDED.question,
  time_from = EXCLUDED.time_from, time_to = EXCLUDED.time_to, conversation_id = EXCLUDED.conversation_id,
  created_at = EXCLUDED.created_at, updated_at = EXCLUDED.updated_at;

-- name: TrimRecentSearches :exec
DELETE FROM user_recent_searches
WHERE id IN (
  SELECT old.id FROM user_recent_searches old
  WHERE old.user_id = @user_id::uuid AND old.signal = @signal::text
  ORDER BY old.updated_at DESC, old.id DESC
  OFFSET @keep::int
);

-- name: ListRecentSearches :many
SELECT id, signal, datasource_uid, language, query, question, time_from, time_to, conversation_id, updated_at
FROM user_recent_searches
WHERE user_id = @user_id::uuid AND signal = @signal::text
ORDER BY updated_at DESC, id DESC
LIMIT @row_limit::int;

-- name: DeleteRecentSearch :execrows
DELETE FROM user_recent_searches
WHERE id = @id::uuid AND user_id = @user_id::uuid;

-- name: DeleteRecentSearches :exec
DELETE FROM user_recent_searches
WHERE user_id = @user_id::uuid;

-- name: GetUserPreferences :one
SELECT time_zone, model, effort FROM user_preferences WHERE user_id = @user_id::uuid;

-- name: SetUserPreferences :one
INSERT INTO user_preferences (user_id, time_zone, model, effort)
VALUES (@user_id::uuid, sqlc.narg('time_zone')::text, sqlc.narg('model')::text, sqlc.narg('effort')::text)
ON CONFLICT (workspace_id, user_id) DO UPDATE SET
  time_zone = CASE WHEN @sets_time_zone::boolean THEN EXCLUDED.time_zone ELSE user_preferences.time_zone END,
  model = CASE WHEN @sets_model::boolean THEN EXCLUDED.model ELSE user_preferences.model END,
  effort = CASE WHEN @sets_model::boolean THEN EXCLUDED.effort ELSE user_preferences.effort END
RETURNING time_zone, model, effort;
