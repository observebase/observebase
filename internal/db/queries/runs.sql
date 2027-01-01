-- name: LockRunsForDashboard :exec
SELECT pg_advisory_xact_lock(hashtextextended('runs:dashboard:' || CAST(@dashboard_id::uuid AS text), 0));

-- name: LockRunQueue :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: LockRunSession :exec
SELECT pg_advisory_xact_lock(hashtextextended('runs:session:' || CAST(@id::uuid AS text), 0));

-- name: LockRun :one
SELECT id FROM runs WHERE id = @id FOR NO KEY UPDATE;

-- name: GetRuns :many
SELECT sqlc.embed(r),
  run_comment_id(r.input)::uuid AS comment_id,
  run_thread_message_id(r.input)::uuid AS thread_message_id,
  COALESCE(CASE WHEN t.author_kind = r.requested_by_kind AND t.author_id = r.requested_by_id THEN t.author_email END,
    (SELECT u.email FROM users u WHERE r.requested_by_kind = 'user' AND u.id = r.requested_by_id), '')::text AS requested_by_email,
  (SELECT d.body -> 'draft' FROM run_drafts d WHERE d.run_id = r.id)::jsonb AS draft,
  (SELECT o.body -> 'suggestion' FROM run_outputs o WHERE o.run_id = r.id AND o.kind = 'proposal' AND o.ref_kind = 'dashboard' ORDER BY o.seq DESC LIMIT 1)::jsonb AS suggestion,
  run_rerun_root(r.rerun_of, r.input)::uuid AS rerun_root,
  (SELECT x.id FROM answers x WHERE x.run_id = r.applies_run_id)::uuid AS applies_finding_id,
  pin.marked_at AS pinned_at, archive.marked_at AS archived_at,
  run_trigger(r.id, r.origin)::text AS trigger,
  assignee_kind(coalesce(a.kind, r.agent_kind))::text AS assigned_kind,
  assignee_id(coalesce(a.kind, r.agent_kind), r.agent_id, a.grant_id, a.service_account_id)::uuid AS assigned_id,
  (CASE WHEN cv.visibility = 'private' THEN r.conversation_id END)::uuid AS chat_id,
  (CASE WHEN cv.visibility = 'private' AND t.author_kind = r.requested_by_kind AND t.author_id = r.requested_by_id THEN t.client_id END)::uuid AS client_id,
  COALESCE(r.input ->> 'prompt', t.body, '')::text AS prompt,
  run_waits_until(r)::timestamptz AS waits_until
FROM runs r
LEFT JOIN conversations cv ON cv.id = r.conversation_id
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN agents a ON a.id = r.agent_id
LEFT JOIN user_bookmarks pin ON r.requested_by_kind = 'user' AND pin.run_id = r.id AND pin.user_id = r.requested_by_id AND pin.kind = 'pin'
LEFT JOIN user_bookmarks archive ON r.requested_by_kind = 'user' AND archive.run_id = r.id AND archive.user_id = r.requested_by_id AND archive.kind = 'archive'
WHERE r.id = ANY(@ids::uuid[])
ORDER BY array_position(@ids::uuid[], r.id);

-- name: GetRunsForAccess :many
SELECT sqlc.embed(r),
  (CASE WHEN r.input ? 'comment_id' THEN run_comment_id(r.input) END)::uuid AS comment_id,
  (CASE WHEN r.input ? 'thread_message_id' THEN run_thread_message_id(r.input) END)::uuid AS thread_message_id,
  (CASE WHEN cv.visibility = 'private' THEN r.conversation_id END)::uuid AS chat_id
FROM runs r
LEFT JOIN conversations cv ON cv.id = r.conversation_id
WHERE r.id = ANY(@ids::uuid[]);

-- name: CountActiveDashboardApplies :one
SELECT count(*) FROM runs r
WHERE r.dashboard_id = @dashboard_id AND r.intent = 'apply' AND r.state IN ('queued', 'running', 'canceling') AND NOT run_waits(r);

-- name: CountRunsWaitingForAgent :one
SELECT count(*) FROM runs r
WHERE r.agent_id = @agent_id::uuid AND r.state = 'queued';

-- name: InsertRun :one
WITH chosen AS (
  SELECT coalesce(sqlc.narg('agent_id')::uuid, (SELECT a.id FROM agents a WHERE a.builtin AND a.owner_id IS NULL)) AS id
)
INSERT INTO runs (
  id, conversation_id, message_id, thread_id, kind, intent, agent_id, agent_kind, agent_name, requested_by_kind, requested_by_id, requested_by_name, origin,
  dashboard_id, applies_run_id, continues_id, parent_id, rerun_of, model, effort, input, conclude_requested_at, base_version, subject_observation_id
)
SELECT
  coalesce(sqlc.narg('id')::uuid, gen_random_uuid()), sqlc.narg('conversation_id')::uuid, sqlc.narg('message_id')::uuid, sqlc.narg('thread_id')::uuid, @kind::text, @intent::text,
  chosen.id, a.kind, a.name, @requested_by_kind::text, @requested_by_id::uuid, @requested_by_name::text, @origin::text,
  sqlc.narg('dashboard_id')::uuid, sqlc.narg('applies_run_id')::uuid, sqlc.narg('continues_id')::uuid, sqlc.narg('parent_id')::uuid, sqlc.narg('rerun_of')::uuid,
  sqlc.narg('model')::text, sqlc.narg('effort')::text, @input::jsonb, CASE WHEN @conclude::boolean THEN clock_timestamp() END,
  sqlc.narg('base_version')::integer, sqlc.narg('subject_observation_id')::uuid
FROM chosen
LEFT JOIN agents a ON a.id = chosen.id
RETURNING id;

-- name: AgentOfAssignee :one
SELECT a.id FROM agents a
WHERE (@kind::text = 'mcp' AND a.grant_id = @id::uuid) OR (@kind::text = 'service_account' AND a.service_account_id = @id::uuid)
  OR (@kind::text = 'a2a' AND a.id = @id::uuid AND a.protocol = 'a2a');

-- name: InsertAgentOfAssignee :one
WITH named AS (
  SELECT coalesce(
    (SELECT c.name FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id WHERE @kind::text = 'mcp' AND g.id = @id::uuid),
    (SELECT s.name FROM service_accounts s WHERE @kind::text = 'service_account' AND s.id = @id::uuid),
    'Connected agent')::text AS base
)
INSERT INTO agents (name, owner_kind, cost_cap_usd, grant_id, service_account_id, kind)
SELECT CASE WHEN NOT @suffixed::boolean AND NOT EXISTS (SELECT 1 FROM agents a WHERE lower(a.name) = lower(n.base)) THEN n.base
    ELSE left(n.base, 100) || ' (' || left(CAST(@id::uuid AS text), 8) || ')' END,
  'user', 1,
  CASE WHEN @kind::text = 'mcp' THEN @id::uuid END,
  CASE WHEN @kind::text = 'service_account' THEN @id::uuid END,
  @kind::text
FROM named n
ON CONFLICT DO NOTHING
RETURNING id;

-- name: ObserverAgent :one
SELECT id FROM agents WHERE builtin AND owner_id IS NULL;

-- name: GetRunApplyingFinding :one
SELECT id FROM runs
WHERE applies_run_id = (SELECT f.run_id FROM answers f WHERE f.id = @finding_id)
  AND state IN ('queued', 'running', 'canceling', 'input_required', 'succeeded');

-- name: RunOfFinding :one
SELECT f.run_id::uuid AS run_id FROM answers f WHERE f.id = @finding_id;

