-- +goose NO TRANSACTION
-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS activity_inbox_next_idx;

CREATE INDEX CONCURRENTLY activity_inbox_next_idx ON activity USING btree (workspace_id, xid, seq) WHERE (type = ANY (ARRAY['proposal.opened'::text, 'observation.block_added'::text, 'observation.change_suggested'::text, 'thread.mentioned'::text, 'thread.replied'::text, 'run.failed'::text, 'run.succeeded'::text, 'proposal.merged'::text, 'proposal.discarded'::text, 'access_request.opened'::text, 'datasource_access.requested'::text, 'custom_agent.woke'::text, 'custom_agent.wake_refused'::text, 'custom_agent.found'::text, 'run.input_requested'::text]));

DROP INDEX CONCURRENTLY IF EXISTS activity_inbox_idx;

ALTER INDEX activity_inbox_next_idx RENAME TO activity_inbox_idx;
