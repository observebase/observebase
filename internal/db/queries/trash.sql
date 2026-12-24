-- name: ListTrash :many
WITH items AS (
  SELECT 'dashboard'::text AS kind, d.id, d.title, d.folder_id, NULL::uuid AS observation_id, 0 AS revision,
    d.deleted_at, d.deleted_by_kind, d.deleted_by_id, d.deleted_by_name
  FROM dashboards d
  WHERE d.deleted_at IS NOT NULL AND d.folder_id = ANY(@editable::uuid[])
  UNION ALL
  SELECT 'observation', o.id, o.title, o.folder_id, NULL, 0,
    o.deleted_at, o.deleted_by_kind, o.deleted_by_id, o.deleted_by_name
  FROM observations o
  WHERE o.deleted_at IS NOT NULL AND (o.folder_id = ANY(@manageable::uuid[])
    OR (o.folder_id = ANY(@editable::uuid[]) AND o.created_by_kind = @caller_kind::text AND o.created_by_id = @caller_id::uuid))
  UNION ALL
  SELECT 'rca', r.id, r.title, o.folder_id, r.observation_id, r.revision,
    r.deleted_at, r.deleted_by_kind, r.deleted_by_id, r.deleted_by_name
  FROM observation_rcas r
  JOIN live_observations o ON o.id = r.observation_id
  WHERE r.deleted_at IS NOT NULL AND o.folder_id = ANY(@editable::uuid[])
)
SELECT i.kind::text AS kind, i.id::uuid AS id, i.title::text AS title, i.folder_id::uuid AS folder_id, f.title AS folder_title,
  i.observation_id::uuid AS observation_id, i.revision::integer AS revision,
  i.deleted_at::timestamptz AS deleted_at, i.deleted_by_kind::text AS deleted_by_kind, i.deleted_by_id::uuid AS deleted_by_id, i.deleted_by_name::text AS deleted_by_name
FROM items i
JOIN folders f ON f.id = i.folder_id
WHERE (sqlc.narg('kind')::text IS NULL OR i.kind = sqlc.narg('kind')::text)
  AND (sqlc.narg('cursor_deleted_at')::timestamptz IS NULL
    OR (i.deleted_at, i.id) < (sqlc.narg('cursor_deleted_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY i.deleted_at DESC, i.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CountTrash :one
SELECT ((SELECT count(*) FROM dashboards d
    WHERE (sqlc.narg('kind')::text IS NULL OR sqlc.narg('kind')::text = 'dashboard')
      AND d.deleted_at IS NOT NULL AND d.folder_id = ANY(@editable::uuid[]))
  + (SELECT count(*) FROM observations o
    WHERE (sqlc.narg('kind')::text IS NULL OR sqlc.narg('kind')::text = 'observation')
      AND o.deleted_at IS NOT NULL AND (o.folder_id = ANY(@manageable::uuid[])
        OR (o.folder_id = ANY(@editable::uuid[]) AND o.created_by_kind = @caller_kind::text AND o.created_by_id = @caller_id::uuid)))
  + (SELECT count(*) FROM observation_rcas r JOIN live_observations o ON o.id = r.observation_id
    WHERE (sqlc.narg('kind')::text IS NULL OR sqlc.narg('kind')::text = 'rca')
      AND r.deleted_at IS NOT NULL AND o.folder_id = ANY(@editable::uuid[])))::integer AS total;