-- name: ClaimRun :one
WITH running AS (
  SELECT b.requested_by_kind, b.requested_by_id, count(*) AS runs FROM runs b
  WHERE b.state IN ('running', 'canceling') AND b.lease_until >= clock_timestamp()
  GROUP BY b.requested_by_kind, b.requested_by_id
), picked AS (
  SELECT r.id, (r.started_at IS NULL) AS first_claim FROM runs r
  LEFT JOIN running ON running.requested_by_kind = r.requested_by_kind AND running.requested_by_id = r.requested_by_id
  WHERE r.state IN ('queued', 'running', 'canceling')
    AND r.state = ANY(@from_states::text[])
    AND (r.state = 'queued' OR r.lease_until < clock_timestamp())
    AND r.cancel_requested_at IS NULL
    AND (r.committed_kind = 'version' OR NOT run_saved(r.id))
    AND r.attempt < @max_attempts::integer
    AND CASE @assigned_kind::text
      WHEN 'builtin' THEN r.agent_id IS NULL OR EXISTS (SELECT 1 FROM agents a WHERE a.id = r.agent_id AND a.kind IN ('builtin', 'custom'))
      WHEN 'mcp' THEN EXISTS (SELECT 1 FROM agents a WHERE a.id = r.agent_id AND a.grant_id = sqlc.narg('assigned_id')::uuid)
      WHEN 'service_account' THEN EXISTS (SELECT 1 FROM agents a WHERE a.id = r.agent_id AND a.service_account_id = sqlc.narg('assigned_id')::uuid)
      WHEN 'a2a' THEN r.agent_id = sqlc.narg('assigned_id')::uuid
        AND EXISTS (SELECT 1 FROM agents a WHERE a.id = r.agent_id AND a.protocol = 'a2a')
        AND (SELECT count(*) FROM runs o WHERE o.agent_id = r.agent_id AND o.state IN ('running', 'canceling') AND o.id <> r.id) < @a2a_in_flight::integer
      ELSE false END
    AND (r.dashboard_id IS NULL OR r.intent <> 'apply' OR NOT EXISTS (
      SELECT 1 FROM runs o
      WHERE o.dashboard_id = r.dashboard_id AND o.state IN ('running', 'canceling') AND o.intent = 'apply' AND o.id <> r.id
    ))
    AND (r.conversation_id IS NULL
      OR NOT EXISTS (SELECT 1 FROM conversations cv WHERE cv.id = r.conversation_id AND cv.visibility = 'private')
      OR NOT EXISTS (
        SELECT 1 FROM runs e
        WHERE e.conversation_id = r.conversation_id AND e.state IN ('queued', 'running', 'canceling') AND (e.created_at, e.id) < (r.created_at, r.id)
          AND (e.thread_id IS NOT DISTINCT FROM r.thread_id OR e.id = r.thread_id)
          AND NOT (e.state = 'queued' AND e.cancel_requested_at IS NOT NULL) AND NOT run_waits(e)
      ))
    AND (@assigned_kind::text <> 'builtin' OR NOT run_in_private_thread(r) OR (
      SELECT count(*) FROM runs o
      WHERE o.state IN ('running', 'canceling') AND o.lease_until >= clock_timestamp() AND run_in_private_thread(o)
        AND EXISTS (SELECT 1 FROM run_events e WHERE e.run_id = o.id AND e.kind = 'state' AND e.data ->> 'claimed_by' = @claimed_by::text AND (e.data ->> 'claim_epoch')::integer = o.claim_epoch)
    ) < @thread_places::integer)
  ORDER BY run_in_private_thread(r), coalesce(running.runs, 0), r.created_at, r.id
  FOR UPDATE OF r SKIP LOCKED
  LIMIT 1
), claimed AS (
  UPDATE runs
  SET state = 'running',
    attempt = attempt + 1,
    claim_epoch = claim_epoch + 1,
    lease_until = clock_timestamp() + make_interval(secs => @lease_seconds::double precision),
    started_at = coalesce(started_at, clock_timestamp()),
    last_event_seq = last_event_seq + 1
  FROM picked
  WHERE runs.id = picked.id
  RETURNING runs.workspace_id, runs.id, runs.last_event_seq, runs.claim_epoch, runs.attempt, picked.first_claim
), recorded AS (
  INSERT INTO run_events (workspace_id, run_id, seq, kind, data)
  SELECT c.workspace_id, c.id, c.last_event_seq, 'state',
    jsonb_build_object('state', 'running', 'claimed_by', @claimed_by::text, 'claim_epoch', c.claim_epoch, 'attempt', c.attempt)
  FROM claimed c
)
SELECT id, first_claim::boolean AS first_claim FROM claimed;

-- name: RenewRunLease :one
UPDATE runs
SET lease_until = clock_timestamp() + make_interval(secs => @lease_seconds::double precision)
WHERE id = @id AND state IN ('running', 'canceling') AND claim_epoch = @claim_epoch
RETURNING cancel_requested_at, conclude_requested_at;

-- name: RequestRunConclude :one
UPDATE runs
SET conclude_requested_at = coalesce(conclude_requested_at, clock_timestamp())
WHERE id = @id AND state = ANY(@from_states::text[]) AND kind = 'investigate' AND cancel_requested_at IS NULL
RETURNING id;

-- name: LockExhaustedRuns :many
SELECT r.id, r.claim_epoch, r.attempt, coalesce(r.committed_kind = 'version', false)::boolean AS saved_version FROM runs r
WHERE r.state IN ('running', 'canceling') AND r.state = ANY(@from_states::text[])
  AND r.lease_until < clock_timestamp()
  AND (r.attempt >= @max_attempts::integer OR (run_saved(r.id)
    AND (r.committed_kind IS DISTINCT FROM 'version' OR r.lease_until < clock_timestamp() - make_interval(secs => @lost_seconds::double precision))))
ORDER BY r.id
FOR NO KEY UPDATE OF r;

-- name: LockCanceledRuns :many
SELECT r.id FROM runs r
WHERE r.state IN ('queued', 'running', 'canceling') AND r.state = ANY(@from_states::text[])
  AND r.cancel_requested_at IS NOT NULL
  AND (r.state = 'queued' OR r.lease_until IS NULL OR r.lease_until < clock_timestamp())
ORDER BY r.id
FOR NO KEY UPDATE OF r;

-- name: LockHeldRunToSettle :one
SELECT r.id FROM runs r
WHERE r.id = @id AND r.claim_epoch = @claim_epoch AND r.state = ANY(@from_states::text[]) AND r.cancel_requested_at IS NOT NULL
FOR NO KEY UPDATE OF r;

-- name: RequeueLostOutsideRuns :many
UPDATE runs r SET state = 'queued', claim_epoch = r.claim_epoch + 1
WHERE r.state = 'running' AND r.state = ANY(@from_states::text[]) AND r.cancel_requested_at IS NULL
  AND r.lease_until < clock_timestamp() - make_interval(secs => @lost_seconds::double precision)
  AND EXISTS (SELECT 1 FROM agents a WHERE a.id = r.agent_id AND a.kind NOT IN ('builtin', 'custom')) AND NOT run_saved(r.id)
RETURNING r.id;

-- name: LockUnclaimedRuns :many
WITH waits AS MATERIALIZED (
  SELECT a.id, agent_run_wait(a) AS wait FROM agents a WHERE assignee_kind(a.kind) <> 'builtin'
)
SELECT r.id FROM runs r JOIN waits w ON w.id = r.agent_id
WHERE r.state = ANY(@from_states::text[]) AND run_waits(r) AND greatest(r.created_at, r.lease_until) + w.wait < clock_timestamp()
ORDER BY r.id
FOR NO KEY UPDATE OF r;

-- name: LockRunsOfDeletedDashboards :many
SELECT r.id FROM runs r
WHERE r.id IN (
    SELECT a.id FROM runs a WHERE a.state IN ('queued', 'running', 'canceling')
    UNION ALL
    SELECT p.id FROM runs p JOIN agents g ON g.id = p.agent_id WHERE g.protocol = 'a2a' AND p.state = 'input_required'
    UNION ALL
    SELECT w.run_id FROM run_questions w WHERE w.state = 'open'
  )
  AND r.state = ANY(@from_states::text[])
  AND r.dashboard_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM dashboards d WHERE d.id = r.dashboard_id)
ORDER BY r.id
FOR NO KEY UPDATE OF r;

-- name: LockUnheldBuiltInRuns :many
SELECT r.id, (r.cancel_requested_at IS NOT NULL)::boolean AS cancel_requested FROM runs r
WHERE r.state IN ('queued', 'input_required')
  AND (r.agent_id IS NULL OR EXISTS (SELECT 1 FROM agents a WHERE a.id = r.agent_id AND a.kind IN ('builtin', 'custom')))
ORDER BY r.id
FOR NO KEY UPDATE OF r;

-- name: EndRuns :many
UPDATE runs r
SET state = CASE WHEN s.kept THEN 'succeeded' ELSE @ended_state::text END,
  intent = CASE WHEN s.dashboard_id IS NOT NULL THEN 'apply' ELSE r.intent END,
  dashboard_id = coalesce(r.dashboard_id, s.dashboard_id),
  error = CASE WHEN s.kept THEN NULL ELSE sqlc.narg('error')::text END,
  failure_code = CASE WHEN s.kept THEN NULL ELSE sqlc.narg('failure_code')::text END,
  usage = coalesce(sqlc.narg('usage')::jsonb, r.usage, nullif(r.session -> 'live', 'null'::jsonb), r.session -> 'before'),
  result_version = r.committed_version,
  lease_until = NULL,
  finished_at = clock_timestamp()
