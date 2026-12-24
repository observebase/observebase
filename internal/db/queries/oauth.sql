-- name: CreateOAuthClient :one
INSERT INTO oauth_clients (name, redirect_uris)
SELECT sqlc.narg('name')::text, @redirect_uris::text[]
WHERE (
  SELECT count(*) FROM oauth_clients c
  WHERE NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = c.id)
) < @max_unused::bigint
RETURNING id, name, redirect_uris, registered_at;

-- name: GetOAuthClient :one
SELECT id, name, redirect_uris, registered_at FROM oauth_clients WHERE id = $1;

-- name: CreateOAuthRequest :one
INSERT INTO login_states (kind, client_id, redirect_uri, code_challenge, browser_hash, data, expires_at)
SELECT 'oauth', @client_id::text, @redirect_uri::text, @code_challenge::text, @browser_hash::bytea,
  jsonb_strip_nulls(jsonb_build_object('state', sqlc.narg('state')::text, 'resource', @resource::text)), @expires_at::timestamptz
WHERE (SELECT count(*) FROM login_states WHERE kind = 'oauth' AND expires_at > now()) < @max_outstanding::bigint
RETURNING id;

-- name: GetOAuthRequest :one
SELECT r.id, c.id AS client_id, r.redirect_uri::text AS redirect_uri, (r.data->>'resource')::text AS resource, r.expires_at, r.browser_hash::bytea AS browser_hash, c.name AS client_name, c.registered_at AS client_registered_at, c.redirect_uris AS client_redirect_uris
FROM login_states r
JOIN oauth_clients c ON c.id = r.client_id
WHERE r.kind = 'oauth' AND r.id = $1 AND r.expires_at > now();

-- name: ConsumeOAuthRequest :one
DELETE FROM login_states
WHERE kind = 'oauth' AND id = @id AND expires_at > now() AND browser_hash = @browser_hash
RETURNING client_id::text AS client_id, redirect_uri::text AS redirect_uri, coalesce(data->>'state', '')::text AS state, code_challenge::text AS code_challenge, (data->>'resource')::text AS resource;

-- name: LockOAuthUser :exec
SELECT pg_advisory_xact_lock(hashtextextended('oauth_user:' || CAST(@user_id::uuid AS text), 0));

-- name: CountOAuthSlots :one
SELECT ((SELECT count(*) FROM oauth_grants g
        WHERE g.user_id = @user_id AND oauth_grant_live(g))
     + (SELECT count(DISTINCT c.client_id) FROM oauth_codes c
        WHERE c.user_id = @user_id AND c.used_at IS NULL AND c.expires_at > now()
          AND NOT EXISTS (SELECT 1 FROM oauth_grants g
                          WHERE g.client_id = c.client_id AND g.user_id = c.user_id
                            AND oauth_grant_live(g))))::bigint AS slots;

-- name: HoldsOAuthSlot :one
SELECT (EXISTS (
  SELECT 1 FROM oauth_grants g
  WHERE g.client_id = @client_id AND g.user_id = @user_id AND oauth_grant_live(g)
) OR EXISTS (
  SELECT 1 FROM oauth_codes c
  WHERE c.client_id = @client_id AND c.user_id = @user_id AND c.used_at IS NULL AND c.expires_at > now()
))::boolean AS holds;

-- name: HasLiveOAuthGrant :one
SELECT EXISTS (
  SELECT 1 FROM oauth_grants
  WHERE client_id = @client_id AND user_id = @user_id AND oauth_grant_live(oauth_grants)
);

-- name: CreateOAuthCode :exec
INSERT INTO oauth_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource, expires_at)
VALUES (@code_hash, @client_id, @user_id, @redirect_uri, @code_challenge, @resource, @expires_at);

-- name: UseOAuthCode :one
UPDATE oauth_codes SET used_at = now(), grant_id = @grant_id
WHERE code_hash = @code_hash AND used_at IS NULL AND expires_at > now()
RETURNING client_id, user_id, redirect_uri, code_challenge, resource;

-- name: GetOAuthCode :one
SELECT client_id, user_id, redirect_uri, code_challenge, resource, expires_at, used_at, grant_id, now()::timestamptz AS db_now
FROM oauth_codes
WHERE code_hash = $1
FOR UPDATE;

