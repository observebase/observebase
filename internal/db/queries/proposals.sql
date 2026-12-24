-- name: InsertProposal :one
WITH made AS (
  INSERT INTO proposals (dashboard_id, title, author_kind, author_id, author_name, origin, origin_client, run_id, awaits)
  VALUES (@dashboard_id, @title, @author_kind, @author_id, @author_name,
    sqlc.narg('origin')::text, sqlc.narg('origin_client')::text, sqlc.narg('run_id')::uuid, @awaits)
  RETURNING *
), next AS (
  UPDATE runs r SET last_output_seq = r.last_output_seq + 1, committed_kind = CASE WHEN r.committed_kind IS NULL OR r.committed_kind = 'draft' THEN 'proposal' ELSE r.committed_kind END
  FROM made p
  WHERE r.id = p.run_id
  RETURNING r.id, r.last_output_seq
), output AS (
  INSERT INTO run_outputs (run_id, seq, kind, ref_kind, ref_id, body)
  SELECT n.id, n.last_output_seq, 'proposal', 'proposal', p.id, '{}'::jsonb
  FROM next n
  JOIN made p ON p.run_id = n.id
)
SELECT * FROM made;

-- name: InsertProposalRevision :exec
INSERT INTO proposal_revisions (proposal_id, revision, base_version, spec, summary, checked_panels, panels_with_data)
VALUES (@proposal_id, @revision, @base_version, @spec, @summary, @checked_panels, @panels_with_data);

-- name: LockProposalSlot :exec
SELECT pg_advisory_xact_lock(hashtextextended('proposals:' || CAST(@dashboard_id::uuid AS text) || ':' || @slot::text, 0));

-- name: LockOpenProposalForAuthor :one
SELECT id, revision FROM proposals
WHERE dashboard_id = @dashboard_id AND state = 'open' AND run_id IS NULL
  AND author_kind = @author_kind AND author_id = @author_id
FOR UPDATE;

-- name: LockOpenProposalForRun :one
SELECT id, revision FROM proposals
WHERE dashboard_id = @dashboard_id AND state = 'open' AND run_id = @run_id
FOR UPDATE;

-- name: AdvanceProposalRevision :one
UPDATE proposals SET revision = revision + 1, title = @title, awaits = @awaits, updated_at = clock_timestamp()
WHERE id = @id AND state = 'open'
RETURNING revision;

-- name: CloseProposal :execrows
UPDATE proposals
SET state = @state, closed_at = clock_timestamp(),
  closed_by_kind = @closed_by_kind, closed_by_id = @closed_by_id, closed_by_name = @closed_by_name,
  close_reason = sqlc.narg('close_reason'),
  updated_at = clock_timestamp()
WHERE id = @id AND state = 'open' AND revision = @revision;

-- name: GetProposal :one
SELECT sqlc.embed(p), r.base_version, r.summary, r.spec, r.checked_panels, r.panels_with_data, v.version AS merged_version
FROM proposals p
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.revision = p.revision
LEFT JOIN dashboard_versions v ON v.merged_proposal_id = p.id
WHERE p.id = @id;

-- name: ListDashboardProposals :many
SELECT sqlc.embed(p), r.base_version, r.summary, v.version AS merged_version
FROM proposals p
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.revision = p.revision
LEFT JOIN dashboard_versions v ON v.merged_proposal_id = p.id
WHERE p.dashboard_id = @dashboard_id
  AND (sqlc.narg('state')::text IS NULL OR p.state = sqlc.narg('state')::text)
  AND (sqlc.narg('run_id')::uuid IS NULL OR p.run_id = sqlc.narg('run_id')::uuid)
  AND (sqlc.narg('before_at')::timestamptz IS NULL
    OR (p.created_at, p.id) < (sqlc.narg('before_at')::timestamptz, sqlc.narg('before_id')::uuid))
ORDER BY p.created_at DESC, p.id DESC
LIMIT @row_limit;

-- name: CountPanelComments :many
WITH roots AS (
  SELECT r.id, (r.refs #>> '{anchor,panel_id}')::text AS panel_id FROM messages r
  WHERE r.dashboard_id = @dashboard_id AND r.thread_id IS NULL AND r.kind IN ('message', 'run') AND r.state = 'sent'
    AND r.refs #>> '{anchor,panel_id}' = ANY(@panel_ids::text[])
), counted AS (
  SELECT r.panel_id, r.id AS message_id FROM roots r
  UNION ALL
  SELECT r.panel_id, m.id FROM roots r
  JOIN messages m ON m.thread_id = r.id AND m.kind IN ('message', 'run') AND m.state = 'sent'
)
SELECT c.panel_id::text AS panel_id, count(*)::int AS comments
FROM counted c
GROUP BY c.panel_id;

-- name: ProposalEditorCandidates :many
SELECT v.author_id
FROM dashboard_versions v
WHERE v.dashboard_id = @dashboard_id AND v.author_kind = 'user' AND v.author_id <> @author_id
GROUP BY v.author_id
ORDER BY max(v.version) DESC, v.author_id
LIMIT 5;
