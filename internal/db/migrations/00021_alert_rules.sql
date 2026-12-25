-- +goose Up
-- +goose StatementBegin
CREATE TABLE alert_rules (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    kind text NOT NULL,
    source jsonb NOT NULL,
    comparison text NOT NULL,
    threshold double precision NOT NULL,
    hold_seconds integer NOT NULL,
    interval_seconds integer NOT NULL,
    severity text DEFAULT ''::text NOT NULL,
    state text NOT NULL,
    status text DEFAULT 'ok'::text NOT NULL,
    problem text DEFAULT ''::text NOT NULL,
    series jsonb DEFAULT '[]'::jsonb NOT NULL,
    checked_at timestamp with time zone,
    next_due_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT alert_rules_pkey PRIMARY KEY (id),
    CONSTRAINT alert_rules_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT alert_rules_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT alert_rules_comparison_check CHECK ((comparison = ANY (ARRAY['above'::text, 'below'::text]))),
    CONSTRAINT alert_rules_state_check CHECK ((state = ANY (ARRAY['active'::text, 'paused'::text]))),
    CONSTRAINT alert_rules_status_check CHECK ((status = ANY (ARRAY['ok'::text, 'pending'::text, 'firing'::text, 'no_data'::text, 'error'::text]))),
    CONSTRAINT alert_rules_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT alert_rules_source_check CHECK ((jsonb_typeof(source) = 'object'::text)),
    CONSTRAINT alert_rules_series_check CHECK ((jsonb_typeof(series) = 'array'::text))
);

CREATE INDEX alert_rules_due_idx ON alert_rules USING btree (workspace_id, next_due_at) WHERE (state = 'active'::text);

ALTER TABLE alert_rules ENABLE ROW LEVEL SECURITY;

CREATE POLICY alert_rules_workspace ON alert_rules USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE alerts DROP CONSTRAINT alerts_source_kind_check;

ALTER TABLE alerts ADD CONSTRAINT alerts_source_kind_check CHECK ((source_kind = ANY (ARRAY['user'::text, 'service_account'::text, 'alert_rule'::text])));
-- +goose StatementEnd
