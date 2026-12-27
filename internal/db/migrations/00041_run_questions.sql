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
    CONSTRAINT run_questions_workspace_id_id_key UNIQUE (workspace_id, id),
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

ALTER TABLE notifications ADD COLUMN question_id uuid;

ALTER TABLE notifications ADD CONSTRAINT notifications_question_id_fkey FOREIGN KEY (workspace_id, question_id) REFERENCES run_questions(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;

ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind = ANY (ARRAY['test'::text, 'alert'::text, 'question'::text]));

ALTER TABLE notifications ADD CONSTRAINT notifications_question_id_check CHECK ((kind = 'question'::text) = (question_id IS NOT NULL));

CREATE INDEX notifications_question_idx ON notifications USING btree (question_id) WHERE question_id IS NOT NULL;

-- +goose StatementBegin
CREATE FUNCTION drop_notifications_of_settled_question() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  DELETE FROM notifications WHERE workspace_id = NEW.workspace_id AND question_id = NEW.id AND state = 'waiting';
  RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER run_questions_drop_notifications AFTER UPDATE OF state ON run_questions FOR EACH ROW WHEN (OLD.state = 'open' AND NEW.state <> 'open') EXECUTE FUNCTION drop_notifications_of_settled_question();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION inbox_reason(a activity, reader uuid, editable uuid[], repair_prefix text) RETURNS text
    LANGUAGE sql STABLE
    AS $$
  SELECT CASE
    WHEN a.type = 'proposal.opened' AND a.folder_id = ANY(editable) AND EXISTS (
      SELECT 1 FROM proposals p
      WHERE p.id = a.target_id AND p.state = 'open' AND CASE WHEN p.awaits = 'requester'
        THEN p.author_kind = 'user' AND p.author_id = reader
        ELSE NOT (p.author_kind = 'user' AND p.author_id = reader) END
    ) THEN 'proposal'
    WHEN a.type = 'observation.block_added' AND a.data->>'state' = 'requested'
      AND NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
      SELECT 1 FROM live_observations o
      JOIN observation_blocks b ON b.observation_id = o.id
      WHERE o.id = a.target_id AND b.id = (a.data->>'block_id')::uuid AND b.state = 'requested'
        AND o.created_by_kind = 'user' AND o.created_by_id = reader AND o.folder_id = ANY(editable)
    ) THEN 'requested_block'
    WHEN a.type = 'observation.change_suggested'
      AND NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
      SELECT 1 FROM live_observations o
      JOIN observation_suggestions s ON s.observation_id = o.id
      JOIN observation_blocks b ON b.id = s.block_id AND b.version = s.base_version
      WHERE o.id = a.target_id AND s.id = (a.data->>'suggestion_id')::uuid AND s.state = 'open'
        AND o.created_by_kind = 'user' AND o.created_by_id = reader AND o.folder_id = ANY(editable)
    ) THEN 'suggested_change'
    WHEN a.type = 'thread.mentioned' AND NOT (a.actor_kind = 'user' AND a.actor_id = reader)
      AND a.data->'mentioned'->>'kind' = 'user' AND a.data->'mentioned'->>'id' = reader::text
    THEN 'mention'
    WHEN a.type = 'thread.replied' AND (
      (NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
        SELECT 1 FROM messages reply
        JOIN messages earlier ON earlier.conversation_id = reply.conversation_id AND earlier.created_at < reply.created_at
          AND (earlier.thread_id IS NOT DISTINCT FROM reply.thread_id OR earlier.id = reply.thread_id)
        WHERE reply.id = (a.data->>'message_id')::uuid AND a.target_id IN (reply.id, reply.thread_id)
          AND earlier.author_kind = 'user' AND earlier.author_id = reader
          AND earlier.kind IN ('message', 'run') AND earlier.state = 'sent' AND a.target_id IN (earlier.id, earlier.thread_id)
      ))
      OR (a.run_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM runs r
        WHERE r.id = a.run_id AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
      ))
    ) THEN 'reply'
    WHEN a.type = 'run.failed' AND EXISTS (
      SELECT 1 FROM runs r
      WHERE r.id = a.target_id AND r.requested_by_kind = 'user' AND r.requested_by_id = reader AND r.state = 'failed'
        AND NOT EXISTS (SELECT 1 FROM runs c WHERE c.continues_id = r.id)
    ) THEN 'run_failed'
    WHEN a.type = 'run.succeeded' AND EXISTS (
      SELECT 1 FROM runs r
      LEFT JOIN messages t ON t.id = r.message_id
      WHERE r.id = a.target_id AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
        AND r.intent = 'apply' AND r.base_version IS NOT NULL AND starts_with(COALESCE(r.input ->> 'prompt', t.body, ''), repair_prefix)
        AND EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND o.kind = 'version')
    ) THEN 'repaired'
    WHEN a.type IN ('proposal.merged', 'proposal.discarded')
      AND NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
      SELECT 1 FROM proposals p
      WHERE p.id = a.target_id AND p.author_kind = 'user' AND p.author_id = reader
    ) THEN 'proposal_closed'
    WHEN a.type = 'access_request.opened' AND EXISTS (
      SELECT 1 FROM access_requests r
      WHERE r.id = a.target_id AND reader = ANY(r.granters) AND (access_request_open(r) OR (r.decision IS DISTINCT FROM 'granted' AND EXISTS (
        SELECT 1 FROM user_inbox_items s WHERE s.seq = a.seq AND s.user_id = reader AND s.done
      )))
    ) THEN 'access_request'
    WHEN a.type = 'datasource_access.requested' AND EXISTS (
      SELECT 1 FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE m.user_id = reader AND m.workspace_id = a.workspace_id AND m.role = 'admin' AND u.deactivated_at IS NULL
    ) AND EXISTS (
      SELECT 1 FROM access_requests r
      JOIN datasources d ON d.id = r.target_id AND d.kind = 'query'
      WHERE r.id = a.target_id AND r.target_kind = 'datasource' AND (access_request_open(r) OR EXISTS (
        SELECT 1 FROM user_inbox_items s WHERE s.seq = a.seq AND s.user_id = reader AND s.done
      ))
    ) THEN 'datasource_access'
    WHEN a.type IN ('custom_agent.woke', 'custom_agent.wake_refused') AND a.data->'notify' @> to_jsonb(reader::text)
    THEN 'custom_agent_wake'
    WHEN a.type = 'custom_agent.found' AND a.data->'notify' @> to_jsonb(reader::text)
    THEN 'custom_agent_finding'
    WHEN a.type = 'run.input_requested' AND EXISTS (
      SELECT 1 FROM run_questions q JOIN runs r ON r.id = q.run_id
      WHERE q.id = (a.data->>'question_id')::uuid AND r.id = a.target_id AND q.state = 'open'
        AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
    ) THEN 'question'
  END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION inbox_superseded(a activity, reader uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT a.type = 'thread.replied' AND (
    EXISTS (
      SELECT 1 FROM activity m
      WHERE m.xid = a.xid AND m.type = 'thread.mentioned' AND m.target_id = a.target_id
        AND m.data->>'message_id' = a.data->>'message_id'
        AND m.data->'mentioned'->>'kind' = 'user' AND m.data->'mentioned'->>'id' = reader::text
    )
    OR EXISTS (
      SELECT 1 FROM messages m
      JOIN runs r ON r.id = m.run_id
      WHERE m.id = (a.data->>'message_id')::uuid AND m.kind = 'run'
        AND r.state = 'failed' AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
        AND NOT EXISTS (SELECT 1 FROM runs c WHERE c.continues_id = r.id)
    )
    OR EXISTS (
      SELECT 1 FROM run_questions q
      JOIN runs r ON r.id = q.run_id
      WHERE q.message_id = (a.data->>'message_id')::uuid AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
    )
  )
$$;
-- +goose StatementEnd

DROP INDEX activity_inbox_idx;

CREATE INDEX activity_inbox_idx ON activity USING btree (workspace_id, xid, seq) WHERE (type = ANY (ARRAY['proposal.opened'::text, 'observation.block_added'::text, 'observation.change_suggested'::text, 'thread.mentioned'::text, 'thread.replied'::text, 'run.failed'::text, 'run.succeeded'::text, 'proposal.merged'::text, 'proposal.discarded'::text, 'access_request.opened'::text, 'datasource_access.requested'::text, 'custom_agent.woke'::text, 'custom_agent.wake_refused'::text, 'custom_agent.found'::text, 'run.input_requested'::text]));
