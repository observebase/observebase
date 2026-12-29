-- +goose NO TRANSACTION
-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS messages_queued_next_key;

CREATE UNIQUE INDEX CONCURRENTLY messages_queued_next_key ON messages USING btree (conversation_id, thread_id) NULLS NOT DISTINCT WHERE (state = 'queued'::text);

DROP INDEX CONCURRENTLY IF EXISTS messages_queued_key;

ALTER INDEX messages_queued_next_key RENAME TO messages_queued_key;
