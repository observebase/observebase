-- name: ListFollowUps :many
SELECT f.id, f.title, f.done_at, f.created_at,
  u.id AS owner_user_id, coalesce(nullif(u.name, ''), u.email, '')::text AS owner_user_name,
  f.owner_team_id, coalesce(t.name, '')::text AS owner_team_name
FROM observation_follow_ups f
LEFT JOIN workspace_members m ON m.user_id = f.owner_user_id AND m.state = 'active' AND m.workspace_id = f.workspace_id
LEFT JOIN users u ON u.id = m.user_id AND u.deactivated_at IS NULL
LEFT JOIN teams t ON t.id = f.owner_team_id
WHERE f.observation_id = @observation_id
ORDER BY f.created_at, f.id;

-- name: CountFollowUps :one
SELECT count(*) FROM observation_follow_ups WHERE observation_id = @observation_id;

-- name: AddFollowUp :one
INSERT INTO observation_follow_ups (observation_id, title, owner_user_id, owner_team_id)
VALUES (@observation_id, @title, sqlc.narg('owner_user_id')::uuid, sqlc.narg('owner_team_id')::uuid)
RETURNING id;

-- name: ChangeFollowUp :execrows
UPDATE observation_follow_ups
SET title = coalesce(sqlc.narg('title')::text, title),
  owner_user_id = CASE WHEN @set_owner::boolean THEN sqlc.narg('owner_user_id')::uuid ELSE owner_user_id END,
  owner_team_id = CASE WHEN @set_owner::boolean THEN sqlc.narg('owner_team_id')::uuid ELSE owner_team_id END,
  done_at = CASE sqlc.narg('done')::boolean WHEN true THEN coalesce(done_at, clock_timestamp()) WHEN false THEN NULL ELSE done_at END
WHERE id = @id AND observation_id = @observation_id;

-- name: DeleteFollowUp :execrows
DELETE FROM observation_follow_ups WHERE id = @id AND observation_id = @observation_id;
