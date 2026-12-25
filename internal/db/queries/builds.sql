-- name: InsertAgentRequestBuild :one
WITH next AS (
  SELECT r.id FROM runs r
  WHERE r.id = @agent_request_id::uuid AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer
    AND NOT EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND ((o.kind = 'version' AND NOT coalesce((o.body ->> 'partial')::boolean, false)) OR (o.kind = 'proposal' AND o.ref_kind = 'proposal') OR o.kind = 'draft'))
    AND (sqlc.narg('dashboard_id')::uuid IS NULL OR EXISTS (SELECT 1 FROM live_dashboards d WHERE d.id = sqlc.narg('dashboard_id')::uuid))
    AND (sqlc.narg('folder_id')::uuid IS NULL OR EXISTS (SELECT 1 FROM folders f WHERE f.id = sqlc.narg('folder_id')::uuid))
  FOR NO KEY UPDATE
)
INSERT INTO run_drafts (run_id, kind, dashboard_id, base_version, body)
SELECT n.id, 'build', sqlc.narg('dashboard_id')::uuid, sqlc.narg('base_version')::integer,
  jsonb_build_object('spec', @spec::jsonb, 'planned_panels', @planned_panels::integer, 'summary', @summary::text, 'panels', @panels::integer, 'saves', 1)
    || CASE WHEN sqlc.narg('unverified')::jsonb IS NOT NULL THEN jsonb_build_object('unverified', sqlc.narg('unverified')::jsonb) ELSE '{}'::jsonb END
    || CASE WHEN sqlc.narg('folder_id')::uuid IS NOT NULL THEN jsonb_build_object('folder_id', sqlc.narg('folder_id')::uuid) ELSE '{}'::jsonb END
FROM next n
ON CONFLICT DO NOTHING
RETURNING (body ->> 'saves')::integer AS saves, (body ->> 'folder_id')::uuid AS folder_id, updated_at;

-- name: UpdateAgentRequestBuild :one
UPDATE run_drafts b
SET body = (b.body - 'base_version' - 'unverified')
    || jsonb_build_object('spec', @spec::jsonb, 'planned_panels', @planned_panels::integer, 'summary', @summary::text, 'panels', @panels::integer,
      'saves', (b.body ->> 'saves')::integer + 1)
    || CASE WHEN sqlc.narg('unverified')::jsonb IS NOT NULL THEN jsonb_build_object('unverified', sqlc.narg('unverified')::jsonb) ELSE '{}'::jsonb END,
  updated_at = clock_timestamp()
FROM runs r
WHERE b.run_id = @agent_request_id::uuid AND b.kind = 'build'
  AND (b.body ->> 'saves')::integer = @expected_saves::integer AND b.base_version IS NOT DISTINCT FROM sqlc.narg('expected_base_version')::integer
  AND r.id = b.run_id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer
  AND NOT EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND ((o.kind = 'version' AND NOT coalesce((o.body ->> 'partial')::boolean, false)) OR (o.kind = 'proposal' AND o.ref_kind = 'proposal') OR o.kind = 'draft'))
RETURNING (b.body ->> 'saves')::integer AS saves, (b.body ->> 'folder_id')::uuid AS folder_id, b.updated_at;

-- name: AgentRequestBuildHeld :one
SELECT EXISTS (
  SELECT 1 FROM runs r
  WHERE r.id = @agent_request_id::uuid AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer
    AND NOT EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND ((o.kind = 'version' AND NOT coalesce((o.body ->> 'partial')::boolean, false)) OR (o.kind = 'proposal' AND o.ref_kind = 'proposal') OR o.kind = 'draft'))
)::boolean;

-- name: RebaseAgentRequestBuild :execrows
UPDATE run_drafts b
SET base_version = @base_version::integer,
  body = (b.body - 'base_version' - 'unverified')
    || jsonb_build_object('spec', @spec::jsonb, 'panels', @panels::integer)
    || CASE WHEN sqlc.narg('unverified')::jsonb IS NOT NULL THEN jsonb_build_object('unverified', sqlc.narg('unverified')::jsonb) ELSE '{}'::jsonb END,
  updated_at = clock_timestamp()
FROM runs r
WHERE b.run_id = @agent_request_id::uuid AND b.kind = 'build'
  AND (b.body ->> 'saves')::integer = @expected_saves::integer AND b.base_version = @expected_base_version::integer
  AND r.id = b.run_id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer;