-- name: ReplaceLiveOAuthGrant :exec
UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'replaced'
WHERE client_id = $1 AND user_id = $2 AND revoked_at IS NULL;

-- name: CreateOAuthGrant :one
INSERT INTO oauth_grants (client_id, user_id, resource, expires_at)
VALUES (@client_id, @user_id, @resource, @expires_at)
RETURNING id, created_at, expires_at;

-- name: CreateOAuthToken :exec
INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at)
VALUES (@token_hash, @grant_id, @kind, @expires_at);

-- name: SetOAuthGrantExpiry :exec
UPDATE oauth_grants SET expires_at = @expires_at WHERE id = @id;

-- name: GetOAuthRefresh :one
SELECT t.grant_id, t.expires_at, t.rotated_at, g.client_id, g.user_id, g.resource, g.created_at, g.revoked_at, g.revoked_reason, now()::timestamptz AS db_now
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
WHERE t.token_hash = $1 AND t.kind = 'refresh'
FOR UPDATE OF t, g;

-- name: RotateOAuthRefresh :exec
UPDATE oauth_tokens SET rotated_at = now() WHERE token_hash = $1;

-- name: GetOAuthAccess :one
SELECT g.id, g.user_id, g.last_used_at, g.mode, g.resource, c.name
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
JOIN oauth_clients c ON c.id = g.client_id
WHERE t.token_hash = @token_hash
  AND t.kind = 'access'
  AND t.expires_at > now()
  AND oauth_grant_live(g);

-- name: TouchOAuthGrant :exec
UPDATE oauth_grants SET last_used_at = now()
WHERE id = @id AND (last_used_at IS NULL OR last_used_at < now() - @min_age::interval);

-- name: GetOAuthTokenGrant :one
SELECT t.grant_id, g.client_id
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
WHERE t.token_hash = $1;

-- name: RevokeOAuthGrant :execrows
UPDATE oauth_grants SET revoked_at = now(), revoked_reason = @reason::text, revoked_by = sqlc.narg('by')::uuid
WHERE id = @id AND revoked_at IS NULL;

-- name: DeleteUnusedUserOAuthCodes :execrows
DELETE FROM oauth_codes WHERE user_id = @user_id AND used_at IS NULL;

-- name: RevokeUserOAuthGrants :execrows
UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'admin', revoked_by = sqlc.narg('by')::uuid
WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: CountLiveUserOAuthGrants :one
SELECT count(*) FROM oauth_grants WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: RevokeUserOAuthGrant :execrows
UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'user', revoked_by = @user_id
WHERE id = @id AND user_id = @user_id AND revoked_at IS NULL;

-- name: ListUserOAuthGrants :many
SELECT g.id, g.client_id, c.name AS client_name, c.redirect_uris AS client_redirect_uris,
       g.user_id, u.name AS user_name, u.email AS user_email,
       g.created_at, g.last_used_at, g.expires_at,
       g.mode, g.revoked_at, g.revoked_reason,
       w.seen_at AS worker_seen_at,
       EXISTS (
         SELECT 1 FROM runs r JOIN agents ra ON ra.id = r.agent_id
         WHERE r.state IN ('running', 'canceling') AND ra.grant_id = g.id AND r.lease_until > clock_timestamp()
       ) AS worker_working,
       clock_timestamp()::timestamptz AS checked_at
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
JOIN users u ON u.id = g.user_id
LEFT JOIN presence w ON w.kind = 'worker' AND w.id = 'mcp:' || g.id::text
WHERE g.user_id = @user_id
  AND (@include_ended::boolean OR oauth_grant_live(g))
  AND (sqlc.narg('before_created')::timestamptz IS NULL
       OR (g.created_at, g.id) < (sqlc.narg('before_created')::timestamptz, sqlc.narg('before_id')::uuid))
ORDER BY g.created_at DESC, g.id DESC
LIMIT @lim OFFSET @row_offset;

-- name: CountUserOAuthGrants :one
SELECT count(*) FROM oauth_grants g
WHERE g.user_id = @user_id
  AND (@include_ended::boolean OR oauth_grant_live(g));

