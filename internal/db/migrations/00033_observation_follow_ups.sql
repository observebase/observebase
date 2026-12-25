-- +goose Up
CREATE TABLE observation_follow_ups (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    observation_id uuid NOT NULL,
    title text NOT NULL,
    owner_user_id uuid,
    owner_team_id uuid,
    done_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT observation_follow_ups_title_check CHECK (char_length(title) BETWEEN 1 AND 200),
    CONSTRAINT observation_follow_ups_owner_check CHECK (owner_user_id IS NULL OR owner_team_id IS NULL),
    CONSTRAINT observation_follow_ups_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT observation_follow_ups_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT observation_follow_ups_owner_team_id_fkey FOREIGN KEY (workspace_id, owner_team_id) REFERENCES teams(workspace_id, id) ON DELETE SET NULL (owner_team_id)
);

CREATE INDEX observation_follow_ups_observation_idx ON observation_follow_ups USING btree (workspace_id, observation_id, created_at, id);

CREATE INDEX observation_follow_ups_owner_user_idx ON observation_follow_ups USING btree (owner_user_id) WHERE owner_user_id IS NOT NULL;

CREATE INDEX observation_follow_ups_owner_team_idx ON observation_follow_ups USING btree (workspace_id, owner_team_id) WHERE owner_team_id IS NOT NULL;

ALTER TABLE observation_follow_ups ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_follow_ups_workspace ON observation_follow_ups USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);
