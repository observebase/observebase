-- name: LockAlertSource :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: GetAlertByFingerprint :one
SELECT * FROM alerts WHERE source_id = @source_id AND fingerprint = @fingerprint;

-- name: InsertAlert :one
INSERT INTO alerts (source_kind, source_id, source_name, fingerprint, title, summary, severity, service, labels, annotations, url, started_at)
VALUES (@source_kind, @source_id, @source_name, @fingerprint, @title, @summary, @severity, @service, @labels, @annotations, @url, @started_at)
RETURNING *;

-- name: UpdateAlert :one
UPDATE alerts
SET source_name = @source_name, title = @title, summary = @summary, severity = @severity, service = @service, labels = @labels, annotations = @annotations, url = @url,
  state = @state, started_at = @started_at, ended_at = sqlc.narg('ended_at'), count = @count, received_at = now()
WHERE id = @id
RETURNING *;

-- name: TouchAlert :exec
UPDATE alerts SET received_at = now() WHERE id = @id;

-- name: GetAlert :one
SELECT * FROM alerts WHERE id = @id;

-- name: ListAlerts :many
SELECT * FROM alerts
WHERE (@state::text = '' OR state = @state::text)
  AND (@severity::text = '' OR severity = @severity::text)
  AND (@service::text = '' OR lower(service) = lower(@service::text))
  AND (sqlc.narg('cursor_time')::timestamptz IS NULL
    OR (started_at, id) < (sqlc.narg('cursor_time')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY started_at DESC, id DESC
LIMIT @row_limit;

-- name: PruneAlerts :execrows
DELETE FROM alerts
WHERE id IN (SELECT old.id FROM alerts old WHERE old.received_at < @cutoff ORDER BY old.received_at, old.id LIMIT @batch);
