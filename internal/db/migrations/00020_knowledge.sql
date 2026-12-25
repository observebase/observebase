-- +goose Up
CREATE TABLE knowledge (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    kind text NOT NULL,
    title text NOT NULL,
    body text NOT NULL,
    services text[] DEFAULT '{}'::text[] NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    approved_by_id uuid,
    approved_by_name text,
    source_path text,
    source_gone boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT knowledge_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT knowledge_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id),
    CONSTRAINT knowledge_kind_check CHECK (kind IN ('runbook', 'lesson')),
    CONSTRAINT knowledge_title_check CHECK (char_length(title) BETWEEN 1 AND 120),
    CONSTRAINT knowledge_body_check CHECK (char_length(body) BETWEEN 1 AND 8000),
    CONSTRAINT knowledge_services_check CHECK (cardinality(services) <= 10),
    CONSTRAINT knowledge_version_check CHECK (version >= 1),
    CONSTRAINT knowledge_approved_by_check CHECK ((approved_by_id IS NULL) = (approved_by_name IS NULL)),
    CONSTRAINT knowledge_source_check CHECK (source_path IS NOT NULL OR (NOT source_gone AND approved_by_id IS NOT NULL)),
    CONSTRAINT knowledge_created_by_kind_check CHECK (created_by_kind IN ('user', 'service_account')),
    CONSTRAINT knowledge_origin_check CHECK (origin IN ('web', 'cli', 'mcp', 'api')),
    CONSTRAINT knowledge_origin_client_check CHECK (origin_client IS NULL OR (origin IS NOT NULL AND origin = 'mcp' AND length(origin_client) BETWEEN 1 AND 64))
);

CREATE INDEX knowledge_updated_idx ON knowledge USING btree (workspace_id, updated_at DESC, id DESC);

CREATE UNIQUE INDEX knowledge_source_key ON knowledge USING btree (workspace_id, source_path) WHERE source_path IS NOT NULL;

CREATE INDEX knowledge_run_idx ON knowledge USING btree (run_id) WHERE run_id IS NOT NULL;

CREATE INDEX knowledge_search_idx ON knowledge USING gin (search_vector(title, search_words(services), body, ''));

ALTER TABLE knowledge ENABLE ROW LEVEL SECURITY;

CREATE POLICY knowledge_workspace ON knowledge USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

ALTER TABLE proposals ALTER COLUMN dashboard_id DROP NOT NULL;
ALTER TABLE proposals ADD COLUMN subject_kind text DEFAULT 'dashboard'::text NOT NULL;
ALTER TABLE proposals ADD COLUMN knowledge_id uuid;
ALTER TABLE proposals ADD CONSTRAINT proposals_subject_check CHECK (
    (subject_kind = 'dashboard' AND dashboard_id IS NOT NULL AND knowledge_id IS NULL)
    OR (subject_kind = 'knowledge' AND dashboard_id IS NULL));
ALTER TABLE proposals ADD CONSTRAINT proposals_knowledge_id_fkey FOREIGN KEY (workspace_id, knowledge_id) REFERENCES knowledge(workspace_id, id) ON DELETE CASCADE;

CREATE INDEX proposals_knowledge_idx ON proposals USING btree (knowledge_id) WHERE knowledge_id IS NOT NULL;

CREATE INDEX proposals_knowledge_list_idx ON proposals USING btree (workspace_id, state, created_at DESC, id DESC) WHERE subject_kind = 'knowledge';

ALTER TABLE proposal_revisions DROP CONSTRAINT proposal_revisions_base_version_check;
ALTER TABLE proposal_revisions ADD CONSTRAINT proposal_revisions_base_version_check CHECK (base_version >= 0);

ALTER TABLE activity DROP CONSTRAINT activity_target_kind_check;
ALTER TABLE activity ADD CONSTRAINT activity_target_kind_check CHECK (target_kind IN ('dashboard', 'annotation', 'run', 'thread', 'saved_search', 'observation', 'proposal', 'user', 'service_account', 'webhook', 'mcp_client', 'outbound_domain', 'grafana_connection', 'public_link', 'datasource', 'access_request', 'datasource_access', 'custom_agent', 'conversation', 'folder', 'home_dashboard', 'alert', 'service', 'knowledge')) NOT VALID;
ALTER TABLE activity VALIDATE CONSTRAINT activity_target_kind_check;

CREATE OR REPLACE FUNCTION run_saved(run uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM dashboard_versions v WHERE v.run_id = run)
    OR EXISTS (SELECT 1 FROM answers a WHERE a.run_id = run)
    OR EXISTS (SELECT 1 FROM proposals p WHERE p.run_id = run AND p.subject_kind = 'dashboard')
    OR EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = run AND o.kind = 'draft')
$$;
