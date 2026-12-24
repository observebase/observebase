-- name: SetRunEventsLockTimeout :exec
SELECT set_config('lock_timeout', @timeout::text, true);

-- name: AddRunEventsPartition :one
SELECT run_events_add_partition(@month::date);

-- name: ListRunEventsPartitions :many
SELECT c.relname::text AS name, i.inhdetachpending AS detach_pending
FROM pg_catalog.pg_inherits i JOIN pg_catalog.pg_class c ON c.oid = i.inhrelid
WHERE i.inhparent = 'run_events'::regclass
ORDER BY c.relname;

-- name: ListDetachedRunEventsPartitions :many
SELECT c.relname::text AS name
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND n.nspname = current_schema() AND c.relname ~ '^run_events_[0-9]{6}$'
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhrelid = c.oid)
ORDER BY c.relname;

-- name: RunEventsPartitionHoldsUnfinishedRuns :one
SELECT EXISTS (
  SELECT 1 FROM run_events e JOIN runs r ON r.workspace_id = e.workspace_id AND r.id = e.run_id
  WHERE e.at >= @starts::timestamptz AND e.at < @ends::timestamptz AND r.state NOT IN ('succeeded', 'failed', 'canceled')
)::boolean AS held;
