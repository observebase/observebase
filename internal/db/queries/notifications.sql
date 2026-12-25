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
FROM users u JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active'
WHERE u.id = @user_id AND u.deactivated_at IS NULL
RETURNING id;

-- name: NotifyUserGroup :many
INSERT INTO notifications (user_id, channel, kind)
SELECT u.id, 'email', @kind
FROM team_members tm
JOIN users u ON u.id = tm.user_id
JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active'
WHERE tm.team_id = @team_id AND u.deactivated_at IS NULL
RETURNING id;

-- name: ListNotifications :many
SELECT n.*, u.name AS user_name, u.email AS user_email
FROM notifications n JOIN users u ON u.id = n.user_id
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.narg('lim')::int OFFSET @row_offset::int;

-- name: CountNotifications :one
SELECT count(*)::integer FROM notifications;