-- name: GetAgentRequestBuild :one
SELECT b.run_id AS agent_request_id, b.dashboard_id, b.base_version, (b.body -> 'spec')::jsonb AS spec, (b.body -> 'unverified')::jsonb AS unverified,
  coalesce((b.body ->> 'planned_panels')::integer, 0)::integer AS planned_panels, coalesce(b.body ->> 'summary', '')::text AS summary,
  coalesce((b.body ->> 'saves')::integer, 1)::integer AS saves, coalesce((b.body ->> 'panels')::integer, 0)::integer AS panels,
  (SELECT f.id FROM folders f WHERE f.id = (b.body ->> 'folder_id')::uuid) AS folder_id, b.created_at, b.updated_at,
  coalesce((b.body ->> 'unsaved')::boolean, false)::boolean AS unsaved, (b.body ->> 'carried_from')::uuid AS carried_from
FROM run_drafts b
WHERE b.run_id = @agent_request_id AND b.kind = 'build';

-- name: GetAgentRequestBuildView :one
SELECT b.run_id AS agent_request_id, b.dashboard_id, b.base_version, (b.body -> 'spec')::jsonb AS spec, (b.body -> 'unverified')::jsonb AS unverified,
  coalesce((b.body ->> 'planned_panels')::integer, 0)::integer AS planned_panels, coalesce(b.body ->> 'summary', '')::text AS summary,
  coalesce((b.body ->> 'saves')::integer, 1)::integer AS saves, coalesce((b.body ->> 'panels')::integer, 0)::integer AS panels,
  b.created_at, b.updated_at,
  r.requested_by_kind, r.requested_by_id, coalesce(r.input ->> 'origin', '')::text AS origin, coalesce(r.input ->> 'origin_client', '')::text AS origin_client,
  coalesce((b.body ->> 'unsaved')::boolean, false)::boolean AS unsaved, r.state AS run_state
FROM run_drafts b
JOIN runs r ON r.id = b.run_id
WHERE b.run_id = @agent_request_id AND b.kind = 'build';

-- name: ListAgentRequestBuildState :many
SELECT q.id::uuid AS id, (b.saves IS NOT NULL)::boolean AS held, coalesce(b.saves, 0)::integer AS saves, coalesce(b.panels, 0)::integer AS panels,
  coalesce(b.planned_panels, 0)::integer AS planned_panels, coalesce(b.title, '')::text AS title, b.updated_at,
  (SELECT c.id FROM runs c WHERE c.continues_id = q.id) AS continued_by,
  (SELECT t.id FROM runs t WHERE t.rerun_of = q.id AND t.input ? 'retry') AS retried_by,
  rp.id AS proposal_id, coalesce(rp.state, '')::text AS proposal_state, coalesce(rp.merged_version, 0)::integer AS proposal_merged_version,
  coalesce(rp.withdrawn, false)::boolean AS proposal_withdrawn,
  b.base_version,
  coalesce((SELECT d.latest_version FROM live_dashboards d WHERE d.id = b.dashboard_id), 0)::integer AS latest_version,
  r.state AS run_state, r.result_kind, r.committed_kind, r.committed_version, r.build_saved_at, r.finished_at,
  EXISTS (SELECT 1 FROM run_events e WHERE e.run_id = q.id AND e.kind = 'step' AND coalesce(e.tool, '') <> '')::boolean AS made_calls,
  coalesce(b.unsaved, false)::boolean AS draft_held, r.draft_carried_to, (d.summary IS NOT NULL)::boolean AS draft_kept,
  coalesce(d.summary, b.summary, '')::text AS draft_summary
FROM unnest(@ids::uuid[]) AS q(id)
JOIN runs r ON r.id = q.id
LEFT JOIN LATERAL (
  SELECT (o.body ->> 'saves')::integer AS saves, (o.body ->> 'panels')::integer AS panels, (o.body ->> 'planned_panels')::integer AS planned_panels,
    o.body #>> '{spec,title}' AS title, o.updated_at, o.base_version, o.dashboard_id,
    (o.body ->> 'unsaved')::boolean AS unsaved, o.body ->> 'summary' AS summary
  FROM run_drafts o WHERE o.run_id = q.id AND o.kind = 'build'
) b ON true
LEFT JOIN LATERAL (
  SELECT coalesce(o.body ->> 'summary', '') AS summary FROM run_outputs o WHERE o.run_id = q.id AND o.kind = 'draft' LIMIT 1
) d ON true
LEFT JOIN LATERAL (
  SELECT p.id, p.state,
    (SELECT v.version FROM dashboard_versions v WHERE v.merged_proposal_id = p.id) AS merged_version,
    (p.state = 'discarded' AND p.closed_by_kind = p.author_kind AND p.closed_by_id = p.author_id) AS withdrawn
  FROM proposals p WHERE p.run_id = q.id AND p.subject_kind = 'dashboard' ORDER BY p.created_at DESC, p.id DESC LIMIT 1
) rp ON true;

