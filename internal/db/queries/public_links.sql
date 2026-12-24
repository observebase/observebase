-- name: CreatePublicLink :one
INSERT INTO public_links (dashboard_id, token_hash, display_prefix, label, variables, selections, expires_at, created_by_kind, created_by_id, created_by_name)
VALUES (@dashboard_id, @token_hash, @display_prefix, @label, @variables, @selections, sqlc.narg('expires_at')::timestamptz, @created_by_kind, @created_by_id, @created_by_name)
RETURNING id, dashboard_id, display_prefix, label, variables, selections, expires_at, created_by_kind, created_by_id, created_by_name, created_at, last_viewed_at;

-- name: ListPublicLinks :many
SELECT id, dashboard_id, display_prefix, label, variables, selections, expires_at, created_by_kind, created_by_id, created_by_name, created_at, last_viewed_at
FROM public_links
WHERE dashboard_id = @dashboard_id
ORDER BY (expires_at IS NOT NULL AND expires_at <= @now::timestamptz), created_at DESC, id DESC
LIMIT 100;

-- name: LockDashboardForLinks :exec
SELECT 1 FROM live_dashboards dashboards WHERE id = @id FOR NO KEY UPDATE;

-- name: LockObservationForLinks :exec
SELECT 1 FROM live_observations observations WHERE id = @id FOR NO KEY UPDATE;

-- name: CountPublicLinks :one
SELECT count(*)::int FROM public_links
WHERE dashboard_id = @dashboard_id AND (expires_at IS NULL OR expires_at > @now::timestamptz);

-- name: GetPublicLinkForUpdate :one
SELECT id, dashboard_id, display_prefix, label, variables, selections, expires_at, created_by_kind, created_by_id, created_by_name, created_at, last_viewed_at
FROM public_links
WHERE id = @id AND dashboard_id = @dashboard_id
FOR UPDATE;

-- name: UpdatePublicLinkExpiry :one
UPDATE public_links SET expires_at = sqlc.narg('expires_at')::timestamptz
WHERE id = @id AND dashboard_id = @dashboard_id
RETURNING id, dashboard_id, display_prefix, label, variables, selections, expires_at, created_by_kind, created_by_id, created_by_name, created_at, last_viewed_at;

-- name: DeletePublicLink :execrows
DELETE FROM public_links WHERE id = @id AND dashboard_id = @dashboard_id;

-- name: PublicLinkByTokenHash :one
SELECT p.id, p.dashboard_id, p.variables, p.selections, p.expires_at, d.latest_version, f.admins_only
FROM public_links p
JOIN live_dashboards d ON d.id = p.dashboard_id
JOIN folders f ON f.id = d.folder_id
WHERE p.token_hash = @token_hash;

-- name: TouchPublicLink :exec
UPDATE public_links SET last_viewed_at = now()
WHERE id = @id AND (last_viewed_at IS NULL OR last_viewed_at < now() - interval '1 minute');

-- name: CreateRCAPublicLink :one
INSERT INTO public_links (rca_id, token_hash, display_prefix, variables, selections, expires_at, created_by_kind, created_by_id, created_by_name)
VALUES (@rca_id, @token_hash, @display_prefix, 'frozen', '{}', sqlc.narg('expires_at')::timestamptz, @created_by_kind, @created_by_id, @created_by_name)
RETURNING id, rca_id, display_prefix, expires_at, created_by_kind, created_by_id, created_by_name, created_at, last_viewed_at;

-- name: ListRCAPublicLinks :many
SELECT id, rca_id, display_prefix, expires_at, created_by_kind, created_by_id, created_by_name, created_at, last_viewed_at
FROM public_links
WHERE rca_id = @rca_id
ORDER BY created_at DESC, id DESC;

-- name: CountObservationPublicLinks :one
SELECT count(*)::int
FROM public_links p
JOIN live_observation_rcas r ON r.id = p.rca_id
WHERE r.observation_id = @observation_id;

-- name: GetRCAPublicLinkForUpdate :one
SELECT p.id, p.expires_at, r.revision
FROM public_links p
JOIN live_observation_rcas r ON r.id = p.rca_id
WHERE p.id = @link_id AND r.observation_id = @observation_id
FOR UPDATE OF p;

-- name: UpdateRCAPublicLinkExpiry :one
WITH updated AS (
  UPDATE public_links p SET expires_at = sqlc.narg('expires_at')::timestamptz
  WHERE p.id = @link_id AND p.rca_id IN (SELECT r.id FROM live_observation_rcas r WHERE r.observation_id = @observation_id)
  RETURNING p.id, p.rca_id, p.display_prefix, p.expires_at, p.created_by_kind, p.created_by_id, p.created_by_name, p.created_at, p.last_viewed_at
)
SELECT u.id, u.rca_id, u.display_prefix, u.expires_at, u.created_by_kind, u.created_by_id, u.created_by_name, u.created_at, u.last_viewed_at, r.revision
FROM updated u JOIN live_observation_rcas r ON r.id = u.rca_id;

-- name: DeleteRCAPublicLink :execrows
DELETE FROM public_links p
WHERE p.id = @link_id AND p.rca_id IN (SELECT r.id FROM live_observation_rcas r WHERE r.observation_id = @observation_id);

-- name: RCAPublicLinkByTokenHash :one
SELECT p.id AS link_id, p.expires_at, r.id AS rca_id, r.observation_id, r.revision, r.title, r.summary, r.observation_state,
  r.time_from, r.time_to, r.content, r.created_by_name, r.created_at, f.personal, f.admins_only
FROM public_links p
JOIN live_observation_rcas r ON r.id = p.rca_id
JOIN live_observations o ON o.id = r.observation_id
JOIN folders f ON f.id = o.folder_id
WHERE p.token_hash = @token_hash;

-- name: DashboardHasLivePublicLinks :one
SELECT EXISTS (
  SELECT 1 FROM public_links WHERE dashboard_id = @dashboard_id AND (expires_at IS NULL OR expires_at > now())
)::bool;

-- name: FolderHasLivePublicLinks :one
SELECT (
  EXISTS (
    SELECT 1 FROM public_links p JOIN live_dashboards d ON d.id = p.dashboard_id
    WHERE d.folder_id = @folder_id AND (p.expires_at IS NULL OR p.expires_at > now())
  ) OR EXISTS (
    SELECT 1 FROM public_links p
    JOIN live_observation_rcas r ON r.id = p.rca_id
    JOIN live_observations o ON o.id = r.observation_id
    WHERE o.folder_id = @folder_id AND (p.expires_at IS NULL OR p.expires_at > now())
  )
)::bool;

-- name: ObservationHasLivePublicLinks :one
SELECT EXISTS (
  SELECT 1 FROM public_links p JOIN live_observation_rcas r ON r.id = p.rca_id
  WHERE r.observation_id = @observation_id AND (p.expires_at IS NULL OR p.expires_at > now())
)::bool;

-- name: ShareObservationFolderAdminsOnly :one
SELECT f.admins_only FROM live_observations o JOIN folders f ON f.id = o.folder_id WHERE o.id = @observation_id FOR SHARE OF f;

-- name: ShareDashboardFolderAdminsOnly :one
SELECT f.admins_only FROM live_dashboards d JOIN folders f ON f.id = d.folder_id WHERE d.id = @dashboard_id FOR SHARE OF f;

-- name: PublicLinkWorkspace :one
SELECT workspace_id FROM public_links WHERE token_hash = @token_hash;
