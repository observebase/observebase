-- name: CountAlertRules :one
SELECT count(*)::int FROM alert_rules;

-- name: InsertAlertRule :one
INSERT INTO alert_rules (name, kind, source, comparison, threshold, hold_seconds, interval_seconds, severity, state, created_by_kind, created_by_id, created_by_name)
VALUES (@name, @kind, @source, @comparison, @threshold, @hold_seconds, @interval_seconds, @severity, @state, @created_by_kind, @created_by_id, @created_by_name)
RETURNING *;

-- name: ListAlertRules :many
SELECT * FROM alert_rules ORDER BY lower(name), id;

-- name: ListDueAlertRules :many
SELECT * FROM alert_rules
WHERE state = 'active' AND next_due_at <= @now::timestamptz
ORDER BY next_due_at, id;

-- name: SetAlertRuleChecked :execrows
UPDATE alert_rules
SET status = @status, problem = @problem, series = @series, checked_at = @checked_at, next_due_at = @next_due_at
WHERE id = @id AND state = 'active' AND updated_at = @updated_at;

-- name: GetAlertRule :one
SELECT * FROM alert_rules WHERE id = @id;

-- name: LockAlertRule :one
SELECT * FROM alert_rules WHERE id = @id FOR UPDATE;

-- name: UpdateAlertRule :one
UPDATE alert_rules
SET name = @name, source = @source, comparison = @comparison, threshold = @threshold, hold_seconds = @hold_seconds, interval_seconds = @interval_seconds,
  severity = @severity, state = @state, status = @status, problem = @problem, series = @series, next_due_at = now(), updated_at = clock_timestamp()
WHERE id = @id
RETURNING *;

-- name: DeleteAlertRule :exec
DELETE FROM alert_rules WHERE id = @id;
