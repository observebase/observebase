-- name: ShareDatasourceUIDs :exec
SELECT pg_advisory_xact_lock_shared(hashtextextended('datasource_uid:' || u.uid, 0)) FROM unnest(@uids::text[]) AS u(uid);

-- name: LockDatasourceUID :exec
SELECT pg_advisory_xact_lock(hashtextextended('datasource_uid:' || @uid::text, 0));

-- name: ShareDatasourceAudiences :many
SELECT uid, audience FROM datasources WHERE uid = ANY(@uids::text[]) AND kind = 'query' ORDER BY uid FOR SHARE;

-- name: AdminsOnlyDatasourceUIDs :many
SELECT uid FROM datasources WHERE audience = 'admins' AND kind = 'query' ORDER BY uid;

-- name: ShareFolderPlacement :one
SELECT id, title, admins_only FROM folders WHERE id = @id FOR SHARE;

-- name: RunAnswerKeptWithAdmins :one
SELECT run_answer_kept_with_admins(r.id, '{}')::boolean FROM runs r WHERE r.id = @id;

-- name: RunAnswersKeptWithAdmins :many
SELECT r.id, run_answer_kept_with_admins(r.id, '{}')::boolean AS kept FROM runs r WHERE r.id = ANY(@ids::uuid[]);

-- name: FindingRun :one
SELECT run_id FROM answers WHERE id = @id;

-- name: PlacementDashboardVersions :many
SELECT v.dashboard_id AS id, v.version AS seq, d.title, d.folder_id, f.title AS folder_title, f.personal AS folder_personal, v.spec AS payload
FROM dashboard_versions v
JOIN live_dashboards d ON d.id = v.dashboard_id
JOIN folders f ON f.id = d.folder_id
WHERE (sqlc.narg('folder_id')::uuid IS NULL OR d.folder_id = sqlc.narg('folder_id')::uuid)
  AND (NOT @shared_only::boolean OR NOT f.admins_only)
  AND (v.dashboard_id, v.version) > (@after_id::uuid, @after_seq::int)
  AND EXISTS (SELECT 1 FROM unnest(@uids::text[]) AS u(uid) WHERE position('"' || u.uid || '"' IN v.spec::text) > 0)
ORDER BY v.dashboard_id, v.version
LIMIT @page_size;

-- name: PlacementProposalRevisions :many
SELECT r.proposal_id AS id, r.revision AS seq, p.title, d.folder_id, f.title AS folder_title, f.personal AS folder_personal, r.spec AS payload
FROM proposal_revisions r
JOIN proposals p ON p.id = r.proposal_id
JOIN live_dashboards d ON d.id = p.dashboard_id
JOIN folders f ON f.id = d.folder_id
WHERE (sqlc.narg('folder_id')::uuid IS NULL OR d.folder_id = sqlc.narg('folder_id')::uuid)
  AND (NOT @shared_only::boolean OR NOT f.admins_only)
  AND (r.proposal_id, r.revision) > (@after_id::uuid, @after_seq::int)
  AND EXISTS (SELECT 1 FROM unnest(@uids::text[]) AS u(uid) WHERE position('"' || u.uid || '"' IN r.spec::text) > 0)
ORDER BY r.proposal_id, r.revision
LIMIT @page_size;

