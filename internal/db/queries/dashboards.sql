-- name: CreateDashboard :one
INSERT INTO dashboards (
  title, description, tags, latest_version, created_by_kind, created_by_id, created_by_name, created_by_email,
  created_origin, created_origin_client, created_via, created_run_id, folder_id, copied_restricted_answer
) VALUES (
  @title, @description, @tags, 1, @created_by_kind, @created_by_id, @created_by_name, sqlc.narg('created_by_email')::text,
  sqlc.narg('created_origin')::text, sqlc.narg('created_origin_client')::text, @created_via,
  sqlc.narg('created_run_id')::uuid,
  coalesce(sqlc.narg('folder_id')::uuid, general_folder_id()),
  @copied_restricted_answer
)
RETURNING *;

-- name: InsertDashboardVersion :one
WITH saved AS (
  INSERT INTO dashboard_versions (
    dashboard_id, version, parent_version, restored_from, spec, summary,
    author_kind, author_id, author_name, author_email, run_id, origin, origin_client, unverified, merged_proposal_id
  ) VALUES (
    @dashboard_id, @version, @parent_version, @restored_from, @spec, @summary,
    @author_kind, @author_id, @author_name, @author_email, sqlc.narg('run_id')::uuid,
    sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, sqlc.narg('unverified')::jsonb, sqlc.narg('merged_proposal_id')::uuid
  )
  RETURNING dashboard_id, version, parent_version, restored_from, summary,
    author_kind, author_id, author_name, author_email, origin, origin_client, run_id, merged_proposal_id, created_at
), next AS (
  UPDATE runs r SET last_output_seq = r.last_output_seq + 1,
    committed_kind = CASE WHEN r.committed_kind = 'finding' THEN 'finding' ELSE 'version' END,
    committed_version = v.version, committed_dashboard_id = v.dashboard_id
  FROM saved v
  WHERE r.id = v.run_id
  RETURNING r.id, r.last_output_seq
), output AS (
  INSERT INTO run_outputs (run_id, seq, kind, ref_kind, ref_id, ref_version, body)
  SELECT n.id, n.last_output_seq, 'version', 'dashboard', v.dashboard_id, v.version, '{}'::jsonb
  FROM next n
  JOIN saved v ON v.run_id = n.id
)
SELECT dashboard_id, version, parent_version, restored_from, summary,
  author_kind, author_id, author_name, author_email, origin, origin_client, run_id, merged_proposal_id, created_at
FROM saved;

-- name: BumpDashboardVersion :one
UPDATE dashboards
SET latest_version = latest_version + 1, title = @title, description = @description, tags = @tags, updated_at = now()
WHERE id = @id AND latest_version = @expected_version AND deleted_at IS NULL
RETURNING *;

-- name: GetDashboardLatestVersion :one
SELECT latest_version FROM live_dashboards dashboards WHERE id = $1;

-- name: GetDashboard :one
SELECT sqlc.embed(d), sqlc.embed(v), f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal
FROM dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
JOIN folders f ON f.id = d.folder_id
WHERE d.id = $1 AND d.deleted_at IS NULL;

-- name: GetDashboardVersion :one
SELECT sqlc.embed(d), sqlc.embed(v),
  lv.author_kind AS updated_by_kind, lv.author_id AS updated_by_id,
  lv.author_name AS updated_by_name, lv.author_email AS updated_by_email,
  f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal
FROM dashboards d
JOIN folders f ON f.id = d.folder_id
JOIN dashboard_versions lv ON lv.dashboard_id = d.id AND lv.version = d.latest_version
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = @version
WHERE d.id = @id AND d.deleted_at IS NULL;

-- name: GetDashboardVersionWithoutSpec :one
SELECT sqlc.embed(d),
  v.version, v.parent_version, v.restored_from, v.summary, v.author_kind, v.author_id, v.author_name, v.author_email,
  v.created_at, v.origin, v.origin_client, v.unverified, v.merged_proposal_id, v.run_id,
  lv.author_kind AS updated_by_kind, lv.author_id AS updated_by_id,
  lv.author_name AS updated_by_name, lv.author_email AS updated_by_email,
  f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal
FROM dashboards d
JOIN folders f ON f.id = d.folder_id
JOIN dashboard_versions lv ON lv.dashboard_id = d.id AND lv.version = d.latest_version
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = @version
WHERE d.id = @id AND d.deleted_at IS NULL;

