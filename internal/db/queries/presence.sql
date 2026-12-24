-- name: UpsertServerInstance :exec
INSERT INTO presence (id, kind, version) VALUES (@id, 'server', @version)
ON CONFLICT (id) DO UPDATE SET seen_at = now(), version = EXCLUDED.version
WHERE presence.kind = 'server';

-- name: DeleteStaleServerInstances :exec
DELETE FROM presence WHERE kind = 'server' AND seen_at < now() - make_interval(secs => @stale_seconds::double precision);

-- name: CountLiveServerInstances :one
SELECT count(*)::int FROM presence WHERE kind = 'server' AND seen_at >= now() - make_interval(secs => @stale_seconds::double precision);

-- name: DeleteServerInstance :exec
DELETE FROM presence WHERE kind = 'server' AND id = @id;

-- name: TouchAgentWorker :exec
INSERT INTO presence (id, kind, principal_kind, principal_id, client, started_at, seen_at)
VALUES (@id, 'worker', @principal_kind::text, sqlc.narg('principal_id'), @client, clock_timestamp(), clock_timestamp())
ON CONFLICT (id) DO UPDATE SET client = EXCLUDED.client, seen_at = EXCLUDED.seen_at
WHERE presence.kind = 'worker';

-- name: PruneAgentWorkers :execrows
DELETE FROM presence w
WHERE w.kind = 'worker'
  AND ((w.principal_kind = 'mcp' AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.id = w.principal_id AND oauth_grant_live(g)))
    OR (w.principal_kind = 'service_account' AND NOT EXISTS (SELECT 1 FROM service_accounts s WHERE s.id = w.principal_id)));
