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
