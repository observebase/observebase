-- +goose Up
ALTER TABLE runs ADD COLUMN parent_id uuid;

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_parent_id_fkey FOREIGN KEY (workspace_id, parent_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (parent_id);

CREATE INDEX runs_parent_idx ON runs USING btree (parent_id) WHERE (parent_id IS NOT NULL);

ALTER TABLE answers ADD COLUMN thread_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL;

CREATE FUNCTION run_in_private_thread(r runs) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$ SELECT r.thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM conversations c WHERE c.id = r.conversation_id AND c.visibility = 'private') $$;
