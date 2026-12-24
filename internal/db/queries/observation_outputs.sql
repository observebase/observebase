-- name: GetObservationPin :one
SELECT annotation_id, created_at
FROM observation_links
WHERE kind = 'pin' AND observation_id = @observation_id AND dashboard_id = @dashboard_id;

-- name: LockObservationOutput :exec
SELECT pg_advisory_xact_lock(hashtextextended('observation-output:' || @name::text, 0));

-- name: InsertObservationPin :exec
INSERT INTO observation_links (kind, observation_id, dashboard_id, annotation_id)
VALUES ('pin', @observation_id, @dashboard_id, @annotation_id);

-- name: GetObservationDashboard :one
SELECT dashboard_id
FROM observation_links
WHERE kind = 'link'
  AND observation_id = @observation_id
  AND block_id IS NOT DISTINCT FROM sqlc.narg('block_id')::uuid
  AND created_by_kind = @created_by_kind::text
  AND created_by_id = @created_by_id::uuid;

-- name: DeleteObservationDashboard :exec
DELETE FROM observation_links
WHERE kind = 'link'
  AND observation_id = @observation_id
  AND block_id IS NOT DISTINCT FROM sqlc.narg('block_id')::uuid
  AND created_by_kind = @created_by_kind::text
  AND created_by_id = @created_by_id::uuid;

-- name: InsertObservationDashboard :exec
INSERT INTO observation_links (kind, observation_id, block_id, dashboard_id, created_by_kind, created_by_id)
VALUES ('link', @observation_id, sqlc.narg('block_id')::uuid, @dashboard_id, @created_by_kind::text, @created_by_id::uuid);

-- name: GetObservationRunDashboard :one
SELECT r.dashboard_id
FROM live_observations o
JOIN runs r ON r.id = o.run_id
WHERE o.id = @id;

-- name: ListObservationPinAnnotations :many
SELECT annotation_id FROM observation_links WHERE kind = 'pin' AND observation_id = @observation_id;
