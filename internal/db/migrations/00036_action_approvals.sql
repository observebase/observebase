-- +goose Up
-- +goose StatementBegin
CREATE TABLE action_request_approvals (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    action_request_id uuid NOT NULL,
    user_id uuid NOT NULL,
    user_name text NOT NULL,
    approved_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT action_request_approvals_pkey PRIMARY KEY (action_request_id, user_id),
    CONSTRAINT action_request_approvals_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT action_request_approvals_request_fkey FOREIGN KEY (workspace_id, action_request_id) REFERENCES action_requests(workspace_id, id) ON DELETE CASCADE
);

CREATE INDEX action_request_approvals_workspace_idx ON action_request_approvals USING btree (workspace_id, action_request_id);

ALTER TABLE action_request_approvals ENABLE ROW LEVEL SECURITY;

CREATE POLICY action_request_approvals_workspace ON action_request_approvals USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));
-- +goose StatementEnd
