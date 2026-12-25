-- name: SearchWorkspace :many
WITH visible_dashboards AS NOT MATERIALIZED (
  SELECT d.id, d.folder_id, d.latest_version, d.updated_at
  FROM live_dashboards d
  WHERE d.folder_id = ANY(@folders::uuid[])
),
visible_annotations AS NOT MATERIALIZED (
  SELECT a.id, a.created_at, coalesce(d.folder_id, general_folder_id()) AS folder_id
  FROM annotations a
  LEFT JOIN live_dashboards d ON d.id = a.dashboard_id
  WHERE (a.dashboard_id IS NULL OR d.id IS NOT NULL)
    AND coalesce(d.folder_id, general_folder_id()) = ANY(@folders::uuid[])
),
visible_observations AS NOT MATERIALIZED (
  SELECT o.id, o.folder_id, o.updated_at
  FROM live_observations o
  WHERE o.folder_id = ANY(@folders::uuid[])
),
held_answers AS NOT MATERIALIZED (
  SELECT f.observation_id, b.position, f.title, f.markdown, f.root_cause_component
  FROM answers f
  JOIN observation_blocks b ON b.observation_id = f.observation_id AND (b.body ->> 'run_id')::uuid = f.answer_id
    AND b.kind = 'run' AND b.state = 'live' AND coalesce(b.body -> 'cites', '[]'::jsonb) IN ('[]'::jsonb, 'null'::jsonb)
  WHERE f.observation_id IS NOT NULL
    AND NOT EXISTS (
      SELECT 1 FROM observation_blocks t
      WHERE t.observation_id = f.observation_id AND t.run_id = f.run_id AND t.kind = 'text'
    )
),
observation_matches AS NOT MATERIALIZED (
  SELECT o.id AS observation_id,
    ts_rank_cd(observation_search_vector(o.title, o.summary), search_query(@words::text, sqlc.narg('prefix')::text), 1) AS rank
  FROM live_observations o
  JOIN visible_observations vo ON vo.id = o.id
  WHERE 'observation' = ANY(@kinds::text[])
    AND observation_search_vector(o.title, o.summary) @@ search_query(@words::text, sqlc.narg('prefix')::text)
  UNION ALL
  SELECT b.observation_id,
    ts_rank_cd(observation_block_search_vector(b.body), search_query(@words::text, sqlc.narg('prefix')::text), 1) AS rank
  FROM observation_blocks b
  JOIN visible_observations vo ON vo.id = b.observation_id
  WHERE 'observation' = ANY(@kinds::text[])
    AND b.kind = 'text' AND b.state = 'live'
    AND observation_block_search_vector(b.body) @@ search_query(@words::text, sqlc.narg('prefix')::text)
  UNION ALL
  SELECT f.observation_id,
    ts_rank_cd(answer_root_cause_search_vector(f.root_cause_component), search_query(@words::text, sqlc.narg('prefix')::text), 1) AS rank
  FROM answers f
  JOIN visible_observations vo ON vo.id = f.observation_id
  WHERE 'observation' = ANY(@kinds::text[])
    AND f.root_cause_component IS NOT NULL
    AND EXISTS (
      SELECT 1 FROM observation_blocks b
      WHERE b.observation_id = f.observation_id AND b.run_id = f.run_id AND b.kind = 'text' AND b.state = 'live'
    )
    AND answer_root_cause_search_vector(f.root_cause_component) @@ search_query(@words::text, sqlc.narg('prefix')::text)
  UNION ALL
  SELECT h.observation_id,
    ts_rank_cd(answer_search_vector(h.root_cause_component, h.title, h.markdown), search_query(@words::text, sqlc.narg('prefix')::text), 1) AS rank
  FROM held_answers h
  JOIN visible_observations vo ON vo.id = h.observation_id
  WHERE 'observation' = ANY(@kinds::text[])
    AND answer_search_vector(h.root_cause_component, h.title, h.markdown) @@ search_query(@words::text, sqlc.narg('prefix')::text)
),
hits AS (
  (SELECT 'dashboard'::text AS kind, v.dashboard_id AS id, d.updated_at AS changed_at, d.folder_id AS folder_id,
      'dashboard'::text AS subject_kind, v.dashboard_id AS subject_id,
      ts_rank_cd(dashboard_search_vector(v.spec), search_query(@words::text, sqlc.narg('prefix')::text), 1)
        * search_recency(d.updated_at, @as_of::timestamptz) AS score
    FROM dashboard_versions v
    JOIN visible_dashboards d ON d.id = v.dashboard_id AND v.version = d.latest_version
    WHERE 'dashboard' = ANY(@kinds::text[])
      AND dashboard_search_vector(v.spec) @@ search_query(@words::text, sqlc.narg('prefix')::text)
    ORDER BY score DESC, changed_at DESC, id
    LIMIT @row_window::integer)
  UNION ALL
  (SELECT 'annotation'::text AS kind, a.id AS id, a.created_at AS changed_at, va.folder_id AS folder_id, 'annotation'::text AS subject_kind, a.id AS subject_id,
      ts_rank_cd(annotation_search_vector(a.text, a.tags), search_query(@words::text, sqlc.narg('prefix')::text), 1)
        * search_recency(a.created_at, @as_of::timestamptz) AS score
    FROM annotations a
    JOIN visible_annotations va ON va.id = a.id
    WHERE 'annotation' = ANY(@kinds::text[])
      AND annotation_search_vector(a.text, a.tags) @@ search_query(@words::text, sqlc.narg('prefix')::text)
    ORDER BY score DESC, changed_at DESC, id
    LIMIT @row_window::integer)
  UNION ALL
  (SELECT 'observation'::text AS kind, vo.id AS id, vo.updated_at AS changed_at, vo.folder_id AS folder_id, 'observation'::text AS subject_kind, vo.id AS subject_id,
      max(om.rank) * search_recency(vo.updated_at, @as_of::timestamptz) AS score
    FROM observation_matches om
    JOIN visible_observations vo ON vo.id = om.observation_id
    GROUP BY vo.id, vo.updated_at, vo.folder_id
    ORDER BY score DESC, changed_at DESC, id
    LIMIT @row_window::integer)
  UNION ALL
  (SELECT 'comment'::text AS kind, m.id AS id, coalesce(m.edited_at, m.created_at) AS changed_at,
      coalesce(va.folder_id, vd.folder_id, vo.folder_id) AS folder_id,
      CASE WHEN va.id IS NOT NULL THEN 'annotation' WHEN vd.id IS NOT NULL THEN 'dashboard' ELSE 'observation' END AS subject_kind,
      coalesce(va.id, vd.id, vo.id) AS subject_id,
      ts_rank_cd(message_search_vector(m.body), search_query(@words::text, sqlc.narg('prefix')::text), 1)
        * search_recency(coalesce(m.edited_at, m.created_at), @as_of::timestamptz) AS score
    FROM messages m
    JOIN conversations c ON c.id = m.conversation_id AND c.visibility = 'shared'
    LEFT JOIN messages root ON root.id = m.thread_id
    CROSS JOIN LATERAL (SELECT
      (coalesce(root.refs, m.refs) #>> '{anchor,annotation_id}')::uuid AS annotation_id,
      coalesce(root.refs, m.refs) #>> '{anchor,kind}' AS anchor_kind) anchored
    LEFT JOIN visible_annotations va ON va.id = anchored.annotation_id
    LEFT JOIN visible_dashboards vd ON anchored.annotation_id IS NULL AND c.subject_kind = 'dashboard' AND vd.id = c.dashboard_id
    LEFT JOIN visible_observations vo ON anchored.annotation_id IS NULL AND c.subject_kind = 'observation' AND vo.id = c.observation_id
    WHERE 'comment' = ANY(@kinds::text[])
      AND message_search_vector(m.body) @@ search_query(@words::text, sqlc.narg('prefix')::text)
      AND m.kind IN ('message', 'run') AND m.state = 'sent'
      AND anchored.anchor_kind IS DISTINCT FROM 'answer'
      AND (vd.id IS NOT NULL OR va.id IS NOT NULL OR vo.id IS NOT NULL)
    ORDER BY score DESC, changed_at DESC, id
    LIMIT @row_window::integer)
  UNION ALL
  (SELECT 'saved_search'::text AS kind, s.id AS id, s.updated_at AS changed_at, s.folder_id AS folder_id, 'saved_search'::text AS subject_kind, s.id AS subject_id,
      ts_rank_cd(saved_search_search_vector(s.title, s.query, s.filters), search_query(@words::text, sqlc.narg('prefix')::text), 1)
        * search_recency(s.updated_at, @as_of::timestamptz) AS score
    FROM saved_searches s
    WHERE 'saved_search' = ANY(@kinds::text[])
      AND s.folder_id = ANY(@folders::uuid[])
      AND saved_search_search_vector(s.title, s.query, s.filters) @@ search_query(@words::text, sqlc.narg('prefix')::text)
    ORDER BY score DESC, changed_at DESC, id
    LIMIT @row_window::integer)
  UNION ALL
  (SELECT 'knowledge'::text AS kind, k.id AS id, k.updated_at AS changed_at, general_folder_id() AS folder_id, 'knowledge'::text AS subject_kind, k.id AS subject_id,
      ts_rank_cd(search_vector(k.title, search_words(k.services), k.body, ''), search_query(@words::text, sqlc.narg('prefix')::text), 1)
        * search_recency(k.updated_at, @as_of::timestamptz) AS score
    FROM knowledge k
    WHERE 'knowledge' = ANY(@kinds::text[])
      AND general_folder_id() = ANY(@folders::uuid[])
      AND search_vector(k.title, search_words(k.services), k.body, '') @@ search_query(@words::text, sqlc.narg('prefix')::text)
    ORDER BY score DESC, changed_at DESC, id
    LIMIT @row_window::integer)
),
page AS (
  SELECT h.kind, h.id, h.changed_at, h.folder_id, h.subject_kind, h.subject_id, h.score
  FROM hits h
  ORDER BY h.score DESC, h.changed_at DESC, h.kind, h.id
  OFFSET @row_offset::integer
  LIMIT @row_limit::integer
)
SELECT p.kind, p.id, p.score::float8 AS score, p.changed_at, p.folder_id, fo.title AS folder_title,
  p.subject_kind, p.subject_id,
  CASE p.subject_kind
    WHEN 'dashboard' THEN sd.title
    WHEN 'annotation' THEN split_part(sa.text, E'\n', 1)
    WHEN 'observation' THEN so.title
    WHEN 'knowledge' THEN sk.title
    ELSE ss.title
  END::text AS title,
  ts_headline('english',
    translate(CASE p.kind
      WHEN 'dashboard' THEN observespec_search_text(sv.spec)
      WHEN 'annotation' THEN sa.text
      WHEN 'comment' THEN message_search_text(m.body)
      WHEN 'knowledge' THEN sk.body
      WHEN 'observation' THEN concat_ws(E'\n', so.summary, (
        SELECT string_agg(x.markdown, E'\n' ORDER BY x.position)
        FROM (
          SELECT b.position, b.body ->> 'markdown' AS markdown
          FROM observation_blocks b
          WHERE b.observation_id = so.id AND b.kind = 'text' AND b.state = 'live'
          UNION ALL
          SELECT h.position, h.title || E'\n\n' || h.markdown
          FROM held_answers h
          WHERE h.observation_id = so.id
        ) x))
      ELSE coalesce(ss.query, '')
    END, chr(2) || chr(3), ''),
    search_query(@words::text, sqlc.narg('prefix')::text),
    'StartSel=' || chr(2) || ', StopSel=' || chr(3) || ', MaxWords=24, MinWords=8, MaxFragments=2, FragmentDelimiter=" ... "')::text AS headline,
  (CASE WHEN m.thread_id IS NOT NULL OR m.kind = 'message' THEN COALESCE(m.thread_id, m.id) END)::uuid AS thread_id,
  ad.id AS annotation_dashboard_id,
  ad.title AS annotation_dashboard_title,
  sa.time_from AS annotation_time_from,
  sa.time_to AS annotation_time_to,
  ss.kind AS saved_kind,
  ss.datasource_uid AS saved_datasource_uid,
  ss.query AS saved_query,
  ss.filters AS saved_filters,
  ss.time_from AS saved_time_from,
  ss.time_to AS saved_time_to
FROM page p
LEFT JOIN folders fo ON fo.id = p.folder_id
LEFT JOIN live_dashboards sd ON p.subject_kind = 'dashboard' AND sd.id = p.subject_id
LEFT JOIN dashboard_versions sv ON p.kind = 'dashboard' AND sv.dashboard_id = sd.id AND sv.version = sd.latest_version
LEFT JOIN annotations sa ON p.subject_kind = 'annotation' AND sa.id = p.subject_id
LEFT JOIN live_dashboards ad ON ad.id = sa.dashboard_id
LEFT JOIN live_observations so ON p.subject_kind = 'observation' AND so.id = p.subject_id
LEFT JOIN saved_searches ss ON p.subject_kind = 'saved_search' AND ss.id = p.subject_id
LEFT JOIN knowledge sk ON p.subject_kind = 'knowledge' AND sk.id = p.subject_id
LEFT JOIN messages m ON p.kind = 'comment' AND m.id = p.id
ORDER BY p.score DESC, p.changed_at DESC, p.kind, p.id;