-- name: GetDashboardVersionSpec :one
SELECT spec FROM dashboard_versions WHERE dashboard_id = @id AND version = @version;

-- name: GetDashboardVersionUnverified :one
SELECT unverified FROM dashboard_versions WHERE dashboard_id = @id AND version = @version;

-- name: ListDashboards :many
SELECT sqlc.embed(d),
  v.author_kind AS updated_by_kind, v.author_id AS updated_by_id,
  v.author_name AS updated_by_name, v.author_email AS updated_by_email,
  v.datasource_uids,
  (SELECT count(*) FROM messages root
    WHERE root.dashboard_id = d.id AND root.thread_id IS NULL AND root.resolved_at IS NULL) AS open_comment_count,
  (SELECT count(*) FROM dashboard_views w
    WHERE w.dashboard_id = d.id AND w.day >= @views_since::date)::integer AS view_count,
  f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal, lower(f.title)::text AS folder_sort_title,
  lower(d.title)::text AS title_sort
FROM dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
JOIN folders f ON f.id = d.folder_id
WHERE (sqlc.narg('cursor_updated_at')::timestamptz IS NULL
    OR (d.updated_at, d.id) < (sqlc.narg('cursor_updated_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
  AND d.deleted_at IS NULL AND d.folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder')::uuid IS NULL OR d.folder_id = sqlc.narg('folder')::uuid)
  AND (sqlc.narg('creator_kind')::text IS NULL
    OR (d.created_by_kind = sqlc.narg('creator_kind')::text AND d.created_by_id = sqlc.narg('creator_id')::uuid))
  AND (NOT @only_agent::boolean OR d.created_via = 'agent')
  AND (NOT @only_mcp::boolean OR d.created_origin = 'mcp')
  AND (sqlc.narg('mcp_client')::text IS NULL OR d.created_origin_client = sqlc.narg('mcp_client')::text)
  AND (sqlc.narg('datasource')::text IS NULL OR v.datasource_uids @> ARRAY[sqlc.narg('datasource')::text])
  AND (sqlc.narg('tags')::text[] IS NULL OR d.tags @> sqlc.narg('tags')::text[])
  AND (sqlc.narg('problem')::text IS NULL OR EXISTS (
    SELECT 1 FROM dashboard_health_status s
    WHERE s.id = d.id AND (health_problem_matches(sqlc.narg('problem')::text, s.query_failed, s.no_data,
      s.variable_failed, s.duplicate_title, s.last_viewed_at, s.created_at, @unopened_before::timestamptz)
      OR (sqlc.narg('problem')::text = 'any' AND s.outdated AND (s.old_check_problems OR EXISTS (
        SELECT 1 FROM runs a
        WHERE a.dashboard_id = d.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text)))))))
  AND (sqlc.narg('q')::text IS NULL
    OR strpos(lower(d.title), lower(sqlc.narg('q')::text)) > 0
    OR strpos(lower(d.description), lower(sqlc.narg('q')::text)) > 0)
ORDER BY d.updated_at DESC, d.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ListDashboardsByViews :many
SELECT sqlc.embed(d),
  v.author_kind AS updated_by_kind, v.author_id AS updated_by_id,
  v.author_name AS updated_by_name, v.author_email AS updated_by_email,
  v.datasource_uids,
  (SELECT count(*) FROM messages root
    WHERE root.dashboard_id = d.id AND root.thread_id IS NULL AND root.resolved_at IS NULL) AS open_comment_count,
  vc.n AS view_count,
  f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal, lower(f.title)::text AS folder_sort_title,
  lower(d.title)::text AS title_sort
FROM dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
JOIN folders f ON f.id = d.folder_id
CROSS JOIN LATERAL (
  SELECT count(*)::integer AS n FROM dashboard_views w
  WHERE w.dashboard_id = d.id AND w.day >= @views_since::date
) vc
WHERE (sqlc.narg('cursor_views')::integer IS NULL
    OR (vc.n, d.updated_at, d.id) < (sqlc.narg('cursor_views')::integer, sqlc.narg('cursor_updated_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
  AND d.deleted_at IS NULL AND d.folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder')::uuid IS NULL OR d.folder_id = sqlc.narg('folder')::uuid)
  AND (sqlc.narg('creator_kind')::text IS NULL
    OR (d.created_by_kind = sqlc.narg('creator_kind')::text AND d.created_by_id = sqlc.narg('creator_id')::uuid))
  AND (NOT @only_agent::boolean OR d.created_via = 'agent')
  AND (NOT @only_mcp::boolean OR d.created_origin = 'mcp')
  AND (sqlc.narg('mcp_client')::text IS NULL OR d.created_origin_client = sqlc.narg('mcp_client')::text)
  AND (sqlc.narg('datasource')::text IS NULL OR v.datasource_uids @> ARRAY[sqlc.narg('datasource')::text])
  AND (sqlc.narg('tags')::text[] IS NULL OR d.tags @> sqlc.narg('tags')::text[])
  AND (sqlc.narg('problem')::text IS NULL OR EXISTS (
    SELECT 1 FROM dashboard_health_status s
    WHERE s.id = d.id AND (health_problem_matches(sqlc.narg('problem')::text, s.query_failed, s.no_data,
      s.variable_failed, s.duplicate_title, s.last_viewed_at, s.created_at, @unopened_before::timestamptz)
      OR (sqlc.narg('problem')::text = 'any' AND s.outdated AND (s.old_check_problems OR EXISTS (
        SELECT 1 FROM runs a
        WHERE a.dashboard_id = d.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text)))))))
  AND (sqlc.narg('q')::text IS NULL
    OR strpos(lower(d.title), lower(sqlc.narg('q')::text)) > 0
    OR strpos(lower(d.description), lower(sqlc.narg('q')::text)) > 0)
ORDER BY vc.n DESC, d.updated_at DESC, d.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ListDashboardsByName :many
SELECT sqlc.embed(d),
  v.author_kind AS updated_by_kind, v.author_id AS updated_by_id,
  v.author_name AS updated_by_name, v.author_email AS updated_by_email,
  v.datasource_uids,
  (SELECT count(*) FROM messages root
    WHERE root.dashboard_id = d.id AND root.thread_id IS NULL AND root.resolved_at IS NULL) AS open_comment_count,
  (SELECT count(*) FROM dashboard_views w
    WHERE w.dashboard_id = d.id AND w.day >= @views_since::date)::integer AS view_count,
  f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal, lower(f.title)::text AS folder_sort_title,
  lower(d.title)::text AS title_sort
FROM dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
JOIN folders f ON f.id = d.folder_id
WHERE (sqlc.narg('cursor_title')::text IS NULL
    OR (lower(d.title), d.id) > (sqlc.narg('cursor_title')::text, sqlc.narg('cursor_id')::uuid))
  AND d.deleted_at IS NULL AND d.folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder')::uuid IS NULL OR d.folder_id = sqlc.narg('folder')::uuid)
  AND (sqlc.narg('creator_kind')::text IS NULL
    OR (d.created_by_kind = sqlc.narg('creator_kind')::text AND d.created_by_id = sqlc.narg('creator_id')::uuid))
  AND (NOT @only_agent::boolean OR d.created_via = 'agent')
  AND (NOT @only_mcp::boolean OR d.created_origin = 'mcp')
  AND (sqlc.narg('mcp_client')::text IS NULL OR d.created_origin_client = sqlc.narg('mcp_client')::text)
  AND (sqlc.narg('datasource')::text IS NULL OR v.datasource_uids @> ARRAY[sqlc.narg('datasource')::text])
  AND (sqlc.narg('tags')::text[] IS NULL OR d.tags @> sqlc.narg('tags')::text[])
  AND (sqlc.narg('problem')::text IS NULL OR EXISTS (
    SELECT 1 FROM dashboard_health_status s
    WHERE s.id = d.id AND (health_problem_matches(sqlc.narg('problem')::text, s.query_failed, s.no_data,
      s.variable_failed, s.duplicate_title, s.last_viewed_at, s.created_at, @unopened_before::timestamptz)
      OR (sqlc.narg('problem')::text = 'any' AND s.outdated AND (s.old_check_problems OR EXISTS (
        SELECT 1 FROM runs a
        WHERE a.dashboard_id = d.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text)))))))
  AND (sqlc.narg('q')::text IS NULL
    OR strpos(lower(d.title), lower(sqlc.narg('q')::text)) > 0
    OR strpos(lower(d.description), lower(sqlc.narg('q')::text)) > 0)
ORDER BY lower(d.title), d.id
LIMIT @row_limit OFFSET @row_offset;

-- name: ListDashboardsByFolder :many
SELECT sqlc.embed(d),
  v.author_kind AS updated_by_kind, v.author_id AS updated_by_id,
  v.author_name AS updated_by_name, v.author_email AS updated_by_email,
  v.datasource_uids,
  (SELECT count(*) FROM messages root
    WHERE root.dashboard_id = d.id AND root.thread_id IS NULL AND root.resolved_at IS NULL) AS open_comment_count,
  (SELECT count(*) FROM dashboard_views w
    WHERE w.dashboard_id = d.id AND w.day >= @views_since::date)::integer AS view_count,
  f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal, lower(f.title)::text AS folder_sort_title,
  lower(d.title)::text AS title_sort
FROM dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
JOIN folders f ON f.id = d.folder_id
WHERE (sqlc.narg('c_folder')::uuid IS NULL
    OR (NOT f.personal, NOT coalesce(f.id = sqlc.narg('own_folder')::uuid, false), f.general, lower(f.title), f.id) > (NOT sqlc.narg('c_personal')::boolean, NOT sqlc.narg('c_own')::boolean, sqlc.narg('c_general')::boolean, sqlc.narg('c_title')::text, sqlc.narg('c_folder')::uuid)
    OR ((NOT f.personal, NOT coalesce(f.id = sqlc.narg('own_folder')::uuid, false), f.general, lower(f.title), f.id) = (NOT sqlc.narg('c_personal')::boolean, NOT sqlc.narg('c_own')::boolean, sqlc.narg('c_general')::boolean, sqlc.narg('c_title')::text, sqlc.narg('c_folder')::uuid)
      AND (d.updated_at, d.id) < (sqlc.narg('c_updated_at')::timestamptz, sqlc.narg('c_id')::uuid)))
  AND d.deleted_at IS NULL AND d.folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder')::uuid IS NULL OR d.folder_id = sqlc.narg('folder')::uuid)
  AND (sqlc.narg('creator_kind')::text IS NULL
    OR (d.created_by_kind = sqlc.narg('creator_kind')::text AND d.created_by_id = sqlc.narg('creator_id')::uuid))
  AND (NOT @only_agent::boolean OR d.created_via = 'agent')
  AND (NOT @only_mcp::boolean OR d.created_origin = 'mcp')
  AND (sqlc.narg('mcp_client')::text IS NULL OR d.created_origin_client = sqlc.narg('mcp_client')::text)
  AND (sqlc.narg('datasource')::text IS NULL OR v.datasource_uids @> ARRAY[sqlc.narg('datasource')::text])
  AND (sqlc.narg('tags')::text[] IS NULL OR d.tags @> sqlc.narg('tags')::text[])
  AND (sqlc.narg('problem')::text IS NULL OR EXISTS (
    SELECT 1 FROM dashboard_health_status s
    WHERE s.id = d.id AND (health_problem_matches(sqlc.narg('problem')::text, s.query_failed, s.no_data,
      s.variable_failed, s.duplicate_title, s.last_viewed_at, s.created_at, @unopened_before::timestamptz)
      OR (sqlc.narg('problem')::text = 'any' AND s.outdated AND (s.old_check_problems OR EXISTS (
        SELECT 1 FROM runs a
        WHERE a.dashboard_id = d.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text)))))))
  AND (sqlc.narg('q')::text IS NULL
    OR strpos(lower(d.title), lower(sqlc.narg('q')::text)) > 0
    OR strpos(lower(d.description), lower(sqlc.narg('q')::text)) > 0)
ORDER BY NOT f.personal, NOT coalesce(f.id = sqlc.narg('own_folder')::uuid, false), f.general, lower(f.title), f.id, d.updated_at DESC, d.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountDashboards :one
SELECT count(*)
FROM live_dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
WHERE d.folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder')::uuid IS NULL OR d.folder_id = sqlc.narg('folder')::uuid)
  AND (sqlc.narg('creator_kind')::text IS NULL
    OR (d.created_by_kind = sqlc.narg('creator_kind')::text AND d.created_by_id = sqlc.narg('creator_id')::uuid))
  AND (NOT @only_agent::boolean OR d.created_via = 'agent')
  AND (NOT @only_mcp::boolean OR d.created_origin = 'mcp')
  AND (sqlc.narg('mcp_client')::text IS NULL OR d.created_origin_client = sqlc.narg('mcp_client')::text)
  AND (sqlc.narg('datasource')::text IS NULL OR v.datasource_uids @> ARRAY[sqlc.narg('datasource')::text])
  AND (sqlc.narg('tags')::text[] IS NULL OR d.tags @> sqlc.narg('tags')::text[])
  AND (sqlc.narg('problem')::text IS NULL OR EXISTS (
    SELECT 1 FROM dashboard_health_status s
    WHERE s.id = d.id AND (health_problem_matches(sqlc.narg('problem')::text, s.query_failed, s.no_data,
      s.variable_failed, s.duplicate_title, s.last_viewed_at, s.created_at, @unopened_before::timestamptz)
      OR (sqlc.narg('problem')::text = 'any' AND s.outdated AND (s.old_check_problems OR EXISTS (
        SELECT 1 FROM runs a
        WHERE a.dashboard_id = d.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text)))))))
  AND (sqlc.narg('q')::text IS NULL
    OR strpos(lower(d.title), lower(sqlc.narg('q')::text)) > 0
    OR strpos(lower(d.description), lower(sqlc.narg('q')::text)) > 0);

-- name: CountDashboardsByDatasource :many
SELECT uid::text AS uid, count(*)::integer AS dashboards
FROM live_dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
CROSS JOIN LATERAL unnest(v.datasource_uids) AS uid
WHERE d.folder_id = ANY(@folders::uuid[])
GROUP BY uid;

-- name: ListDashboardTags :many
SELECT tag::text AS tag, count(*)::integer AS dashboards
FROM live_dashboards d
CROSS JOIN LATERAL unnest(d.tags) AS tag
WHERE d.folder_id = ANY(@folders::uuid[])
GROUP BY tag
ORDER BY tag COLLATE "C"
LIMIT 500;

-- name: ListDashboardVersions :many
SELECT dashboard_id, version, parent_version, restored_from, summary,
  author_kind, author_id, author_name, author_email, origin, origin_client, run_id, merged_proposal_id, created_at
FROM dashboard_versions
WHERE dashboard_id = @id AND (sqlc.narg('before')::int IS NULL OR version < sqlc.narg('before')::int)
ORDER BY version DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountDashboardVersions :one
SELECT count(*) FROM dashboard_versions WHERE dashboard_id = @id;

-- name: DeleteDashboard :execrows
DELETE FROM dashboards d
WHERE d.id = @id
  AND NOT EXISTS (
    SELECT 1 FROM dashboard_versions v
    JOIN runs r ON r.id = v.run_id
    WHERE v.dashboard_id = d.id AND r.base_version IS NULL AND r.intent <> 'suggest' AND r.state IN ('queued', 'running', 'canceling')
  );

-- name: TrashDashboard :execrows
UPDATE dashboards d
SET deleted_at = clock_timestamp(), deleted_by_kind = @deleted_by_kind::text, deleted_by_id = @deleted_by_id::uuid, deleted_by_name = @deleted_by_name::text
WHERE d.id = @id AND d.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM dashboard_versions v
    JOIN runs r ON r.id = v.run_id
    WHERE v.dashboard_id = d.id AND NOT r.input ? 'base_version' AND r.intent <> 'suggest' AND r.state IN ('queued', 'running', 'canceling')
  );

-- name: LockTrashedDashboard :one
SELECT title FROM dashboards WHERE id = @id AND deleted_at IS NOT NULL FOR UPDATE;

-- name: RestoreDashboard :execrows
UPDATE dashboards SET deleted_at = NULL, deleted_by_kind = NULL, deleted_by_id = NULL, deleted_by_name = NULL
WHERE id = @id AND deleted_at IS NOT NULL;

-- name: ExpiredTrashedDashboards :many
SELECT id FROM dashboards WHERE deleted_at < @cutoff::timestamptz ORDER BY deleted_at, id LIMIT @row_limit;

-- name: LockDashboardForDelete :one
SELECT title FROM live_dashboards dashboards WHERE id = @id FOR UPDATE;

-- name: MoveDashboard :one
UPDATE dashboards SET folder_id = @folder_id WHERE id = @id AND folder_id = @from_folder_id RETURNING *;

-- name: NotifyEvent :exec
SELECT pg_notify(@channel::text, @payload::text);

-- name: GetRunProposal :one
SELECT id, dashboard_id, revision FROM proposals
WHERE run_id = @run_id AND subject_kind = 'dashboard'
ORDER BY created_at DESC, id DESC
LIMIT 1;
