-- name: AddSeenServices :exec
INSERT INTO services (name)
SELECT DISTINCT ON (lower(n.name)) n.name FROM unnest(@names::text[]) AS n(name)
WHERE NOT EXISTS (SELECT 1 FROM services s WHERE lower(s.name) = lower(n.name))
ORDER BY lower(n.name), n.name
LIMIT @most::integer
ON CONFLICT (workspace_id, lower(name)) DO NOTHING;

-- name: CountStoredServices :one
SELECT count(*)::integer FROM services;

-- name: RecordServiceSources :exec
INSERT INTO service_sources (service_id, datasource_uid, signal, first_seen_at, last_seen_at)
SELECT s.id, @datasource_uid, @signal, @seen_at, @seen_at FROM services s
WHERE lower(s.name) IN (SELECT lower(n.name) FROM unnest(@names::text[]) AS n(name))
ORDER BY s.id
ON CONFLICT (workspace_id, service_id, datasource_uid, signal) DO UPDATE SET last_seen_at = greatest(service_sources.last_seen_at, excluded.last_seen_at);

-- name: RecordServiceDependencies :exec
INSERT INTO service_dependencies (caller_id, callee_id, datasource_uid, first_seen_at, last_seen_at)
SELECT DISTINCT a.id, b.id, @datasource_uid::text, @seen_at::timestamptz, @seen_at::timestamptz
FROM (SELECT unnest(@callers::text[]) AS caller, unnest(@callees::text[]) AS callee) AS e
JOIN services a ON lower(a.name) = lower(e.caller)
JOIN services b ON lower(b.name) = lower(e.callee)
WHERE a.id <> b.id
ORDER BY a.id, b.id
ON CONFLICT (workspace_id, caller_id, callee_id, datasource_uid) DO UPDATE SET last_seen_at = greatest(service_dependencies.last_seen_at, excluded.last_seen_at);

-- name: PruneServiceDependencies :exec
DELETE FROM service_dependencies WHERE last_seen_at < @before;

-- name: PruneServiceSources :exec
DELETE FROM service_sources WHERE last_seen_at < @before;

-- name: PruneSeenServices :exec
DELETE FROM services s WHERE NOT s.declared AND NOT EXISTS (SELECT 1 FROM service_sources x WHERE x.workspace_id = s.workspace_id AND x.service_id = s.id);