-- name: PlacementObservations :many
SELECT o.id, o.title, o.folder_id, f.title AS folder_title, f.personal AS folder_personal
FROM live_observations o
JOIN folders f ON f.id = o.folder_id
WHERE (sqlc.narg('folder_id')::uuid IS NULL OR o.folder_id = sqlc.narg('folder_id')::uuid)
  AND (NOT @shared_only::boolean OR NOT f.admins_only)
  AND o.id > @after_id::uuid
  AND (EXISTS (SELECT 1 FROM observation_blocks b, unnest(@uids::text[]) AS u(uid)
      WHERE b.observation_id = o.id AND b.kind = 'panel' AND position('"' || u.uid || '"' IN b.body::text) > 0)
    OR EXISTS (SELECT 1 FROM observation_block_versions v, unnest(@uids::text[]) AS u(uid)
      WHERE v.observation_id = o.id AND v.kind = 'panel' AND position('"' || u.uid || '"' IN v.body::text) > 0)
    OR EXISTS (SELECT 1 FROM observation_suggestions g, unnest(@uids::text[]) AS u(uid)
      WHERE g.observation_id = o.id AND g.kind = 'panel' AND position('"' || u.uid || '"' IN g.body::text) > 0)
    OR EXISTS (SELECT 1 FROM snapshots s WHERE s.observation_id = o.id
      AND (s.datasource_uids && @uids::text[]
        OR EXISTS (SELECT 1 FROM unnest(@uids::text[]) AS u(uid)
          WHERE position('"' || u.uid || '"' IN s.panel::text) > 0 OR position('"' || u.uid || '"' IN s.query::text) > 0))))
ORDER BY o.id
LIMIT @page_size;

-- name: PlacementSavedSearches :many
SELECT s.id, s.title, s.folder_id, f.title AS folder_title, f.personal AS folder_personal, s.datasource_uid
FROM saved_searches s
JOIN folders f ON f.id = s.folder_id
WHERE s.datasource_uid = ANY(@uids::text[])
  AND (sqlc.narg('folder_id')::uuid IS NULL OR s.folder_id = sqlc.narg('folder_id')::uuid)
  AND (NOT @shared_only::boolean OR NOT f.admins_only)
  AND s.id > @after_id::uuid
ORDER BY s.id
LIMIT @page_size;

-- name: PlacementDashboardSpecs :many
SELECT v.spec FROM dashboard_versions v WHERE v.dashboard_id = @id
UNION ALL
SELECT r.spec FROM proposal_revisions r JOIN proposals p ON p.id = r.proposal_id WHERE p.dashboard_id = @id;

-- name: PlacementObservationPanels :many
SELECT b.body FROM observation_blocks b WHERE b.observation_id = @id AND b.kind = 'panel'
UNION
SELECT v.body FROM observation_block_versions v WHERE v.observation_id = @id AND v.kind = 'panel'
UNION
SELECT g.body FROM observation_suggestions g WHERE g.observation_id = @id AND g.kind = 'panel' AND g.action = 'replace';

-- name: PlacementObservationSnapshots :many
SELECT panel, query, datasource_uids FROM snapshots WHERE observation_id = @id;

-- name: LockDashboardPlacement :one
SELECT folder_id FROM live_dashboards dashboards WHERE id = @id FOR UPDATE;

-- name: ShareDashboardPlacement :one
SELECT folder_id FROM live_dashboards dashboards WHERE id = @id FOR SHARE;

-- name: DashboardHoldsRestrictedAnswer :one
SELECT dashboard_holds_restricted_answer(@id::uuid)::boolean;

-- name: ObservationHoldsRestrictedAnswer :one
SELECT observation_holds_restricted_answer(@id::uuid)::boolean;

-- name: DashboardKeptWithAdmins :one
SELECT (dashboard_holds_restricted_answer(d.id) OR dashboard_holds_restricted_run(d.id))::boolean AS restricted,
  (f.admins_only AND dashboard_has_run_in_flight(d.id))::boolean AS in_flight
FROM live_dashboards d JOIN folders f ON f.id = d.folder_id WHERE d.id = @id;

-- name: ObservationKeptWithAdmins :one
SELECT (observation_holds_restricted_answer(o.id) OR observation_holds_restricted_run(o.id))::boolean AS restricted,
  (f.admins_only AND observation_has_run_in_flight(o.id))::boolean AS in_flight
FROM live_observations o JOIN folders f ON f.id = o.folder_id WHERE o.id = @id;

