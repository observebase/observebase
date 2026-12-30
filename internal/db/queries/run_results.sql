-- name: LockRunForResult :one
SELECT id FROM runs WHERE id = @run_id AND claim_epoch = @claim_epoch FOR UPDATE;

-- name: InsertRunResult :one
WITH next AS (
  UPDATE runs SET last_output_seq = last_output_seq + 1
  WHERE id = @run_id
  RETURNING id, last_output_seq
), added AS (
  INSERT INTO run_outputs (run_id, seq, kind, body)
  SELECT n.id, n.last_output_seq, 'result', @body::jsonb FROM next n
  RETURNING seq
)
SELECT seq FROM added;

-- name: CountRunResults :one
SELECT count(*) FROM run_outputs WHERE run_id = @run_id AND kind = 'result';

-- name: ListRunResults :many
SELECT body FROM run_outputs WHERE run_id = @run_id AND kind = 'result' ORDER BY seq;

-- name: ListResultsOfRuns :many
SELECT run_id, body FROM run_outputs WHERE run_id = ANY(@run_ids::uuid[]) AND kind = 'result' ORDER BY run_id, seq;

-- name: RunHasSameResult :one
SELECT EXISTS (
  SELECT 1 FROM run_outputs
  WHERE run_id = @run_id AND kind = 'result'
    AND body->>'signal' = @signal::text
    AND body->>'datasource_uid' = @datasource_uid::text AND body->>'query' = @query::text
    AND body->>'from' = @window_from::text AND body->>'to' = @window_to::text
);

-- name: RunHasResult :one
SELECT EXISTS (SELECT 1 FROM run_outputs WHERE run_id = @id AND kind = 'result');

-- name: SucceedSearchRun :one
UPDATE runs
SET state = 'succeeded',
  usage = sqlc.narg('usage')::jsonb,
  lease_until = NULL,
  finished_at = clock_timestamp()
WHERE runs.id = @id AND runs.state = ANY(@from_states::text[]) AND runs.claim_epoch = @claim_epoch
  AND runs.kind = 'search'
  AND EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = runs.id AND o.kind = 'result')
RETURNING id;

-- name: RunFoundRows :one
SELECT EXISTS (
  SELECT 1 FROM run_outputs
  WHERE run_id = @id AND kind = 'result'
    AND body->'snapshot' @? '$ ? (exists(@.lines[*]) || exists(@.traces[*]) || exists(@.series[*]) || exists(@.histogram[*] ? (@.count > 0)))'
);
