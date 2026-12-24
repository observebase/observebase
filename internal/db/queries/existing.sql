-- name: ExistingCandidates :many
WITH dashboard_hits AS (
  SELECT d.id FROM dashboard_versions v
  JOIN live_dashboards d ON d.id = v.dashboard_id AND d.latest_version = v.version
  WHERE 'dashboard' = ANY(@kinds::text[]) AND dashboard_search_vector(v.spec) @@ any_words_query(@words::text[], 'ABCD')
  UNION SELECT t.dashboard_id FROM query_terms t WHERE t.subject_kind = 'dashboard' AND 'dashboard' = ANY(@kinds::text[]) AND t.metrics && @metrics::text[]
  UNION SELECT t.dashboard_id FROM query_terms t WHERE t.subject_kind = 'dashboard' AND 'dashboard' = ANY(@kinds::text[]) AND t.metric_prefixes && @words::text[]
  UNION SELECT t.dashboard_id FROM query_terms t WHERE t.subject_kind = 'dashboard' AND 'dashboard' = ANY(@kinds::text[]) AND t.selectors && @selectors::text[]
  UNION SELECT t.dashboard_id FROM query_terms t WHERE t.subject_kind = 'dashboard' AND 'dashboard' = ANY(@kinds::text[]) AND t.services && @services::text[]
),
dashboard_top AS (
  SELECT d.id,
    coalesce(ts_rank_cd(dashboard_search_vector(v.spec), any_words_query(@words::text[], 'ABCD'), 1), 0)::float8
      + coalesce(t.metrics && @metrics::text[], false)::int + coalesce(t.metric_prefixes && @words::text[], false)::int
      + coalesce(t.selectors && @selectors::text[], false)::int + coalesce(t.services && @services::text[], false)::int AS score,
    d.updated_at
  FROM dashboard_hits h
  JOIN live_dashboards d ON d.id = h.id
  JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
  LEFT JOIN query_terms t ON t.subject_id = d.id
  WHERE d.folder_id = ANY(@folders::uuid[])
  ORDER BY score DESC, d.updated_at DESC, d.id
  LIMIT @row_limit::integer
),
observation_hits AS (
  SELECT o.id FROM live_observations o
  WHERE 'observation' = ANY(@kinds::text[]) AND observation_search_vector(o.title, o.summary) @@ any_words_query(@words::text[], 'ABCD')
  UNION SELECT t.observation_id FROM query_terms t WHERE t.subject_kind = 'observation' AND 'observation' = ANY(@kinds::text[]) AND t.metrics && @metrics::text[]
  UNION SELECT t.observation_id FROM query_terms t WHERE t.subject_kind = 'observation' AND 'observation' = ANY(@kinds::text[]) AND t.metric_prefixes && @words::text[]
  UNION SELECT t.observation_id FROM query_terms t WHERE t.subject_kind = 'observation' AND 'observation' = ANY(@kinds::text[]) AND t.selectors && @selectors::text[]
  UNION SELECT t.observation_id FROM query_terms t WHERE t.subject_kind = 'observation' AND 'observation' = ANY(@kinds::text[]) AND t.services && @services::text[]
),
observation_top AS (
  SELECT o.id,
    coalesce(ts_rank_cd(observation_search_vector(o.title, o.summary), any_words_query(@words::text[], 'ABCD'), 1), 0)::float8
      + coalesce(t.metrics && @metrics::text[], false)::int + coalesce(t.metric_prefixes && @words::text[], false)::int
      + coalesce(t.selectors && @selectors::text[], false)::int + coalesce(t.services && @services::text[], false)::int AS score,
    o.updated_at
  FROM observation_hits h
  JOIN live_observations o ON o.id = h.id
  LEFT JOIN query_terms t ON t.subject_id = o.id
  WHERE o.folder_id = ANY(@folders::uuid[])
  ORDER BY score DESC, o.updated_at DESC, o.id
  LIMIT @row_limit::integer
)
SELECT 'dashboard'::text AS kind, d.id, d.folder_id, f.title AS folder_title, d.title, d.updated_at AS changed_at,
  d.created_by_name AS owner, v.author_name AS changed_by,
  coalesce(t.data_panels, 0)::integer AS data_panels,
  ARRAY(SELECT u.w FROM unnest(@words::text[]) AS u(w) WHERE x.vec @@ any_words_query(ARRAY[u.w], 'A'))::text[] AS title_words,
  ARRAY(SELECT u.w FROM unnest(@words::text[]) AS u(w) WHERE x.vec @@ any_words_query(ARRAY[u.w], 'AB'))::text[] AS body_words,
  ARRAY(SELECT u.m FROM unnest(@metrics::text[]) AS u(m) WHERE u.m = ANY(coalesce(t.metrics, '{}')))::text[] AS matched_metrics,
  ARRAY(SELECT u.s FROM unnest(@services::text[]) AS u(s) WHERE u.s = ANY(coalesce(t.services, '{}')))::text[] AS matched_services,
  ARRAY(SELECT u.s FROM unnest(@selectors::text[]) AS u(s) WHERE u.s = ANY(coalesce(t.selectors, '{}')))::text[] AS matched_selectors,
  coalesce(cardinality(t.metrics), 0)::integer AS metric_total,
  coalesce(t.metric_prefixes, '{}')::text[] AS metric_prefixes,
  ARRAY(SELECT (SELECT count(*) FROM unnest(coalesce(t.metrics, '{}')) AS m WHERE left(m, length(u.w) + 1) = u.w || '_')::integer
    FROM unnest(@words::text[]) WITH ORDINALITY AS u(w, n) ORDER BY u.n)::integer[] AS prefix_counts,
  coalesce(t.datasource_types, '{}')::text[] AS datasource_types,
  coalesce(t.datasource_uids, '{}')::text[] AS datasource_uids
