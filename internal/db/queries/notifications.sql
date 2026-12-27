-- name: GetMailServer :one
SELECT * FROM mail_servers;

-- name: GetMailServerForUpdate :one
SELECT * FROM mail_servers FOR UPDATE;

-- name: InsertMailServer :one
INSERT INTO mail_servers (host, port, security, username, password_ciphertext, from_address, allow_private, private_granted, updated_by_name, id)
VALUES (@host, @port, @security, sqlc.narg('username'), @password_ciphertext, @from_address, @allow_private, @private_granted, @updated_by_name, @id)
RETURNING *;

-- name: UpdateMailServer :one
UPDATE mail_servers
SET host = @host,
  port = @port,
  security = @security,
  username = sqlc.narg('username'),
  password_ciphertext = @password_ciphertext,
  from_address = @from_address,
  allow_private = @allow_private,
  private_granted = @private_granted,
  updated_by_name = @updated_by_name,
  updated_at = clock_timestamp()
WHERE id = @id
RETURNING *;

-- name: DeleteMailServer :one
DELETE FROM mail_servers RETURNING *;

-- name: NotifyUser :many
INSERT INTO notifications (user_id, channel, kind)
SELECT u.id, 'email', @kind
FROM users u JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id = @user_id AND u.deactivated_at IS NULL
RETURNING id;

-- name: NotifyUserGroup :many
INSERT INTO notifications (user_id, channel, kind)
SELECT u.id, 'email', @kind
FROM team_members tm
JOIN users u ON u.id = tm.user_id
JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE tm.team_id = @team_id AND u.deactivated_at IS NULL
RETURNING id;

-- name: LockAlertNotifications :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: NotifyServiceOwners :execrows
WITH opened AS (
  SELECT a.id, s.owner_user_id, s.owner_team_id
  FROM alerts a JOIN services s ON lower(s.name) = lower(a.service) AND s.workspace_id = a.workspace_id
  WHERE a.id = ANY(@alert_ids::uuid[]) AND a.workspace_id = current_setting('observebase.workspace_id')::uuid
), owners AS (
  SELECT owner_user_id AS user_id, id FROM opened WHERE owner_user_id IS NOT NULL
  UNION
  SELECT tm.user_id, o.id FROM opened o JOIN team_members tm ON tm.team_id = o.owner_team_id AND tm.workspace_id = current_setting('observebase.workspace_id')::uuid
), targets AS (
  SELECT u.id AS user_id, array_agg(w.id ORDER BY w.id) AS alert_ids
  FROM owners w
  JOIN users u ON u.id = w.user_id AND u.deactivated_at IS NULL
  JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.role <> 'auditor' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
  WHERE EXISTS (SELECT 1 FROM mail_servers ms WHERE ms.workspace_id = m.workspace_id)
  GROUP BY u.id
), joined AS (
  UPDATE notifications n
  SET alert_ids = ARRAY(SELECT DISTINCT unnest(n.alert_ids || t.alert_ids))
  FROM targets t
  WHERE n.user_id = t.user_id AND n.kind = 'alert' AND n.state = 'waiting' AND n.attempts = 0 AND n.next_attempt_at > clock_timestamp()
  RETURNING n.user_id
)
INSERT INTO notifications (user_id, channel, kind, alert_ids, next_attempt_at)
SELECT t.user_id, 'email', 'alert', t.alert_ids, clock_timestamp() + make_interval(secs => @wait_seconds::double precision)
FROM targets t
WHERE t.user_id NOT IN (SELECT user_id FROM joined);

-- name: NotifyAskedPerson :exec
INSERT INTO notifications (user_id, channel, kind, question_id, next_attempt_at)
SELECT u.id, 'email', 'question', q.id, clock_timestamp() + make_interval(secs => @wait_seconds::double precision)
FROM run_questions q
JOIN runs r ON r.id = q.run_id
JOIN users u ON u.id = r.requested_by_id AND r.requested_by_kind = 'user' AND u.deactivated_at IS NULL
JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = q.workspace_id
WHERE q.id = @question_id::uuid AND q.workspace_id = current_setting('observebase.workspace_id')::uuid
  AND EXISTS (SELECT 1 FROM mail_servers ms WHERE ms.workspace_id = q.workspace_id);

-- name: GetNotifiedQuestion :one
SELECT q.run_id, q.expires_at, coalesce(r.agent_name, 'Observer')::text AS agent_name
FROM run_questions q JOIN runs r ON r.id = q.run_id
WHERE q.id = @id;

-- name: ListNotifiedAlerts :many
SELECT * FROM alerts WHERE id = ANY(@ids::uuid[]) ORDER BY started_at DESC, id LIMIT @row_limit;

-- name: ListNotifications :many
SELECT n.*, u.name AS user_name, u.email AS user_email
FROM notifications n JOIN users u ON u.id = n.user_id
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: CountNotifications :one
SELECT count(*)::integer FROM notifications;

-- name: ClaimNotification :one
UPDATE notifications
SET lease_id = gen_random_uuid(),
  lease_until = clock_timestamp() + make_interval(secs => @lease_seconds::double precision)
WHERE id = (
  SELECT n.id FROM notifications n
  WHERE n.state = 'waiting'
    AND n.next_attempt_at <= clock_timestamp()
    AND (n.lease_until IS NULL OR n.lease_until < clock_timestamp())
  ORDER BY n.next_attempt_at, n.id
  FOR UPDATE SKIP LOCKED
  LIMIT 1
)
RETURNING *, (created_at < clock_timestamp() - make_interval(secs => @give_up_seconds::double precision))::boolean AS expired;

-- name: NotificationRecipient :one
SELECT u.email, u.name
FROM users u JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.id = @user_id AND u.deactivated_at IS NULL AND (m.role <> 'auditor' OR @kind::text <> 'alert');

-- name: FinishNotification :execrows
UPDATE notifications
SET state = @state,
  attempts = attempts + @attempted::integer,
  error_code = sqlc.narg('error_code'),
  status_code = sqlc.narg('status_code'),
  finished_at = clock_timestamp(),
  lease_id = NULL,
  lease_until = NULL
WHERE id = @id AND lease_id = @lease_id AND state = 'waiting';

-- name: RetryNotification :execrows
UPDATE notifications
SET attempts = attempts + 1,
  error_code = @error_code,
  status_code = sqlc.narg('status_code'),
  next_attempt_at = clock_timestamp() + make_interval(secs => @retry_in_seconds::double precision),
  lease_id = NULL,
  lease_until = NULL
WHERE id = @id AND lease_id = @lease_id AND state = 'waiting';

-- name: ReleaseNotification :execrows
UPDATE notifications SET lease_id = NULL, lease_until = NULL WHERE id = @id AND lease_id = @lease_id;

-- name: PruneNotifications :execrows
DELETE FROM notifications
WHERE id IN (SELECT old.id FROM notifications old WHERE old.finished_at < @cutoff ORDER BY old.finished_at, old.id LIMIT @batch);
