-- +goose Up
CREATE TABLE observation_suggestions (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    observation_id uuid NOT NULL,
    block_id uuid NOT NULL,
    base_version integer NOT NULL,
    kind text NOT NULL,
    action text NOT NULL,
    body jsonb,
    agent_text boolean NOT NULL,
    state text DEFAULT 'open' NOT NULL,
    thread_id uuid,
    run_id uuid,
    author_kind text NOT NULL,
    author_id uuid NOT NULL,
    author_name text NOT NULL,
    origin text,
    origin_client text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    decided_at timestamp with time zone,
    decided_by_kind text,
    decided_by_id uuid,
    decided_by_name text,
    accepted_version integer,
    CONSTRAINT observation_suggestions_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT observation_suggestions_thread_id_fkey FOREIGN KEY (workspace_id, thread_id) REFERENCES messages(workspace_id, id) ON DELETE SET NULL (thread_id),
    CONSTRAINT observation_suggestions_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id),
    CONSTRAINT observation_suggestions_base_version_check CHECK (base_version >= 1),
    CONSTRAINT observation_suggestions_action_check CHECK (action IN ('replace', 'remove')),
    CONSTRAINT observation_suggestions_body_check CHECK ((action = 'replace') = (body IS NOT NULL) AND (body IS NULL OR jsonb_typeof(body) = 'object')),
    CONSTRAINT observation_suggestions_state_check CHECK (state IN ('open', 'accepted', 'rejected', 'withdrawn')),
    CONSTRAINT observation_suggestions_decided_check CHECK ((state = 'open') = (decided_at IS NULL) AND num_nonnulls(decided_at, decided_by_kind, decided_by_id, decided_by_name) IN (0, 4)),
    CONSTRAINT observation_suggestions_accepted_check CHECK ((state = 'accepted') = (accepted_version IS NOT NULL)),
    CONSTRAINT observation_suggestions_author_kind_check CHECK (author_kind IN ('user', 'service_account'))
);

CREATE INDEX observation_suggestions_observation_idx ON observation_suggestions USING btree (workspace_id, observation_id, state, created_at);

CREATE UNIQUE INDEX observation_suggestions_accepted_key ON observation_suggestions USING btree (block_id, accepted_version) WHERE accepted_version IS NOT NULL;

CREATE INDEX observation_suggestions_thread_idx ON observation_suggestions USING btree (thread_id) WHERE thread_id IS NOT NULL;

CREATE INDEX observation_suggestions_run_idx ON observation_suggestions USING btree (run_id) WHERE run_id IS NOT NULL;

ALTER TABLE observation_suggestions ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_suggestions_workspace ON observation_suggestions USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION keep_copies_of_run(run uuid) RETURNS void
    LANGUAGE sql
    AS $$
  UPDATE dashboards x SET copied_restricted_answer = true
  WHERE NOT x.copied_restricted_answer
    AND (x.created_run_id = run
      OR x.id IN (SELECT v.dashboard_id FROM dashboard_versions v WHERE v.run_id = run)
      OR x.id IN (SELECT p.dashboard_id FROM proposals p WHERE p.run_id = run)
      OR x.id IN (SELECT c.dashboard_id FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE m.run_id = run AND c.visibility = 'shared')
      OR x.id IN (SELECT p.dashboard_id FROM messages m JOIN conversations c ON c.id = m.conversation_id JOIN proposals p ON p.id = c.proposal_id WHERE m.run_id = run AND c.visibility = 'shared'))
    AND run_answer_kept_with_admins(run, ARRAY[x.id]);
  UPDATE observations x SET copied_restricted_answer = true
  WHERE NOT x.copied_restricted_answer
    AND (x.id IN (SELECT b.observation_id FROM observation_blocks b WHERE b.run_id = run)
      OR x.id IN (SELECT v.observation_id FROM observation_block_versions v WHERE v.run_id = run OR v.edited_by_run = run)
      OR x.id IN (SELECT s.observation_id FROM observation_suggestions s WHERE s.run_id = run)
      OR x.id IN (SELECT a.observation_id FROM answers a WHERE a.run_id = run)
      OR x.id IN (SELECT c.observation_id FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE m.run_id = run AND c.visibility = 'shared'))
    AND run_answer_kept_with_admins(run, ARRAY[x.id]);
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION observation_holds_restricted_answer(observation uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM observations o WHERE o.id = observation AND o.copied_restricted_answer)
    OR EXISTS (SELECT 1 FROM observation_blocks b JOIN runs r ON r.id = b.run_id WHERE b.observation_id = observation AND run_answer_kept_with_admins(r.id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM (
        SELECT v.run_id AS id FROM observation_block_versions v WHERE v.observation_id = observation
        UNION SELECT v.edited_by_run FROM observation_block_versions v WHERE v.observation_id = observation
      ) held JOIN runs r ON r.id = held.id WHERE run_answer_kept_with_admins(r.id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM observation_suggestions s WHERE s.observation_id = observation AND run_answer_kept_with_admins(s.run_id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM answers a WHERE a.observation_id = observation AND run_answer_kept_with_admins(a.run_id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM messages m JOIN conversations c ON c.id = m.conversation_id JOIN runs r ON r.id = m.run_id
               WHERE c.visibility = 'shared' AND c.observation_id = observation AND run_answer_kept_with_admins(r.id, ARRAY[observation]))
$$;
-- +goose StatementEnd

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
  END
$$;
-- +goose StatementEnd

DROP INDEX activity_inbox_idx;

CREATE INDEX activity_inbox_idx ON activity USING btree (workspace_id, xid, seq) WHERE (type = ANY (ARRAY['proposal.opened'::text, 'observation.block_added'::text, 'observation.change_suggested'::text, 'thread.mentioned'::text, 'thread.replied'::text, 'run.failed'::text, 'run.succeeded'::text, 'proposal.merged'::text, 'proposal.discarded'::text, 'access_request.opened'::text, 'datasource_access.requested'::text, 'custom_agent.woke'::text, 'custom_agent.wake_refused'::text, 'custom_agent.found'::text]));