FROM dashboard_top top
JOIN live_dashboards d ON d.id = top.id
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
JOIN folders f ON f.id = d.folder_id
LEFT JOIN query_terms t ON t.subject_id = d.id
CROSS JOIN LATERAL (SELECT dashboard_search_vector(v.spec) AS vec) x
UNION ALL
SELECT 'observation'::text AS kind, o.id, o.folder_id, f.title AS folder_title, o.title, o.updated_at AS changed_at,
  o.created_by_name AS owner, ''::text AS changed_by,
  coalesce(t.data_panels, 0)::integer AS data_panels,
  ARRAY(SELECT u.w FROM unnest(@words::text[]) AS u(w) WHERE x.vec @@ any_words_query(ARRAY[u.w], 'A'))::text[] AS title_words,
  ARRAY(SELECT u.w FROM unnest(@words::text[]) AS u(w) WHERE x.vec @@ any_words_query(ARRAY[u.w], 'AB'))::text[] AS body_words,
  ARRAY(SELECT u.m FROM unnest(@metrics::text[]) AS u(m) WHERE u.m = ANY(coalesce(t.metrics, '{}')))::text[] AS matched_metrics,
  ARRAY(SELECT u.s FROM unnest(@services::text[]) AS u(s) WHERE u.s = ANY(coalesce(t.services, '{}')))::text[] AS matched_services,
  ARRAY(SELECT u.s FROM unnest(@selectors::text[]) AS u(s) WHERE u.s = ANY(coalesce(t.selectors, '{}')))::text[] AS matched_selectors,
  coalesce(cardinality(t.metrics), 0)::integer AS metric_total,
  coalesce(t.metric_prefixes, '{}')::text[] AS metric_prefixes,
  ARRAY(SELECT (SELECT count(*) FROM unnest(coalesce(t.metrics, '{}')) AS m WHERE left(m, length(u.w) + 1) = u.w || '_')::integer
    FROM unnest(@words::text[]) WITH ORDINALITY AS u(w, n) ORDER BY u.n)::integer[] AS prefix_counts,
  coalesce(t.datasource_types, '{}')::text[] AS datasource_types,
  coalesce(t.datasource_uids, '{}')::text[] AS datasource_uids
FROM observation_top top
JOIN live_observations o ON o.id = top.id
JOIN folders f ON f.id = o.folder_id
LEFT JOIN query_terms t ON t.subject_id = o.id
CROSS JOIN LATERAL (SELECT observation_search_vector(o.title, o.summary) AS vec) x;

-- name: ExistingChecked :one
SELECT
  (SELECT count(*) FROM live_dashboards dashboards WHERE folder_id = ANY(@folders::uuid[]))::integer AS dashboards,
  (SELECT count(*) FROM live_observations observations WHERE folder_id = ANY(@folders::uuid[]))::integer AS observations,
  (SELECT count(*) FROM live_dashboards d LEFT JOIN query_terms t ON t.subject_id = d.id
    WHERE d.folder_id = ANY(@folders::uuid[]) AND (t.subject_id IS NULL OR t.extractor < @extractor::smallint))::integer
  + (SELECT count(*) FROM live_observations o LEFT JOIN query_terms t ON t.subject_id = o.id
    WHERE o.folder_id = ANY(@folders::uuid[]) AND (t.subject_id IS NULL OR t.extractor < @extractor::smallint))::integer AS not_indexed;

-- name: ExistingResolve :many
SELECT 'dashboard'::text AS kind, d.id, d.folder_id, f.title AS folder_title, d.title, d.updated_at AS changed_at,
  d.created_by_name AS owner, v.author_name AS changed_by
FROM live_dashboards d
JOIN dashboard_versions v ON v.dashboard_id = d.id AND v.version = d.latest_version
JOIN folders f ON f.id = d.folder_id
WHERE d.id = ANY(@dashboards::uuid[]) AND d.folder_id = ANY(@folders::uuid[])
UNION ALL
SELECT 'observation'::text AS kind, o.id, o.folder_id, f.title AS folder_title, o.title, o.updated_at AS changed_at,
  o.created_by_name AS owner, ''::text AS changed_by
FROM live_observations o
JOIN folders f ON f.id = o.folder_id
WHERE o.id = ANY(@observations::uuid[]) AND o.folder_id = ANY(@folders::uuid[]);
