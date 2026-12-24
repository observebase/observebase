-- name: UpsertQueryTerms :exec
INSERT INTO query_terms (
    subject_kind, dashboard_id, observation_id, version, extractor, datasource_uids, datasource_types, metrics,
    metric_prefixes, selectors, services, tables, data_panels, unparsed, truncated
) VALUES (
    @subject_kind, sqlc.narg('dashboard_id')::uuid, sqlc.narg('observation_id')::uuid, @version, @extractor, @datasource_uids, @datasource_types, @metrics,
    @metric_prefixes, @selectors, @services, @tables, @data_panels, @unparsed, @truncated
)
ON CONFLICT (workspace_id, subject_id) DO UPDATE SET
    version = EXCLUDED.version,
    extractor = EXCLUDED.extractor,
    datasource_uids = EXCLUDED.datasource_uids,
    datasource_types = EXCLUDED.datasource_types,
    metrics = EXCLUDED.metrics,
    metric_prefixes = EXCLUDED.metric_prefixes,
    selectors = EXCLUDED.selectors,
    services = EXCLUDED.services,
    tables = EXCLUDED.tables,
    data_panels = EXCLUDED.data_panels,
    unparsed = EXCLUDED.unparsed,
    truncated = EXCLUDED.truncated,
    indexed_at = now()
WHERE query_terms.subject_kind = 'observation'
   OR (query_terms.version, query_terms.extractor) < (EXCLUDED.version, EXCLUDED.extractor);

-- name: DashboardsNeedingQueryTerms :many
SELECT d.id, d.latest_version, v.spec
FROM live_dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
LEFT JOIN query_terms t ON t.subject_id = d.id
WHERE t.subject_id IS NULL OR t.extractor < @extractor::smallint OR t.version < d.latest_version
ORDER BY d.id
LIMIT @row_limit;

-- name: ObservationsNeedingQueryTerms :many
SELECT o.id
FROM live_observations o
LEFT JOIN query_terms t ON t.subject_id = o.id
WHERE t.subject_id IS NULL OR t.extractor < @extractor::smallint
ORDER BY o.id
LIMIT @row_limit;
