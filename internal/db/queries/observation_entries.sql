-- name: AddObservationEntry :exec
INSERT INTO observation_entries (observation_id, kind, happened_at, text, outcome, alert_id, run_id, key, created_by_kind, created_by_id, created_by_name, origin, origin_client)
VALUES (@observation_id, @kind, @happened_at, @text, sqlc.narg('outcome')::text, sqlc.narg('alert_id')::uuid, sqlc.narg('run_id')::uuid, @key,
  @created_by_kind::text, @created_by_id::uuid, @created_by_name::text, sqlc.narg('origin')::text, sqlc.narg('origin_client')::text)
ON CONFLICT ON CONSTRAINT observation_entries_key_key DO NOTHING;

-- name: HoldObservationsOfAlert :many
SELECT observations.id FROM observations
WHERE observations.deleted_at IS NULL AND EXISTS (
  SELECT 1 FROM observation_entries e
  WHERE e.observation_id = observations.id AND e.alert_id = @alert_id::uuid AND e.kind = 'alert_opened'
    AND (observations.state = 'open' OR e.key = observation_entry_key('alert_opened', @alert_id, @since)))
ORDER BY observations.id
FOR KEY SHARE;

-- name: HoldObservationsOfReports :exec
SELECT observations.id FROM observations
WHERE observations.deleted_at IS NULL AND observations.id IN (
  SELECT e.observation_id FROM alerts a JOIN observation_entries e ON e.alert_id = a.id AND e.kind = 'alert_opened'
  WHERE a.source_id = @source_id AND a.fingerprint = ANY(@fingerprints::text[]))
ORDER BY observations.id
FOR KEY SHARE;

-- name: AddRunAlertEntries :exec
WITH named AS (
  SELECT jsonb_path_query(r.input, '$.context[*] ? (@.kind == "alert").id') #>> '{}' AS id
  FROM runs r WHERE r.id = @run_id
  UNION
  SELECT jsonb_path_query(m.refs, '$.objects[*] ? (@.kind == "alert").id') #>> '{}'
  FROM runs r JOIN messages m ON m.id = r.message_id WHERE r.id = @run_id
), seen AS (
  SELECT a.id, a.title, a.severity, a.service, a.started_at, a.ended_at FROM alerts a
  WHERE a.id IN (SELECT n.id::uuid FROM named n)
  ORDER BY a.id
  FOR SHARE
)
INSERT INTO observation_entries (observation_id, kind, happened_at, text, severity, service, alert_id, key)
SELECT @observation_id::uuid, change.kind, change.at, left(s.title, 500), s.severity, s.service, s.id, observation_entry_key(change.kind, s.id, s.started_at)
FROM seen s CROSS JOIN LATERAL (VALUES ('alert_opened', s.started_at), ('alert_resolved', s.ended_at)) AS change(kind, at)
WHERE change.at IS NOT NULL
ON CONFLICT ON CONSTRAINT observation_entries_key_key DO NOTHING;

-- name: AddAlertChangeEntries :exec
INSERT INTO observation_entries (observation_id, kind, happened_at, text, severity, service, alert_id, key)
SELECT o.id, change.kind, change.at, left(a.title, 500), a.severity, a.service, a.id, observation_entry_key(change.kind, a.id, a.started_at)
FROM alerts a
CROSS JOIN LATERAL (SELECT CASE a.state WHEN 'resolved' THEN 'alert_resolved' ELSE 'alert_opened' END AS kind, coalesce(a.ended_at, a.started_at) AS at) change
JOIN observations o ON o.deleted_at IS NULL AND EXISTS (
  SELECT 1 FROM observation_entries e
  WHERE e.observation_id = o.id AND e.alert_id = a.id AND e.kind = 'alert_opened'
    AND (change.kind = 'alert_opened' AND o.state = 'open' OR e.key = observation_entry_key('alert_opened', a.id, a.started_at)))
