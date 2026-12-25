-- +goose Up
-- +goose StatementBegin
CREATE TABLE alerts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    source_kind text NOT NULL,
    source_id uuid NOT NULL,
    source_name text NOT NULL,
    fingerprint text NOT NULL,
    title text NOT NULL,
    summary text DEFAULT ''::text NOT NULL,
    severity text DEFAULT ''::text NOT NULL,
    service text DEFAULT ''::text NOT NULL,
    labels jsonb NOT NULL,
    annotations jsonb NOT NULL,
    url text DEFAULT ''::text NOT NULL,
    state text DEFAULT 'firing'::text NOT NULL,
    started_at timestamp with time zone NOT NULL,
    ended_at timestamp with time zone,
    received_at timestamp with time zone DEFAULT now() NOT NULL,
    count integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT alerts_pkey PRIMARY KEY (id),
    CONSTRAINT alerts_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT alerts_fingerprint_key UNIQUE (workspace_id, source_id, fingerprint),
    CONSTRAINT alerts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT alerts_source_kind_check CHECK ((source_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT alerts_state_check CHECK ((state = ANY (ARRAY['firing'::text, 'resolved'::text]))),
    CONSTRAINT alerts_ended_check CHECK (((state = 'resolved'::text) = (ended_at IS NOT NULL))),
    CONSTRAINT alerts_count_check CHECK ((count >= 1)),
    CONSTRAINT alerts_labels_check CHECK ((jsonb_typeof(labels) = 'object'::text)),
    CONSTRAINT alerts_annotations_check CHECK ((jsonb_typeof(annotations) = 'object'::text))
);

CREATE INDEX alerts_started_idx ON alerts USING btree (workspace_id, started_at DESC, id DESC);

CREATE INDEX alerts_received_idx ON alerts USING btree (workspace_id, received_at);

ALTER TABLE alerts ENABLE ROW LEVEL SECURITY;

CREATE POLICY alerts_workspace ON alerts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE activity DROP CONSTRAINT activity_target_kind_check;

ALTER TABLE activity ADD CONSTRAINT activity_target_kind_check CHECK ((target_kind = ANY (ARRAY['dashboard'::text, 'annotation'::text, 'run'::text, 'thread'::text, 'saved_search'::text, 'observation'::text, 'proposal'::text, 'user'::text, 'service_account'::text, 'webhook'::text, 'mcp_client'::text, 'outbound_domain'::text, 'grafana_connection'::text, 'public_link'::text, 'datasource'::text, 'access_request'::text, 'datasource_access'::text, 'custom_agent'::text, 'conversation'::text, 'folder'::text, 'home_dashboard'::text, 'alert'::text])));
-- +goose StatementEnd
