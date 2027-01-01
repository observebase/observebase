-- name: CreateObservation :one
INSERT INTO observations (folder_id, title, time_from, time_to, created_by_kind, created_by_id, created_by_name, origin, origin_client, run_id)
VALUES (@folder_id, @title, sqlc.narg('time_from')::timestamptz, sqlc.narg('time_to')::timestamptz,
  @created_by_kind, @created_by_id, @created_by_name, sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, sqlc.narg('run_id')::uuid)
RETURNING *;

-- name: ObservationByID :one
SELECT * FROM observations WHERE id = @id AND observations.deleted_at IS NULL;

-- name: FoldersOfObservations :many
SELECT id, folder_id FROM observations WHERE id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- name: ObservationIsAdminsOnly :one
SELECT f.admins_only FROM observations o JOIN folders f ON f.id = o.folder_id WHERE o.id = @id;

-- name: LockObservation :one
SELECT * FROM observations WHERE id = @id AND observations.deleted_at IS NULL FOR UPDATE;

-- name: ListObservations :many
SELECT * FROM observations
WHERE observations.deleted_at IS NULL AND folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder_id')::uuid IS NULL OR folder_id = sqlc.narg('folder_id')::uuid)
  AND (sqlc.narg('state')::text IS NULL OR state = sqlc.narg('state')::text)
  AND (sqlc.narg('title_query')::text IS NULL OR title ILIKE '%' || sqlc.narg('title_query')::text || '%')
  AND (sqlc.narg('created_by_id')::uuid IS NULL
    OR (created_by_kind = sqlc.narg('created_by_kind')::text AND created_by_id = sqlc.narg('created_by_id')::uuid))
  AND (@include_agents::boolean OR NOT EXISTS (SELECT 1 FROM agents a WHERE a.observation_id = observations.id AND a.deleted_at IS NULL))
  AND (sqlc.narg('cursor_updated_at')::timestamptz IS NULL
    OR (updated_at, id) < (sqlc.narg('cursor_updated_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY
  (CASE WHEN @sort::text = 'title' AND NOT @descending::boolean THEN lower(title) END) ASC,
  (CASE WHEN @sort::text = 'title' AND @descending::boolean THEN lower(title) END) DESC,
  (CASE WHEN @sort::text = 'created' AND NOT @descending::boolean THEN created_at END) ASC,
  (CASE WHEN @sort::text = 'created' AND @descending::boolean THEN created_at END) DESC,
  (CASE WHEN @sort::text = 'updated' AND NOT @descending::boolean THEN updated_at END) ASC,
  (CASE WHEN @sort::text = 'updated' AND @descending::boolean THEN updated_at END) DESC,
  (CASE WHEN NOT @descending::boolean THEN id END) ASC,
  (CASE WHEN @descending::boolean THEN id END) DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountObservations :one
SELECT count(*)::integer FROM live_observations observations
WHERE folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder_id')::uuid IS NULL OR folder_id = sqlc.narg('folder_id')::uuid)
  AND (sqlc.narg('state')::text IS NULL OR state = sqlc.narg('state')::text)
  AND (sqlc.narg('title_query')::text IS NULL OR title ILIKE '%' || sqlc.narg('title_query')::text || '%')
  AND (sqlc.narg('created_by_id')::uuid IS NULL
    OR (created_by_kind = sqlc.narg('created_by_kind')::text AND created_by_id = sqlc.narg('created_by_id')::uuid))
  AND (@include_agents::boolean OR NOT EXISTS (SELECT 1 FROM agents a WHERE a.observation_id = observations.id AND a.deleted_at IS NULL));

-- name: TrashObservation :execrows
UPDATE observations
SET deleted_at = clock_timestamp(), deleted_by_kind = @deleted_by_kind::text, deleted_by_id = @deleted_by_id::uuid, deleted_by_name = @deleted_by_name::text
WHERE id = @id AND deleted_at IS NULL;

-- name: TrashedObservation :one
SELECT * FROM observations WHERE id = @id AND deleted_at IS NOT NULL;

-- name: LockTrashedObservation :one
SELECT * FROM observations WHERE id = @id AND deleted_at IS NOT NULL FOR UPDATE;

-- name: RestoreObservation :execrows
UPDATE observations SET deleted_at = NULL, deleted_by_kind = NULL, deleted_by_id = NULL, deleted_by_name = NULL
WHERE id = @id AND deleted_at IS NOT NULL;

-- name: ExpiredTrashedObservations :many
SELECT id FROM observations WHERE deleted_at < @cutoff::timestamptz ORDER BY deleted_at, id LIMIT @row_limit;

-- name: DeleteObservation :execrows
DELETE FROM observations WHERE id = @id;

-- name: UpdateObservation :one
UPDATE observations
SET title = @title, time_from = sqlc.narg('time_from')::timestamptz, time_to = sqlc.narg('time_to')::timestamptz, updated_at = clock_timestamp()
WHERE id = @id
RETURNING *;

-- name: MoveObservation :one
UPDATE observations SET folder_id = @folder_id, updated_at = clock_timestamp() WHERE id = @id RETURNING *;

-- name: ResolveObservation :one
UPDATE observations
SET state = 'resolved', summary = @summary, resolved_at = clock_timestamp(), updated_at = clock_timestamp()
WHERE id = @id AND state = ANY(@from_states::text[])
RETURNING *;

-- name: ReopenObservation :one
UPDATE observations
SET state = 'open', resolved_at = NULL, updated_at = clock_timestamp()
WHERE id = @id AND state = ANY(@from_states::text[])
RETURNING *;

-- name: TouchObservation :exec
UPDATE observations SET updated_at = clock_timestamp() WHERE id = @id;

-- name: ObservationThread :one
SELECT m.id FROM conversations c
JOIN messages m ON m.workspace_id = c.workspace_id AND m.conversation_id = c.id AND m.kind = 'page'
WHERE c.observation_id = @observation_id AND c.visibility = 'shared';

-- name: ObservationChat :one
SELECT c.id FROM conversations c
WHERE c.observation_id = @observation_id AND c.visibility = 'shared';

-- name: ObservationThreads :many
SELECT c.observation_id, m.id FROM conversations c
JOIN messages m ON m.workspace_id = c.workspace_id AND m.conversation_id = c.id AND m.kind = 'page'
WHERE c.observation_id = ANY(@observation_ids::uuid[]) AND c.visibility = 'shared';

-- name: BlocksOfObservation :many
SELECT * FROM observation_blocks WHERE observation_id = @observation_id ORDER BY position;

-- name: BlockByID :one
SELECT * FROM observation_blocks WHERE id = @id;

-- name: CountBlocks :one
SELECT count(*)::integer AS total, (count(*) FILTER (WHERE kind IN ('panel', 'snapshot')))::integer AS panels
FROM observation_blocks
WHERE observation_id = @observation_id;

-- name: InsertBlock :one
INSERT INTO observation_blocks (observation_id, kind, state, position, width, height, body, snapshot_id, run_id,
  created_by_kind, created_by_id, created_by_name, origin, origin_client, agent_text)
VALUES (@observation_id, @kind, @state, @position, @width, sqlc.narg('height')::integer, @body::jsonb, sqlc.narg('snapshot_id')::uuid, sqlc.narg('run_id')::uuid,
  @created_by_kind, @created_by_id, @created_by_name, sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, @agent_text)
RETURNING *;

-- name: ShiftBlocks :exec
UPDATE observation_blocks
SET position = position + @delta::integer
WHERE observation_id = @observation_id
  AND position BETWEEN @from_position::integer AND @to_position::integer
  AND id IS DISTINCT FROM sqlc.narg('except_id')::uuid;

-- name: UpdateBlock :one
UPDATE observation_blocks
SET body = @body::jsonb, width = @width, height = sqlc.narg('height')::integer, position = @position, version = version + 1, updated_at = clock_timestamp(),
  agent_text = agent_text OR @agent_text::boolean
WHERE id = @id AND version = @version AND state = ANY(@from_states::text[])
RETURNING *;

-- name: ArrangeBlocks :exec
WITH arranged AS (
  SELECT unnest(@ids::uuid[]) AS id, unnest(@positions::integer[]) AS position,
    unnest(@widths::text[]) AS width, unnest(@heights::integer[]) AS height
)
UPDATE observation_blocks AS b
SET position = arranged.position, width = arranged.width, height = NULLIF(arranged.height, 0)
FROM arranged
WHERE b.id = arranged.id AND b.observation_id = @observation_id;

-- name: KeepBlock :one
UPDATE observation_blocks
SET state = 'live', version = version + 1, updated_at = clock_timestamp()
WHERE id = @id AND version = @version AND state = ANY(@from_states::text[])
RETURNING *;

-- name: DeleteBlock :execrows
DELETE FROM observation_blocks
WHERE id = @id AND state = ANY(@from_states::text[])
  AND (sqlc.narg('version')::integer IS NULL OR version = sqlc.narg('version')::integer);

-- name: InsertSnapshot :one
INSERT INTO snapshots (observation_id, panel, query, frames, user_scoped, time_from, time_to,
  created_by_kind, created_by_id, created_by_name, origin, origin_client, run_id, datasource_uids)
VALUES (@observation_id, @panel::jsonb, @query::jsonb, @frames::jsonb, @user_scoped, @time_from, @time_to,
  @created_by_kind, @created_by_id, @created_by_name, sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, sqlc.narg('run_id')::uuid,
  @datasource_uids::text[])
RETURNING *;

-- name: SnapshotByID :one
SELECT * FROM snapshots WHERE id = @id;

-- name: BlocksOfSnapshot :many
SELECT * FROM observation_blocks WHERE snapshot_id = @snapshot_id;

-- name: AddBlockVersion :exec
INSERT INTO observation_block_versions (observation_id, block_id, version, kind, state, body, position, width, height, snapshot_id, run_id, agent_text, removed,
  author_kind, author_id, author_name, origin, origin_client, edited_by_run, created_at)
SELECT b.observation_id, b.id, b.version + (CASE WHEN sqlc.narg('removed_from')::integer IS NULL THEN 0 ELSE 1 END), b.kind, b.state, b.body, coalesce(sqlc.narg('removed_from')::integer, b.position), b.width, b.height, b.snapshot_id, b.run_id, b.agent_text, sqlc.narg('removed_from')::integer IS NOT NULL,
  @author_kind::text, @author_id::uuid, @author_name::text, sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, sqlc.narg('edited_by_run')::uuid,
  coalesce(nullif(current_setting('observebase.versions_saved_at', true), ''), set_config('observebase.versions_saved_at', clock_timestamp()::text, true))::timestamptz
FROM observation_blocks b
WHERE b.id = @block_id;

-- name: ExtendBlockVersion :execrows
UPDATE observation_block_versions v
SET body = b.body, agent_text = b.agent_text
FROM observation_blocks b
WHERE b.id = @block_id AND v.block_id = b.id
  AND v.version = (SELECT max(latest.version) FROM observation_block_versions latest WHERE latest.block_id = b.id)
  AND v.created_at > now() - interval '5 minutes'
  AND v.author_kind = @author_kind AND v.author_id = @author_id
  AND v.origin IS NOT DISTINCT FROM sqlc.narg('origin')::text AND v.origin_client IS NOT DISTINCT FROM sqlc.narg('origin_client')::text
  AND v.edited_by_run IS NULL
  AND NOT EXISTS (SELECT 1 FROM observation_suggestions s WHERE s.block_id = v.block_id AND s.accepted_version = v.version);

-- name: ListBlockVersions :many
SELECT sqlc.embed(v), s.author_kind AS suggested_by_kind, s.author_id AS suggested_by_id, s.author_name AS suggested_by_name,
  s.origin AS suggested_origin, s.origin_client AS suggested_origin_client, s.run_id AS suggested_by_run
FROM observation_block_versions v
LEFT JOIN observation_suggestions s ON s.block_id = v.block_id AND s.accepted_version = v.version
WHERE v.observation_id = @observation_id
  AND (v.state = 'live' OR @can_edit::boolean OR EXISTS (
    SELECT 1 FROM observation_block_versions first
    WHERE first.block_id = v.block_id AND first.author_kind = @viewer_kind::text AND first.author_id = @viewer_id::uuid
      AND first.version = (SELECT min(oldest.version) FROM observation_block_versions oldest WHERE oldest.block_id = v.block_id)))
  AND (sqlc.narg('cursor_time')::timestamptz IS NULL
    OR (v.created_at, v.block_id) < (sqlc.narg('cursor_time')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY v.created_at DESC, v.block_id DESC
LIMIT @row_limit;

-- name: BlockVersion :one
SELECT * FROM observation_block_versions WHERE block_id = @block_id AND version = @version;

-- name: LatestBlockVersion :one
SELECT * FROM observation_block_versions WHERE block_id = @block_id ORDER BY version DESC LIMIT 1;

-- name: BlockVersionsAt :many
SELECT DISTINCT ON (block_id) * FROM observation_block_versions
WHERE observation_id = @observation_id AND created_at <= @at::timestamptz
ORDER BY block_id, version DESC;

-- name: FirstBlockVersion :one
SELECT * FROM observation_block_versions WHERE block_id = @block_id ORDER BY version LIMIT 1;

-- name: BlockPlacesChangedSince :many
SELECT block_id, removed, position FROM (
  SELECT v.block_id, v.removed, v.position, v.created_at, lag(v.removed, 1, true) OVER (PARTITION BY v.block_id ORDER BY v.version) AS was_gone
  FROM observation_block_versions v
  WHERE v.observation_id = @observation_id
) v
WHERE created_at > @at::timestamptz AND removed <> was_gone
ORDER BY created_at DESC, removed, position;

-- name: RestoreBlockContent :one
UPDATE observation_blocks
SET body = @body::jsonb, agent_text = @agent_text, version = version + 1, updated_at = clock_timestamp()
WHERE id = @id
RETURNING *;

-- name: ReturnRemovedBlock :one
INSERT INTO observation_blocks (id, observation_id, kind, state, position, width, height, version, body, snapshot_id, run_id, agent_text,
  created_by_kind, created_by_id, created_by_name, origin, origin_client, created_at)
SELECT v.block_id, v.observation_id, v.kind, latest.state, @position, latest.width, latest.height, latest.version + 1, v.body, v.snapshot_id, v.run_id, v.agent_text,
  first.author_kind, first.author_id, first.author_name, first.origin, first.origin_client, first.created_at
FROM observation_block_versions v
JOIN observation_block_versions latest ON latest.block_id = v.block_id
  AND latest.version = (SELECT max(newest.version) FROM observation_block_versions newest WHERE newest.block_id = v.block_id)
JOIN observation_block_versions first ON first.block_id = v.block_id
  AND first.version = (SELECT min(oldest.version) FROM observation_block_versions oldest WHERE oldest.block_id = v.block_id)
WHERE v.block_id = @block_id AND v.version = @version
RETURNING *;
