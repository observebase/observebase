-- +goose Up
CREATE TABLE observation_block_versions (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    observation_id uuid NOT NULL,
    block_id uuid NOT NULL,
    version integer NOT NULL,
    kind text NOT NULL,
    state text NOT NULL,
    body jsonb NOT NULL,
    position integer NOT NULL,
    width text NOT NULL,
    height integer,
    snapshot_id uuid,
    run_id uuid,
    agent_text boolean NOT NULL,
    removed boolean DEFAULT false NOT NULL,
    author_kind text NOT NULL,
    author_id uuid NOT NULL,
    author_name text NOT NULL,
    origin text,
    origin_client text,
    edited_by_run uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT observation_block_versions_pkey PRIMARY KEY (block_id, version),
    CONSTRAINT observation_block_versions_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT observation_block_versions_snapshot_id_fkey FOREIGN KEY (workspace_id, snapshot_id) REFERENCES snapshots(workspace_id, id),
    CONSTRAINT observation_block_versions_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id),
    CONSTRAINT observation_block_versions_edited_by_run_fkey FOREIGN KEY (workspace_id, edited_by_run) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (edited_by_run),
    CONSTRAINT observation_block_versions_version_check CHECK (version >= 1),
    CONSTRAINT observation_block_versions_state_check CHECK (state IN ('live', 'requested')),
    CONSTRAINT observation_block_versions_body_check CHECK (jsonb_typeof(body) = 'object'),
    CONSTRAINT observation_block_versions_author_kind_check CHECK (author_kind IN ('user', 'service_account'))
);

CREATE INDEX observation_block_versions_observation_idx ON observation_block_versions USING btree (workspace_id, observation_id, created_at DESC, block_id DESC);

CREATE INDEX observation_block_versions_snapshot_idx ON observation_block_versions USING btree (snapshot_id) WHERE snapshot_id IS NOT NULL;

CREATE INDEX observation_block_versions_run_idx ON observation_block_versions USING btree (run_id) WHERE run_id IS NOT NULL;

CREATE INDEX observation_block_versions_edited_by_run_idx ON observation_block_versions USING btree (edited_by_run) WHERE edited_by_run IS NOT NULL;

ALTER TABLE observation_block_versions ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_block_versions_workspace ON observation_block_versions USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

INSERT INTO observation_block_versions (workspace_id, observation_id, block_id, version, kind, state, body, position, width, height, snapshot_id, run_id, agent_text,
    author_kind, author_id, author_name, origin, origin_client, edited_by_run, created_at)
SELECT workspace_id, observation_id, id, version, kind, state, body, position, width, height, snapshot_id, run_id, agent_text,
    created_by_kind, created_by_id, created_by_name, origin, origin_client, run_id, created_at
FROM observation_blocks;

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
    OR EXISTS (SELECT 1 FROM answers a WHERE a.observation_id = observation AND run_answer_kept_with_admins(a.run_id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM messages m JOIN conversations c ON c.id = m.conversation_id JOIN runs r ON r.id = m.run_id
               WHERE c.visibility = 'shared' AND c.observation_id = observation AND run_answer_kept_with_admins(r.id, ARRAY[observation]))
$$;
-- +goose StatementEnd
