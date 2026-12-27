-- name: AddRunQuestion :one
INSERT INTO run_questions (run_id, message_id, questions, conversation, expires_at)
VALUES (@run_id::uuid, sqlc.narg('message_id')::uuid, @questions::jsonb, sqlc.narg('conversation')::bytea, clock_timestamp() + make_interval(days => @wait_days::integer))
RETURNING id;

-- name: ListRunQuestions :many
SELECT q.id, q.run_id, q.message_id, q.state, q.questions, q.answers, q.reply, q.asked_at, q.expires_at, q.settled_at, q.answered_by_id, q.answered_by_name,
  r.requested_by_kind, r.requested_by_id, t.id AS started_thread_id, COALESCE(t.refs #>> '{started,title}', '')::text AS started_thread_title
FROM run_questions q JOIN runs r ON r.id = q.run_id
LEFT JOIN messages t ON t.id = r.thread_id AND t.refs ? 'started'
WHERE q.run_id = ANY(@run_ids::uuid[]) OR q.message_id = ANY(@message_ids::uuid[])
ORDER BY q.asked_at, q.id;

-- name: LockAskingRun :one
SELECT id FROM runs WHERE id = @id AND state = 'input_required' AND cancel_requested_at IS NULL
FOR NO KEY UPDATE;

-- name: LockOpenRunQuestion :one
SELECT id, message_id, questions FROM run_questions
WHERE run_id = @run_id::uuid AND state = 'open'
FOR NO KEY UPDATE;

-- name: AnswerRunQuestion :one
UPDATE run_questions SET state = 'answered', answers = sqlc.narg('answers')::jsonb, reply = sqlc.narg('reply')::text,
  answered_by_id = @answered_by_id::uuid, answered_by_name = @answered_by_name::text, settled_at = clock_timestamp()
WHERE id = @id
RETURNING settled_at;

-- name: OpenRunQuestionID :one
SELECT id FROM run_questions WHERE run_id = @run_id::uuid AND state = 'open';

-- name: WithdrawRunQuestion :exec
UPDATE run_questions SET state = 'withdrawn', settled_at = clock_timestamp()
WHERE run_id = @run_id::uuid AND state = 'open';

-- name: AppendToMessageBody :one
UPDATE messages SET body = body || @added::text WHERE id = @id RETURNING conversation_id, thread_id;

-- name: ResumeAskedRun :one
UPDATE runs r
SET state = 'queued', attempt = r.attempt - 1,
  session = (coalesce(r.session, '{}'::jsonb) - 'usage') #- '{counts,tool_calls}' || jsonb_build_object('resumes', true)
    || CASE WHEN jsonb_typeof(r.session -> 'live') = 'object' THEN jsonb_build_object('before', r.session -> 'live') ELSE '{}'::jsonb END
WHERE r.id = @id AND r.state = ANY(@from_states::text[]) AND r.cancel_requested_at IS NULL
RETURNING r.id;

-- name: SavedRunConversation :one
SELECT conversation FROM run_questions
WHERE run_id = @run_id::uuid AND state <> 'open'
ORDER BY asked_at DESC, id DESC
LIMIT 1;

-- name: DropSavedRunConversation :exec
UPDATE run_questions SET conversation = NULL
WHERE run_id = @run_id::uuid AND conversation IS NOT NULL;

-- name: LockRunAskingInPlace :one
SELECT r.id FROM runs r
WHERE r.state = 'input_required' AND r.requested_by_kind = 'user' AND r.requested_by_id = @requested_by_id::uuid
  AND r.conversation_id = @conversation_id::uuid AND r.thread_id IS NOT DISTINCT FROM sqlc.narg('thread_id')::uuid
  AND EXISTS (SELECT 1 FROM run_questions q WHERE q.run_id = r.id AND q.state = 'open')
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1
FOR NO KEY UPDATE OF r NOWAIT;

-- name: RunAskingInPlace :one
SELECT r.agent_id::uuid AS agent_id, r.agent_kind::text AS agent_kind, coalesce(r.agent_name, 'Observer')::text AS agent_name FROM runs r
WHERE r.state = 'input_required' AND r.requested_by_kind = 'user' AND r.requested_by_id = @requested_by_id::uuid
  AND r.conversation_id = @conversation_id::uuid AND r.thread_id IS NOT DISTINCT FROM sqlc.narg('thread_id')::uuid
  AND EXISTS (SELECT 1 FROM run_questions q WHERE q.run_id = r.id AND q.state = 'open')
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1;

-- name: LockRunsAskingInMessages :many
SELECT r.id FROM run_questions q JOIN runs r ON r.id = q.run_id JOIN messages m ON m.id = q.message_id
WHERE q.state = 'open' AND r.state = ANY(@from_states::text[])
  AND (m.id = @message_id::uuid OR m.thread_id = @message_id::uuid)
ORDER BY r.id
FOR UPDATE OF r NOWAIT;

-- name: LockRunsNobodyAnswered :many
SELECT r.id FROM run_questions q JOIN runs r ON r.id = q.run_id
WHERE q.state = 'open' AND q.expires_at < clock_timestamp() AND r.state = 'input_required' AND r.state = ANY(@from_states::text[])
ORDER BY r.id
FOR NO KEY UPDATE OF r;

-- name: ExpireRunQuestions :exec
UPDATE run_questions SET state = 'expired', settled_at = clock_timestamp()
WHERE run_id = ANY(@run_ids::uuid[]) AND state = 'open';
