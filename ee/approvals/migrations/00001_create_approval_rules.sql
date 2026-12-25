-- +goose Up
-- +goose StatementBegin
CREATE TABLE eeapprovals_rules (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL PRIMARY KEY REFERENCES workspaces(id),
    revision bigint NOT NULL CHECK (revision > 0),
    rules jsonb NOT NULL CHECK (jsonb_typeof(rules) = 'array'),
    updated_by_name text NOT NULL,
    updated_at timestamptz DEFAULT clock_timestamp() NOT NULL
);

ALTER TABLE eeapprovals_rules ENABLE ROW LEVEL SECURITY;

CREATE POLICY eeapprovals_rules_workspace ON eeapprovals_rules USING (workspace_id = current_setting('observebase.workspace_id')::uuid) WITH CHECK (workspace_id = current_setting('observebase.workspace_id')::uuid);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE eeapprovals_rules;
-- +goose StatementEnd
