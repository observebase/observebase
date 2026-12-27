-- +goose Up
CREATE TABLE run_questions (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    run_id uuid NOT NULL,
    message_id uuid,
    state text DEFAULT 'open' NOT NULL,
    questions jsonb NOT NULL,
    answers jsonb,
    reply text,
    conversation bytea,
    asked_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    settled_at timestamp with time zone,
    answered_by_id uuid,
    answered_by_name text,
    CONSTRAINT run_questions_pkey PRIMARY KEY (id),
    CONSTRAINT run_questions_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT run_questions_message_id_fkey FOREIGN KEY (workspace_id, message_id) REFERENCES messages(workspace_id, id) ON DELETE SET NULL (message_id),
    CONSTRAINT run_questions_state_check CHECK (state IN ('open', 'answered', 'withdrawn', 'expired')),
    CONSTRAINT run_questions_questions_check CHECK (jsonb_typeof(questions) = 'array'),
    CONSTRAINT run_questions_answered_check CHECK ((state = 'answered') = (answered_by_id IS NOT NULL) AND (state = 'answered') = (answers IS NOT NULL OR reply IS NOT NULL)),
    CONSTRAINT run_questions_settled_check CHECK ((state = 'open') = (settled_at IS NULL))
);

CREATE UNIQUE INDEX run_questions_open_key ON run_questions USING btree (run_id) WHERE state = 'open';

CREATE INDEX run_questions_expiry_idx ON run_questions USING btree (workspace_id, expires_at) WHERE state = 'open';

CREATE INDEX run_questions_run_idx ON run_questions USING btree (workspace_id, run_id, asked_at);

CREATE INDEX run_questions_message_idx ON run_questions USING btree (message_id) WHERE message_id IS NOT NULL;

ALTER TABLE run_questions ENABLE ROW LEVEL SECURITY;

CREATE POLICY run_questions_workspace ON run_questions USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

-- +goose StatementBegin
CREATE FUNCTION close_questions_of_ended_run() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  UPDATE run_questions SET conversation = NULL,
    state = CASE WHEN state = 'open' THEN 'withdrawn' ELSE state END,
    settled_at = coalesce(settled_at, clock_timestamp())
  WHERE workspace_id = NEW.workspace_id AND run_id = NEW.id AND (state = 'open' OR conversation IS NOT NULL);
  RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER runs_close_questions AFTER UPDATE OF state ON runs FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state AND NEW.state IN ('succeeded', 'failed', 'canceled')) EXECUTE FUNCTION close_questions_of_ended_run();
