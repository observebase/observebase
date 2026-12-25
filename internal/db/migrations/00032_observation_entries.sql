-- +goose Up
CREATE TABLE observation_entries (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    observation_id uuid NOT NULL,
    kind text NOT NULL,
    happened_at timestamp with time zone NOT NULL,
    text text DEFAULT ''::text NOT NULL,
    outcome text,
    severity text DEFAULT ''::text NOT NULL,
    service text DEFAULT ''::text NOT NULL,
    alert_id uuid,
    run_id uuid,
    key text NOT NULL,
    created_by_kind text,
    created_by_id uuid,
    created_by_name text,
    origin text,
    origin_client text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT observation_entries_key_key UNIQUE (workspace_id, observation_id, key),
    CONSTRAINT observation_entries_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT observation_entries_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id),
    CONSTRAINT observation_entries_kind_check CHECK (CASE kind
        WHEN 'verdict' THEN alert_id IS NOT NULL AND outcome IS NOT NULL AND outcome IN ('act_now', 'act_later', 'fix_alert')
        WHEN 'recovery' THEN alert_id IS NOT NULL AND outcome IS NOT NULL AND outcome IN ('recovered', 'not_recovered', 'unknown')
        WHEN 'alert_opened' THEN alert_id IS NOT NULL AND outcome IS NULL
        WHEN 'alert_resolved' THEN alert_id IS NOT NULL AND outcome IS NULL
        WHEN 'resolved' THEN alert_id IS NULL AND outcome IS NULL
        WHEN 'reopened' THEN alert_id IS NULL AND outcome IS NULL
        ELSE false END),
    CONSTRAINT observation_entries_text_check CHECK (char_length(text) <= 500),
    CONSTRAINT observation_entries_created_by_check CHECK ((created_by_kind IS NULL) = (created_by_id IS NULL) AND (created_by_kind IS NULL) = (created_by_name IS NULL)),
    CONSTRAINT observation_entries_created_by_kind_check CHECK (created_by_kind IN ('user', 'service_account', 'alert_rule')),
    CONSTRAINT observation_entries_origin_check CHECK (origin IN ('web', 'cli', 'mcp', 'api')),
    CONSTRAINT observation_entries_origin_client_check CHECK (origin_client IS NULL OR (origin IS NOT NULL AND origin = 'mcp' AND length(origin_client) BETWEEN 1 AND 64))
);

CREATE FUNCTION observation_entry_key(kind text, alert uuid, since timestamp with time zone) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT kind || ':' || alert || ':' || extract(epoch FROM since) $$;

CREATE INDEX observation_entries_alert_idx ON observation_entries USING btree (workspace_id, alert_id) WHERE alert_id IS NOT NULL;

CREATE INDEX observation_entries_run_idx ON observation_entries USING btree (run_id) WHERE run_id IS NOT NULL;

ALTER TABLE observation_entries ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_entries_workspace ON observation_entries USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);
