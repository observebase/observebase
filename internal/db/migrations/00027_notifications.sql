-- +goose Up
CREATE TABLE notifications (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    channel text NOT NULL,
    kind text NOT NULL,
    state text DEFAULT 'waiting'::text NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    lease_id uuid,
    lease_until timestamp with time zone,
    error_code text,
    status_code integer,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT notifications_pkey PRIMARY KEY (id),
    CONSTRAINT notifications_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT notifications_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT notifications_channel_check CHECK (channel = ANY (ARRAY['email'::text])),
    CONSTRAINT notifications_kind_check CHECK (kind = ANY (ARRAY['test'::text])),
    CONSTRAINT notifications_state_check CHECK (state = ANY (ARRAY['waiting'::text, 'sent'::text, 'failed'::text])),
    CONSTRAINT notifications_finished_check CHECK ((state = 'waiting'::text) = (finished_at IS NULL)),
    CONSTRAINT notifications_error_check CHECK (state <> 'sent'::text OR error_code IS NULL)
);

CREATE INDEX notifications_waiting_idx ON notifications USING btree (workspace_id, next_attempt_at, id) WHERE (state = 'waiting'::text);

CREATE INDEX notifications_created_idx ON notifications USING btree (workspace_id, created_at DESC, id DESC);

CREATE INDEX notifications_finished_idx ON notifications USING btree (finished_at) WHERE (finished_at IS NOT NULL);

CREATE INDEX notifications_user_idx ON notifications USING btree (user_id);

ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;

CREATE POLICY notifications_workspace ON notifications USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));