FROM (
  SELECT x.id, run_saved(x.id) AS kept,
    (SELECT v.dashboard_id FROM dashboard_versions v JOIN runs q ON q.id = v.run_id
      WHERE v.run_id = x.id AND (q.dashboard_id IS NULL OR v.dashboard_id = q.dashboard_id)
      ORDER BY v.version DESC LIMIT 1) AS dashboard_id
  FROM unnest(@ids::uuid[]) AS x(id)
) s
WHERE r.id = s.id
RETURNING r.id;

-- name: LockRunAndItsThreads :exec
SELECT r.id FROM runs r
WHERE r.id = @id OR r.parent_id = @id
ORDER BY r.id
FOR UPDATE OF r;

-- name: LockRunToCancel :one
SELECT r.id, r.state AS prior_state, (r.cancel_requested_at IS NULL)::boolean AS first_request,
  (r.state = 'queued' OR r.lease_until IS NULL OR r.lease_until < clock_timestamp())::boolean AS finishes
FROM runs r
WHERE r.id = @id AND r.state = ANY(@from_states::text[]) AND r.intent <> 'suggest'
FOR UPDATE OF r;

-- name: RequestRunCancel :exec
WITH requested AS (
  UPDATE runs
  SET cancel_requested_at = coalesce(cancel_requested_at, clock_timestamp()),
    canceled_by_kind = CASE WHEN @first_request::boolean THEN @by_kind::text ELSE canceled_by_kind END,
    canceled_by_id = CASE WHEN @first_request::boolean THEN @by_id::uuid ELSE canceled_by_id END,
    canceled_by_name = CASE WHEN @first_request::boolean THEN @by_name::text ELSE canceled_by_name END,
    state = CASE WHEN @finishes::boolean THEN state ELSE 'canceling' END,
    last_event_seq = last_event_seq + CASE WHEN @first_request::boolean THEN 1 ELSE 0 END
  WHERE id = @id
  RETURNING workspace_id, id, last_event_seq
)
INSERT INTO run_events (workspace_id, run_id, seq, kind, data)
SELECT q.workspace_id, q.id, q.last_event_seq, 'state',
  jsonb_build_object('state', 'canceling', 'by', jsonb_build_object('kind', @by_kind::text, 'id', @by_id::uuid, 'name', @by_name::text))
FROM requested q
WHERE @first_request::boolean;

-- name: CountQueuedRunsBefore :one
SELECT count(*) FROM runs r
WHERE r.state = 'queued' AND (r.created_at, r.id) < (@created_at::timestamptz, @id::uuid) AND NOT run_waits(r);

-- name: SucceedRun :one
WITH done AS (
  UPDATE runs r
  SET state = 'succeeded',
    intent = 'apply',
    usage = sqlc.narg('usage')::jsonb,
    dashboard_id = coalesce(r.dashboard_id, (
      SELECT v.dashboard_id FROM dashboard_versions v WHERE v.run_id = r.id ORDER BY v.version DESC LIMIT 1)),
    result_version = r.committed_version,
    lease_until = NULL,
    finished_at = clock_timestamp()
  WHERE r.id = @id AND r.state = ANY(@from_states::text[]) AND r.claim_epoch = @claim_epoch
  RETURNING r.id
)
SELECT id FROM done;

-- name: FailRun :one
UPDATE runs
SET state = 'failed',
  error = @error::text,
  failure_code = sqlc.narg('failure_code')::text,
  usage = coalesce(sqlc.narg('usage')::jsonb, session -> 'before'),
  result_version = committed_version,
  lease_until = NULL,
  finished_at = clock_timestamp()
WHERE id = @id AND state = ANY(@from_states::text[]) AND claim_epoch = @claim_epoch
RETURNING id;

-- name: LockHeldRun :one
SELECT id FROM runs
WHERE id = @id AND state = ANY(@from_states::text[]) AND claim_epoch = @claim_epoch
FOR NO KEY UPDATE;

-- name: ReleaseRun :one
UPDATE runs
SET state = 'queued', attempt = attempt - 1, lease_until = NULL,
  check_failures = check_failures + CASE WHEN @check_failed::boolean THEN 1 ELSE 0 END
WHERE id = @id AND state = ANY(@from_states::text[]) AND claim_epoch = @claim_epoch AND NOT run_saved(id)
RETURNING id;

-- name: ChangeRunKind :one
UPDATE runs r
SET state = 'queued', attempt = r.attempt - 1, lease_until = NULL,
  kind = @kind::text, intent = @intent::text, base_version = sqlc.narg('base_version')::integer,
  thread_id = coalesce(r.thread_id, r.message_id),
  input = r.input - 'kind_open' - CASE WHEN @intent::text = 'apply' THEN ARRAY['window', 'as_of'] ELSE '{}'::text[] END,
  session = jsonb_strip_nulls(jsonb_build_object('attempt', 0, 'before', r.session -> 'live', 'reactions', r.session -> 'reactions',
    'calls', r.session -> 'calls', 'earlier', r.session -> 'earlier'))
WHERE r.id = @id AND r.state = ANY(@from_states::text[]) AND r.claim_epoch = @claim_epoch AND r.cancel_requested_at IS NULL
  AND r.input @> '{"kind_open": true}' AND NOT coalesce((r.session ->> 'wrote')::boolean, false) AND coalesce((r.session ->> 'writing')::integer, 0) = 0 AND NOT run_saved(r.id)
  AND NOT EXISTS (SELECT 1 FROM run_drafts b WHERE b.run_id = r.id AND b.kind = 'build')
  AND NOT EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id)
RETURNING r.id;

-- name: ParkRun :one
UPDATE runs
SET state = 'input_required', lease_until = NULL
WHERE id = @id AND state = ANY(@from_states::text[]) AND claim_epoch = @claim_epoch AND cancel_requested_at IS NULL AND NOT run_saved(id)
RETURNING id;

-- name: LockParkedRunInThread :one
SELECT r.id FROM runs r
WHERE r.state = 'input_required' AND r.agent_id = @agent_id::uuid AND r.conversation_id = @conversation_id::uuid AND r.thread_id = @thread_id::uuid
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1
FOR NO KEY UPDATE OF r;

-- name: LockParkedRunInThreadNow :one
SELECT r.id FROM runs r
WHERE r.state = 'input_required' AND r.agent_id = @agent_id::uuid AND r.conversation_id = @conversation_id::uuid AND r.thread_id = @thread_id::uuid
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1
FOR NO KEY UPDATE OF r NOWAIT;

-- name: ResumeRun :one
UPDATE runs
SET state = 'queued', attempt = attempt - 1,
  session = coalesce(session, '{}'::jsonb) || jsonb_build_object('reply', jsonb_build_object('message_id', @message_id::uuid, 'text', @reply::text))
WHERE id = @id AND state = ANY(@from_states::text[]) AND cancel_requested_at IS NULL
RETURNING id;

-- name: GetRunReply :one
SELECT coalesce(session -> 'reply', 'null'::jsonb)::jsonb AS reply FROM runs
WHERE id = @id AND claim_epoch = @claim_epoch;

-- name: GetDashboardRun :one
SELECT id FROM runs WHERE id = @id AND dashboard_id = @dashboard_id AND intent = 'apply';

