-- +goose Up
ALTER TABLE folder_permissions ADD COLUMN team_id uuid;

ALTER TABLE folder_permissions
    ADD CONSTRAINT folder_permissions_team_id_fkey FOREIGN KEY (workspace_id, team_id) REFERENCES teams(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE folder_permissions DROP CONSTRAINT folder_permissions_check;

ALTER TABLE folder_permissions
    ADD CONSTRAINT folder_permissions_check CHECK (num_nonnulls(user_id, group_name, team_id) = 1);

CREATE UNIQUE INDEX folder_permissions_team_idx ON folder_permissions USING btree (folder_id, team_id) WHERE (team_id IS NOT NULL);

CREATE INDEX folder_permissions_team_id_idx ON folder_permissions USING btree (workspace_id, team_id) WHERE (team_id IS NOT NULL);

INSERT INTO folder_permissions (workspace_id, folder_id, team_id, level, created_by_id, created_at)
SELECT p.workspace_id, p.folder_id, t.id, p.level, p.created_by_id, p.created_at
FROM folder_permissions p
JOIN teams t ON t.workspace_id = p.workspace_id AND t.name = p.group_name;

DELETE FROM folder_permissions p
USING teams t
WHERE t.workspace_id = p.workspace_id AND t.name = p.group_name
  AND NOT EXISTS (SELECT 1 FROM users u WHERE p.group_name = ANY(u.groups));