-- name: DeleteAgentRequestBuild :execrows
DELETE FROM run_drafts b
USING runs r
WHERE b.run_id = @agent_request_id::uuid AND b.kind = 'build'
  AND r.id = b.run_id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer;

-- name: DeleteCommittedAgentRequestBuild :execrows
DELETE FROM run_drafts b
USING runs r
WHERE b.run_id = @agent_request_id::uuid AND b.kind = 'build'
  AND (b.body ->> 'saves')::integer = @expected_saves::integer AND b.base_version IS NOT DISTINCT FROM sqlc.narg('expected_base_version')::integer
  AND r.id = b.run_id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer;

-- name: DeleteExpiredAgentRequestBuilds :execrows
DELETE FROM run_drafts b
USING runs r
WHERE b.kind = 'build' AND r.id = b.run_id
  AND r.finished_at < clock_timestamp() - make_interval(days => @days::integer);

-- name: MarkRunBuildSaved :one
WITH saved AS (
  UPDATE runs r
  SET dashboard_id = @dashboard_id::uuid, intent = 'apply', build_saved_at = clock_timestamp(), result_version = @result_version::integer,
    committed_kind = NULLIF(r.committed_kind, 'version'), committed_version = NULL, committed_dashboard_id = NULL
  WHERE r.id = @id AND r.state = ANY(@from_states::text[]) AND r.build_saved_at IS NULL
  RETURNING r.id, r.build_saved_at
), output AS (
  UPDATE run_outputs o SET body = o.body || jsonb_build_object('partial', true, 'saved_at', s.build_saved_at)
  FROM saved s
  WHERE o.run_id = s.id AND o.kind = 'version' AND o.ref_id = @dashboard_id::uuid AND o.ref_version = @result_version::integer
)
SELECT id FROM saved;

-- name: DeleteStoppedAgentRequestBuild :execrows
DELETE FROM run_drafts b
USING runs r
WHERE b.run_id = @agent_request_id::uuid AND b.kind = 'build'
  AND r.id = b.run_id AND EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND o.kind = 'version' AND coalesce((o.body ->> 'partial')::boolean, false));

-- name: MoveAgentRequestBuild :execrows
WITH moved AS (
  UPDATE run_drafts b SET run_id = t.id
  FROM runs r, runs t
  WHERE b.run_id = @from_id::uuid AND b.kind = 'build' AND r.id = b.run_id AND t.id = @to_id::uuid
    AND r.state = ANY(@from_states::text[]) AND NOT EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND o.kind = 'version' AND coalesce((o.body ->> 'partial')::boolean, false))
  RETURNING r.id AS from_id, t.id AS to_id, coalesce((b.body ->> 'unsaved')::boolean, false) AS unsaved
)
UPDATE runs r SET draft_carried_to = CASE WHEN m.unsaved THEN m.to_id ELSE r.draft_carried_to END
FROM moved m
WHERE r.id = m.from_id;

-- name: MarkRunCommitted :execrows
SELECT r.id FROM runs r
WHERE r.id = @id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch
FOR NO KEY UPDATE;

-- name: DeleteDashboardDrafts :exec
DELETE FROM run_drafts WHERE dashboard_id = @dashboard_id;

-- name: KeepAgentRequestBuildAsDraft :execrows
UPDATE run_drafts b
SET body = b.body || jsonb_build_object('unsaved', true, 'summary', @summary::text), updated_at = clock_timestamp()
FROM runs r
WHERE b.run_id = @agent_request_id::uuid AND b.kind = 'build'
  AND (b.body ->> 'saves')::integer = @expected_saves::integer AND b.base_version = @expected_base_version::integer
  AND r.id = b.run_id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer;

