-- +goose Up
-- +goose StatementBegin
CREATE TABLE eeaccess_datasource_groups (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'))::uuid NOT NULL REFERENCES workspaces (id),
    datasource_id uuid NOT NULL,
    team_id uuid NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    PRIMARY KEY (workspace_id, datasource_id, team_id),
    FOREIGN KEY (workspace_id, datasource_id) REFERENCES datasources (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, team_id) REFERENCES teams (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX eeaccess_datasource_groups_team_idx ON eeaccess_datasource_groups (workspace_id, team_id);
ALTER TABLE eeaccess_datasource_groups ENABLE ROW LEVEL SECURITY;
CREATE POLICY eeaccess_datasource_groups_workspace ON eeaccess_datasource_groups
    USING (workspace_id = (current_setting('observebase.workspace_id'))::uuid)
    WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'))::uuid);

CREATE FUNCTION eeaccess_forget_datasource_groups() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM eeaccess_datasource_groups WHERE workspace_id = NEW.workspace_id AND datasource_id = NEW.id;
    RETURN NULL;
END
$$;
CREATE TRIGGER eeaccess_datasource_opened AFTER UPDATE OF audience ON datasources
    FOR EACH ROW WHEN (NEW.audience <> 'admins') EXECUTE FUNCTION eeaccess_forget_datasource_groups();
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER eeaccess_datasource_opened ON datasources;
DROP FUNCTION eeaccess_forget_datasource_groups();
DROP TABLE eeaccess_datasource_groups;
-- +goose StatementEnd