-- name: DashboardRestrictedRun :one
SELECT r.id, run_prompt(r.input, r.message_id)::text AS prompt, r.requested_by_kind, r.requested_by_id FROM runs r
WHERE r.id IN (
    SELECT v.run_id FROM dashboard_versions v WHERE v.dashboard_id = @id::uuid
    UNION SELECT d.created_run_id FROM live_dashboards d WHERE d.id = @id::uuid
    UNION SELECT p.run_id FROM proposals p WHERE p.dashboard_id = @id::uuid
    UNION SELECT m.run_id FROM messages m JOIN conversations c ON c.id = m.conversation_id
      WHERE m.run_id IS NOT NULL AND c.visibility = 'shared'
        AND (c.dashboard_id = @id::uuid OR c.proposal_id IN (SELECT p.id FROM proposals p WHERE p.dashboard_id = @id::uuid))
    UNION SELECT a.id FROM runs a WHERE a.dashboard_id = @id::uuid)
  AND run_answer_kept_with_admins(r.id, ARRAY[@id::uuid])
ORDER BY r.created_at, r.id LIMIT 1;

-- name: ObservationRestrictedRun :one
SELECT r.id, run_prompt(r.input, r.message_id)::text AS prompt, r.requested_by_kind, r.requested_by_id FROM runs r
WHERE r.id IN (
    SELECT b.run_id FROM observation_blocks b WHERE b.observation_id = @id::uuid
    UNION SELECT v.run_id FROM observation_block_versions v WHERE v.observation_id = @id::uuid
    UNION SELECT v.edited_by_run FROM observation_block_versions v WHERE v.observation_id = @id::uuid
    UNION SELECT g.run_id FROM observation_suggestions g WHERE g.observation_id = @id::uuid
    UNION SELECT f.run_id FROM answers f WHERE f.observation_id = @id::uuid
    UNION SELECT m.run_id FROM messages m JOIN conversations c ON c.id = m.conversation_id
      WHERE m.run_id IS NOT NULL AND c.visibility = 'shared' AND c.observation_id = @id::uuid
    UNION SELECT a.id FROM runs a WHERE a.observation_id = @id::uuid OR a.subject_observation_id = @id::uuid)
  AND run_answer_kept_with_admins(r.id, ARRAY[@id::uuid])
ORDER BY r.created_at, r.id LIMIT 1;

-- name: RestrictedAnswerHolders :many
SELECT kind, id, title, restricted FROM (
  SELECT 'dashboard'::text AS kind, d.id, d.title, (dashboard_holds_restricted_answer(d.id) OR dashboard_holds_restricted_run(d.id))::boolean AS restricted, dashboard_has_run_in_flight(d.id) AS in_flight
  FROM live_dashboards d WHERE d.folder_id = @folder_id
  UNION ALL
  SELECT 'observation'::text, o.id, o.title, (observation_holds_restricted_answer(o.id) OR observation_holds_restricted_run(o.id))::boolean, observation_has_run_in_flight(o.id)
  FROM live_observations o WHERE o.folder_id = @folder_id
) held
WHERE restricted OR in_flight
ORDER BY restricted DESC, kind, title, id
LIMIT @row_limit;

-- name: RestrictedAnswerFolder :one
SELECT COALESCE(
  (SELECT f.id FROM runs r
    CROSS JOIN LATERAL (VALUES
      (1, (SELECT d.folder_id FROM live_dashboards d WHERE d.id = r.dashboard_id)),
      (2, (SELECT o.folder_id FROM live_observations o WHERE o.id = r.observation_id)),
      (3, (SELECT o.folder_id FROM live_observations o WHERE o.id = r.subject_observation_id))) AS subject(rank, folder_id)
    JOIN folders f ON f.id = subject.folder_id
    WHERE r.id = @run_id AND f.admins_only
    ORDER BY subject.rank LIMIT 1),
  (SELECT f.id FROM folders f WHERE f.id = sqlc.narg('audit_folder_id')::uuid AND f.admins_only)
)::uuid AS folder_id;