-- name: MarkRunDraft :execrows
WITH marked AS (
  UPDATE runs r SET last_output_seq = r.last_output_seq + 1, committed_kind = 'draft'
  WHERE r.id = @id::uuid AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer AND r.committed_kind IS NULL
  RETURNING r.id, r.last_output_seq
)
INSERT INTO run_outputs (run_id, seq, kind, ref_kind, ref_id, ref_version, body)
SELECT m.id, m.last_output_seq, 'draft', 'dashboard', @dashboard_id::uuid, @base_version::integer, jsonb_build_object('summary', @summary::text)
FROM marked m;

-- name: NoteRunDraft :exec
WITH next AS (
  UPDATE runs r SET last_output_seq = r.last_output_seq + 1
  WHERE r.id = @id::uuid AND NOT EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND o.kind = 'draft')
  RETURNING r.id, r.last_output_seq
)
INSERT INTO run_outputs (run_id, seq, kind, ref_kind, ref_id, ref_version, body)
SELECT n.id, n.last_output_seq, 'draft', 'dashboard', @dashboard_id::uuid, @base_version::integer, jsonb_build_object('summary', @summary::text)
FROM next n;

-- name: GetRunDraftOutput :one
SELECT o.ref_id AS dashboard_id, o.ref_version AS base_version, coalesce(o.body ->> 'summary', '')::text AS summary
FROM run_outputs o
WHERE o.run_id = @run_id AND o.kind = 'draft';

-- name: TakeDraftBuild :one
WITH target AS (
  SELECT r.id, r.dashboard_id, r.requested_by_kind, r.requested_by_id FROM runs r
  WHERE r.id = @id::uuid AND r.kind = 'revise' AND r.intent = 'apply' AND r.dashboard_id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM run_drafts h WHERE h.run_id = r.id)
), source AS (
  SELECT b.run_id FROM run_drafts b
  JOIN target t ON b.dashboard_id = t.dashboard_id
  JOIN runs s ON s.id = b.run_id AND s.requested_by_kind = t.requested_by_kind AND s.requested_by_id = t.requested_by_id
  WHERE b.kind = 'build' AND coalesce((b.body ->> 'unsaved')::boolean, false) AND s.state IN ('succeeded', 'failed', 'canceled')
  ORDER BY b.updated_at DESC, b.run_id
  LIMIT 1
  FOR UPDATE OF b
), moved AS (
  UPDATE run_drafts b SET run_id = t.id, body = b.body || jsonb_build_object('carried_from', s.run_id)
  FROM source s, target t
  WHERE b.run_id = s.run_id AND b.kind = 'build'
  RETURNING s.run_id AS from_id, t.id AS to_id
), carried AS (
  UPDATE runs r SET draft_carried_to = m.to_id FROM moved m WHERE r.id = m.from_id
)
SELECT from_id::uuid AS from_id FROM moved;

-- name: GetDraftBuildOf :one
SELECT b.run_id, b.dashboard_id, b.base_version, (b.body -> 'spec')::jsonb AS spec, (b.body -> 'unverified')::jsonb AS unverified,
  coalesce((b.body ->> 'saves')::integer, 1)::integer AS saves, coalesce(b.body ->> 'summary', '')::text AS summary, b.updated_at
FROM run_drafts b
JOIN runs r ON r.id = b.run_id
WHERE b.dashboard_id = @dashboard_id::uuid AND b.kind = 'build' AND coalesce((b.body ->> 'unsaved')::boolean, false)
  AND r.requested_by_kind = @requested_by_kind::text AND r.requested_by_id = @requested_by_id::uuid
  AND r.state IN ('succeeded', 'failed', 'canceled')
ORDER BY b.updated_at DESC, b.run_id
LIMIT 1;

-- name: DeleteDraftBuild :execrows
DELETE FROM run_drafts b
USING runs r
WHERE b.run_id = @agent_request_id::uuid AND b.kind = 'build' AND coalesce((b.body ->> 'unsaved')::boolean, false)
  AND r.id = b.run_id AND r.state IN ('succeeded', 'failed', 'canceled');

-- name: SettleSavedDraft :execrows
UPDATE runs SET result_version = committed_version
WHERE id = @id::uuid AND committed_kind = 'version' AND committed_version IS NOT NULL AND state IN ('succeeded', 'failed', 'canceled');

-- name: GetRunDraftRule :one
SELECT requested_by_kind, run_prompt(input, message_id)::text AS prompt FROM runs WHERE id = @id::uuid;
