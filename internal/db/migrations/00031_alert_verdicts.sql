-- +goose Up
-- +goose StatementBegin
CREATE TABLE alert_verdicts (
    run_id uuid NOT NULL,
    alert_id uuid NOT NULL,
    verdict text NOT NULL,
    reason text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT alert_verdicts_pkey PRIMARY KEY (run_id),
    CONSTRAINT alert_verdicts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT alert_verdicts_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT alert_verdicts_alert_id_fkey FOREIGN KEY (workspace_id, alert_id) REFERENCES alerts(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT alert_verdicts_verdict_check CHECK ((verdict = ANY (ARRAY['act_now'::text, 'act_later'::text, 'fix_alert'::text]))),
    CONSTRAINT alert_verdicts_reason_check CHECK (((char_length(reason) >= 1) AND (char_length(reason) <= 300)))
);

CREATE INDEX alert_verdicts_alert_idx ON alert_verdicts USING btree (workspace_id, alert_id, created_at DESC);

ALTER TABLE alert_verdicts ENABLE ROW LEVEL SECURITY;

CREATE POLICY alert_verdicts_workspace ON alert_verdicts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));
-- +goose StatementEnd
