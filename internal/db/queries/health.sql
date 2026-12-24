-- name: DashboardsDueForHealth :many
SELECT d.id, d.latest_version, v.spec
FROM live_dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
WHERE d.health_checked_at IS NULL OR (
  d.health_checked_at < @run_started::timestamptz
  AND (
    d.health_checked_at < @checked_before::timestamptz
    OR d.health_version < d.latest_version
    OR d.health_issues @> '[{"kind":"query_failed"}]'::jsonb
    OR d.health_issues @> '[{"kind":"variable_failed"}]'::jsonb
  )
)
ORDER BY d.health_checked_at ASC NULLS FIRST, d.id
LIMIT @row_limit;

-- name: UpsertDashboardHealth :exec
UPDATE dashboards
SET health_version = @version::integer,
    health_checked_at = @checked_at::timestamptz,
    health_skipped = @skipped::text,
    health_issues = @issues::jsonb
WHERE id = @dashboard_id;

-- name: ListHealth :many
SELECT r.id, r.title, r.created_at, r.folder_id, r.folder_title, r.folder_general, r.folder_personal,
  r.checked_version, r.checked_at, r.skipped, r.issues, r.last_viewed_at, r.duplicate_title,
  r.rank::integer AS rank, r.seen_at::timestamptz AS seen_at,
  dd.latest_version AS latest_version,
  EXISTS (SELECT 1 FROM live_dashboards sd WHERE sd.id = r.id AND sd.created_via = 'starter')::boolean AS provisioned,
  rep.id AS repair_id, coalesce(rep.status, '')::text AS repair_status, coalesce(rep.state, '')::text AS repair_state,
  rep.result_version AS repair_version, coalesce(rep.result_kind, '')::text AS repair_result_kind,
  coalesce(rep.error, '')::text AS repair_error, rep.updated_at AS repair_updated_at
FROM (
  SELECT s.*,
    CASE WHEN s.query_failed OR s.variable_failed THEN 0 WHEN s.no_data THEN 1
      WHEN s.duplicate_title THEN 2
      WHEN w.awaits_recheck AND NOT health_problem_matches('any', s.query_failed, s.no_data, s.variable_failed,
        s.duplicate_title, s.last_viewed_at, s.created_at, @unopened_before::timestamptz) THEN 4
      ELSE 3 END AS rank,
    coalesce(s.last_viewed_at, 'epoch'::timestamptz) AS seen_at
  FROM dashboard_health_status s
  CROSS JOIN LATERAL (
    SELECT s.outdated AND (s.old_check_problems OR EXISTS (
      SELECT 1 FROM runs a
      WHERE a.dashboard_id = s.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text)
    )) AS awaits_recheck
  ) w
  WHERE s.folder_id = ANY(@folders::uuid[])
    AND (sqlc.narg('folder')::uuid IS NULL OR s.folder_id = sqlc.narg('folder')::uuid)
    AND (coalesce(cardinality(@dashboard_ids::uuid[]), 0) = 0 OR s.id = ANY(@dashboard_ids::uuid[]))
    AND (@every_requested::boolean OR health_problem_matches(@kind::text, s.query_failed, s.no_data, s.variable_failed,
      s.duplicate_title, s.last_viewed_at, s.created_at, @unopened_before::timestamptz)
      OR (@kind::text = 'any' AND w.awaits_recheck))
) r
JOIN live_dashboards dd ON dd.id = r.id
LEFT JOIN LATERAL (
  SELECT a.id, (CASE a.state WHEN 'canceling' THEN 'running' WHEN 'canceled' THEN 'failed' ELSE a.state END)::text AS status, a.state, a.result_version, a.result_kind, a.error,
    coalesce(a.finished_at, a.started_at, a.created_at) AS updated_at
  FROM runs a
  WHERE a.dashboard_id = r.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text)
  ORDER BY a.created_at DESC, a.id DESC
  LIMIT 1
) rep ON true
WHERE sqlc.narg('cursor_rank')::integer IS NULL
  OR r.rank > sqlc.narg('cursor_rank')::integer
  OR (r.rank = sqlc.narg('cursor_rank')::integer AND (
       r.seen_at < sqlc.narg('cursor_seen')::timestamptz
       OR (r.seen_at = sqlc.narg('cursor_seen')::timestamptz
           AND (r.title, r.id) > (sqlc.narg('cursor_title')::text, sqlc.narg('cursor_id')::uuid))))
ORDER BY r.rank, r.seen_at DESC, r.title, r.id
LIMIT @row_limit;

-- name: HealthSummary :one
SELECT
  count(*) FILTER (WHERE health_problem_matches('any', s.query_failed, s.no_data, s.variable_failed, s.duplicate_title,
    s.last_viewed_at, s.created_at, @unopened_before::timestamptz)
    OR (s.outdated AND (s.old_check_problems OR EXISTS (
      SELECT 1 FROM runs a
      WHERE a.dashboard_id = s.id AND a.intent = 'apply' AND a.base_version IS NOT NULL AND starts_with(run_prompt(a.input, a.message_id), @repair_prefix::text))))) AS dashboards,
  count(*) FILTER (WHERE s.query_failed OR s.variable_failed) AS failing,
  count(*) FILTER (WHERE s.query_failed) AS query_failed,
  count(*) FILTER (WHERE s.variable_failed) AS variable_failed,
  count(*) FILTER (WHERE s.no_data) AS no_data,
  count(*) FILTER (WHERE s.duplicate_title) AS duplicate_titles,
  count(*) FILTER (WHERE coalesce(s.last_viewed_at, s.created_at) < @unopened_before::timestamptz) AS unopened
FROM dashboard_health_status s
WHERE s.folder_id = ANY(@folders::uuid[])
  AND (sqlc.narg('folder')::uuid IS NULL OR s.folder_id = sqlc.narg('folder')::uuid);

-- name: RecordDashboardView :exec
WITH recorded AS (
  INSERT INTO dashboard_views (dashboard_id, user_id, day, views, last_viewed_at)
  VALUES (@dashboard_id, @user_id, (now() AT TIME ZONE 'utc')::date, 1, now())
  ON CONFLICT (dashboard_id, user_id, day) DO UPDATE SET views = dashboard_views.views + 1, last_viewed_at = EXCLUDED.last_viewed_at
  WHERE dashboard_views.last_viewed_at < now() - interval '10 minutes'
  RETURNING dashboard_id, last_viewed_at
)
UPDATE dashboards d SET last_viewed_at = r.last_viewed_at
FROM recorded r
WHERE d.id = r.dashboard_id AND (d.last_viewed_at IS NULL OR d.last_viewed_at < r.last_viewed_at);

-- name: CountDashboardViews :one
SELECT count(*)::integer FROM dashboard_views
WHERE dashboard_id = @dashboard_id AND day >= @views_since::date;

-- name: PruneDashboardViewDays :execrows
DELETE FROM dashboard_views v
WHERE v.day < @kept_since::date
  AND EXISTS (SELECT 1 FROM dashboard_views n WHERE n.dashboard_id = v.dashboard_id AND n.user_id = v.user_id AND n.day > v.day);

-- name: HealthRepairTarget :one
SELECT d.folder_id, d.latest_version, coalesce(d.health_version, 0)::integer AS checked_version, d.health_issues AS issues,
  (d.created_via = 'starter')::boolean AS provisioned
FROM live_dashboards d
WHERE d.id = @dashboard_id;
