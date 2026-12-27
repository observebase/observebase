-- name: InsertFinding :one
WITH n AS (
  SELECT coalesce(sqlc.narg('id')::uuid, gen_random_uuid()) AS id
), saved AS (
INSERT INTO answers (id, answer_id, run_id, dashboard_id, ask_dashboard_id, observation_id, title, markdown, evidence, time_from, time_to,
  created_by_kind, created_by_id, created_by_name, origin, origin_client, suggested_change, observe_worthy, as_of,
  root_cause_component, root_cause_kind, root_cause_summary, onset, impact, confidence, ruled_out, next_steps, no_incident, unverified, causes, claims, evidence_windows, coverage, hypotheses, existing, thread_ids, kept_at)
SELECT n.id, coalesce(sqlc.narg('run_id')::uuid, n.id), sqlc.narg('run_id')::uuid, sqlc.narg('dashboard_id')::uuid, sqlc.narg('ask_dashboard_id')::uuid, sqlc.narg('observation_id')::uuid,
  @title, @markdown, @evidence::jsonb, @time_from, @time_to, @created_by_kind, @created_by_id, @created_by_name,
  sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, sqlc.narg('suggested_change')::text, @observe_worthy, sqlc.narg('as_of')::timestamptz,
  sqlc.narg('root_cause_component')::text, sqlc.narg('root_cause_kind')::text, sqlc.narg('root_cause_summary')::text, sqlc.narg('onset')::timestamptz,
  sqlc.narg('impact')::text, sqlc.narg('confidence')::text, sqlc.narg('ruled_out')::text[], sqlc.narg('next_steps')::text[], sqlc.narg('no_incident')::boolean, sqlc.narg('unverified')::jsonb, sqlc.narg('causes')::jsonb, sqlc.narg('claims')::jsonb, sqlc.narg('evidence_windows')::jsonb, sqlc.narg('coverage')::jsonb, sqlc.narg('hypotheses')::jsonb, sqlc.narg('existing')::jsonb, coalesce(@thread_ids::uuid[], '{}'),
  CASE WHEN sqlc.narg('observation_id')::uuid IS NOT NULL THEN clock_timestamp() END
FROM n
ON CONFLICT (run_id) WHERE run_id IS NOT NULL DO NOTHING
RETURNING id, answer_id, run_id, dashboard_id, observation_id, title
), committed AS (
  UPDATE runs r SET committed_kind = 'finding' FROM saved s WHERE r.id = s.run_id
)
SELECT id, answer_id, run_id, dashboard_id, observation_id, title FROM saved;

-- name: CountThreadsInChatOfRun :one
SELECT count(*) FROM runs r
JOIN messages m ON m.conversation_id = r.conversation_id AND m.id = ANY(@thread_ids::uuid[]) AND m.thread_id IS NULL AND m.state = 'sent'
WHERE r.id = @run_id::uuid
  AND (EXISTS (SELECT 1 FROM runs t WHERE t.thread_id = m.id) OR EXISTS (SELECT 1 FROM messages x WHERE x.thread_id = m.id));

-- name: GetFinding :one
SELECT sqlc.embed(f), o.folder_id AS observation_folder_id, (r.input #>> '{window,to}')::timestamptz AS request_to,
  r.requested_by_kind AS requested_by_kind, r.requested_by_id AS requested_by_id, ask.title AS ask_dashboard_title,
  run_thread_message_id(r.input)::uuid AS request_thread_message_id, COALESCE(run_answer_kept_with_admins(r.id, '{}'), false)::boolean AS kept_with_admins
FROM answers f
LEFT JOIN live_observations o ON o.id = f.observation_id
LEFT JOIN runs r ON r.id = f.run_id
LEFT JOIN live_dashboards ask ON ask.id = f.ask_dashboard_id
WHERE f.answer_id = @id;

-- name: GetFindingByAgentRequest :one
SELECT sqlc.embed(f), o.folder_id AS observation_folder_id,
  r.requested_by_kind AS requested_by_kind, r.requested_by_id AS requested_by_id, ask.title AS ask_dashboard_title,
  run_thread_message_id(r.input)::uuid AS request_thread_message_id, run_answer_kept_with_admins(r.id, '{}')::boolean AS kept_with_admins
FROM answers f
LEFT JOIN live_observations o ON o.id = f.observation_id
JOIN runs r ON r.id = f.run_id
LEFT JOIN live_dashboards ask ON ask.id = f.ask_dashboard_id
WHERE f.run_id = @run_id;

-- name: ListFindingsByAgentRequest :many
SELECT sqlc.embed(f), o.folder_id AS observation_folder_id,
  r.requested_by_kind AS requested_by_kind, r.requested_by_id AS requested_by_id, ask.title AS ask_dashboard_title,
  run_thread_message_id(r.input)::uuid AS request_thread_message_id, run_answer_kept_with_admins(r.id, '{}')::boolean AS kept_with_admins
FROM answers f
LEFT JOIN live_observations o ON o.id = f.observation_id
JOIN runs r ON r.id = f.run_id
LEFT JOIN live_dashboards ask ON ask.id = f.ask_dashboard_id
WHERE f.run_id = ANY(@run_ids::uuid[]);

-- name: LockFinding :one
SELECT kept_at FROM answers WHERE id = @id FOR UPDATE;

-- name: KeepFindingInObservation :exec
UPDATE answers SET observation_id = @observation_id, kept_at = clock_timestamp()
WHERE id = @id AND kept_at IS NULL;

-- name: ListObservationFindingFields :many
SELECT f.* FROM answers f
WHERE f.observation_id = @observation_id
  AND EXISTS (
    SELECT 1 FROM observation_blocks b
    WHERE b.observation_id = f.observation_id AND b.run_id = f.run_id AND b.kind = 'text'
  )
  AND (root_cause_kind IS NOT NULL OR onset IS NOT NULL OR impact IS NOT NULL OR confidence IS NOT NULL
    OR ruled_out IS NOT NULL OR next_steps IS NOT NULL OR no_incident IS NOT NULL OR unverified IS NOT NULL OR causes IS NOT NULL)
ORDER BY f.created_at, f.id;

-- name: MarkRunFindingCommitted :execrows
SELECT r.id FROM runs r
WHERE r.id = @id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch
FOR NO KEY UPDATE;
