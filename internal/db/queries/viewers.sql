-- name: RecordDashboardViewer :exec
WITH recorded AS (
  INSERT INTO dashboard_views (dashboard_id, user_id, day, views, last_viewed_at)
  SELECT @dashboard_id::uuid, u.id, (clock_timestamp() AT TIME ZONE 'utc')::date, 1, clock_timestamp() FROM users u WHERE u.id = @user_id::uuid
  ON CONFLICT (dashboard_id, user_id, day) DO UPDATE SET last_viewed_at = EXCLUDED.last_viewed_at
  RETURNING dashboard_id, last_viewed_at
)
UPDATE dashboards d SET last_viewed_at = r.last_viewed_at
FROM recorded r
WHERE d.id = r.dashboard_id AND (d.last_viewed_at IS NULL OR d.last_viewed_at < r.last_viewed_at - interval '10 minutes');

-- name: ListDashboardViewers :many
SELECT u.id, u.name, u.email
FROM users u
WHERE EXISTS (
  SELECT 1 FROM dashboard_views v
  WHERE v.dashboard_id = @dashboard_id::uuid AND v.user_id = u.id
    AND v.day >= ((clock_timestamp() - make_interval(secs => @window_seconds::int)) AT TIME ZONE 'utc')::date
    AND v.last_viewed_at > clock_timestamp() - make_interval(secs => @window_seconds::int)
)
ORDER BY lower(coalesce(nullif(u.name, ''), u.email)), u.id;
