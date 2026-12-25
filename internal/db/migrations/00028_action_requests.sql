-- +goose Up
-- +goose StatementBegin
CREATE TABLE action_requests (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    source_id uuid NOT NULL,
    source_uid text NOT NULL,
    source_name text NOT NULL,
    source_url text NOT NULL,
    source_audience text NOT NULL,
    tool text NOT NULL,
    tool_hash text NOT NULL,
    arguments text NOT NULL,
    digest text NOT NULL,
    reason text NOT NULL,
    requested_by_kind text NOT NULL,
    requested_by_id uuid NOT NULL,
    requested_by_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    state text DEFAULT 'waiting'::text NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    decided_at timestamp with time zone,
    decided_by_id uuid,
    decided_by_name text,
    finished_at timestamp with time zone,
    failure text,
    result text,
    result_cut boolean DEFAULT false NOT NULL,
    CONSTRAINT action_requests_pkey PRIMARY KEY (id),
    CONSTRAINT action_requests_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT action_requests_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT action_requests_requested_by_kind_check CHECK ((requested_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT action_requests_hash_check CHECK (((tool_hash ~ '^[0-9a-f]{64}$'::text) AND (digest ~ '^[0-9a-f]{64}$'::text))),
    CONSTRAINT action_requests_state_check CHECK ((state = ANY (ARRAY['waiting'::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text, 'rejected'::text, 'expired'::text]))),
    CONSTRAINT action_requests_decided_check CHECK ((((state = ANY (ARRAY['waiting'::text, 'expired'::text])) = (decided_by_id IS NULL)) AND ((decided_by_id IS NULL) = (decided_at IS NULL)) AND ((decided_by_id IS NULL) = (decided_by_name IS NULL)))),
    CONSTRAINT action_requests_finished_check CHECK (((state = ANY (ARRAY['succeeded'::text, 'failed'::text, 'unknown'::text])) = (finished_at IS NOT NULL)))
);

CREATE INDEX action_requests_created_idx ON action_requests USING btree (workspace_id, created_at DESC, id DESC);

CREATE INDEX action_requests_open_idx ON action_requests USING btree (workspace_id, requested_by_id) WHERE (state = ANY (ARRAY['waiting'::text, 'running'::text]));

ALTER TABLE action_requests ENABLE ROW LEVEL SECURITY;

CREATE POLICY action_requests_workspace ON action_requests USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE activity DROP CONSTRAINT activity_target_kind_check;

ALTER TABLE activity ADD CONSTRAINT activity_target_kind_check CHECK ((target_kind = ANY (ARRAY['dashboard'::text, 'annotation'::text, 'run'::text, 'thread'::text, 'saved_search'::text, 'observation'::text, 'proposal'::text, 'user'::text, 'service_account'::text, 'webhook'::text, 'mcp_client'::text, 'outbound_domain'::text, 'grafana_connection'::text, 'public_link'::text, 'datasource'::text, 'access_request'::text, 'datasource_access'::text, 'custom_agent'::text, 'conversation'::text, 'folder'::text, 'home_dashboard'::text, 'alert'::text, 'service'::text, 'knowledge'::text, 'action_request'::text])));
-- +goose StatementEnd