WHERE a.id = @alert_id
ON CONFLICT ON CONSTRAINT observation_entries_key_key DO NOTHING;

-- name: ListObservationTimeline :many
WITH firing AS (
  SELECT opened.happened_at AS since, coalesce(ended.happened_at, now()) AS until
  FROM observation_entries opened
  LEFT JOIN observation_entries ended ON ended.observation_id = opened.observation_id
    AND ended.key = replace(opened.key, 'alert_opened:', 'alert_resolved:')
  WHERE opened.observation_id = @observation_id AND opened.kind = 'alert_opened'
  UNION ALL
  SELECT o.time_from, o.time_to FROM live_observations o WHERE o.id = @observation_id AND o.time_from IS NOT NULL
), readable_runs AS (
  SELECT b.run_id FROM observation_blocks b
  WHERE b.observation_id = @observation_id AND b.run_id IS NOT NULL
    AND (b.state = 'live' OR @can_edit::boolean OR (b.created_by_kind = @viewer_kind::text AND b.created_by_id = @viewer_id::uuid))
    AND (EXISTS (SELECT 1 FROM live_observations o JOIN folders d ON d.id = o.folder_id WHERE o.id = @observation_id AND d.admins_only)
      OR NOT coalesce(run_answer_kept_with_admins(b.run_id, ARRAY[@observation_id::uuid]), false))
), entries AS (
  SELECT e.id, e.kind, e.happened_at, e.text, coalesce(e.outcome, '')::text AS outcome, e.severity, e.service, e.alert_id, e.run_id,
    e.created_by_kind, e.created_by_id, e.created_by_name, e.origin, e.origin_client
  FROM observation_entries e
  WHERE e.observation_id = @observation_id AND (e.kind <> 'verdict' OR e.run_id IN (SELECT readable_runs.run_id FROM readable_runs))
  UNION ALL
  SELECT f.answer_id, 'finding', f.created_at, f.title, '', '', '', NULL, f.run_id,
    f.created_by_kind, f.created_by_id, f.created_by_name, f.origin, f.origin_client
  FROM answers f
  WHERE f.observation_id = @observation_id AND f.run_id IN (SELECT readable_runs.run_id FROM readable_runs)
  UNION ALL
  SELECT m.id, 'message', m.created_at, m.body, '', '', '', NULL, NULL,
    m.author_kind, m.author_id, m.author_name, m.origin, m.origin_client
  FROM conversations c JOIN messages m ON m.conversation_id = c.id
  WHERE c.observation_id = @observation_id AND c.visibility = 'shared' AND m.kind = 'message' AND m.state = 'sent'
    AND m.author_kind IN ('user', 'service_account')
  UNION ALL
  SELECT n.id, 'deploy', n.time_from, n.text, '', '', '', NULL, NULL,
    n.created_by_kind, n.created_by, coalesce(nullif(u.name, ''), u.email, sa.name), n.origin, n.origin_client
  FROM annotations n
  LEFT JOIN users u ON u.id = n.created_by
  LEFT JOIN service_accounts sa ON sa.id = n.created_by
  WHERE n.dashboard_id IS NULL AND NOT n.copied_restricted_answer AND n.tags && ARRAY['deploy', 'deployment', 'release']
    AND EXISTS (SELECT 1 FROM firing f WHERE n.time_from BETWEEN f.since - interval '1 hour' AND f.until)
)
SELECT entries.id, entries.kind, entries.happened_at, entries.text, entries.outcome, entries.severity, entries.service, entries.alert_id, entries.run_id,
  entries.created_by_kind, entries.created_by_id, entries.created_by_name, entries.origin, entries.origin_client
FROM entries
WHERE sqlc.narg('cursor_time')::timestamptz IS NULL
  OR (entries.happened_at, entries.id) < (sqlc.narg('cursor_time')::timestamptz, sqlc.narg('cursor_id')::uuid)
ORDER BY entries.happened_at DESC, entries.id DESC
LIMIT @row_limit;