-- name: SetMyOAuthGrantMode :one
WITH g AS (
  UPDATE oauth_grants og SET mode = @mode
  WHERE og.id = @id AND og.user_id = @user_id AND oauth_grant_live(og)
  RETURNING og.*
)
SELECT g.id, g.client_id, c.name AS client_name, c.redirect_uris AS client_redirect_uris,
       g.user_id, u.name AS user_name, u.email AS user_email,
       g.created_at, g.last_used_at, g.expires_at,
       g.mode, g.revoked_at, g.revoked_reason,
       w.seen_at AS worker_seen_at,
       EXISTS (
         SELECT 1 FROM runs r JOIN agents ra ON ra.id = r.agent_id
         WHERE r.state IN ('running', 'canceling') AND ra.grant_id = g.id AND r.lease_until > clock_timestamp()
       ) AS worker_working,
       clock_timestamp()::timestamptz AS checked_at
FROM g
JOIN oauth_clients c ON c.id = g.client_id
JOIN users u ON u.id = g.user_id
LEFT JOIN presence w ON w.kind = 'worker' AND w.id = 'mcp:' || g.id::text;

-- name: ListOAuthGrants :many
SELECT g.id, g.client_id, c.name AS client_name, c.redirect_uris AS client_redirect_uris,
       g.user_id, u.name AS user_name, u.email AS user_email,
       g.created_at, g.last_used_at, g.expires_at,
       g.mode, g.revoked_at, g.revoked_reason,
       w.seen_at AS worker_seen_at,
       EXISTS (
         SELECT 1 FROM runs r JOIN agents ra ON ra.id = r.agent_id
         WHERE r.state IN ('running', 'canceling') AND ra.grant_id = g.id AND r.lease_until > clock_timestamp()
       ) AS worker_working,
       clock_timestamp()::timestamptz AS checked_at
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
JOIN users u ON u.id = g.user_id
LEFT JOIN presence w ON w.kind = 'worker' AND w.id = 'mcp:' || g.id::text
WHERE (@include_ended::boolean OR oauth_grant_live(g))
  AND (sqlc.narg('before_created')::timestamptz IS NULL
       OR (g.created_at, g.id) < (sqlc.narg('before_created')::timestamptz, sqlc.narg('before_id')::uuid))
ORDER BY g.created_at DESC, g.id DESC
LIMIT @lim OFFSET @row_offset;

-- name: CountOAuthGrants :one
SELECT count(*) FROM oauth_grants g
WHERE (@include_ended::boolean OR oauth_grant_live(g));

-- name: PruneOAuthCodes :execrows
DELETE FROM oauth_codes
WHERE code_hash IN (
  SELECT old.code_hash FROM oauth_codes old
  WHERE old.expires_at < now() - interval '10 minutes'
  LIMIT 10000
);

-- name: PruneOAuthTokens :execrows
DELETE FROM oauth_tokens
WHERE token_hash IN (
  SELECT old.token_hash FROM oauth_tokens old
  WHERE old.expires_at < now()
  LIMIT 10000
);

-- name: PruneOAuthGrants :execrows
DELETE FROM oauth_grants
WHERE id IN (
  SELECT old.id FROM oauth_grants old
  WHERE coalesce(old.revoked_at, old.expires_at) < now() - interval '30 days'
  LIMIT 10000
);

-- name: PruneOAuthClients :execrows
DELETE FROM oauth_clients
WHERE id IN (
  SELECT old.id FROM oauth_clients old
  WHERE old.registered_at < now() - interval '24 hours'
    AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = old.id)
    AND NOT EXISTS (SELECT 1 FROM oauth_codes c WHERE c.client_id = old.id)
    AND NOT EXISTS (SELECT 1 FROM login_states r WHERE r.kind = 'oauth' AND r.client_id = old.id)
  LIMIT 10000
);

-- name: GetOAuthGrantSubject :one
SELECT c.name AS client_name, g.user_id, COALESCE(NULLIF(u.name, ''), u.email)::text AS user_name, g.mode
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
JOIN users u ON u.id = g.user_id
WHERE g.id = @id;
