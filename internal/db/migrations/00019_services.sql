-- +goose Up
-- +goose StatementBegin
CREATE TABLE services (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    name text NOT NULL,
    declared boolean DEFAULT false NOT NULL,
    owner_user_id uuid,
    owner_team_id uuid,
    links jsonb DEFAULT '[]'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT services_pkey PRIMARY KEY (id),
    CONSTRAINT services_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT services_name_check CHECK (char_length(name) >= 1 AND char_length(name) <= 200),
    CONSTRAINT services_owner_check CHECK (owner_user_id IS NULL OR owner_team_id IS NULL),
    CONSTRAINT services_links_check CHECK (jsonb_typeof(links) = 'array'),
    CONSTRAINT services_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT services_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT services_owner_team_id_fkey FOREIGN KEY (workspace_id, owner_team_id) REFERENCES teams(workspace_id, id) ON DELETE SET NULL (owner_team_id)
);

CREATE UNIQUE INDEX services_name_key ON services (workspace_id, lower(name));
CREATE INDEX services_owner_user_idx ON services (owner_user_id) WHERE owner_user_id IS NOT NULL;
CREATE INDEX services_owner_team_idx ON services (workspace_id, owner_team_id) WHERE owner_team_id IS NOT NULL;

CREATE TABLE service_sources (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    service_id uuid NOT NULL,
    datasource_uid text NOT NULL,
    signal text NOT NULL,
    first_seen_at timestamp with time zone NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    CONSTRAINT service_sources_pkey PRIMARY KEY (workspace_id, service_id, datasource_uid, signal),
    CONSTRAINT service_sources_signal_check CHECK (signal = ANY (ARRAY['logs'::text, 'traces'::text, 'metrics'::text])),
    CONSTRAINT service_sources_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT service_sources_service_id_fkey FOREIGN KEY (workspace_id, service_id) REFERENCES services(workspace_id, id) ON DELETE CASCADE
);

CREATE TABLE service_dependencies (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    caller_id uuid NOT NULL,
    callee_id uuid NOT NULL,
    datasource_uid text NOT NULL,
    first_seen_at timestamp with time zone NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    CONSTRAINT service_dependencies_pkey PRIMARY KEY (workspace_id, caller_id, callee_id, datasource_uid),
    CONSTRAINT service_dependencies_ends_check CHECK (caller_id <> callee_id),
    CONSTRAINT service_dependencies_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT service_dependencies_caller_id_fkey FOREIGN KEY (workspace_id, caller_id) REFERENCES services(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT service_dependencies_callee_id_fkey FOREIGN KEY (workspace_id, callee_id) REFERENCES services(workspace_id, id) ON DELETE CASCADE
);

CREATE INDEX service_dependencies_callee_idx ON service_dependencies (workspace_id, callee_id);

ALTER TABLE services ENABLE ROW LEVEL SECURITY;
CREATE POLICY services_workspace ON services USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));
ALTER TABLE service_sources ENABLE ROW LEVEL SECURITY;
CREATE POLICY service_sources_workspace ON service_sources USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));
ALTER TABLE service_dependencies ENABLE ROW LEVEL SECURITY;
CREATE POLICY service_dependencies_workspace ON service_dependencies USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE activity DROP CONSTRAINT activity_target_kind_check;
ALTER TABLE activity ADD CONSTRAINT activity_target_kind_check CHECK ((target_kind = ANY (ARRAY['dashboard'::text, 'annotation'::text, 'run'::text, 'thread'::text, 'saved_search'::text, 'observation'::text, 'proposal'::text, 'user'::text, 'service_account'::text, 'webhook'::text, 'mcp_client'::text, 'outbound_domain'::text, 'grafana_connection'::text, 'public_link'::text, 'datasource'::text, 'access_request'::text, 'datasource_access'::text, 'custom_agent'::text, 'conversation'::text, 'folder'::text, 'home_dashboard'::text, 'alert'::text, 'service'::text])));
-- +goose StatementEnd
