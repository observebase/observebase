-- name: AppendRunText :one
WITH held AS (
  SELECT r.workspace_id, r.id, r.claim_epoch FROM runs r
  WHERE r.id = @run_id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch
  FOR SHARE OF r
)
INSERT INTO run_texts AS t (workspace_id, run_id, claim_epoch, ends_at, text)
SELECT h.workspace_id, h.id, h.claim_epoch, char_length(@text::text), right(@text::text, @max_runes::integer) FROM held h
ON CONFLICT (workspace_id, run_id) DO UPDATE
SET claim_epoch = EXCLUDED.claim_epoch,
  ends_at = EXCLUDED.ends_at + CASE WHEN t.claim_epoch = EXCLUDED.claim_epoch THEN t.ends_at ELSE 0 END,
  text = right(CASE WHEN t.claim_epoch = EXCLUDED.claim_epoch THEN t.text ELSE '' END || @text::text, @max_runes::integer)
RETURNING ends_at;

-- name: GetRunText :one
SELECT t.claim_epoch, t.ends_at, t.text FROM run_texts t
JOIN runs r ON r.workspace_id = t.workspace_id AND r.id = t.run_id
WHERE t.run_id = @run_id AND r.claim_epoch = t.claim_epoch AND r.state IN ('running', 'canceling');
