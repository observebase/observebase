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
LIMIT @row_limit OFFSET @row_offset;

-- name: CountAlerts :one
SELECT count(*) FROM alerts
WHERE (@state::text = '' OR state = @state::text)
  AND (@severity::text = '' OR severity = @severity::text)
  AND (@service::text = '' OR lower(service) = lower(@service::text));

-- name: PruneAlerts :execrows
DELETE FROM alerts
WHERE id IN (SELECT old.id FROM alerts old WHERE old.received_at < @cutoff ORDER BY old.received_at, old.id LIMIT @batch);

-- name: InsertAlertVerdict :exec
INSERT INTO alert_verdicts (run_id, alert_id, verdict, reason)
VALUES (@run_id, @alert_id, @verdict, @reason);

-- name: ListAlertVerdicts :many
SELECT v.run_id, v.verdict, v.reason, v.created_at, o.id AS observation_id, coalesce(g.name, r.input #>> '{scope,agent,name}', '')::text AS agent_name
FROM alert_verdicts v
JOIN runs r ON r.id = v.run_id
JOIN live_observations o ON o.id = r.observation_id AND o.folder_id = ANY(@folders::uuid[])
  AND EXISTS (SELECT 1 FROM observation_blocks b WHERE b.observation_id = o.id AND b.run_id = r.id AND b.state = 'live')
JOIN folders f ON f.id = o.folder_id
LEFT JOIN agents g ON g.id = r.agent_id
WHERE v.alert_id = @alert_id AND (@admin_only_too::boolean OR NOT (f.admins_only OR run_answer_kept_with_admins(r.id, '{}')))
ORDER BY v.created_at DESC, v.run_id
LIMIT @row_limit;

-- name: SetAlertRecovery :one
UPDATE alerts SET recovery = sqlc.narg('recovery'), recovery_at = sqlc.narg('recovery_at')
WHERE id = @id
RETURNING *;

-- name: ListAlertsToCheckOfRun :many
WITH named AS (
  SELECT object ->> 'kind' AS kind, object ->> 'id' AS id
  FROM runs r CROSS JOIN LATERAL jsonb_path_query(r.input, '$.context[*]') object WHERE r.id = @run_id
  UNION
  SELECT object ->> 'kind', object ->> 'id'
  FROM runs r JOIN messages m ON m.id = r.message_id CROSS JOIN LATERAL jsonb_path_query(m.refs, '$.objects[*]') object WHERE r.id = @run_id
)
SELECT a.id FROM alerts a
WHERE a.id::text IN (SELECT n.id FROM named n WHERE n.kind = 'alert')
  OR a.state = 'firing' AND lower(a.service) IN (SELECT lower(n.id) FROM named n WHERE n.kind = 'service')
ORDER BY a.id;

-- name: ListDueAlertRecoveries :many
SELECT * FROM alerts
WHERE recovery = 'pending' AND recovery_at <= @now
ORDER BY recovery_at, id
LIMIT @row_limit;

-- name: FinishAlertRecovery :one
UPDATE alerts SET recovery = @recovery::text, recovery_at = @checked_at
WHERE id = @id AND recovery = 'pending' AND recovery_at = @due_at
RETURNING *;
