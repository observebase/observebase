-- name: RunAgents :many
SELECT r.id AS run_id, coalesce(a.kind, r.agent_kind, 'builtin')::text AS kind, coalesce(a.name, r.agent_name, 'Observer')::text AS name,
  coalesce(a.owner_kind, '')::text AS owner_kind, a.owner_id, o.folder_id, (a.deleted_at IS NOT NULL)::boolean AS deleted
FROM runs r
LEFT JOIN agents a ON a.id = coalesce((r.input ->> 'agent_id')::uuid, r.agent_id)
LEFT JOIN live_observations o ON o.id = a.observation_id
WHERE r.id = ANY(@run_ids::uuid[]);
