-- name: LockActiveUser :one
SELECT name FROM users WHERE id = @id AND deactivated_at IS NULL FOR UPDATE;

-- name: CreateCLILoginRequest :one
INSERT INTO login_states (kind, user_id, redirect_uri, code_challenge, browser_hash, data, expires_at)
SELECT 'cli', @user_id::uuid, @redirect_uri::text, @code_challenge::text, @browser_hash::bytea,
  jsonb_strip_nulls(jsonb_build_object('state', @state::text, 'label', sqlc.narg('label')::text, 'access', @access::text)),
  now() + make_interval(secs => @ttl_seconds::double precision)
WHERE (SELECT count(*) FROM login_states WHERE kind = 'cli' AND user_id = @user_id AND code_hash IS NULL AND expires_at > now()) < @max_pending::bigint
RETURNING id;

-- name: GetCLILoginRequest :one
SELECT id, user_id::uuid AS user_id, redirect_uri::text AS redirect_uri, coalesce(data->>'label', '')::text AS label, coalesce(data->>'access', 'read')::text AS access, browser_hash::bytea AS browser_hash, expires_at FROM login_states
WHERE kind = 'cli' AND id = @id AND code_hash IS NULL AND expires_at > now();

-- name: ApproveCLILoginRequest :one
UPDATE login_states SET code_hash = @code_hash, expires_at = now() + make_interval(secs => @ttl_seconds::double precision)
WHERE kind = 'cli' AND id = @id AND user_id = @user_id AND browser_hash = @browser_hash AND code_hash IS NULL AND expires_at > now()
RETURNING redirect_uri::text AS redirect_uri, coalesce(data->>'state', '')::text AS state;

-- name: DenyCLILoginRequest :one
DELETE FROM login_states
WHERE kind = 'cli' AND id = @id AND user_id = @user_id AND browser_hash = @browser_hash AND code_hash IS NULL AND expires_at > now()
RETURNING redirect_uri::text AS redirect_uri, coalesce(data->>'state', '')::text AS state;

-- name: ConsumeCLILoginCode :one
DELETE FROM login_states WHERE kind = 'cli' AND code_hash = @code_hash
RETURNING user_id::uuid AS user_id, redirect_uri::text AS redirect_uri, code_challenge::text AS code_challenge, coalesce(data->>'label', '')::text AS label, coalesce(data->>'access', 'read')::text AS access, expires_at > now() AS live;

-- name: EndOldestCLISessions :exec
DELETE FROM sessions WHERE id IN (
    SELECT s.id FROM sessions s WHERE s.user_id = @user_id AND s.kind = 'cli' AND s.expires_at > now()
    ORDER BY s.created_at DESC, s.id DESC OFFSET @keep::integer
);

-- name: CreateCLISession :one
INSERT INTO sessions (token_hash, user_id, expires_at, kind, label, cli_access) VALUES (@token_hash, @user_id, @expires_at, 'cli', @label, @access::text)
RETURNING id, expires_at;

-- name: ListCLISessions :many
SELECT id, label, coalesce(cli_access, 'read')::text AS access, created_at, expires_at FROM sessions
WHERE user_id = @user_id AND kind = 'cli' AND expires_at > now()
ORDER BY created_at DESC, id DESC;

-- name: EndCLISession :one
DELETE FROM sessions WHERE id = @id AND user_id = @user_id AND kind = 'cli'
RETURNING label;
