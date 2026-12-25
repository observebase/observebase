-- name: UpsertUser :one
INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups, first_user)
VALUES (@oidc_issuer, @oidc_subject, @email, @name, coalesce(@groups::text[], '{}'), NOT EXISTS (SELECT 1 FROM users))
ON CONFLICT (oidc_issuer, oidc_subject)
DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name, groups = EXCLUDED.groups,
  last_login_at = CASE WHEN users.deactivated_at IS NULL THEN now() ELSE users.last_login_at END,
  last_seen_at = CASE WHEN users.deactivated_at IS NULL THEN now() ELSE users.last_seen_at END
RETURNING id, email, name, created_at, deactivated_at, first_user, install_admin_source AS install_superuser_source, (xmax = 0)::boolean AS inserted;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, expires_at, from_link) VALUES (@token_hash, @user_id, @expires_at, @from_link);

-- name: GetSessionUser :one
SELECT u.id, u.email, u.name, u.last_seen_at, coalesce(m.role, '')::text AS role, u.install_admin_source AS install_superuser_source, s.id AS session_id, (s.cli_access IS NOT DISTINCT FROM 'write')::boolean AS cli_writes, s.from_link, u.groups
FROM sessions s JOIN users u ON u.id = s.user_id
LEFT JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE s.token_hash = @token_hash AND s.kind = @kind AND s.expires_at > now() AND u.deactivated_at IS NULL;

-- name: ListUserWorkspaces :many
SELECT w.id, w.slug, w.name, w.state, (CASE WHEN u.install_admin_source IS NOT NULL THEN 'superuser' ELSE m.role END)::text AS role
FROM users u CROSS JOIN workspaces w
LEFT JOIN workspace_members m ON m.workspace_id = w.id AND m.user_id = u.id AND m.state = 'active'
WHERE u.id = $1 AND w.state IN ('active', 'suspended') AND (m.user_id IS NOT NULL OR u.install_admin_source IS NOT NULL)
ORDER BY m.created_at NULLS LAST, w.created_at, w.id;

-- name: TouchUserSeen :exec
UPDATE users SET last_seen_at = now()
WHERE id = @id AND last_seen_at < now() - @min_age::interval;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: PruneExpiredSessions :execrows
DELETE FROM sessions WHERE ctid IN (SELECT ctid FROM sessions WHERE expires_at <= now() LIMIT 10000);

-- name: CreateLoginState :execrows
INSERT INTO login_states (kind, state_hash, data, expires_at)
SELECT 'oidc', @state_hash::bytea, jsonb_build_object('nonce', @nonce::text, 'code_verifier', @code_verifier::text, 'return_to', @return_to::text), @expires_at::timestamptz
WHERE (SELECT count(*) FROM login_states WHERE kind = 'oidc' AND expires_at > now()) < @max_outstanding::bigint;

-- name: ConsumeLoginState :one
DELETE FROM login_states
WHERE kind = 'oidc' AND state_hash = $1 AND expires_at > now()
RETURNING (data->>'nonce')::text AS nonce, (data->>'code_verifier')::text AS code_verifier, (data->>'return_to')::text AS return_to;

-- name: DeleteExpiredLoginStates :execrows
DELETE FROM login_states WHERE expires_at <= now();

-- name: ListInstallSuperuserContacts :many
SELECT name, email FROM users
WHERE install_admin_source IS NOT NULL AND deactivated_at IS NULL
ORDER BY created_at, id
LIMIT @row_limit;

-- name: ListBrowserSessions :many
SELECT id, created_at, expires_at, (token_hash = @current_hash)::boolean AS current FROM sessions
WHERE user_id = @user_id AND kind = 'browser' AND expires_at > now()
ORDER BY created_at DESC, id DESC;

-- name: EndBrowserSession :one
DELETE FROM sessions WHERE id = @id AND user_id = @user_id AND kind = 'browser' AND expires_at > now()
RETURNING (token_hash = @current_hash)::boolean AS current;

-- name: EndOtherBrowserSessions :one
WITH ended AS (
    DELETE FROM sessions WHERE user_id = @user_id AND kind = 'browser' AND token_hash <> @current_hash RETURNING expires_at
)
SELECT (count(*) FILTER (WHERE expires_at > now()))::integer AS ended FROM ended;

-- name: HasUsers :one
SELECT EXISTS (SELECT 1 FROM users);

-- name: CreateSignInLink :one
INSERT INTO login_states (kind, state_hash, user_id, expires_at)
VALUES ('link', @state_hash::bytea, @user_id, now() + make_interval(secs => @ttl_seconds::float8))
RETURNING expires_at;

-- name: ConsumeSignInLink :one
DELETE FROM login_states
WHERE kind = 'link' AND state_hash = @state_hash::bytea AND expires_at > now()
RETURNING user_id;

-- name: SignInLinkUser :one
UPDATE users SET last_login_at = now(), last_seen_at = now()
WHERE id = $1 AND deactivated_at IS NULL
RETURNING id;

-- name: ListAdminsForLinks :many
SELECT u.id, u.email FROM users u
LEFT JOIN workspace_members m ON m.user_id = u.id AND m.state = 'active' AND m.role = 'admin' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE u.deactivated_at IS NULL AND (u.install_admin_source IS NOT NULL OR m.user_id IS NOT NULL)
ORDER BY u.email, u.id;

-- name: MoveLinkUserToProvider :execrows
UPDATE users SET oidc_issuer = @oidc_issuer, oidc_subject = @oidc_subject
WHERE users.oidc_issuer = @link_issuer AND lower(users.email) = lower(@email::text)
  AND NOT EXISTS (SELECT 1 FROM users known WHERE known.oidc_issuer = @oidc_issuer AND known.oidc_subject = @oidc_subject);

-- name: InsertProvisionedUser :one
INSERT INTO users (oidc_issuer, oidc_subject, email, name)
VALUES (@oidc_issuer, @oidc_subject, @email, @name)
ON CONFLICT (oidc_issuer, oidc_subject) DO NOTHING
RETURNING id;

-- name: UpdateProvisionedUser :exec
UPDATE users SET oidc_subject = @oidc_subject, email = @email, name = @name
WHERE id = @id AND oidc_issuer = @oidc_issuer;

-- name: IsInvited :one
SELECT EXISTS (SELECT 1 FROM workspace_members WHERE state = 'invited' AND lower(email) = lower(@email::text));

-- name: UserHoldsAdmin :one
SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = @id AND (u.first_user OR u.install_admin_source IS NOT NULL
  OR EXISTS (SELECT 1 FROM workspace_members m WHERE m.user_id = u.id AND 'admin' IN (m.role, m.manual_role))));

-- name: LockProvisionedUser :one
SELECT oidc_subject, email, name FROM users WHERE id = @id AND oidc_issuer = @oidc_issuer FOR UPDATE;

-- name: FindProvisionedUser :one
SELECT id FROM users WHERE oidc_issuer = @oidc_issuer AND oidc_subject = @oidc_subject;

-- name: ListProvisionedUsers :many
SELECT id, oidc_subject, email, name, deactivated_at FROM users
WHERE oidc_issuer = @oidc_issuer AND id = ANY(@ids::uuid[]);