-- name: ListDashboardRuns :many
SELECT id FROM runs
WHERE dashboard_id = @dashboard_id AND intent = 'apply'
  AND (@reader_admin::boolean OR (requested_by_kind = @reader_kind AND requested_by_id = @reader_id::uuid) OR NOT run_answer_kept_with_admins(id, '{}'))
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (created_at, id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: LatestRunsForComments :many
SELECT DISTINCT ON (r.input ->> 'comment_id') (r.input ->> 'comment_id')::uuid AS comment_id, r.id,
  (CASE r.state WHEN 'canceling' THEN 'running' WHEN 'canceled' THEN 'failed' ELSE r.state END)::text AS status
FROM runs r
WHERE r.input ? 'comment_id' AND r.input ->> 'comment_id' = ANY(ARRAY(SELECT unnest(@comment_ids::uuid[])::text))
ORDER BY r.input ->> 'comment_id', r.created_at DESC, r.id DESC;

-- name: CountActiveObservebaseRequestsBy :one
SELECT count(*) FROM runs r
WHERE r.kind = 'build' AND r.intent = 'ask' AND r.state IN ('queued', 'running', 'canceling') AND r.requested_by_id = @requested_by_id AND NOT run_waits(r)
  AND r.parent_id IS NULL AND (@in_thread::boolean OR r.thread_id IS NULL)
  AND NOT EXISTS (SELECT 1 FROM conversations c WHERE c.id = r.conversation_id AND c.visibility = 'private' AND c.observation_id IS NOT NULL);

-- name: CountActiveObservebaseRequests :one
SELECT count(*) FROM runs r
WHERE r.kind = 'build' AND r.intent = 'ask' AND r.state IN ('queued', 'running', 'canceling') AND NOT run_waits(r)
  AND NOT EXISTS (SELECT 1 FROM conversations c WHERE c.id = r.conversation_id AND c.visibility = 'private' AND c.observation_id IS NOT NULL);

-- name: GetRunByClient :one
SELECT r.id FROM runs r
JOIN messages m ON m.id = r.message_id
WHERE m.author_kind = @requested_by_kind::text AND m.author_id = @requested_by_id::uuid AND m.client_id = @client_id::text
  AND r.requested_by_kind = @requested_by_kind::text AND r.requested_by_id = @requested_by_id::uuid;

-- name: GetRunSavedVersion :one
SELECT dashboard_id, version FROM dashboard_versions
WHERE run_id = @run_id
  AND (sqlc.narg('dashboard_id')::uuid IS NULL OR dashboard_id = sqlc.narg('dashboard_id')::uuid);

-- name: AppendRunStep :execrows
WITH next AS (
  UPDATE runs SET last_event_seq = last_event_seq + 1
  WHERE id = @id AND state IN ('running', 'canceling') AND claim_epoch = @claim_epoch::integer
  RETURNING workspace_id, id, last_event_seq
)
INSERT INTO run_events (workspace_id, run_id, seq, kind, tool, status, data)
SELECT n.workspace_id, n.id, n.last_event_seq, 'step', sqlc.narg('tool')::text, sqlc.narg('status')::text, @data::jsonb FROM next n;

-- name: SeedRunStep :execrows
WITH next AS (
  UPDATE runs SET last_event_seq = last_event_seq + 1
  WHERE id = @id AND state = 'queued'
  RETURNING workspace_id, id, last_event_seq
)
INSERT INTO run_events (workspace_id, run_id, seq, kind, tool, status, data)
SELECT n.workspace_id, n.id, n.last_event_seq, 'step', sqlc.narg('tool')::text, sqlc.narg('status')::text, @data::jsonb FROM next n;

-- name: ListEventsOfRuns :many
SELECT run_id, kind, coalesce(tool, '')::text AS tool, coalesce(status, '')::text AS status, data, at
FROM run_events WHERE run_id = ANY(@run_ids::uuid[])
ORDER BY run_id, seq;

-- name: ListRunSummaryTools :many
SELECT r.id::uuid AS run_id, t.tool::text AS tool, t.source::text AS source
FROM unnest(@run_ids::uuid[]) AS r(id)
CROSS JOIN LATERAL (
  SELECT e.tool, (CASE WHEN r.id = ANY(@with_sources::uuid[]) THEN coalesce(e.data ->> 'source', '') ELSE '' END) AS source, min(e.seq) AS first_seq
  FROM run_events e
  WHERE e.run_id = r.id AND e.kind = 'step' AND e.tool IS NOT NULL AND e.tool NOT IN ('', 'agent', 'report_run')
  GROUP BY 1, 2
  ORDER BY first_seq
  LIMIT @max_tools
) t
ORDER BY r.id, t.first_seq;

-- name: ListRunStepsForUpdate :many
SELECT e.seq, e.at, e.tool, e.status, e.data FROM run_events e
JOIN runs r ON r.id = e.run_id
WHERE e.run_id = @id AND e.kind = 'step' AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer
ORDER BY e.seq
FOR UPDATE OF e;

-- name: SetRunStepData :execrows
UPDATE run_events e SET data = @data::jsonb
FROM runs r
WHERE e.run_id = @id AND e.seq = @seq AND e.at = @at AND e.kind = 'step'
  AND r.id = e.run_id AND r.state IN ('running', 'canceling') AND r.claim_epoch = @claim_epoch::integer;

-- name: ListRunsBy :many
SELECT r.id, r.intent, (CASE WHEN r.kind IN ('ask', 'investigate') THEN 'investigate' ELSE 'build' END)::text AS kind, (r.kind = 'investigate')::boolean AS investigation,
  run_trigger(r.id, r.origin)::text AS trigger, COALESCE(r.input ->> 'prompt', t.body, '')::text AS prompt, r.dashboard_id, r.input,
  (CASE r.state WHEN 'canceling' THEN 'running' WHEN 'canceled' THEN 'failed' ELSE r.state END)::text AS status, r.state, r.result_kind, r.attempt AS attempts, r.result_version, r.error,
  r.created_at, r.started_at, r.finished_at,
  r.failure_code, r.build_saved_at, r.continues_id,
  r.title, pin.marked_at AS pinned_at, r.observation_id, (CASE WHEN cv.visibility = 'private' THEN r.conversation_id END)::uuid AS chat_id,
  run_comment_id(r.input)::uuid AS comment_id, run_thread_message_id(r.input)::uuid AS thread_message_id, r.subject_observation_id,
  r.committed_kind, r.committed_version, r.committed_dashboard_id, r.conclude_requested_at,
  r.requested_by_kind, r.requested_by_id, r.requested_by_name, run_waits_until(r)::timestamptz AS waits_until,
  assignee_kind(coalesce((SELECT a.kind FROM agents a WHERE a.id = r.agent_id), r.agent_kind))::text AS assigned_kind,
  (CASE WHEN cv.visibility = 'private' THEN cv.observation_id END)::uuid AS chat_observation_id,
  d.title AS dashboard_title,
  o.title AS observation_title,
  f.id AS finding_id
FROM runs r
LEFT JOIN conversations cv ON cv.id = r.conversation_id
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN user_bookmarks pin ON r.requested_by_kind = 'user' AND pin.run_id = r.id AND pin.user_id = r.requested_by_id AND pin.kind = 'pin'
LEFT JOIN live_dashboards d ON d.id = r.dashboard_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[])
LEFT JOIN live_observations o ON o.id = r.observation_id AND o.folder_id = ANY(sqlc.arg('folders')::uuid[])
LEFT JOIN answers f ON f.run_id = r.id AND o.id IS NOT NULL
WHERE r.requested_by_kind = @requested_by_kind AND r.requested_by_id = @requested_by_id AND r.intent <> 'suggest' AND r.origin <> 'system'
  AND EXISTS (SELECT 1 FROM user_bookmarks archive WHERE r.requested_by_kind = 'user' AND archive.run_id = r.id AND archive.user_id = r.requested_by_id AND archive.kind = 'archive') = @archived::boolean
  AND (sqlc.narg('dashboard_id')::uuid IS NULL OR r.dashboard_id = sqlc.narg('dashboard_id')::uuid)
  AND (sqlc.narg('chat_id')::uuid IS NULL OR (cv.visibility = 'private' AND r.conversation_id = sqlc.narg('chat_id')::uuid) OR r.id = sqlc.narg('chat_id')::uuid)
  AND (sqlc.narg('observation_id')::uuid IS NULL OR r.subject_observation_id = sqlc.narg('observation_id')::uuid OR r.observation_id = sqlc.narg('observation_id')::uuid)
  AND (NOT sqlc.arg('anchored')::boolean OR r.input -> 'anchor' IS NOT NULL)
  AND (sqlc.narg('pinned')::boolean IS NULL OR (pin.marked_at IS NOT NULL) = sqlc.narg('pinned')::boolean)
  AND (sqlc.narg('pattern')::text IS NULL OR r.title ILIKE sqlc.narg('pattern')::text OR COALESCE(r.input ->> 'prompt', t.body, '') ILIKE sqlc.narg('pattern')::text OR EXISTS (
    SELECT 1 FROM answers sf
    WHERE sf.run_id = r.id AND sf.markdown ILIKE sqlc.narg('pattern')::text
      AND CASE WHEN sf.observation_id IS NULL
        THEN sf.dashboard_id IS NULL OR EXISTS (SELECT 1 FROM live_dashboards sd WHERE sd.id = sf.dashboard_id AND sd.folder_id = ANY(sqlc.arg('folders')::uuid[]))
        ELSE EXISTS (SELECT 1 FROM live_observations so WHERE so.id = sf.observation_id AND so.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      END))
  AND (sqlc.narg('states')::text[] IS NULL OR r.state = ANY(sqlc.narg('states')::text[]))
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR ((pin.marked_at IS NOT NULL) = @cursor_pinned::boolean
      AND (r.created_at, r.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
    OR (@cursor_pinned::boolean AND pin.marked_at IS NULL))
ORDER BY (pin.marked_at IS NOT NULL) DESC, r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: ListRunsAll :many
SELECT r.id, r.intent, (CASE WHEN r.kind IN ('ask', 'investigate') THEN 'investigate' ELSE 'build' END)::text AS kind, (r.kind = 'investigate')::boolean AS investigation,
  run_trigger(r.id, r.origin)::text AS trigger, COALESCE(r.input ->> 'prompt', t.body, '')::text AS prompt, r.dashboard_id, r.input,
  (CASE r.state WHEN 'canceling' THEN 'running' WHEN 'canceled' THEN 'failed' ELSE r.state END)::text AS status, r.state, r.result_kind, r.attempt AS attempts, r.result_version, r.error,
  r.created_at, r.started_at, r.finished_at,
  r.failure_code, r.build_saved_at, r.continues_id,
  r.title, pin.marked_at AS pinned_at, r.observation_id, (CASE WHEN cv.visibility = 'private' THEN r.conversation_id END)::uuid AS chat_id,
  run_comment_id(r.input)::uuid AS comment_id, run_thread_message_id(r.input)::uuid AS thread_message_id, r.subject_observation_id,
  r.committed_kind, r.committed_version, r.committed_dashboard_id, r.conclude_requested_at,
  r.requested_by_kind, r.requested_by_id, r.requested_by_name, run_waits_until(r)::timestamptz AS waits_until,
  assignee_kind(coalesce((SELECT a.kind FROM agents a WHERE a.id = r.agent_id), r.agent_kind))::text AS assigned_kind,
  (CASE WHEN cv.visibility = 'private' THEN cv.observation_id END)::uuid AS chat_observation_id,
  d.title AS dashboard_title,
  o.title AS observation_title,
  f.id AS finding_id
FROM runs r
LEFT JOIN conversations cv ON cv.id = r.conversation_id
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN user_bookmarks pin ON r.requested_by_kind = 'user' AND pin.run_id = r.id AND pin.user_id = r.requested_by_id AND pin.kind = 'pin'
LEFT JOIN live_dashboards d ON d.id = r.dashboard_id AND d.folder_id = ANY(sqlc.arg('folders')::uuid[])
LEFT JOIN live_observations o ON o.id = r.observation_id AND o.folder_id = ANY(sqlc.arg('folders')::uuid[])
LEFT JOIN answers f ON f.run_id = r.id AND o.id IS NOT NULL
WHERE r.intent <> 'suggest' AND r.origin <> 'system'
  AND EXISTS (SELECT 1 FROM user_bookmarks archive WHERE r.requested_by_kind = 'user' AND archive.run_id = r.id AND archive.user_id = r.requested_by_id AND archive.kind = 'archive') = @archived::boolean
  AND (sqlc.narg('dashboard_id')::uuid IS NULL OR r.dashboard_id = sqlc.narg('dashboard_id')::uuid)
  AND (sqlc.narg('chat_id')::uuid IS NULL OR (cv.visibility = 'private' AND r.conversation_id = sqlc.narg('chat_id')::uuid) OR r.id = sqlc.narg('chat_id')::uuid)
  AND (sqlc.narg('observation_id')::uuid IS NULL OR r.subject_observation_id = sqlc.narg('observation_id')::uuid OR r.observation_id = sqlc.narg('observation_id')::uuid)
  AND (sqlc.narg('pinned')::boolean IS NULL OR (pin.marked_at IS NOT NULL) = sqlc.narg('pinned')::boolean)
  AND (sqlc.narg('pattern')::text IS NULL OR r.title ILIKE sqlc.narg('pattern')::text OR COALESCE(r.input ->> 'prompt', t.body, '') ILIKE sqlc.narg('pattern')::text OR EXISTS (
    SELECT 1 FROM answers sf
    WHERE sf.run_id = r.id AND sf.markdown ILIKE sqlc.narg('pattern')::text
      AND CASE WHEN sf.observation_id IS NULL
        THEN sf.dashboard_id IS NULL OR EXISTS (SELECT 1 FROM live_dashboards sd WHERE sd.id = sf.dashboard_id AND sd.folder_id = ANY(sqlc.arg('folders')::uuid[]))
        ELSE EXISTS (SELECT 1 FROM live_observations so WHERE so.id = sf.observation_id AND so.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      END))
  AND (sqlc.narg('states')::text[] IS NULL OR r.state = ANY(sqlc.narg('states')::text[]))
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (r.created_at, r.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: CountRunsBy :one
SELECT count(*) AS total
FROM runs r
LEFT JOIN conversations cv ON cv.id = r.conversation_id
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN user_bookmarks pin ON r.requested_by_kind = 'user' AND pin.run_id = r.id AND pin.user_id = r.requested_by_id AND pin.kind = 'pin'
WHERE r.requested_by_kind = @requested_by_kind AND r.requested_by_id = @requested_by_id AND r.intent <> 'suggest' AND r.origin <> 'system'
  AND EXISTS (SELECT 1 FROM user_bookmarks archive WHERE r.requested_by_kind = 'user' AND archive.run_id = r.id AND archive.user_id = r.requested_by_id AND archive.kind = 'archive') = @archived::boolean
  AND (sqlc.narg('dashboard_id')::uuid IS NULL OR r.dashboard_id = sqlc.narg('dashboard_id')::uuid)
  AND (sqlc.narg('chat_id')::uuid IS NULL OR (cv.visibility = 'private' AND r.conversation_id = sqlc.narg('chat_id')::uuid) OR r.id = sqlc.narg('chat_id')::uuid)
  AND (sqlc.narg('observation_id')::uuid IS NULL OR r.subject_observation_id = sqlc.narg('observation_id')::uuid OR r.observation_id = sqlc.narg('observation_id')::uuid)
  AND (NOT sqlc.arg('anchored')::boolean OR r.input -> 'anchor' IS NOT NULL)
  AND (sqlc.narg('pinned')::boolean IS NULL OR (pin.marked_at IS NOT NULL) = sqlc.narg('pinned')::boolean)
  AND (sqlc.narg('pattern')::text IS NULL OR r.title ILIKE sqlc.narg('pattern')::text OR COALESCE(r.input ->> 'prompt', t.body, '') ILIKE sqlc.narg('pattern')::text OR EXISTS (
    SELECT 1 FROM answers sf
    WHERE sf.run_id = r.id AND sf.markdown ILIKE sqlc.narg('pattern')::text
      AND CASE WHEN sf.observation_id IS NULL
        THEN sf.dashboard_id IS NULL OR EXISTS (SELECT 1 FROM live_dashboards sd WHERE sd.id = sf.dashboard_id AND sd.folder_id = ANY(sqlc.arg('folders')::uuid[]))
        ELSE EXISTS (SELECT 1 FROM live_observations so WHERE so.id = sf.observation_id AND so.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      END))
  AND (sqlc.narg('states')::text[] IS NULL OR r.state = ANY(sqlc.narg('states')::text[]));

-- name: CountRunsAll :one
SELECT count(*) AS total, count(DISTINCT (r.requested_by_kind, r.requested_by_id)) AS users
FROM runs r
LEFT JOIN conversations cv ON cv.id = r.conversation_id
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN user_bookmarks pin ON r.requested_by_kind = 'user' AND pin.run_id = r.id AND pin.user_id = r.requested_by_id AND pin.kind = 'pin'
WHERE r.intent <> 'suggest' AND r.origin <> 'system'
  AND EXISTS (SELECT 1 FROM user_bookmarks archive WHERE r.requested_by_kind = 'user' AND archive.run_id = r.id AND archive.user_id = r.requested_by_id AND archive.kind = 'archive') = @archived::boolean
  AND (sqlc.narg('dashboard_id')::uuid IS NULL OR r.dashboard_id = sqlc.narg('dashboard_id')::uuid)
  AND (sqlc.narg('chat_id')::uuid IS NULL OR (cv.visibility = 'private' AND r.conversation_id = sqlc.narg('chat_id')::uuid) OR r.id = sqlc.narg('chat_id')::uuid)
  AND (sqlc.narg('observation_id')::uuid IS NULL OR r.subject_observation_id = sqlc.narg('observation_id')::uuid OR r.observation_id = sqlc.narg('observation_id')::uuid)
  AND (sqlc.narg('pinned')::boolean IS NULL OR (pin.marked_at IS NOT NULL) = sqlc.narg('pinned')::boolean)
  AND (sqlc.narg('pattern')::text IS NULL OR r.title ILIKE sqlc.narg('pattern')::text OR COALESCE(r.input ->> 'prompt', t.body, '') ILIKE sqlc.narg('pattern')::text OR EXISTS (
    SELECT 1 FROM answers sf
    WHERE sf.run_id = r.id AND sf.markdown ILIKE sqlc.narg('pattern')::text
      AND CASE WHEN sf.observation_id IS NULL
        THEN sf.dashboard_id IS NULL OR EXISTS (SELECT 1 FROM live_dashboards sd WHERE sd.id = sf.dashboard_id AND sd.folder_id = ANY(sqlc.arg('folders')::uuid[]))
        ELSE EXISTS (SELECT 1 FROM live_observations so WHERE so.id = sf.observation_id AND so.folder_id = ANY(sqlc.arg('folders')::uuid[]))
      END))
  AND (sqlc.narg('states')::text[] IS NULL OR r.state = ANY(sqlc.narg('states')::text[]));

-- name: CountActiveSuggestRequestsBy :one
SELECT count(*) FROM runs
WHERE intent = 'suggest' AND state IN ('queued', 'running', 'canceling') AND requested_by_id = @requested_by_id;

-- name: CountActiveSuggestRequests :one
SELECT count(*) FROM runs WHERE intent = 'suggest' AND state IN ('queued', 'running', 'canceling');

-- name: InsertSuggestDraft :exec
INSERT INTO run_drafts (run_id, kind, dashboard_id, base_version, body)
VALUES (@run_id, 'suggest', sqlc.narg('dashboard_id')::uuid, sqlc.narg('base_version')::integer, @body::jsonb);

-- name: SucceedSuggestRun :one
WITH done AS (
  UPDATE runs
  SET state = 'succeeded',
    usage = sqlc.narg('usage')::jsonb,
    lease_until = NULL,
    finished_at = clock_timestamp(),
    last_output_seq = last_output_seq + 1
  WHERE id = @id AND state = ANY(@from_states::text[]) AND claim_epoch = @claim_epoch
  RETURNING id, dashboard_id, last_output_seq, base_version, input ->> 'panel_id' AS panel_id
), proposed AS (
  INSERT INTO run_outputs (run_id, seq, kind, ref_kind, ref_id, ref_version, body)
  SELECT d.id, d.last_output_seq, 'proposal', 'dashboard', d.dashboard_id, d.base_version,
    jsonb_strip_nulls(jsonb_build_object('panel_id', d.panel_id, 'suggestion', @suggestion::jsonb))
  FROM done d
)
SELECT id FROM done;

-- name: GetSuggestRun :one
SELECT id FROM runs WHERE id = @id AND dashboard_id = @dashboard_id AND intent = 'suggest';

-- name: CountActiveInvestigationsBy :one
SELECT count(*) FROM runs r
WHERE r.kind = 'investigate' AND r.state IN ('queued', 'running', 'canceling') AND r.requested_by_id = @requested_by_id AND r.parent_id IS NULL AND NOT run_waits(r);

-- name: CountActiveStartedRunsBy :one
SELECT count(*) FROM runs r
WHERE r.parent_id IS NOT NULL AND r.state IN ('queued', 'running', 'canceling') AND r.requested_by_id = @requested_by_id;

-- name: LockRunToStartThreads :one
SELECT r.id FROM runs r
WHERE r.id = @id AND r.state = 'running' AND r.claim_epoch = @claim_epoch AND r.cancel_requested_at IS NULL
FOR NO KEY UPDATE OF r;

-- name: NameThreadOfReply :execrows
UPDATE runs SET input = input || jsonb_build_object('reply_thread_title', @title::text)
WHERE id = @id AND state = 'running' AND claim_epoch = @claim_epoch AND cancel_requested_at IS NULL;

-- name: ListStartedThreads :many
SELECT r.id AS run_id, m.id AS thread_id, m.body AS request, COALESCE(m.refs #>> '{started,title}', '')::text AS title
FROM runs r
JOIN messages m ON m.id = r.thread_id AND m.id = r.message_id
WHERE r.parent_id = @parent_id::uuid
ORDER BY r.created_at, r.id;

-- name: GetChatRunKept :one
SELECT run_answer_kept_with_admins(r.id, '{}')::boolean AS kept_with_admins FROM runs r
JOIN conversations c ON c.id = r.conversation_id AND c.visibility = 'private'
WHERE r.id = @run_id::uuid AND r.conversation_id = @chat_id::uuid;

-- name: LockRunsStartedBy :many
SELECT r.id FROM runs r
WHERE r.parent_id = @parent_id::uuid AND r.state = ANY(@from_states::text[]) AND r.cancel_requested_at IS NULL
ORDER BY r.id
FOR UPDATE OF r;

-- name: CountActiveInvestigations :one
SELECT count(*) FROM runs r WHERE r.kind = 'investigate' AND r.state IN ('queued', 'running', 'canceling') AND NOT run_waits(r);

-- name: SucceedFindingRun :one
UPDATE runs
SET state = 'succeeded',
  usage = sqlc.narg('usage')::jsonb,
  result_version = committed_version,
  lease_until = NULL,
  finished_at = clock_timestamp()
WHERE runs.id = @id AND runs.state = ANY(@from_states::text[]) AND runs.claim_epoch = @claim_epoch
  AND runs.intent <> 'suggest'
  AND EXISTS (SELECT 1 FROM answers f WHERE f.run_id = runs.id)
RETURNING id;

-- name: RunHasProposal :one
SELECT EXISTS (SELECT 1 FROM proposals WHERE run_id = @id AND subject_kind = 'dashboard');

-- name: SucceedProposalRun :one
UPDATE runs
SET state = 'succeeded',
  usage = sqlc.narg('usage')::jsonb,
  result_version = committed_version,
  lease_until = NULL,
  finished_at = clock_timestamp()
WHERE runs.id = @id AND runs.state = ANY(@from_states::text[]) AND runs.claim_epoch = @claim_epoch
  AND EXISTS (SELECT 1 FROM proposals p WHERE p.run_id = runs.id AND p.subject_kind = 'dashboard')
RETURNING id;

-- name: RunHasDraft :one
SELECT EXISTS (SELECT 1 FROM run_outputs WHERE run_id = @id AND kind = 'draft');

-- name: SucceedDraftRun :one
UPDATE runs
SET state = 'succeeded',
  usage = sqlc.narg('usage')::jsonb,
  lease_until = NULL,
  finished_at = clock_timestamp()
WHERE runs.id = @id AND runs.state = ANY(@from_states::text[]) AND runs.claim_epoch = @claim_epoch
  AND EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = runs.id AND o.kind = 'draft')
RETURNING id;

-- name: UpdateRunListFields :one
WITH run AS (
  UPDATE runs
  SET title = CASE WHEN @set_title::boolean THEN sqlc.narg('title')::text ELSE runs.title END
  WHERE runs.id = @id
  RETURNING runs.id, runs.requested_by_kind, runs.requested_by_id
), conversation AS (
  UPDATE conversations SET title = sqlc.narg('title')::text
  WHERE conversations.id = @id AND @set_title::boolean
), pinned_run AS (
  INSERT INTO user_bookmarks (user_id, kind, run_id)
  SELECT run.requested_by_id, 'pin', run.id FROM run
  WHERE sqlc.narg('pinned')::boolean AND run.requested_by_kind = 'user'
  ON CONFLICT (run_id, user_id, kind) WHERE run_id IS NOT NULL DO NOTHING
), pinned_chat AS (
  INSERT INTO user_bookmarks (user_id, kind, conversation_id)
  SELECT run.requested_by_id, 'pin', c.id FROM run JOIN conversations c ON c.id = run.id
  WHERE sqlc.narg('pinned')::boolean AND run.requested_by_kind = 'user'
  ON CONFLICT (conversation_id, user_id, kind) WHERE conversation_id IS NOT NULL DO NOTHING
), unpinned AS (
  DELETE FROM user_bookmarks p USING run
  WHERE NOT sqlc.narg('pinned')::boolean AND p.user_id = run.requested_by_id AND p.kind = 'pin'
    AND (p.run_id = run.id OR p.conversation_id = run.id)
)
SELECT id FROM run;

-- name: ArchiveRun :execrows
WITH run AS (
  SELECT r.id, r.requested_by_kind, r.requested_by_id, r.conversation_id FROM runs r WHERE r.id = @id
), archived_run AS (
  INSERT INTO user_bookmarks (user_id, kind, run_id)
  SELECT run.requested_by_id, 'archive', run.id FROM run
  WHERE run.requested_by_kind = 'user'
  ON CONFLICT (run_id, user_id, kind) WHERE run_id IS NOT NULL DO NOTHING
), archived_chat AS (
  INSERT INTO user_bookmarks (user_id, kind, conversation_id)
  SELECT run.requested_by_id, 'archive', c.id FROM run JOIN conversations c ON c.id = run.conversation_id AND c.visibility = 'private'
  WHERE run.requested_by_kind = 'user'
    AND NOT EXISTS (
      SELECT 1 FROM runs o
      WHERE o.conversation_id = run.conversation_id AND o.id <> run.id
        AND NOT EXISTS (SELECT 1 FROM user_bookmarks a WHERE a.run_id = o.id AND a.user_id = o.requested_by_id AND a.kind = 'archive'))
  ON CONFLICT (conversation_id, user_id, kind) WHERE conversation_id IS NOT NULL DO NOTHING
)
SELECT 1 FROM run;

-- name: UnarchiveRun :execrows
WITH run AS (
  SELECT r.id, r.requested_by_kind, r.requested_by_id, r.conversation_id FROM runs r WHERE r.id = @id
), restored_run AS (
  DELETE FROM user_bookmarks a USING run
  WHERE run.requested_by_kind = 'user' AND a.run_id = run.id AND a.user_id = run.requested_by_id AND a.kind = 'archive'
), restored_chat AS (
  DELETE FROM user_bookmarks a USING run, conversations c
  WHERE run.requested_by_kind = 'user' AND c.id = run.conversation_id AND c.visibility = 'private'
    AND a.conversation_id = c.id AND a.user_id = run.requested_by_id AND a.kind = 'archive'
)
SELECT 1 FROM run;

-- name: GetAssigneeName :one
SELECT coalesce(
  (SELECT c.name FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id WHERE @kind::text = 'mcp' AND g.id = @id::uuid),
  (SELECT s.name FROM service_accounts s WHERE @kind::text = 'service_account' AND s.id = @id::uuid),
  (SELECT a.name FROM agents a WHERE @kind::text = 'a2a' AND a.id = @id::uuid AND a.protocol = 'a2a'),
  (SELECT a.name FROM agents a WHERE a.id = @id::uuid),
  (SELECT r.agent_name FROM runs r WHERE r.agent_id = @id::uuid AND r.agent_name IS NOT NULL LIMIT 1),
  ''
)::text AS name;

-- name: SetRunObservation :exec
WITH next AS (
  UPDATE runs SET last_output_seq = last_output_seq + 1, observation_id = coalesce(observation_id, @observation_id::uuid)
  WHERE id = @id AND NOT EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = @id AND o.kind = 'block' AND o.ref_id = @observation_id::uuid)
  RETURNING id, last_output_seq
)
INSERT INTO run_outputs (run_id, seq, kind, ref_kind, ref_id, body)
SELECT n.id, n.last_output_seq, 'block', 'observation', @observation_id::uuid, '{}'::jsonb
FROM next n;

-- name: ListRunsAwaitingReply :many
SELECT r.id FROM runs r
WHERE r.state = ANY(@terminal::text[])
  AND run_thread_message_id(r.input) IS NOT NULL
  AND r.finished_at > clock_timestamp() - make_interval(secs => @within_seconds::float8)
  AND r.thread_replied_at IS NULL
  AND r.thread_reply_abandoned_at IS NULL
  AND (sqlc.narg('after_finished_at')::timestamptz IS NULL
    OR r.finished_at < sqlc.narg('after_finished_at')::timestamptz
    OR (r.finished_at = sqlc.narg('after_finished_at')::timestamptz AND r.id > sqlc.narg('after_id')::uuid))
ORDER BY r.finished_at DESC, r.id
LIMIT @max_rows::int;

-- name: AbandonThreadReplies :execrows
UPDATE runs r SET thread_reply_abandoned_at = clock_timestamp()
WHERE r.state = ANY(@terminal::text[])
  AND r.input ? 'thread_message_id'
  AND r.thread_reply_abandoned_at IS NULL
  AND r.finished_at <= clock_timestamp() - make_interval(secs => @within_seconds::float8)
  AND NOT EXISTS (SELECT 1 FROM messages m JOIN conversations c ON c.id = m.conversation_id
    WHERE m.run_id = r.id AND m.kind = 'run' AND c.visibility = 'shared');

-- name: ChatTurnsBefore :many
SELECT r.id, COALESCE(r.input ->> 'prompt', t.body, '')::text AS prompt, r.result_version, f.markdown AS answer, v.summary AS version_summary
FROM runs r
JOIN conversations cv ON cv.id = r.conversation_id AND cv.visibility = 'private'
LEFT JOIN messages t ON t.id = r.message_id
LEFT JOIN answers f ON f.run_id = r.id
LEFT JOIN dashboard_versions v ON v.run_id = r.id
WHERE r.conversation_id = @chat_id AND r.state = 'succeeded'
  AND (r.created_at, r.id) < (SELECT b.created_at, b.id FROM runs b WHERE b.id = @before_id)
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit;

-- name: ListRunVersions :many
SELECT r.id, r.state, (r.input -> 'window' ->> 'from')::timestamptz AS context_from, (r.input -> 'window' ->> 'to')::timestamptz AS context_to,
  (r.input ->> 'as_of')::timestamptz AS as_of, r.created_at
FROM runs r
WHERE (r.id = @root OR run_rerun_root(r.rerun_of, r.input) = @root) AND r.conversation_id = @chat_id
  AND EXISTS (SELECT 1 FROM conversations cv WHERE cv.id = r.conversation_id AND cv.visibility = 'private')
ORDER BY r.created_at, r.id
LIMIT 50;

-- name: BuiltinSpendSince :one
SELECT (
  coalesce((SELECT sum((f.usage ->> 'cost_usd')::float8) FROM runs f
    LEFT JOIN agents a ON a.id = f.agent_id
    WHERE assignee_kind(coalesce(a.kind, f.agent_kind)) = 'builtin' AND f.usage IS NOT NULL AND f.finished_at >= @since), 0)
  + coalesce((SELECT sum(coalesce(
      CASE WHEN r.state <> 'queued' AND (r.session ->> 'attempt')::integer = r.attempt THEN (r.session -> 'live' ->> 'cost_usd')::float8 END,
      (r.session -> 'before' ->> 'cost_usd')::float8)) FROM runs r
    LEFT JOIN agents a ON a.id = r.agent_id
    WHERE r.state IN ('queued', 'running', 'canceling', 'input_required') AND assignee_kind(coalesce(a.kind, r.agent_kind)) = 'builtin' AND r.usage IS NULL), 0)
)::float8 AS cost_usd;

-- name: CountBuiltinRunsStartedSince :one
SELECT count(*)::bigint FROM runs r
LEFT JOIN agents a ON a.id = r.agent_id
WHERE assignee_kind(coalesce(a.kind, r.agent_kind)) = 'builtin' AND r.started_at >= @since AND r.origin <> 'system'
  AND coalesce(r.failure_code, '') NOT IN ('daily_run_limit', 'daily_spend_limit', 'daily_spend_unread');

-- name: ListCustomAgentRuns :many
SELECT id, state, created_at, finished_at, failure_code FROM runs
WHERE agent_id = @agent_id::uuid AND input #> '{scope,agent}' IS NOT NULL AND input #> '{scope,agent,asked}' IS NULL
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: GetRunSession :one
SELECT (session - 'attempt')::jsonb AS state, claim_epoch, (runs.state = 'input_required')::boolean AS waits FROM runs
WHERE id = @id AND session IS NOT NULL AND (session ->> 'attempt')::integer = @attempt::integer;

-- name: StoreRunSession :execrows
UPDATE runs SET session = @state::jsonb || jsonb_build_object('attempt', @attempt::integer)
  || CASE WHEN session ? 'a2a' THEN jsonb_build_object('a2a', session -> 'a2a') ELSE '{}'::jsonb END
WHERE id = @id AND attempt = @attempt::integer AND claim_epoch = @claim_epoch::integer;

-- name: GetRunSessionSettled :one
SELECT coalesce(session -> 'settled' ->> 'kind', '')::text AS kind
FROM runs
WHERE id = @id AND (session ->> 'attempt')::integer = @attempt::integer AND claim_epoch = @claim_epoch;

-- name: GetRunSessionLive :one
SELECT coalesce(session -> 'live', 'null'::jsonb)::jsonb AS live
FROM runs
WHERE id = @id AND (session ->> 'attempt')::integer = @attempt::integer AND claim_epoch = @claim_epoch;

-- name: RunKeptASession :one
SELECT (session IS NOT NULL)::boolean FROM runs WHERE id = @id;

-- name: GetPriorRunSession :one
SELECT (session - 'attempt')::jsonb AS state FROM runs
WHERE id = @id AND session IS NOT NULL AND coalesce((session ->> 'attempt')::integer, 0) < @attempt::integer;

-- name: GetContinuedRunSession :one
SELECT (p.session - 'attempt')::jsonb AS state FROM runs r
JOIN runs p ON p.id = r.continues_id
WHERE r.id = @id AND p.session IS NOT NULL;

-- name: ShareRunTargets :exec
WITH targets AS (
  SELECT r.dashboard_id, r.observation_id, (b.body ->> 'folder_id')::uuid AS folder_id
  FROM runs r LEFT JOIN run_drafts b ON b.run_id = r.id AND b.kind = 'build' WHERE r.id = @id
  UNION ALL
  SELECT b.dashboard_id, r.subject_observation_id, NULL
  FROM runs r LEFT JOIN run_drafts b ON b.run_id = r.id AND b.kind = 'build' WHERE r.id = @id
  UNION ALL
  SELECT COALESCE(c.dashboard_id, p.dashboard_id), c.observation_id, NULL
  FROM runs r
  JOIN messages m ON m.id = run_thread_message_id(r.input)
  JOIN conversations c ON c.id = m.conversation_id
  LEFT JOIN proposals p ON p.id = c.proposal_id
  WHERE r.id = @id
),
locked_dashboards AS (
  SELECT d.folder_id FROM dashboards d WHERE d.id IN (SELECT dashboard_id FROM targets) ORDER BY d.id FOR SHARE
),
locked_observations AS (
  SELECT o.folder_id FROM observations o WHERE o.id IN (SELECT observation_id FROM targets) ORDER BY o.id FOR SHARE
)
SELECT f.id FROM folders f
WHERE f.id IN (SELECT folder_id FROM locked_dashboards UNION SELECT folder_id FROM locked_observations UNION SELECT folder_id FROM targets)
ORDER BY f.id FOR SHARE;

-- name: GetRunWrites :one
SELECT
  r.intent,
  (tm.id IS NOT NULL)::boolean AS in_thread,
  (r.observation_id IS NOT NULL)::boolean AS into_observation,
  (r.dashboard_id IS NOT NULL)::boolean AS on_dashboard,
  (b.run_id IS NOT NULL)::boolean AS building,
  COALESCE((
    SELECT f.admins_only
    FROM messages m
    JOIN conversations c ON c.id = m.conversation_id
    LEFT JOIN proposals p ON p.id = c.proposal_id
    LEFT JOIN dashboards d ON d.id = COALESCE(c.dashboard_id, p.dashboard_id)
    LEFT JOIN observations o ON o.id = c.observation_id
    JOIN folders f ON f.id = COALESCE(d.folder_id, o.folder_id)
    WHERE m.id = tm.id
  ), false)::boolean AS thread_admins_only,
  COALESCE((
    SELECT f.admins_only FROM observations o JOIN folders f ON f.id = o.folder_id WHERE o.id = r.observation_id
  ), false)::boolean AS observation_admins_only,
  COALESCE((
    SELECT f.admins_only FROM dashboards d JOIN folders f ON f.id = d.folder_id WHERE d.id = r.dashboard_id
  ), false)::boolean AS dashboard_admins_only,
  COALESCE((
    SELECT f.admins_only FROM folders f
    WHERE f.id = COALESCE((SELECT x.id FROM folders x WHERE x.id = (b.body ->> 'folder_id')::uuid), (SELECT d.folder_id FROM dashboards d WHERE d.id = b.dashboard_id))
  ), false)::boolean AS build_admins_only,
  (
    SELECT COALESCE(d.folder_id, o.folder_id)
    FROM messages m
    JOIN conversations c ON c.id = m.conversation_id
    LEFT JOIN proposals p ON p.id = c.proposal_id
    LEFT JOIN dashboards d ON d.id = COALESCE(c.dashboard_id, p.dashboard_id)
    LEFT JOIN observations o ON o.id = c.observation_id
    WHERE m.id = tm.id
  )::uuid AS thread_folder_id,
  (SELECT o.folder_id FROM observations o WHERE o.id = r.observation_id)::uuid AS observation_folder_id,
  (SELECT d.folder_id FROM dashboards d WHERE d.id = r.dashboard_id)::uuid AS dashboard_folder_id,
  COALESCE((SELECT x.id FROM folders x WHERE x.id = (b.body ->> 'folder_id')::uuid), (SELECT d.folder_id FROM dashboards d WHERE d.id = b.dashboard_id))::uuid AS build_folder_id
FROM runs r
CROSS JOIN LATERAL (SELECT run_thread_message_id(r.input) AS id) tm
LEFT JOIN run_drafts b ON b.run_id = r.id AND b.kind = 'build'
WHERE r.id = @id;

-- name: MarkRunReadRestricted :execrows
UPDATE runs SET read_restricted = true WHERE id = @id AND NOT read_restricted;

-- name: RunInheritsReadRestricted :one
SELECT (EXISTS (SELECT 1 FROM messages asked
    JOIN messages m ON m.id = COALESCE(asked.thread_id, asked.id) OR m.thread_id = COALESCE(asked.thread_id, asked.id)
    WHERE asked.id = run_thread_message_id(r.input) AND run_answer_kept_with_admins(m.run_id, ARRAY[r.dashboard_id, r.observation_id, r.subject_observation_id]))
  OR EXISTS (SELECT 1 FROM answers f WHERE f.run_id = r.applies_run_id AND run_answer_kept_with_admins(f.run_id, ARRAY[r.dashboard_id, r.observation_id, r.subject_observation_id]))
  OR COALESCE(run_answer_kept_with_admins(r.continues_id, ARRAY[r.dashboard_id, r.observation_id, r.subject_observation_id]), false))::boolean
FROM runs r WHERE r.id = @id;

-- name: TurnsKeptWithAdminsFrom :one
SELECT EXISTS (SELECT 1 FROM unnest(@turn_ids::uuid[]) AS t(id) WHERE run_answer_kept_with_admins(t.id, ARRAY[r.dashboard_id, r.observation_id, r.subject_observation_id]))::boolean
FROM runs r WHERE r.id = @id;

-- name: GetRunA2A :one
SELECT coalesce(session -> 'a2a', 'null'::jsonb)::jsonb AS a2a FROM runs
WHERE id = @id AND claim_epoch = @claim_epoch;

-- name: SetRunA2A :execrows
UPDATE runs SET session = coalesce(session, '{}'::jsonb) || jsonb_build_object('a2a', @a2a::jsonb)
WHERE id = @id AND claim_epoch = @claim_epoch AND state IN ('running', 'canceling');

-- name: LockUnfinishedRunsOfAgent :many
SELECT r.id, r.state, (r.cancel_requested_at IS NOT NULL)::boolean AS cancel_requested FROM runs r
WHERE r.agent_id = @agent_id AND r.state IN ('queued', 'running', 'canceling', 'input_required')
ORDER BY r.id
FOR NO KEY UPDATE OF r;

-- name: PutChatTurnInThread :exec
UPDATE messages SET thread_id = @thread_id::uuid WHERE id = @id::uuid AND thread_id IS NULL;

-- name: ParkedAgentInThread :one
SELECT a.id AS agent_id, a.name AS agent_name
FROM runs r
JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id AND a.protocol = 'a2a'
WHERE r.state = 'input_required' AND r.conversation_id = @conversation_id::uuid AND r.thread_id = @thread_id::uuid
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1;
