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
WHERE u.id = @user_id AND u.deactivated_at IS NULL;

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
