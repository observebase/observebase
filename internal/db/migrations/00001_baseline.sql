-- +goose Up
-- +goose StatementBegin
SET LOCAL check_function_bodies = false;

CREATE TABLE access_requests (
    id uuid NOT NULL,
    requester_kind text NOT NULL,
    requester_id uuid NOT NULL,
    requester_name text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    granters uuid[] NOT NULL,
    activity_seq bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    dashboard_id uuid,
    observation_id uuid,
    datasource_id uuid,
    datasource_kind text GENERATED ALWAYS AS (CASE WHEN (datasource_id IS NOT NULL) THEN 'query'::text ELSE NULL::text END) STORED,
    target_kind text GENERATED ALWAYS AS (CASE WHEN (dashboard_id IS NOT NULL) THEN 'dashboard'::text WHEN (observation_id IS NOT NULL) THEN 'observation'::text WHEN (datasource_id IS NOT NULL) THEN 'datasource'::text ELSE NULL::text END) STORED,
    target_id uuid GENERATED ALWAYS AS (COALESCE(dashboard_id, observation_id, datasource_id)) STORED,
    decision text,
    decided_at timestamp with time zone,
    decided_by_kind text,
    decided_by_id uuid,
    decided_by_name text,
    CONSTRAINT access_requests_check CHECK ((num_nonnulls(dashboard_id, observation_id, datasource_id) = 1)),
    CONSTRAINT access_requests_note_check CHECK (((char_length(note) <= 200) AND (POSITION(('
'::text) IN (note)) = 0) AND (POSITION(('
'::text) IN (note)) = 0))),
    CONSTRAINT access_requests_requester_kind_check CHECK ((requester_kind = ANY (ARRAY['user'::text, 'service_account'::text])))
);

CREATE FUNCTION access_request_open(r access_requests) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT r.decision IS NULL AND r.created_at >= now() - interval '30 days' AND NOT EXISTS (
    SELECT 1 FROM user_inbox_items s
    WHERE s.seq = r.activity_seq AND s.done AND s.user_id = ANY(r.granters)
  ) AND NOT EXISTS (
    SELECT 1 FROM access_requests n
    WHERE n.target_kind = r.target_kind AND n.target_id = r.target_id
      AND n.requester_kind = r.requester_kind AND n.requester_id = r.requester_id
      AND (n.created_at, n.id) > (r.created_at, r.id)
  )
$$;

CREATE FUNCTION agent_assignee_id(id uuid, grant_id uuid, service_account_id uuid, protocol text) RETURNS uuid
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT COALESCE(grant_id, service_account_id, CASE WHEN protocol = 'a2a' THEN id END) $$;

CREATE FUNCTION agent_assignee_kind(grant_id uuid, service_account_id uuid, protocol text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT CASE WHEN grant_id IS NOT NULL THEN 'mcp' WHEN service_account_id IS NOT NULL THEN 'service_account' WHEN protocol = 'a2a' THEN 'a2a' ELSE 'builtin' END $$;

CREATE FUNCTION assignee_id(agent_kind text, agent_id uuid, grant_id uuid, service_account_id uuid) RETURNS uuid
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT CASE WHEN assignee_kind(agent_kind) <> 'builtin' THEN coalesce(grant_id, service_account_id, agent_id) END $$;

CREATE FUNCTION assignee_kind(agent_kind text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT CASE WHEN agent_kind IN ('mcp', 'service_account', 'a2a') THEN agent_kind ELSE 'builtin' END $$;

CREATE FUNCTION annotation_search_vector(body text, tags text[]) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector(split_part(body, E'\n', 1), search_words(tags), body, '')
$$;

CREATE FUNCTION answer_root_cause_search_vector(component text) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector(component, '', '', '')
$$;

CREATE FUNCTION answer_search_vector(component text, title text, markdown text) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector(coalesce(component, ''), '', title || E'\n\n' || markdown, '')
$$;

CREATE FUNCTION any_words_query(words text[], weights text) RETURNS tsquery
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$
WITH cleaned AS (
  SELECT DISTINCT lower(regexp_replace(w, '[^[:alnum:]]', '', 'g')) AS word FROM unnest(words) AS w
), spelled AS (
  SELECT string_agg(word || ':' || weights, ' | ') AS q FROM cleaned WHERE word <> ''
)
SELECT CASE WHEN q IS NULL THEN NULL ELSE to_tsquery('simple', q) || to_tsquery('english', q) END FROM spelled
$$;

CREATE FUNCTION audit_events_add_partition(day date) RETURNS boolean
    LANGUAGE sql
    AS $$
  SELECT audit_events_attach('audit_events_' || to_char(day, 'YYYYMMDD'), day, day + 1);
$$;

CREATE FUNCTION audit_events_attach(name text, starts date, ends date) RETURNS boolean
    LANGUAGE plpgsql
    AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended('audit_events_partitions', 0));
  IF EXISTS (SELECT 1 FROM pg_inherits WHERE inhparent = 'audit_events'::regclass AND inhrelid = to_regclass(name)) THEN
    RETURN false;
  END IF;
  IF to_regclass(name) IS NOT NULL THEN
    RAISE EXCEPTION 'audit partition % already exists outside the audit trail and is refused', name USING ERRCODE = 'duplicate_table';
  END IF;
  EXECUTE format('CREATE TABLE %I (LIKE audit_events INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING GENERATED)', name);
  EXECUTE format('CREATE TRIGGER audit_events_no_truncate BEFORE TRUNCATE ON %I FOR EACH STATEMENT EXECUTE FUNCTION audit_events_refuse_change()', name);
  EXECUTE format('ALTER TABLE audit_events ATTACH PARTITION %I FOR VALUES FROM (%L) TO (%L)', name,
    starts::timestamp AT TIME ZONE 'UTC', ends::timestamp AT TIME ZONE 'UTC');
  RETURN true;
END
$$;

CREATE FUNCTION audit_events_refuse_change() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  RAISE EXCEPTION 'audit_events is append-only: % is refused', TG_OP USING ERRCODE = 'insufficient_privilege';
END
$$;

CREATE FUNCTION create_personal_folder() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  INSERT INTO folders (workspace_id, title, personal, owner_id, created_by_kind, created_by_id, created_by_name)
  SELECT NEW.workspace_id, 'My Dashboards', true, u.id, 'user', u.id, coalesce(nullif(u.name, ''), u.email) FROM users u WHERE u.id = NEW.user_id
  ON CONFLICT (workspace_id, owner_id) WHERE owner_id IS NOT NULL DO NOTHING;
  RETURN NULL;
END
$$;

CREATE FUNCTION dashboard_has_run_in_flight(dashboard uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM runs r WHERE r.dashboard_id = dashboard AND r.state IN ('queued', 'running', 'canceling'))
$$;

CREATE FUNCTION dashboard_holds_restricted_answer(dashboard uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM dashboard_versions v JOIN runs r ON r.id = v.run_id WHERE v.dashboard_id = dashboard AND run_answer_kept_with_admins(r.id, ARRAY[dashboard]))
    OR EXISTS (SELECT 1 FROM dashboards d WHERE d.id = dashboard AND d.copied_restricted_answer)
    OR EXISTS (SELECT 1 FROM annotations n WHERE n.dashboard_id = dashboard AND n.copied_restricted_answer)
    OR EXISTS (SELECT 1 FROM dashboards d JOIN runs r ON r.id = d.created_run_id WHERE d.id = dashboard AND run_answer_kept_with_admins(r.id, ARRAY[dashboard]))
    OR EXISTS (SELECT 1 FROM proposals p JOIN runs r ON r.id = p.run_id WHERE p.dashboard_id = dashboard AND run_answer_kept_with_admins(r.id, ARRAY[dashboard]))
    OR EXISTS (SELECT 1 FROM messages m JOIN conversations c ON c.id = m.conversation_id JOIN runs r ON r.id = m.run_id
               WHERE c.visibility = 'shared' AND (c.dashboard_id = dashboard OR c.proposal_id IN (SELECT p.id FROM proposals p WHERE p.dashboard_id = dashboard))
                 AND run_answer_kept_with_admins(r.id, ARRAY[dashboard]))
$$;

CREATE FUNCTION dashboard_holds_restricted_run(dashboard uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM runs r WHERE r.dashboard_id = dashboard AND run_answer_kept_with_admins(r.id, ARRAY[dashboard]))
$$;

CREATE FUNCTION dashboard_search_vector(spec jsonb) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector(spec ->> 'title', observespec_search_tags(spec), observespec_search_text(spec), observespec_search_code(spec))
$$;

CREATE FUNCTION delete_answer_messages() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  DELETE FROM messages m WHERE m.workspace_id = OLD.workspace_id AND m.refs #>> '{anchor,finding_id}' = OLD.id::text;
  RETURN OLD;
END
$$;

CREATE FUNCTION delete_answers_without_run() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  DELETE FROM answers a WHERE a.run_id IS NULL AND (a.dashboard_id = OLD.id OR a.observation_id = OLD.id);
  RETURN OLD;
END
$$;

CREATE FUNCTION delete_personal_folder_contents() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  DELETE FROM saved_searches s USING folders f WHERE s.folder_id = f.id AND f.owner_id = OLD.id;
  DELETE FROM observations o USING folders f WHERE o.folder_id = f.id AND f.owner_id = OLD.id;
  DELETE FROM dashboards d USING folders f WHERE d.folder_id = f.id AND f.owner_id = OLD.id;
  RETURN OLD;
END
$$;

CREATE FUNCTION delete_text_of_unheld_run() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  DELETE FROM run_texts WHERE workspace_id = NEW.workspace_id AND run_id = NEW.id;
  RETURN NULL;
END
$$;

CREATE FUNCTION delete_unsaved_answers() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  DELETE FROM answers WHERE run_id = OLD.id AND observation_id IS NULL;
  RETURN OLD;
END
$$;

CREATE FUNCTION general_folder_id() RETURNS uuid
    LANGUAGE sql STABLE
    AS $$ SELECT id FROM folders WHERE general AND workspace_id = coalesce(nullif(current_setting('observebase.workspace_id', true), '')::uuid, '00000000-0000-0000-0000-000000000001') $$;

CREATE FUNCTION health_problem_matches(kind text, query_failed boolean, no_data boolean, variable_failed boolean, duplicate_title boolean, last_viewed_at timestamp with time zone, created_at timestamp with time zone, unopened_before timestamp with time zone) RETURNS boolean
    LANGUAGE sql IMMUTABLE
    AS $$
  SELECT CASE kind
    WHEN 'any' THEN query_failed OR no_data OR variable_failed OR duplicate_title
      OR coalesce(last_viewed_at, created_at) < unopened_before
    WHEN 'query_failed' THEN query_failed
    WHEN 'no_data' THEN no_data
    WHEN 'variable_failed' THEN variable_failed
    WHEN 'duplicate_title' THEN duplicate_title
    WHEN 'unopened' THEN coalesce(last_viewed_at, created_at) < unopened_before
    ELSE false END
$$;

CREATE FUNCTION keep_prompt_of_deleted_message() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  UPDATE runs r SET input = jsonb_build_object('prompt', OLD.body) || r.input, message_id = NULL
  WHERE r.message_id = OLD.id;
  RETURN OLD;
END
$$;

CREATE FUNCTION keep_runs_of_deleted_conversation() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  UPDATE runs r SET input = CASE WHEN m.id IS NULL THEN r.input ELSE jsonb_build_object('prompt', m.body) || r.input END,
    conversation_id = NULL, thread_id = NULL, message_id = NULL
  FROM runs x LEFT JOIN messages m ON m.id = x.message_id
  WHERE x.conversation_id = OLD.id AND r.id = x.id;
  RETURN OLD;
END
$$;

CREATE FUNCTION log_position(id xid8) RETURNS xid8
    LANGUAGE sql STABLE PARALLEL SAFE
    AS $$ SELECT (id::text::bigint + 0::bigint)::text::xid8 $$;

CREATE FUNCTION refuse_missing_agent() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
  parent uuid := (to_jsonb(NEW) ->> TG_ARGV[0])::uuid;
  found boolean;
BEGIN
  SELECT true INTO found FROM agents WHERE workspace_id = NEW.workspace_id AND id = parent AND deleted_at IS NULL FOR KEY SHARE;
  IF found IS NULL THEN
    RAISE EXCEPTION '% names a missing row of agents', TG_ARGV[0] USING ERRCODE = 'foreign_key_violation', CONSTRAINT = TG_NAME, TABLE = TG_TABLE_NAME;
  END IF;
  RETURN NULL;
END
$$;

CREATE FUNCTION refuse_missing_parent() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
  parent uuid := (to_jsonb(NEW) ->> TG_ARGV[1])::uuid;
  found boolean;
BEGIN
  EXECUTE format('SELECT true FROM %I WHERE workspace_id = $1 AND id = $2 FOR KEY SHARE', TG_ARGV[0]) INTO found USING NEW.workspace_id, parent;
  IF found IS NULL THEN
    RAISE EXCEPTION '% names a missing row of %', TG_ARGV[1], TG_ARGV[0] USING ERRCODE = 'foreign_key_violation', CONSTRAINT = TG_NAME, TABLE = TG_TABLE_NAME;
  END IF;
  RETURN NULL;
END
$$;

CREATE TABLE activity (
    seq bigint NOT NULL,
    xid xid8 DEFAULT log_position(pg_current_xact_id()) NOT NULL,
    type text NOT NULL,
    target_kind text NOT NULL,
    target_id uuid NOT NULL,
    dashboard_id uuid,
    folder_id uuid,
    actor_kind text NOT NULL,
    actor_id uuid NOT NULL,
    actor_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    data jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finding_id uuid,
    saved_search_id uuid,
    observation_id uuid,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT activity_data_check CHECK ((jsonb_typeof(data) = 'object'::text)),
    CONSTRAINT activity_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT activity_origin_client_check CHECK (((origin_client IS NULL) OR ((origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT activity_type_check CHECK ((type ~ '^[a-z_]+\.[a-z_]+$'::text)),
    CONSTRAINT activity_type_target_check CHECK (((split_part(type, '.'::text, 1) = target_kind) OR ((type = 'finding.created'::text) AND (target_kind = 'run'::text)))),
    CONSTRAINT activity_target_kind_check CHECK ((target_kind = ANY (ARRAY['dashboard'::text, 'annotation'::text, 'run'::text, 'thread'::text, 'saved_search'::text, 'observation'::text, 'proposal'::text, 'user'::text, 'service_account'::text, 'webhook'::text, 'mcp_client'::text, 'outbound_domain'::text, 'grafana_connection'::text, 'public_link'::text, 'datasource'::text, 'access_request'::text, 'datasource_access'::text, 'custom_agent'::text, 'conversation'::text, 'folder'::text, 'home_dashboard'::text, 'alert'::text, 'service'::text, 'knowledge'::text, 'action_request'::text]))),
    CONSTRAINT activity_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'service_account'::text, 'alert_rule'::text])))
);

CREATE FUNCTION inbox_reason(a activity, reader uuid, editable uuid[], repair_prefix text) RETURNS text
    LANGUAGE sql STABLE
    AS $$
  SELECT CASE
    WHEN a.type = 'proposal.opened' AND a.folder_id = ANY(editable) AND EXISTS (
      SELECT 1 FROM proposals p
      WHERE p.id = a.target_id AND p.state = 'open' AND CASE WHEN p.awaits = 'requester'
        THEN p.author_kind = 'user' AND p.author_id = reader
        ELSE NOT (p.author_kind = 'user' AND p.author_id = reader) END
    ) THEN 'proposal'
    WHEN a.type = 'observation.block_added' AND a.data->>'state' = 'requested'
      AND NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
      SELECT 1 FROM live_observations o
      JOIN observation_blocks b ON b.observation_id = o.id
      WHERE o.id = a.target_id AND b.id = (a.data->>'block_id')::uuid AND b.state = 'requested'
        AND o.created_by_kind = 'user' AND o.created_by_id = reader AND o.folder_id = ANY(editable)
    ) THEN 'requested_block'
    WHEN a.type = 'observation.change_suggested'
      AND NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
      SELECT 1 FROM live_observations o
      JOIN observation_suggestions s ON s.observation_id = o.id
      JOIN observation_blocks b ON b.id = s.block_id AND b.version = s.base_version
      WHERE o.id = a.target_id AND s.id = (a.data->>'suggestion_id')::uuid AND s.state = 'open'
        AND o.created_by_kind = 'user' AND o.created_by_id = reader AND o.folder_id = ANY(editable)
    ) THEN 'suggested_change'
    WHEN a.type = 'thread.mentioned' AND NOT (a.actor_kind = 'user' AND a.actor_id = reader)
      AND a.data->'mentioned'->>'kind' = 'user' AND a.data->'mentioned'->>'id' = reader::text
    THEN 'mention'
    WHEN a.type = 'thread.replied' AND (
      (NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
        SELECT 1 FROM messages reply
        JOIN messages earlier ON earlier.conversation_id = reply.conversation_id AND earlier.created_at < reply.created_at
          AND (earlier.thread_id IS NOT DISTINCT FROM reply.thread_id OR earlier.id = reply.thread_id)
        WHERE reply.id = (a.data->>'message_id')::uuid AND a.target_id IN (reply.id, reply.thread_id)
          AND earlier.author_kind = 'user' AND earlier.author_id = reader
          AND earlier.kind IN ('message', 'run') AND earlier.state = 'sent' AND a.target_id IN (earlier.id, earlier.thread_id)
      ))
      OR (a.run_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM runs r
        WHERE r.id = a.run_id AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
      ))
    ) THEN 'reply'
    WHEN a.type = 'run.failed' AND EXISTS (
      SELECT 1 FROM runs r
      WHERE r.id = a.target_id AND r.requested_by_kind = 'user' AND r.requested_by_id = reader AND r.state = 'failed'
        AND NOT EXISTS (SELECT 1 FROM runs c WHERE c.continues_id = r.id)
    ) THEN 'run_failed'
    WHEN a.type = 'run.succeeded' AND EXISTS (
      SELECT 1 FROM runs r
      LEFT JOIN messages t ON t.id = r.message_id
      WHERE r.id = a.target_id AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
        AND r.intent = 'apply' AND r.base_version IS NOT NULL AND starts_with(COALESCE(r.input ->> 'prompt', t.body, ''), repair_prefix)
        AND EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = r.id AND o.kind = 'version')
    ) THEN 'repaired'
    WHEN a.type IN ('proposal.merged', 'proposal.discarded')
      AND NOT (a.actor_kind = 'user' AND a.actor_id = reader) AND EXISTS (
      SELECT 1 FROM proposals p
      WHERE p.id = a.target_id AND p.author_kind = 'user' AND p.author_id = reader
    ) THEN 'proposal_closed'
    WHEN a.type = 'access_request.opened' AND EXISTS (
      SELECT 1 FROM access_requests r
      WHERE r.id = a.target_id AND reader = ANY(r.granters) AND (access_request_open(r) OR (r.decision IS DISTINCT FROM 'granted' AND EXISTS (
        SELECT 1 FROM user_inbox_items s WHERE s.seq = a.seq AND s.user_id = reader AND s.done
      )))
    ) THEN 'access_request'
    WHEN a.type = 'datasource_access.requested' AND EXISTS (
      SELECT 1 FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE m.user_id = reader AND m.workspace_id = a.workspace_id AND m.role = 'admin' AND u.deactivated_at IS NULL
    ) AND EXISTS (
      SELECT 1 FROM access_requests r
      JOIN datasources d ON d.id = r.target_id AND d.kind = 'query'
      WHERE r.id = a.target_id AND r.target_kind = 'datasource' AND (access_request_open(r) OR EXISTS (
        SELECT 1 FROM user_inbox_items s WHERE s.seq = a.seq AND s.user_id = reader AND s.done
      ))
    ) THEN 'datasource_access'
    WHEN a.type IN ('custom_agent.woke', 'custom_agent.wake_refused') AND a.data->'notify' @> to_jsonb(reader::text)
    THEN 'custom_agent_wake'
    WHEN a.type = 'custom_agent.found' AND a.data->'notify' @> to_jsonb(reader::text)
    THEN 'custom_agent_finding'
    WHEN a.type = 'run.input_requested' AND EXISTS (
      SELECT 1 FROM run_questions q JOIN runs r ON r.id = q.run_id
      WHERE q.id = (a.data->>'question_id')::uuid AND r.id = a.target_id AND q.state = 'open'
        AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
    ) THEN 'question'
  END
$$;

CREATE FUNCTION inbox_superseded(a activity, reader uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT a.type = 'thread.replied' AND (
    EXISTS (
      SELECT 1 FROM activity m
      WHERE m.xid = a.xid AND m.type = 'thread.mentioned' AND m.target_id = a.target_id
        AND m.data->>'message_id' = a.data->>'message_id'
        AND m.data->'mentioned'->>'kind' = 'user' AND m.data->'mentioned'->>'id' = reader::text
    )
    OR EXISTS (
      SELECT 1 FROM messages m
      JOIN runs r ON r.id = m.run_id
      WHERE m.id = (a.data->>'message_id')::uuid AND m.kind = 'run'
        AND r.state = 'failed' AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
        AND NOT EXISTS (SELECT 1 FROM runs c WHERE c.continues_id = r.id)
    )
    OR EXISTS (
      SELECT 1 FROM run_questions q
      JOIN runs r ON r.id = q.run_id
      WHERE q.message_id = (a.data->>'message_id')::uuid AND r.requested_by_kind = 'user' AND r.requested_by_id = reader
    )
  )
$$;

CREATE FUNCTION keep_copies_of_deleted_run() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  PERFORM keep_copies_of_run(OLD.id);
  RETURN OLD;
END
$$;

CREATE FUNCTION keep_copies_of_run(run uuid) RETURNS void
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
      OR x.id IN (SELECT s.observation_id FROM observation_suggestions s WHERE s.run_id = run)
      OR x.id IN (SELECT a.observation_id FROM answers a WHERE a.run_id = run)
      OR x.id IN (SELECT c.observation_id FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE m.run_id = run AND c.visibility = 'shared'))
    AND run_answer_kept_with_admins(run, ARRAY[x.id]);
$$;

CREATE FUNCTION mark_runs_kept_by_deleted_subject() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  UPDATE runs r SET read_restricted = true
  FROM (
    SELECT x.id, ARRAY[x.dashboard_id, x.subject_observation_id]
        || ARRAY(SELECT b.ref_id FROM run_outputs b WHERE b.run_id = x.id AND b.kind = 'block') AS subjects
    FROM runs x
    WHERE x.dashboard_id = OLD.id
      OR x.subject_observation_id = OLD.id
      OR x.id IN (SELECT b.run_id FROM run_outputs b WHERE b.kind = 'block' AND b.ref_kind = 'observation' AND b.ref_id = OLD.id)
  ) s
  WHERE r.id = s.id AND NOT r.read_restricted
    AND run_answer_kept_with_admins(r.id, array_remove(s.subjects, OLD.id));
  RETURN OLD;
END
$$;

CREATE FUNCTION message_search_text(body text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT regexp_replace(body, '@\[([^\]\n]*)\]\(user:[0-9a-fA-F-]{36}\)', '@\1', 'g') $$;

CREATE FUNCTION message_search_vector(body text) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector('', '', message_search_text(body), '')
$$;

CREATE TABLE oauth_grants (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    client_id text NOT NULL,
    user_id uuid NOT NULL,
    resource text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    last_used_at timestamp with time zone,
    revoked_at timestamp with time zone,
    revoked_reason text,
    revoked_by uuid,
    mode text DEFAULT 'direct'::text NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT oauth_grants_mode_check CHECK ((mode = ANY (ARRAY['direct'::text, 'propose'::text]))),
    CONSTRAINT oauth_grants_revoked_check CHECK (((revoked_at IS NULL) = (revoked_reason IS NULL))),
    CONSTRAINT oauth_grants_revoked_reason_check CHECK ((revoked_reason = ANY (ARRAY['user'::text, 'admin'::text, 'client'::text, 'replaced'::text, 'refresh_reuse'::text, 'code_reuse'::text])))
);

CREATE FUNCTION oauth_grant_live(g oauth_grants) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$ SELECT g.revoked_at IS NULL AND g.expires_at > now() $$;

CREATE FUNCTION observation_block_search_vector(body jsonb) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector('', '', coalesce(body ->> 'markdown', ''), '')
$$;

CREATE FUNCTION observation_has_run_in_flight(observation uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM runs r WHERE r.subject_observation_id = observation AND r.state IN ('queued', 'running', 'canceling'))
    OR EXISTS (SELECT 1 FROM run_outputs b JOIN runs r ON r.id = b.run_id
      WHERE b.kind = 'block' AND b.ref_kind = 'observation' AND b.ref_id = observation AND r.state IN ('queued', 'running', 'canceling'))
$$;

CREATE FUNCTION observation_holds_restricted_answer(observation uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM observations o WHERE o.id = observation AND o.copied_restricted_answer)
    OR EXISTS (SELECT 1 FROM observation_blocks b JOIN runs r ON r.id = b.run_id WHERE b.observation_id = observation AND run_answer_kept_with_admins(r.id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM (
        SELECT v.run_id AS id FROM observation_block_versions v WHERE v.observation_id = observation
        UNION SELECT v.edited_by_run FROM observation_block_versions v WHERE v.observation_id = observation
      ) held JOIN runs r ON r.id = held.id WHERE run_answer_kept_with_admins(r.id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM observation_suggestions s WHERE s.observation_id = observation AND run_answer_kept_with_admins(s.run_id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM answers a WHERE a.observation_id = observation AND run_answer_kept_with_admins(a.run_id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM messages m JOIN conversations c ON c.id = m.conversation_id JOIN runs r ON r.id = m.run_id
               WHERE c.visibility = 'shared' AND c.observation_id = observation AND run_answer_kept_with_admins(r.id, ARRAY[observation]))
$$;

CREATE FUNCTION observation_holds_restricted_run(observation uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM runs r WHERE r.subject_observation_id = observation
      AND run_answer_kept_with_admins(r.id, ARRAY[observation]))
    OR EXISTS (SELECT 1 FROM run_outputs b WHERE b.kind = 'block' AND b.ref_kind = 'observation' AND b.ref_id = observation
      AND run_answer_kept_with_admins(b.run_id, ARRAY[observation]))
$$;

CREATE FUNCTION observation_rcas_immutable() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  IF (NEW.run_id IS NOT NULL AND NEW.run_id IS DISTINCT FROM OLD.run_id)
    OR (to_jsonb(NEW) - ARRAY['run_id', 'deleted_at', 'deleted_by_kind', 'deleted_by_id', 'deleted_by_name']) <> (to_jsonb(OLD) - ARRAY['run_id', 'deleted_at', 'deleted_by_kind', 'deleted_by_id', 'deleted_by_name']) THEN
    RAISE EXCEPTION 'an RCA revision cannot be changed' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END
$$;

CREATE FUNCTION observation_search_vector(title text, summary text) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector(title, '', coalesce(summary, ''), '')
$$;

CREATE FUNCTION observespec_datasource_uids(spec jsonb) RETURNS text[]
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    AS $_$
WITH refs AS (
  SELECT jsonb_path_query(spec, 'lax $.panels[*].datasource ? (@.type() == "string")') #>> '{}' AS ref
  UNION ALL SELECT jsonb_path_query(spec, 'lax $.panels[*].queries[*].datasource ? (@.type() == "string")') #>> '{}'
  UNION ALL SELECT jsonb_path_query(spec, 'lax $.panels[*].panels[*].datasource ? (@.type() == "string")') #>> '{}'
  UNION ALL SELECT jsonb_path_query(spec, 'lax $.panels[*].panels[*].queries[*].datasource ? (@.type() == "string")') #>> '{}'
  UNION ALL SELECT jsonb_path_query(spec, 'lax $.variables[*].datasource ? (@.type() == "string")') #>> '{}'
), defaults AS (
  SELECT v ->> 'name' AS name, v ->> 'default' AS uid
  FROM jsonb_path_query(spec, 'lax $.variables[*] ? (@."type" == "datasource" && @."default".type() == "string")') AS v
)
SELECT coalesce(array_agg(DISTINCT uid COLLATE "C" ORDER BY uid COLLATE "C"), '{}'::text[]) FROM (
  SELECT ref AS uid FROM refs WHERE left(ref, 2) <> '${'
  UNION ALL SELECT d.uid FROM defaults d WHERE '${' || d.name || '}' IN (SELECT ref FROM refs)
) found
WHERE uid <> ''
$_$;

CREATE FUNCTION observespec_search_code(spec jsonb) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $_$
SELECT coalesce(string_agg(part, E'\n'), '') FROM (
  SELECT jsonb_path_query(spec, 'lax $.panels[*].queries[*].query ? (@.type() == "string")') #>> '{}' AS part
  UNION ALL SELECT jsonb_path_query(spec, 'lax $.panels[*].panels[*].queries[*].query ? (@.type() == "string")') #>> '{}'
) found
$_$;

CREATE FUNCTION observespec_search_tags(spec jsonb) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $_$
SELECT coalesce(string_agg(tag, ' '), '') FROM (
  SELECT jsonb_path_query(spec, 'lax $.tags[*] ? (@.type() == "string")') #>> '{}' AS tag
) found
$_$;

CREATE FUNCTION observespec_search_text(spec jsonb) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $_$
SELECT coalesce(spec ->> 'description', '') || ' ' || coalesce((
  SELECT string_agg(part, ' ') FROM (
    SELECT jsonb_path_query(spec, 'lax $.panels[*].title ? (@.type() == "string")') #>> '{}' AS part
    UNION ALL SELECT jsonb_path_query(spec, 'lax $.panels[*].description ? (@.type() == "string")') #>> '{}'
    UNION ALL SELECT jsonb_path_query(spec, 'lax $.panels[*].panels[*].title ? (@.type() == "string")') #>> '{}'
    UNION ALL SELECT jsonb_path_query(spec, 'lax $.panels[*].panels[*].description ? (@.type() == "string")') #>> '{}'
  ) found
), '')
$_$;

CREATE FUNCTION run_answer_kept_with_admins(run uuid, holders uuid[]) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT r.read_restricted
    OR EXISTS (SELECT 1 FROM dashboards d JOIN folders f ON f.id = d.folder_id WHERE d.id = r.dashboard_id AND NOT d.id = ANY(array_remove(holders, NULL)) AND f.admins_only)
    OR EXISTS (SELECT 1 FROM observations o JOIN folders f ON f.id = o.folder_id
      WHERE (o.id = r.subject_observation_id OR o.id IN (SELECT b.ref_id FROM run_outputs b WHERE b.run_id = r.id AND b.kind = 'block'))
        AND (o.run_id IS DISTINCT FROM r.id OR r.kind = 'investigate') AND NOT o.id = ANY(array_remove(holders, NULL)) AND f.admins_only)
  FROM runs r WHERE r.id = run
$$;

CREATE FUNCTION run_comment_id(input jsonb) RETURNS uuid
    LANGUAGE sql STABLE
    AS $$
  SELECT x.id FROM messages x JOIN conversations c ON c.id = x.conversation_id
  WHERE input ? 'comment_id' AND x.id = (input ->> 'comment_id')::uuid AND x.thread_id IS NULL AND x.kind IN ('message', 'page')
    AND c.visibility = 'shared' AND c.subject_kind <> 'agent' AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL)
$$;

CREATE FUNCTION run_events_add_partition(month date) RETURNS boolean
    LANGUAGE plpgsql
    AS $$
DECLARE
  starts date := date_trunc('month', month)::date;
  name text := 'run_events_' || to_char(date_trunc('month', month), 'YYYYMM');
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended('run_events_partitions', 0));
  IF EXISTS (SELECT 1 FROM pg_inherits WHERE inhparent = 'run_events'::regclass AND inhrelid = to_regclass(name)) THEN
    RETURN false;
  END IF;
  IF to_regclass(name) IS NOT NULL THEN
    RAISE EXCEPTION 'run event partition % already exists outside run_events and is refused', name USING ERRCODE = 'duplicate_table';
  END IF;
  EXECUTE format('CREATE TABLE %I (LIKE run_events INCLUDING DEFAULTS INCLUDING CONSTRAINTS)', name);
  EXECUTE format('ALTER TABLE run_events ATTACH PARTITION %I FOR VALUES FROM (%L) TO (%L)', name,
    starts::timestamp AT TIME ZONE 'UTC', (starts + interval '1 month')::timestamp AT TIME ZONE 'UTC');
  RETURN true;
END
$$;

CREATE FUNCTION run_prompt(input jsonb, message uuid) RETURNS text
    LANGUAGE sql STABLE
    AS $$ SELECT COALESCE(input ->> 'prompt', (SELECT m.body FROM messages m WHERE m.id = message), '') $$;

CREATE FUNCTION run_rerun_root(parent uuid, input jsonb) RETURNS uuid
    LANGUAGE sql STABLE
    AS $$
  SELECT CASE
    WHEN parent IS NULL OR NOT input ? 'retry' THEN parent
    ELSE (
      WITH RECURSIVE up (rerun_of, retry, depth) AS (
        SELECT x.rerun_of, x.input ? 'retry', 1 FROM runs x WHERE x.id = parent
        UNION ALL
        SELECT x.rerun_of, x.input ? 'retry', up.depth + 1 FROM up JOIN runs x ON x.id = up.rerun_of WHERE up.retry AND up.depth < 100
      )
      SELECT up.rerun_of FROM up WHERE NOT up.retry ORDER BY up.depth LIMIT 1)
  END
$$;

CREATE FUNCTION run_saved(run uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
  SELECT EXISTS (SELECT 1 FROM dashboard_versions v WHERE v.run_id = run)
    OR EXISTS (SELECT 1 FROM answers a WHERE a.run_id = run)
    OR EXISTS (SELECT 1 FROM proposals p WHERE p.run_id = run AND p.subject_kind = 'dashboard')
    OR EXISTS (SELECT 1 FROM run_outputs o WHERE o.run_id = run AND o.kind = 'draft')
$$;

CREATE FUNCTION run_thread_message_id(input jsonb) RETURNS uuid
    LANGUAGE sql STABLE
    AS $$
  SELECT x.id FROM messages x JOIN conversations c ON c.id = x.conversation_id
  WHERE input ? 'thread_message_id' AND x.id = (input ->> 'thread_message_id')::uuid AND x.kind IN ('message', 'run')
    AND (x.thread_id IS NOT NULL OR (x.kind = 'message' AND c.visibility = 'shared' AND c.subject_kind <> 'agent'
      AND (c.subject_kind = 'home' OR COALESCE(c.dashboard_id, c.observation_id, c.proposal_id) IS NOT NULL)))
$$;

CREATE FUNCTION run_trigger(run uuid, origin text) RETURNS text
    LANGUAGE sql STABLE
    AS $$
  SELECT CASE origin
    WHEN 'mention' THEN 'mention'
    WHEN 'agent' THEN COALESCE((SELECT CASE WHEN f.trigger_kind IN ('schedule', 'event', 'rule', 'webhook') THEN f.trigger_kind END
      FROM agent_trigger_firings f WHERE f.run_id = run ORDER BY f.fired_at DESC, f.id LIMIT 1), 'user')
    ELSE 'user'
  END
$$;

CREATE FUNCTION saved_search_search_vector(title text, query text, filters jsonb) RETURNS tsvector
    LANGUAGE sql IMMUTABLE COST 1000 PARALLEL SAFE
    SET search_path TO '$user', 'public'
    AS $$
SELECT search_vector(title, '', coalesce(filters ->> 'service', '') || ' ' || coalesce(filters ->> 'span', ''), query)
$$;

CREATE FUNCTION search_query(words text, prefix text) RETURNS tsquery
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$
SELECT CASE
  WHEN prefix IS NULL THEN exact.q
  ELSE exact.q || (websearch_to_tsquery('simple', left(words, length(words) - length(prefix))) && to_tsquery('simple', prefix || ':*'))
END
FROM (SELECT websearch_to_tsquery('simple', words) || websearch_to_tsquery('english', words) AS q) exact
$$;

CREATE FUNCTION search_recency(changed_at timestamp with time zone, as_of timestamp with time zone) RETURNS double precision
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT 1 + 0.5 * power(0.5, greatest(0, extract(epoch FROM as_of - changed_at)) / 2592000.0) $$;

CREATE FUNCTION search_vector(title text, tags text, body text, code text) RETURNS tsvector
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$
SELECT setweight(to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(tags, '')), 'A') || ''' '':1'::tsvector
    || setweight(to_tsvector('english', coalesce(title, '') || ' ' || coalesce(tags, '')), 'A') || ''' '':1'::tsvector
    || setweight(to_tsvector('simple', coalesce(body, '')), 'B') || ''' '':1'::tsvector
    || setweight(to_tsvector('english', coalesce(body, '')), 'B') || ''' '':1'::tsvector
    || setweight(to_tsvector('simple', coalesce(code, '')), 'C') || ''' '':1'::tsvector
    || setweight(to_tsvector('english', coalesce(code, '')), 'C')
$$;

CREATE FUNCTION search_words(words text[]) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT array_to_string(words, ' ') $$;

CREATE FUNCTION snapshots_immutable() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  IF NEW.run_id IS NOT NULL OR (to_jsonb(NEW) - 'run_id') <> (to_jsonb(OLD) - 'run_id') THEN
    RAISE EXCEPTION 'a snapshot cannot be changed' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END
$$;

ALTER TABLE activity ALTER COLUMN seq ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME activity_seq_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE agents (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    name text NOT NULL,
    owner_kind text NOT NULL,
    owner_id uuid,
    instructions text,
    datasource_uids text[] DEFAULT '{}'::text[] NOT NULL,
    folder_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    tools text[] DEFAULT '{}'::text[] NOT NULL,
    tell_user_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    tell_team_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    model text,
    effort text,
    activation text DEFAULT 'manual'::text NOT NULL,
    cost_cap_usd double precision,
    state text DEFAULT 'active'::text NOT NULL,
    observation_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    monthly_cap_usd double precision DEFAULT 50,
    state_changed_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    seen_xid xid8,
    seen_seq bigint,
    protocol text DEFAULT 'mcp'::text NOT NULL,
    builtin boolean DEFAULT false NOT NULL,
    grant_id uuid,
    service_account_id uuid,
    role text,
    write_mode text,
    allow_private boolean DEFAULT false NOT NULL,
    card_url text,
    card jsonb,
    card_fetched_at timestamp with time zone,
    skills jsonb,
    binding text,
    endpoint_url text,
    auth_kind text,
    secret bytea,
    kind text NOT NULL,
    deleted_at timestamp with time zone,
    run_wait_hours integer DEFAULT 24 NOT NULL,
    private_granted boolean DEFAULT false NOT NULL,
    CONSTRAINT agents_a2a_check CHECK (((protocol <> 'a2a'::text) OR ((card_url IS NOT NULL) AND (endpoint_url IS NOT NULL)))),
    CONSTRAINT agents_activation_check CHECK ((activation = 'manual'::text)),
    CONSTRAINT agents_builtin_check CHECK (((NOT builtin) OR ((protocol = 'mcp'::text) AND (grant_id IS NULL) AND (service_account_id IS NULL)))),
    CONSTRAINT agents_connection_check CHECK ((builtin OR (protocol <> 'mcp'::text) OR (num_nonnulls(grant_id, service_account_id) <= 1))),
    CONSTRAINT agents_cost_cap_check CHECK (((cost_cap_usd > (0)::double precision) AND (cost_cap_usd <= (10000)::double precision))),
    CONSTRAINT agents_kind_check CHECK ((kind = ANY (ARRAY['builtin'::text, 'custom'::text, 'a2a'::text, 'mcp'::text, 'service_account'::text]))),
    CONSTRAINT agents_kind_columns_check CHECK ((((kind = 'a2a'::text) = (protocol = 'a2a'::text)) AND ((kind = 'builtin'::text) = (builtin AND (owner_id IS NULL))) AND ((kind = 'custom'::text) = ((protocol = 'mcp'::text) AND (owner_id IS NOT NULL))) AND ((kind <> 'custom'::text) OR (num_nonnulls(grant_id, service_account_id) = 0)) AND ((kind <> 'mcp'::text) OR (service_account_id IS NULL)) AND ((kind <> 'service_account'::text) OR (grant_id IS NULL)))),
    CONSTRAINT agents_monthly_cap_check CHECK (((monthly_cap_usd > (0)::double precision) AND (monthly_cap_usd <= (100000)::double precision))),
    CONSTRAINT agents_owner_kind_check CHECK ((owner_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT agents_protocol_check CHECK ((protocol = ANY (ARRAY['mcp'::text, 'a2a'::text]))),
    CONSTRAINT agents_run_wait_hours_check CHECK (((run_wait_hours >= 1) AND (run_wait_hours <= 168))),
    CONSTRAINT agents_state_check CHECK ((state = ANY (ARRAY['active'::text, 'paused'::text, 'paused_budget'::text, 'paused_admin'::text, 'stopped_lost_access'::text, 'unreachable'::text])))
);

CREATE TABLE observations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    folder_id uuid NOT NULL,
    title text NOT NULL,
    state text DEFAULT 'open'::text NOT NULL,
    summary text,
    time_from timestamp with time zone,
    time_to timestamp with time zone,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    resolved_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    copied_restricted_answer boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    deleted_at timestamp with time zone,
    deleted_by_kind text,
    deleted_by_id uuid,
    deleted_by_name text,
    CONSTRAINT observations_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT observations_deleted_check CHECK ((((deleted_at IS NULL) = (deleted_by_kind IS NULL)) AND ((deleted_by_kind IS NULL) = (deleted_by_id IS NULL)) AND ((deleted_by_kind IS NULL) = (deleted_by_name IS NULL)) AND ((deleted_by_kind IS NULL) OR (deleted_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))))),
    CONSTRAINT observations_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT observations_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT observations_resolved_at_check CHECK (((state = 'resolved'::text) = (resolved_at IS NOT NULL))),
    CONSTRAINT observations_resolved_check CHECK (((state = 'open'::text) OR (summary IS NOT NULL))),
    CONSTRAINT observations_state_check CHECK ((state = ANY (ARRAY['open'::text, 'resolved'::text]))),
    CONSTRAINT observations_summary_check CHECK (((summary IS NULL) OR ((char_length(summary) >= 1) AND (char_length(summary) <= 500)))),
    CONSTRAINT observations_time_check CHECK ((((time_from IS NULL) = (time_to IS NULL)) AND ((time_from IS NULL) OR (time_from < time_to)))),
    CONSTRAINT observations_title_check CHECK (((char_length(title) >= 1) AND (char_length(title) <= 200)))
);

CREATE VIEW live_observations WITH (security_invoker = true) AS
SELECT * FROM observations WHERE deleted_at IS NULL;

CREATE TABLE agent_trigger_firings (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    agent_id uuid NOT NULL,
    trigger_id uuid NOT NULL,
    trigger_kind text NOT NULL,
    fired_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    resolved_at timestamp with time zone,
    outcome text NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    summary text NOT NULL,
    dedupe_key text DEFAULT ''::text NOT NULL,
    hop integer DEFAULT 0 NOT NULL,
    run_id uuid,
    block_id uuid,
    block_version integer,
    message_id uuid,
    CONSTRAINT agent_trigger_firings_hop_check CHECK ((hop >= 0)),
    CONSTRAINT agent_trigger_firings_outcome_check CHECK ((outcome = ANY (ARRAY['woke'::text, 'refused'::text]))),
    CONSTRAINT agent_trigger_firings_summary_check CHECK ((char_length(summary) <= 300))
);

CREATE TABLE agent_triggers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    agent_id uuid NOT NULL,
    kind text NOT NULL,
    filter jsonb NOT NULL,
    cooldown_seconds integer DEFAULT 1800 NOT NULL,
    state text DEFAULT 'active'::text NOT NULL,
    cursor_xid xid8,
    cursor_seq bigint,
    next_due_at timestamp with time zone,
    rule_state text,
    rule_since timestamp with time zone,
    rule_value double precision,
    rule_checked_at timestamp with time zone,
    rule_firing_id uuid,
    last_woke_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT agent_triggers_cooldown_check CHECK (((cooldown_seconds >= 0) AND (cooldown_seconds <= 604800))),
    CONSTRAINT agent_triggers_cursor_check CHECK (((cursor_xid IS NULL) = (cursor_seq IS NULL))),
    CONSTRAINT agent_triggers_kind_check CHECK ((kind = ANY (ARRAY['event'::text, 'rule'::text, 'schedule'::text]))),
    CONSTRAINT agent_triggers_rule_state_check CHECK (((rule_state IS NULL) OR (rule_state = ANY (ARRAY['ok'::text, 'pending'::text, 'firing'::text, 'no_data'::text, 'error'::text])))),
    CONSTRAINT agent_triggers_state_check CHECK ((state = ANY (ARRAY['active'::text, 'paused'::text])))
);

CREATE TABLE custom_agent_versions (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    agent_id uuid NOT NULL,
    version integer NOT NULL,
    definition jsonb NOT NULL,
    changed text[] DEFAULT '{}'::text[] NOT NULL,
    how text,
    restored_from integer,
    run_id uuid,
    author_kind text NOT NULL,
    author_id uuid NOT NULL,
    author_name text NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT custom_agent_versions_author_kind_check CHECK ((author_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT custom_agent_versions_definition_check CHECK ((jsonb_typeof(definition) = 'object'::text)),
    CONSTRAINT custom_agent_versions_how_check CHECK (((how IS NULL) OR (how = ANY (ARRAY['asked_observer'::text, 'edited'::text])))),
    CONSTRAINT custom_agent_versions_restored_from_check CHECK (((restored_from IS NULL) OR (restored_from < version))),
    CONSTRAINT custom_agent_versions_version_check CHECK ((version >= 1))
);

CREATE TABLE annotations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    dashboard_id uuid,
    panel_id text DEFAULT ''::text NOT NULL,
    time_from timestamp with time zone NOT NULL,
    time_to timestamp with time zone,
    text text NOT NULL,
    tags text[] DEFAULT '{}'::text[] NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by_kind text,
    origin text,
    origin_client text,
    copied_restricted_answer boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT annotations_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT annotations_created_by_kind_id_check CHECK (((created_by_kind IS NULL) OR (created_by IS NOT NULL))),
    CONSTRAINT annotations_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT annotations_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT annotations_text_check CHECK ((length(text) <= 2000))
);

CREATE TABLE answers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    answer_id uuid NOT NULL,
    run_id uuid,
    dashboard_id uuid,
    ask_dashboard_id uuid,
    observation_id uuid,
    title text NOT NULL,
    markdown text NOT NULL,
    evidence jsonb DEFAULT '[]'::jsonb NOT NULL,
    time_from timestamp with time zone NOT NULL,
    time_to timestamp with time zone NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    suggested_change text,
    observe_worthy boolean DEFAULT false NOT NULL,
    as_of timestamp with time zone,
    root_cause_component text,
    root_cause_kind text,
    root_cause_summary text,
    onset timestamp with time zone,
    impact text,
    confidence text,
    ruled_out text[],
    next_steps text[],
    no_incident boolean,
    unverified jsonb,
    causes jsonb,
    kept_at timestamp with time zone,
    claims jsonb,
    evidence_windows jsonb,
    coverage jsonb,
    hypotheses jsonb,
    existing jsonb,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    thread_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    CONSTRAINT answers_ask_dashboard_check CHECK (((ask_dashboard_id IS NULL) OR (dashboard_id IS NULL))),
    CONSTRAINT answers_claims_check CHECK (((claims IS NULL) OR ((jsonb_typeof(claims) = 'array'::text) AND (jsonb_array_length(claims) <= 8)))),
    CONSTRAINT answers_coverage_check CHECK (((coverage IS NULL) OR (jsonb_typeof(coverage) = 'object'::text))),
    CONSTRAINT answers_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT answers_evidence_check CHECK (
CASE
    WHEN (jsonb_typeof(evidence) = 'array'::text) THEN (jsonb_array_length(evidence) <= 8)
    ELSE false
END),
    CONSTRAINT answers_evidence_windows_check CHECK (((evidence_windows IS NULL) OR (jsonb_typeof(evidence_windows) = 'object'::text))),
    CONSTRAINT answers_hypotheses_check CHECK (((hypotheses IS NULL) OR ((jsonb_typeof(hypotheses) = 'array'::text) AND (jsonb_array_length(hypotheses) <= 6)))),
    CONSTRAINT answers_markdown_check CHECK (((char_length(markdown) >= 1) AND (char_length(markdown) <= 4000))),
    CONSTRAINT answers_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT answers_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT answers_suggested_change_check CHECK (((suggested_change IS NULL) OR ((char_length(suggested_change) >= 1) AND (char_length(suggested_change) <= 500)))),
    CONSTRAINT answers_title_check CHECK (((char_length(title) >= 1) AND (char_length(title) <= 120))),
    CONSTRAINT answers_unsaved_run_check CHECK (((observation_id IS NOT NULL) OR (run_id IS NOT NULL))),
    CONSTRAINT answers_window_check CHECK ((time_from < time_to))
);

CREATE TABLE audit_events (
    id uuid NOT NULL,
    seq bigint NOT NULL,
    xid xid8 DEFAULT log_position(pg_current_xact_id()) NOT NULL,
    occurred_at timestamp with time zone NOT NULL,
    category text NOT NULL,
    action text NOT NULL,
    outcome text NOT NULL,
    reason text,
    status integer,
    duration_ms integer,
    actor_kind text NOT NULL,
    actor_id uuid,
    actor_name text,
    actor_role text,
    initiator text NOT NULL,
    agent_id uuid,
    agent_name text,
    run_id uuid,
    auth_method text,
    credential_id text,
    origin text NOT NULL,
    origin_client text,
    tool text,
    client_ip inet,
    user_agent text,
    request_id uuid,
    trace_id text,
    http_method text,
    route text,
    target_kind text,
    target_id text,
    target_name text,
    folder_id uuid,
    dashboard_id uuid,
    observation_id uuid,
    thread_id uuid,
    chat_id uuid,
    datasource_uid text,
    data jsonb DEFAULT '{}'::jsonb NOT NULL,
    activity_seq bigint,
    search tsvector GENERATED ALWAYS AS (to_tsvector('simple'::regconfig, ((((((((((((action || ' '::text) || COALESCE(actor_name, ''::text)) || ' '::text) || COALESCE(target_name, ''::text)) || ' '::text) || COALESCE(reason, ''::text)) || ' '::text) || COALESCE(tool, ''::text)) || ' '::text) || COALESCE(route, ''::text)) || ' '::text) || COALESCE((data ->> 'query'::text), ''::text)))) STORED NOT NULL,
    server_id text NOT NULL,
    server_version text NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid,
    scope text DEFAULT 'workspace'::text NOT NULL,
    CONSTRAINT audit_events_action_check CHECK ((action ~ '^[a-z_]+\.[a-z_]+$'::text)),
    CONSTRAINT audit_events_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'service_account'::text, 'anonymous'::text, 'system'::text]))),
    CONSTRAINT audit_events_category_check CHECK ((category = ANY (ARRAY['auth'::text, 'access'::text, 'content'::text, 'conversation'::text, 'agent'::text, 'query'::text, 'admin'::text, 'system'::text]))),
    CONSTRAINT audit_events_data_check CHECK ((jsonb_typeof(data) = 'object'::text)),
    CONSTRAINT audit_events_initiator_check CHECK ((initiator = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text]))),
    CONSTRAINT audit_events_outcome_check CHECK ((outcome = ANY (ARRAY['success'::text, 'denied'::text, 'failed'::text, 'unknown'::text]))),
    CONSTRAINT audit_events_scope_check CHECK (((scope = 'install'::text) = (workspace_id IS NULL)))
)
PARTITION BY RANGE (occurred_at);

CREATE SEQUENCE audit_events_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE audit_events_seq OWNED BY audit_events.seq;

CREATE TABLE conversations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    subject_kind text NOT NULL,
    dashboard_id uuid,
    observation_id uuid,
    proposal_id uuid,
    agent_id uuid,
    visibility text NOT NULL,
    owner_kind text,
    owner_id uuid,
    title text,
    responder_id uuid,
    scope jsonb,
    seen_xid xid8,
    seen_seq bigint,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    last_message_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    pinned_at timestamp with time zone,
    archived_at timestamp with time zone,
    was_home_chat boolean NOT NULL DEFAULT false,
    CONSTRAINT conversations_subject_check CHECK ((((dashboard_id IS NULL) OR (subject_kind = 'dashboard'::text)) AND ((observation_id IS NULL) OR (subject_kind = 'observation'::text)) AND ((proposal_id IS NULL) OR (subject_kind = 'proposal'::text)) AND ((agent_id IS NULL) OR (subject_kind = 'agent'::text)))),
    CONSTRAINT conversations_subject_kind_check CHECK ((subject_kind = ANY (ARRAY['home'::text, 'dashboard'::text, 'observation'::text, 'proposal'::text, 'agent'::text])))
);

CREATE TABLE messages (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    conversation_id uuid NOT NULL,
    thread_id uuid,
    reply_to_id uuid,
    run_id uuid,
    kind text DEFAULT 'message'::text NOT NULL,
    state text DEFAULT 'sent'::text NOT NULL,
    author_kind text NOT NULL,
    author_id uuid NOT NULL,
    author_name text NOT NULL,
    author_email text,
    origin text,
    origin_client text,
    body text NOT NULL,
    refs jsonb DEFAULT '{}'::jsonb NOT NULL,
    dashboard_id uuid,
    dashboard_version integer,
    resolved_by_version integer,
    resolved_at timestamp with time zone,
    resolved_by_kind text,
    resolved_by_id uuid,
    resolved_by_name text,
    resolved_run_id uuid,
    digest jsonb,
    last_reply_at timestamp with time zone,
    agent_id uuid,
    agent_off boolean DEFAULT false NOT NULL,
    due_at timestamp with time zone,
    start_attempts integer DEFAULT 0 NOT NULL,
    starting_until timestamp with time zone,
    model text,
    effort text,
    client_id text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    edited_at timestamp with time zone,
    CONSTRAINT messages_anchor_check CHECK (((dashboard_id IS NULL) = (dashboard_version IS NULL))),
    CONSTRAINT messages_page_check CHECK (((kind <> 'page'::text) OR ((thread_id IS NULL) AND (resolved_at IS NULL) AND (dashboard_id IS NULL) AND (NOT (refs ? 'anchor'::text))))),
    CONSTRAINT messages_reply_check CHECK (((thread_id IS NULL) OR (num_nonnulls(resolved_at, resolved_by_kind, resolved_by_id, resolved_by_name, resolved_run_id, resolved_by_version, digest, last_reply_at) = 0))),
    CONSTRAINT messages_resolved_check CHECK (((resolved_at IS NULL) = (resolved_by_kind IS NULL)))
);

CREATE TABLE user_bookmarks (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    user_id uuid NOT NULL,
    kind text NOT NULL,
    dashboard_id uuid,
    conversation_id uuid,
    run_id uuid,
    message_id uuid,
    marked_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT user_bookmarks_kind_check CHECK ((kind = ANY (ARRAY['star'::text, 'home'::text, 'pin'::text, 'archive'::text, 'mute'::text, 'read'::text]))),
    CONSTRAINT user_bookmarks_target_check CHECK ((num_nonnulls(dashboard_id, conversation_id, run_id, message_id) = 1)),
    CONSTRAINT user_bookmarks_kind_target_check CHECK (
CASE kind
    WHEN 'star'::text THEN (dashboard_id IS NOT NULL)
    WHEN 'home'::text THEN (dashboard_id IS NOT NULL)
    WHEN 'pin'::text THEN ((conversation_id IS NOT NULL) OR (run_id IS NOT NULL))
    WHEN 'archive'::text THEN ((conversation_id IS NOT NULL) OR (run_id IS NOT NULL))
    WHEN 'mute'::text THEN (conversation_id IS NOT NULL)
    WHEN 'read'::text THEN ((conversation_id IS NOT NULL) OR (message_id IS NOT NULL))
    ELSE false
END)
);

CREATE TABLE user_inbox_cursors (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    user_id uuid NOT NULL,
    read_xid xid8 NOT NULL,
    read_seq bigint NOT NULL
);

CREATE TABLE user_inbox_items (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    user_id uuid NOT NULL,
    seq bigint NOT NULL,
    unread boolean NOT NULL,
    done boolean NOT NULL
);

CREATE TABLE user_recent_searches (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    user_id uuid NOT NULL,
    signal text NOT NULL,
    datasource_uid text NOT NULL,
    language text NOT NULL,
    query text NOT NULL,
    question text DEFAULT ''::text NOT NULL,
    time_from timestamp with time zone,
    time_to timestamp with time zone,
    conversation_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT user_recent_searches_signal_check CHECK ((signal = ANY (ARRAY['logs'::text, 'traces'::text, 'metrics'::text]))),
    CONSTRAINT user_recent_searches_datasource_uid_check CHECK ((datasource_uid <> ''::text)),
    CONSTRAINT user_recent_searches_language_check CHECK ((language <> ''::text)),
    CONSTRAINT user_recent_searches_query_check CHECK ((query <> ''::text))
);

CREATE TABLE dashboard_views (
    user_id uuid NOT NULL,
    dashboard_id uuid NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    day date DEFAULT ((now() AT TIME ZONE 'utc'::text))::date NOT NULL,
    views integer DEFAULT 1 NOT NULL,
    last_viewed_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE dashboards (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    title text NOT NULL,
    tags text[] DEFAULT '{}'::text[] NOT NULL,
    latest_version integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    created_by_email text,
    created_origin text,
    created_origin_client text,
    created_via text NOT NULL,
    folder_id uuid DEFAULT general_folder_id() NOT NULL,
    created_run_id uuid,
    copied_restricted_answer boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    last_viewed_at timestamp with time zone,
    health_version integer,
    health_checked_at timestamp with time zone,
    health_skipped text DEFAULT ''::text NOT NULL,
    health_issues jsonb DEFAULT '[]'::jsonb NOT NULL,
    import jsonb,
    deleted_at timestamp with time zone,
    deleted_by_kind text,
    deleted_by_id uuid,
    deleted_by_name text,
    CONSTRAINT dashboards_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT dashboards_deleted_check CHECK ((((deleted_at IS NULL) = (deleted_by_kind IS NULL)) AND ((deleted_by_kind IS NULL) = (deleted_by_id IS NULL)) AND ((deleted_by_kind IS NULL) = (deleted_by_name IS NULL)) AND ((deleted_by_kind IS NULL) OR (deleted_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))))),
    CONSTRAINT dashboards_created_origin_check CHECK ((created_origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT dashboards_created_via_check CHECK ((created_via = ANY (ARRAY['direct'::text, 'agent'::text, 'starter'::text]))),
    CONSTRAINT dashboards_description_check CHECK ((length(description) <= 2000)),
    CONSTRAINT dashboards_health_check CHECK ((((health_version IS NULL) = (health_checked_at IS NULL)) AND (jsonb_typeof(health_issues) = 'array'::text))),
    CONSTRAINT dashboards_latest_version_check CHECK ((latest_version >= 1)),
    CONSTRAINT dashboards_title_check CHECK (((length(title) >= 1) AND (length(title) <= 200)))
);

CREATE VIEW live_dashboards WITH (security_invoker = true) AS
SELECT * FROM dashboards WHERE deleted_at IS NULL;

CREATE TABLE folders (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    title text NOT NULL,
    general boolean DEFAULT false NOT NULL,
    created_by_kind text,
    created_by_id uuid,
    created_by_name text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    personal boolean DEFAULT false NOT NULL,
    owner_id uuid,
    admins_only boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT folders_admins_only_check CHECK ((NOT (admins_only AND (general OR personal)))),
    CONSTRAINT folders_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT folders_kind_check CHECK ((NOT (personal AND general))),
    CONSTRAINT folders_owner_check CHECK (((owner_id IS NOT NULL) = personal)),
    CONSTRAINT folders_title_check CHECK (((char_length(title) >= 1) AND (char_length(title) <= 100) AND (title = btrim(title))))
);

CREATE VIEW dashboard_health_status AS
SELECT d.id, d.title, d.created_at, d.folder_id,
  f.title AS folder_title, f.general AS folder_general, f.personal AS folder_personal,
  d.health_version AS checked_version, d.health_checked_at AS checked_at, d.health_skipped AS skipped,
  d.health_issues AS issues,
  (d.health_version >= d.latest_version AND d.health_issues @> '[{"kind":"query_failed"}]'::jsonb)::boolean AS query_failed,
  (d.health_version >= d.latest_version AND d.health_issues @> '[{"kind":"no_data"}]'::jsonb)::boolean AS no_data,
  (d.health_version >= d.latest_version AND d.health_issues @> '[{"kind":"variable_failed"}]'::jsonb)::boolean AS variable_failed,
  d.last_viewed_at,
  EXISTS (
    SELECT 1 FROM dashboards o
    WHERE o.workspace_id = current_setting('observebase.workspace_id')::uuid AND o.folder_id = d.folder_id AND o.id <> d.id AND lower(o.title) = lower(d.title) AND o.deleted_at IS NULL
  ) AS duplicate_title,
  coalesce(d.health_version < d.latest_version, false) AS outdated,
  (d.health_issues @> '[{"kind":"query_failed"}]'::jsonb
    OR d.health_issues @> '[{"kind":"no_data"}]'::jsonb
    OR d.health_issues @> '[{"kind":"variable_failed"}]'::jsonb)::boolean AS old_check_problems
FROM dashboards d
JOIN folders f ON f.id = d.folder_id AND f.workspace_id = current_setting('observebase.workspace_id')::uuid
WHERE d.workspace_id = current_setting('observebase.workspace_id')::uuid AND d.deleted_at IS NULL;

CREATE TABLE dashboard_versions (
    dashboard_id uuid NOT NULL,
    version integer NOT NULL,
    parent_version integer,
    restored_from integer,
    spec jsonb NOT NULL,
    summary text NOT NULL,
    author_kind text NOT NULL,
    author_id uuid NOT NULL,
    author_name text NOT NULL,
    author_email text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    origin text,
    origin_client text,
    datasource_uids text[] GENERATED ALWAYS AS (observespec_datasource_uids(spec)) STORED NOT NULL,
    unverified jsonb,
    merged_proposal_id uuid,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    run_id uuid,
    CONSTRAINT dashboard_versions_author_kind_check CHECK ((author_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT dashboard_versions_check CHECK ((((version = 1) AND (parent_version IS NULL)) OR (parent_version = (version - 1)))),
    CONSTRAINT dashboard_versions_check1 CHECK (((restored_from IS NULL) OR (restored_from < version))),
    CONSTRAINT dashboard_versions_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT dashboard_versions_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT dashboard_versions_spec_check CHECK ((jsonb_typeof(spec) = 'object'::text)),
    CONSTRAINT dashboard_versions_summary_check CHECK (((length(summary) >= 1) AND (length(summary) <= 500))),
    CONSTRAINT dashboard_versions_unverified_check CHECK (((unverified IS NULL) OR (jsonb_typeof(unverified) = 'object'::text))),
    CONSTRAINT dashboard_versions_version_check CHECK ((version >= 1))
);

CREATE TABLE datasources (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    uid text NOT NULL,
    type text NOT NULL,
    name text NOT NULL,
    config jsonb NOT NULL,
    secrets bytea,
    secret_names text[] DEFAULT '{}'::text[] NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    audience text DEFAULT 'everyone'::text NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    kind text DEFAULT 'query'::text NOT NULL,
    description text,
    provisioned boolean DEFAULT false NOT NULL,
    checked_at timestamp with time zone,
    check_ok boolean,
    check_message text,
    check_failure_kind text,
    private_granted boolean DEFAULT false NOT NULL,
    CONSTRAINT datasources_audience_check CHECK ((audience = ANY (ARRAY['everyone'::text, 'admins'::text]))),
    CONSTRAINT datasources_config_check CHECK ((jsonb_typeof(config) = 'object'::text)),
    CONSTRAINT datasources_kind_check CHECK ((kind = ANY (ARRAY['query'::text, 'import'::text, 'tools'::text]))),
    CONSTRAINT datasources_name_check CHECK (((length(name) >= 1) AND (length(name) <= 100))),
    CONSTRAINT datasources_secret_names_check CHECK (((secrets IS NULL) = (cardinality(secret_names) = 0))),
    CONSTRAINT datasources_secrets_check CHECK (((secrets IS NULL) OR ((octet_length(secrets) >= 1) AND (octet_length(secrets) <= 65536)))),
    CONSTRAINT datasources_uid_check CHECK ((uid ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$'::text)),
    CONSTRAINT datasources_type_check CHECK (type IN ('prometheus', 'clickhouse', 'loki', 'tempo', 'jaeger', 'elasticsearch', 'opensearch', 'grafana', 'mcp'))
);

CREATE TABLE draft_jobs (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    kind text NOT NULL,
    request jsonb NOT NULL,
    requested_by_kind text NOT NULL,
    requested_by_id uuid NOT NULL,
    requested_by_name text NOT NULL,
    requested_role text NOT NULL,
    origin text,
    origin_client text,
    state text DEFAULT 'queued'::text NOT NULL,
    attempt integer DEFAULT 0 NOT NULL,
    claim_epoch integer DEFAULT 0 NOT NULL,
    lease_until timestamp with time zone,
    run_id uuid,
    result jsonb,
    failure_code text,
    failure_message text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT draft_jobs_kind_check CHECK (kind IN ('query', 'agent')),
    CONSTRAINT draft_jobs_requested_by_kind_check CHECK (requested_by_kind IN ('user', 'service_account')),
    CONSTRAINT draft_jobs_state_check CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'canceled')),
    CONSTRAINT draft_jobs_attempt_check CHECK (attempt >= 0),
    CONSTRAINT draft_jobs_lease_check CHECK ((state = 'running') = (lease_until IS NOT NULL)),
    CONSTRAINT draft_jobs_finished_check CHECK ((state IN ('queued', 'running')) = (finished_at IS NULL)),
    CONSTRAINT draft_jobs_result_check CHECK ((state = 'succeeded') = (result IS NOT NULL)),
    CONSTRAINT draft_jobs_failure_check CHECK ((state = 'failed') = (failure_code IS NOT NULL) AND (failure_code IS NULL) = (failure_message IS NULL))
);

CREATE TABLE draft_query_spend (
    principal_key text NOT NULL,
    window_start timestamp with time zone NOT NULL,
    calls integer NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT draft_query_spend_calls_check CHECK ((calls > 0))
);

CREATE TABLE folder_permissions (
    folder_id uuid NOT NULL,
    user_id uuid,
    group_name text,
    level text NOT NULL,
    created_by_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    team_id uuid,
    CONSTRAINT folder_permissions_group_name_check CHECK (((octet_length(group_name) >= 1) AND (octet_length(group_name) <= 256))),
    CONSTRAINT folder_permissions_level_check CHECK ((level = ANY (ARRAY['view'::text, 'comment'::text, 'edit'::text, 'admin'::text]))),
    CONSTRAINT folder_permissions_check CHECK (num_nonnulls(user_id, group_name, team_id) = 1)
);

CREATE TABLE grafana_syncs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    state text NOT NULL,
    request jsonb,
    started_by_kind text,
    started_by_id uuid,
    total integer DEFAULT 0 NOT NULL,
    done integer DEFAULT 0 NOT NULL,
    failed integer DEFAULT 0 NOT NULL,
    skipped integer DEFAULT 0 NOT NULL,
    error text,
    started_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    lease_id uuid,
    leased_by text,
    lease_until timestamp with time zone,
    lease_losses integer DEFAULT 0 NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    items jsonb DEFAULT '[]'::jsonb NOT NULL,
    datasource_id uuid NOT NULL,
    datasource_kind text DEFAULT 'import'::text NOT NULL,
    CONSTRAINT grafana_syncs_counts_check CHECK (((failed + skipped) <= done)),
    CONSTRAINT grafana_syncs_datasource_kind_check CHECK ((datasource_kind = 'import'::text)),
    CONSTRAINT grafana_syncs_done_check CHECK ((done >= 0)),
    CONSTRAINT grafana_syncs_error_check CHECK (((error IS NULL) OR (state = 'failed'::text))),
    CONSTRAINT grafana_syncs_failed_check CHECK ((failed >= 0)),
    CONSTRAINT grafana_syncs_finished_check CHECK (((state = 'running'::text) = (finished_at IS NULL))),
    CONSTRAINT grafana_syncs_lease_check CHECK ((((lease_id IS NULL) = (lease_until IS NULL)) AND ((lease_id IS NULL) = (leased_by IS NULL)))),
    CONSTRAINT grafana_syncs_lease_losses_check CHECK (((lease_losses >= 0) AND (lease_losses <= 2))),
    CONSTRAINT grafana_syncs_lease_state_check CHECK (((state = 'running'::text) OR (lease_id IS NULL))),
    CONSTRAINT grafana_syncs_request_check CHECK (((request IS NULL) OR (jsonb_typeof(request) = 'object'::text))),
    CONSTRAINT grafana_syncs_resumable_check CHECK (((state <> 'running'::text) OR ((request IS NOT NULL) AND (started_by_kind IS NOT NULL) AND (started_by_id IS NOT NULL)))),
    CONSTRAINT grafana_syncs_skipped_check CHECK ((skipped >= 0)),
    CONSTRAINT grafana_syncs_started_by_kind_check CHECK ((started_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT grafana_syncs_state_check CHECK ((state = ANY (ARRAY['running'::text, 'finished'::text, 'failed'::text, 'canceled'::text]))),
    CONSTRAINT grafana_syncs_total_check CHECK ((total >= 0))
);

CREATE TABLE instance (
    singleton boolean DEFAULT true NOT NULL,
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT instance_singleton_check CHECK (singleton)
);

CREATE TABLE jobs (
    name text NOT NULL,
    every_seconds integer NOT NULL,
    next_run_at timestamp with time zone NOT NULL,
    leased_by text DEFAULT ''::text NOT NULL,
    lease_until timestamp with time zone,
    last_started_at timestamp with time zone,
    last_finished_at timestamp with time zone,
    last_outcome text DEFAULT ''::text NOT NULL,
    last_error text DEFAULT ''::text NOT NULL,
    state jsonb DEFAULT '{}'::jsonb NOT NULL
);

CREATE TABLE login_states (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    kind text NOT NULL,
    state_hash bytea,
    client_id text,
    user_id uuid,
    redirect_uri text,
    code_challenge text,
    browser_hash bytea,
    code_hash bytea,
    data jsonb DEFAULT '{}'::jsonb NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT login_states_shape_check CHECK ((((kind = 'oidc'::text) AND (state_hash IS NOT NULL) AND (client_id IS NULL) AND (user_id IS NULL) AND (code_hash IS NULL)) OR ((kind = 'oauth'::text) AND (client_id IS NOT NULL) AND (state_hash IS NULL) AND (user_id IS NULL) AND (code_hash IS NULL)) OR ((kind = 'cli'::text) AND (user_id IS NOT NULL) AND (state_hash IS NULL) AND (client_id IS NULL)) OR ((kind = 'link'::text) AND (state_hash IS NOT NULL) AND (client_id IS NULL) AND (code_hash IS NULL))))
);

CREATE TABLE mcp_source_tools (
    name text NOT NULL,
    state text NOT NULL,
    refusal text,
    description text NOT NULL,
    input_schema jsonb NOT NULL,
    hash text NOT NULL,
    seen_description text,
    seen_input_schema jsonb,
    seen_hash text,
    approved_by uuid,
    approved_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    read_only boolean DEFAULT false NOT NULL,
    seen_read_only boolean,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    datasource_id uuid NOT NULL,
    datasource_kind text DEFAULT 'tools'::text NOT NULL,
    destructive boolean DEFAULT false NOT NULL,
    seen_destructive boolean,
    CONSTRAINT mcp_source_tools_approved_check CHECK (((state = ANY (ARRAY['approved'::text, 'changed'::text, 'gone'::text])) = (approved_at IS NOT NULL))),
    CONSTRAINT mcp_source_tools_datasource_kind_check CHECK ((datasource_kind = 'tools'::text)),
    CONSTRAINT mcp_source_tools_hash_check CHECK ((hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT mcp_source_tools_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
    CONSTRAINT mcp_source_tools_refusal_check CHECK (((state = 'refused'::text) = (refusal IS NOT NULL))),
    CONSTRAINT mcp_source_tools_schema_check CHECK ((jsonb_typeof(input_schema) = 'object'::text)),
    CONSTRAINT mcp_source_tools_seen_check CHECK (((state = 'changed'::text) = ((seen_hash IS NOT NULL) AND (seen_description IS NOT NULL) AND (seen_input_schema IS NOT NULL)))),
    CONSTRAINT mcp_source_tools_state_check CHECK ((state = ANY (ARRAY['offered'::text, 'approved'::text, 'changed'::text, 'gone'::text, 'refused'::text])))
);

CREATE TABLE message_reactions (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    message_id uuid NOT NULL,
    actor_kind text NOT NULL,
    actor_id uuid NOT NULL,
    actor_name text NOT NULL,
    emoji text NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL
);

CREATE TABLE model_providers (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    id uuid NOT NULL,
    uid text NOT NULL,
    kind text NOT NULL,
    label text NOT NULL,
    base_url text,
    key_ciphertext bytea,
    models text[] NOT NULL,
    default_effort text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    provisioned boolean DEFAULT false NOT NULL,
    listed_models jsonb DEFAULT '[]'::jsonb NOT NULL,
    listed_at timestamp with time zone,
    list_failure text,
    hidden_models text[] DEFAULT '{}'::text[] NOT NULL,
    private_granted boolean DEFAULT false NOT NULL,
    CONSTRAINT model_providers_compatible_url_check CHECK (((kind <> 'openai_compatible'::text) OR (base_url IS NOT NULL))),
    CONSTRAINT model_providers_kind_check CHECK ((kind = ANY (ARRAY['anthropic'::text, 'openai'::text, 'openai_compatible'::text])))
);

CREATE TABLE oauth_clients (
    id text DEFAULT (gen_random_uuid())::text NOT NULL,
    name text,
    redirect_uris text[] NOT NULL,
    registered_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT oauth_clients_id_check CHECK (((length(id) >= 1) AND (length(id) <= 255))),
    CONSTRAINT oauth_clients_name_check CHECK (((name IS NULL) OR ((char_length(name) >= 1) AND (char_length(name) <= 64)))),
    CONSTRAINT oauth_clients_redirect_uris_check CHECK (((cardinality(redirect_uris) >= 1) AND (cardinality(redirect_uris) <= 10)))
);

CREATE TABLE oauth_codes (
    code_hash bytea NOT NULL,
    client_id text NOT NULL,
    user_id uuid NOT NULL,
    redirect_uri text NOT NULL,
    code_challenge text NOT NULL,
    resource text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    used_at timestamp with time zone,
    grant_id uuid,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT oauth_codes_code_hash_check CHECK ((length(code_hash) = 32)),
    CONSTRAINT oauth_codes_used_check CHECK (((used_at IS NULL) = (grant_id IS NULL)))
);

CREATE TABLE oauth_tokens (
    token_hash bytea NOT NULL,
    grant_id uuid NOT NULL,
    kind text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    rotated_at timestamp with time zone,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT oauth_tokens_kind_check CHECK ((kind = ANY (ARRAY['access'::text, 'refresh'::text]))),
    CONSTRAINT oauth_tokens_rotated_check CHECK (((kind = 'refresh'::text) OR (rotated_at IS NULL))),
    CONSTRAINT oauth_tokens_token_hash_check CHECK ((length(token_hash) = 32))
);

CREATE TABLE observation_blocks (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    observation_id uuid NOT NULL,
    kind text NOT NULL,
    state text DEFAULT 'live'::text NOT NULL,
    "position" integer NOT NULL,
    width text DEFAULT 'full'::text NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    body jsonb NOT NULL,
    snapshot_id uuid,
    run_id uuid,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    height integer,
    agent_text boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT observation_blocks_body_check CHECK ((jsonb_typeof(body) = 'object'::text)),
    CONSTRAINT observation_blocks_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT observation_blocks_height_check CHECK (((height IS NULL) OR ((height >= 120) AND (height <= 960)))),
    CONSTRAINT observation_blocks_kind_check CHECK ((kind = ANY (ARRAY['text'::text, 'panel'::text, 'snapshot'::text, 'run'::text]))),
    CONSTRAINT observation_blocks_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT observation_blocks_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT observation_blocks_position_check CHECK (("position" >= 0)),
    CONSTRAINT observation_blocks_snapshot_check CHECK (((kind = 'snapshot'::text) = (snapshot_id IS NOT NULL))),
    CONSTRAINT observation_blocks_state_check CHECK ((state = ANY (ARRAY['live'::text, 'requested'::text]))),
    CONSTRAINT observation_blocks_version_check CHECK ((version >= 1)),
    CONSTRAINT observation_blocks_width_check CHECK ((width = ANY (ARRAY['third'::text, 'half'::text, 'two_thirds'::text, 'full'::text])))
);

CREATE TABLE observation_links (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    observation_id uuid NOT NULL,
    kind text NOT NULL,
    dashboard_id uuid NOT NULL,
    annotation_id uuid,
    block_id uuid,
    created_by_kind text,
    created_by_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT observation_links_created_by_kind_check CHECK (((created_by_kind IS NULL) OR (created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text])))),
    CONSTRAINT observation_links_shape_check CHECK ((((kind = 'pin'::text) AND (annotation_id IS NOT NULL) AND (block_id IS NULL) AND (created_by_kind IS NULL) AND (created_by_id IS NULL)) OR ((kind = 'link'::text) AND (annotation_id IS NULL) AND (created_by_kind IS NOT NULL) AND (created_by_id IS NOT NULL))))
);

CREATE TABLE observation_rcas (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    observation_id uuid NOT NULL,
    revision integer NOT NULL,
    title text NOT NULL,
    summary text,
    observation_state text NOT NULL,
    time_from timestamp with time zone,
    time_to timestamp with time zone,
    content jsonb NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    deleted_at timestamp with time zone,
    deleted_by_kind text,
    deleted_by_id uuid,
    deleted_by_name text,
    CONSTRAINT observation_rcas_content_check CHECK ((jsonb_typeof(content) = 'object'::text)),
    CONSTRAINT observation_rcas_deleted_check CHECK ((((deleted_at IS NULL) = (deleted_by_kind IS NULL)) AND ((deleted_by_kind IS NULL) = (deleted_by_id IS NULL)) AND ((deleted_by_kind IS NULL) = (deleted_by_name IS NULL)) AND ((deleted_by_kind IS NULL) OR (deleted_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))))),
    CONSTRAINT observation_rcas_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT observation_rcas_observation_state_check CHECK ((observation_state = ANY (ARRAY['open'::text, 'resolved'::text]))),
    CONSTRAINT observation_rcas_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT observation_rcas_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT observation_rcas_revision_check CHECK ((revision >= 1)),
    CONSTRAINT observation_rcas_summary_check CHECK (((summary IS NULL) OR ((char_length(summary) >= 1) AND (char_length(summary) <= 500)))),
    CONSTRAINT observation_rcas_title_check CHECK (((char_length(title) >= 1) AND (char_length(title) <= 200)))
);

CREATE VIEW live_observation_rcas WITH (security_invoker = true) AS
SELECT * FROM observation_rcas WHERE deleted_at IS NULL;

CREATE TABLE outbound_domains (
    domain text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by_id uuid,
    created_by_name text NOT NULL,
    for_connection boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT outbound_domains_domain_check CHECK (((domain = lower(domain)) AND (domain <> ''::text)))
);

CREATE TABLE presence (
    id text NOT NULL,
    kind text NOT NULL,
    version text DEFAULT ''::text NOT NULL,
    principal_kind text,
    principal_id uuid,
    client text DEFAULT ''::text NOT NULL,
    started_at timestamp with time zone DEFAULT now() NOT NULL,
    seen_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT presence_shape_check CHECK ((((kind = 'server'::text) AND (principal_kind IS NULL) AND (principal_id IS NULL)) OR ((kind = 'worker'::text) AND (principal_kind IS NOT NULL) AND (principal_kind = ANY (ARRAY['mcp'::text, 'service_account'::text])))))
);

CREATE TABLE proposal_revisions (
    proposal_id uuid NOT NULL,
    revision integer NOT NULL,
    base_version integer NOT NULL,
    spec jsonb NOT NULL,
    summary text NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    checked_panels integer,
    panels_with_data integer,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT proposal_revisions_query_check_check CHECK ((((checked_panels IS NULL) AND (panels_with_data IS NULL)) OR ((checked_panels >= 0) AND (panels_with_data >= 0) AND (panels_with_data <= checked_panels)))),
    CONSTRAINT proposal_revisions_revision_check CHECK ((revision >= 1)),
    CONSTRAINT proposal_revisions_spec_check CHECK ((jsonb_typeof(spec) = 'object'::text)),
    CONSTRAINT proposal_revisions_summary_check CHECK (((char_length(summary) >= 1) AND (char_length(summary) <= 500))),
    CONSTRAINT proposal_revisions_base_version_check CHECK (base_version >= 0)
);

CREATE TABLE proposals (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    dashboard_id uuid,
    state text DEFAULT 'open'::text NOT NULL,
    title text NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    author_kind text NOT NULL,
    author_id uuid NOT NULL,
    author_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    closed_at timestamp with time zone,
    closed_by_kind text,
    closed_by_id uuid,
    closed_by_name text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    close_reason text,
    awaits text DEFAULT 'editors'::text NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    subject_kind text DEFAULT 'dashboard'::text NOT NULL,
    knowledge_id uuid,
    CONSTRAINT proposals_author_kind_check CHECK ((author_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT proposals_awaits_check CHECK ((awaits = ANY (ARRAY['editors'::text, 'requester'::text]))),
    CONSTRAINT proposals_close_reason_check CHECK (((close_reason IS NULL) OR ((state = 'discarded'::text) AND ((char_length(close_reason) >= 1) AND (char_length(close_reason) <= 500))))),
    CONSTRAINT proposals_closed_by_kind_check CHECK ((closed_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT proposals_closed_check CHECK ((((state = 'open'::text) = (closed_at IS NULL)) AND ((state = 'open'::text) = (closed_by_kind IS NULL)) AND ((closed_by_kind IS NULL) = (closed_by_id IS NULL)) AND ((closed_by_kind IS NULL) = (closed_by_name IS NULL)))),
    CONSTRAINT proposals_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT proposals_origin_client_check CHECK (((origin_client IS NULL) OR ((origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT proposals_revision_check CHECK ((revision >= 1)),
    CONSTRAINT proposals_state_check CHECK ((state = ANY (ARRAY['open'::text, 'merged'::text, 'discarded'::text]))),
    CONSTRAINT proposals_title_check CHECK (((char_length(title) >= 1) AND (char_length(title) <= 200))),
    CONSTRAINT proposals_subject_check CHECK ((subject_kind = 'dashboard' AND dashboard_id IS NOT NULL AND knowledge_id IS NULL) OR (subject_kind = 'knowledge' AND dashboard_id IS NULL))
);

CREATE TABLE provisioned_files (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    path text NOT NULL,
    kind text NOT NULL,
    dashboard_id uuid,
    content_sha256 text,
    folder_title text,
    applied_by_id uuid,
    last_error text DEFAULT ''::text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public_links (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    dashboard_id uuid,
    token_hash bytea NOT NULL,
    display_prefix text NOT NULL,
    variables text NOT NULL,
    selections jsonb DEFAULT '{}'::jsonb NOT NULL,
    expires_at timestamp with time zone,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_viewed_at timestamp with time zone,
    rca_id uuid,
    label text DEFAULT ''::text NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT public_links_label_check CHECK ((char_length(label) <= 80)),
    CONSTRAINT public_links_subject_check CHECK ((num_nonnulls(dashboard_id, rca_id) = 1)),
    CONSTRAINT public_links_token_hash_check CHECK ((length(token_hash) = 32)),
    CONSTRAINT public_links_variables_check CHECK ((variables = ANY (ARRAY['frozen'::text, 'free'::text])))
);

CREATE TABLE query_terms (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    subject_kind text NOT NULL,
    dashboard_id uuid,
    observation_id uuid,
    subject_id uuid GENERATED ALWAYS AS (COALESCE(dashboard_id, observation_id)) STORED NOT NULL,
    version integer NOT NULL,
    extractor smallint NOT NULL,
    datasource_uids text[] NOT NULL,
    datasource_types text[] NOT NULL,
    metrics text[] NOT NULL,
    metric_prefixes text[] NOT NULL,
    selectors text[] NOT NULL,
    services text[] NOT NULL,
    tables text[] NOT NULL,
    data_panels integer NOT NULL,
    unparsed integer NOT NULL,
    truncated boolean NOT NULL,
    indexed_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT query_terms_subject_check CHECK ((((subject_kind = 'dashboard'::text) = (dashboard_id IS NOT NULL)) AND ((subject_kind = 'observation'::text) = (observation_id IS NOT NULL)))),
    CONSTRAINT query_terms_subject_kind_check CHECK ((subject_kind = ANY (ARRAY['dashboard'::text, 'observation'::text])))
);

CREATE TABLE runs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    conversation_id uuid,
    message_id uuid,
    kind text NOT NULL,
    intent text NOT NULL,
    title text,
    agent_id uuid,
    requested_by_kind text NOT NULL,
    requested_by_id uuid NOT NULL,
    requested_by_name text NOT NULL,
    origin text NOT NULL,
    state text DEFAULT 'queued'::text NOT NULL,
    failure_code text,
    dashboard_id uuid,
    applies_run_id uuid,
    continues_id uuid,
    read_restricted boolean DEFAULT false NOT NULL,
    model text,
    effort text,
    input jsonb DEFAULT '{}'::jsonb NOT NULL,
    session jsonb,
    push_config bytea,
    attempt integer DEFAULT 0 NOT NULL,
    claim_epoch integer DEFAULT 0 NOT NULL,
    lease_until timestamp with time zone,
    started_at timestamp with time zone,
    cancel_requested_at timestamp with time zone,
    conclude_requested_at timestamp with time zone,
    error text,
    usage jsonb,
    last_event_seq bigint DEFAULT 0 NOT NULL,
    rerun_of uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    last_output_seq integer DEFAULT 0 NOT NULL,
    thread_id uuid,
    agent_kind text,
    agent_name text,
    base_version integer,
    subject_observation_id uuid,
    observation_id uuid,
    result_version integer,
    committed_kind text,
    committed_version integer,
    committed_dashboard_id uuid,
    build_saved_at timestamp with time zone,
    check_failures integer DEFAULT 0 NOT NULL,
    canceled_by_kind text,
    canceled_by_id uuid,
    canceled_by_name text,
    thread_replied_at timestamp with time zone,
    thread_reply_abandoned_at timestamp with time zone,
    result_kind text GENERATED ALWAYS AS (
CASE
    WHEN (build_saved_at IS NOT NULL) THEN 'partial_version'::text
    WHEN (state <> 'succeeded'::text) THEN 'none'::text
    WHEN (committed_kind = 'finding'::text) THEN 'observation'::text
    WHEN (committed_version IS NOT NULL) THEN 'version'::text
    WHEN (intent = 'suggest'::text) THEN 'suggestion'::text
    WHEN (committed_kind = 'proposal'::text) THEN 'proposal'::text
    WHEN (committed_kind = 'draft'::text) THEN 'draft'::text
    ELSE 'none'::text
END) STORED NOT NULL,
    draft_carried_to uuid,
    parent_id uuid,
    CONSTRAINT runs_agent_name_check CHECK ((char_length(agent_name) <= 512)),
    CONSTRAINT runs_attempt_check CHECK (((attempt >= 0) AND (claim_epoch >= 0))),
    CONSTRAINT runs_canceled_by_check CHECK ((((canceled_by_kind IS NULL) = (canceled_by_id IS NULL)) AND ((canceled_by_kind IS NULL) = (canceled_by_name IS NULL)) AND ((canceled_by_kind IS NULL) OR (cancel_requested_at IS NOT NULL)) AND (char_length(canceled_by_kind) <= 32) AND (char_length(canceled_by_name) <= 512))),
    CONSTRAINT runs_canceling_check CHECK (((state <> 'canceling'::text) OR (cancel_requested_at IS NOT NULL))),
    CONSTRAINT runs_check_failures_check CHECK ((check_failures >= 0)),
    CONSTRAINT runs_committed_check CHECK ((((committed_version IS NULL) = (committed_dashboard_id IS NULL)) AND ((committed_kind IS NOT NULL) OR (committed_version IS NULL)))),
    CONSTRAINT runs_committed_kind_check CHECK ((committed_kind = ANY (ARRAY['finding'::text, 'version'::text, 'proposal'::text, 'draft'::text]))),
    CONSTRAINT runs_effort_check CHECK ((char_length(effort) <= 32)),
    CONSTRAINT runs_error_check CHECK ((char_length(error) <= 2000)),
    CONSTRAINT runs_failure_code_check CHECK ((failure_code ~ '^[a-z0-9_]{1,64}$'::text)),
    CONSTRAINT runs_intent_check CHECK ((intent = ANY (ARRAY['ask'::text, 'apply'::text, 'suggest'::text]))),
    CONSTRAINT runs_kind_check CHECK ((kind = ANY (ARRAY['ask'::text, 'investigate'::text, 'build'::text, 'revise'::text, 'search'::text, 'draft'::text]))),
    CONSTRAINT runs_model_check CHECK ((char_length(model) <= 256)),
    CONSTRAINT runs_origin_check CHECK ((origin = ANY (ARRAY['user'::text, 'mention'::text, 'agent'::text, 'system'::text, 'a2a'::text]))),
    CONSTRAINT runs_requested_by_check CHECK (((char_length(requested_by_kind) BETWEEN 1 AND 32) AND (char_length(requested_by_name) <= 512))),
    CONSTRAINT runs_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'running'::text, 'canceling'::text, 'input_required'::text, 'succeeded'::text, 'failed'::text, 'canceled'::text]))),
    CONSTRAINT runs_thread_reply_check CHECK ((((thread_replied_at IS NULL) AND (thread_reply_abandoned_at IS NULL)) OR (input ? 'thread_message_id'::text))),
    CONSTRAINT runs_thread_requires_conversation_check CHECK (((thread_id IS NULL) OR (conversation_id IS NOT NULL))),
    CONSTRAINT runs_title_check CHECK ((char_length(title) <= 120))
);

CREATE FUNCTION agent_run_wait(a agents) RETURNS interval
    LANGUAGE sql STABLE
    AS $$
  SELECT CASE
      WHEN a.kind = 'mcp' AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.id = a.grant_id AND oauth_grant_live(g)) THEN interval '10 minutes'
      WHEN a.kind = 'service_account' AND NOT EXISTS (SELECT 1 FROM service_accounts s WHERE s.id = a.service_account_id AND s.takes_runs) THEN interval '10 minutes'
      ELSE make_interval(hours => a.run_wait_hours) END
$$;

CREATE FUNCTION run_waits(r runs) RETURNS boolean
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT r.state = 'queued' AND r.cancel_requested_at IS NULL AND assignee_kind(r.agent_kind) <> 'builtin' $$;

CREATE FUNCTION run_waits_until(r runs) RETURNS timestamp with time zone
    LANGUAGE sql STABLE
    AS $$ SELECT greatest(r.created_at, r.lease_until) + agent_run_wait(a) FROM agents a WHERE a.id = r.agent_id AND run_waits(r) $$;

CREATE TABLE run_outputs (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    run_id uuid NOT NULL,
    seq integer NOT NULL,
    kind text NOT NULL,
    ref_kind text,
    ref_id uuid,
    ref_version integer,
    body jsonb DEFAULT '{}'::jsonb NOT NULL,
    placed_by_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT run_outputs_kind_check CHECK ((kind = ANY (ARRAY['version'::text, 'proposal'::text, 'block'::text, 'result'::text, 'placement'::text, 'draft'::text])))
);

CREATE TABLE run_drafts (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    run_id uuid NOT NULL,
    kind text NOT NULL,
    dashboard_id uuid,
    agent_id uuid,
    base_version integer,
    body jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT run_drafts_agent_check CHECK (((agent_id IS NULL) OR (kind = 'agent'::text))),
    CONSTRAINT run_drafts_body_check CHECK ((jsonb_typeof(body) = 'object'::text) AND
CASE kind
    WHEN 'build'::text THEN (body ? 'spec'::text)
    WHEN 'suggest'::text THEN ((body ? 'panel_id'::text) AND (body ? 'draft'::text))
    WHEN 'agent'::text THEN (body ? 'agent'::text)
    ELSE false
END),
    CONSTRAINT run_drafts_dashboard_check CHECK (((dashboard_id IS NULL) OR (kind = ANY (ARRAY['build'::text, 'suggest'::text])))),
    CONSTRAINT run_drafts_kind_check CHECK ((kind = ANY (ARRAY['build'::text, 'suggest'::text, 'agent'::text])))
);

CREATE TABLE run_events (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    run_id uuid NOT NULL,
    seq bigint NOT NULL,
    kind text NOT NULL,
    tool text,
    status text,
    data jsonb DEFAULT '{}'::jsonb NOT NULL,
    at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT run_events_data_check CHECK ((pg_column_size(data) <= 16384))
)
PARTITION BY RANGE (at);

CREATE TABLE users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    oidc_issuer text NOT NULL,
    oidc_subject text NOT NULL,
    email text NOT NULL,
    name text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_login_at timestamp with time zone DEFAULT now() NOT NULL,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    groups text[] DEFAULT '{}'::text[] NOT NULL,
    threads_seen_since timestamp with time zone DEFAULT now() NOT NULL,
    deactivated_at timestamp with time zone,
    deactivated_by_id uuid,
    deactivated_by_name text,
    first_user boolean DEFAULT false NOT NULL,
    install_admin_source text,
    CONSTRAINT users_install_admin_source_check CHECK ((install_admin_source = ANY (ARRAY['admin_emails'::text, 'first_user'::text, 'manual'::text])))
);

CREATE TABLE run_texts (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    run_id uuid NOT NULL,
    claim_epoch integer NOT NULL,
    ends_at bigint NOT NULL,
    text text STORAGE MAIN NOT NULL,
    CONSTRAINT run_texts_text_check CHECK (char_length(text) <= 2000 AND char_length(text) <= ends_at)
) WITH (fillfactor = 50);

CREATE TABLE run_tokens (
    token_hash bytea NOT NULL,
    attempt integer NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    claim_epoch integer NOT NULL,
    time_limited boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    run_id uuid,
    CONSTRAINT run_tokens_attempt_check CHECK ((attempt >= 1)),
    CONSTRAINT run_tokens_token_hash_check CHECK ((length(token_hash) = 32))
);

CREATE TABLE saved_prompts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    owner_id uuid NOT NULL,
    name text NOT NULL,
    body text NOT NULL,
    shared boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT saved_prompts_body_check CHECK (((char_length(body) >= 1) AND (char_length(body) <= 4000))),
    CONSTRAINT saved_prompts_name_check CHECK (((char_length(name) >= 1) AND (char_length(name) <= 64)))
);

CREATE TABLE saved_searches (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    kind text NOT NULL,
    title text NOT NULL,
    datasource_uid text NOT NULL,
    query text,
    filters jsonb DEFAULT '{}'::jsonb NOT NULL,
    time_from text NOT NULL,
    time_to text NOT NULL,
    folder_id uuid NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT saved_searches_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT saved_searches_datasource_uid_check CHECK ((datasource_uid ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$'::text)),
    CONSTRAINT saved_searches_filters_check CHECK ((jsonb_typeof(filters) = 'object'::text)),
    CONSTRAINT saved_searches_kind_check CHECK ((kind = ANY (ARRAY['logs'::text, 'traces'::text, 'metrics'::text]))),
    CONSTRAINT saved_searches_logs_query_check CHECK (((kind <> 'logs'::text) OR (query IS NOT NULL))),
    CONSTRAINT saved_searches_metrics_query_check CHECK (((kind <> 'metrics'::text) OR (query IS NOT NULL))),
    CONSTRAINT saved_searches_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT saved_searches_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT saved_searches_query_check CHECK (((char_length(query) >= 1) AND (char_length(query) <= 8000))),
    CONSTRAINT saved_searches_time_from_check CHECK (((char_length(time_from) >= 1) AND (char_length(time_from) <= 64))),
    CONSTRAINT saved_searches_time_to_check CHECK (((char_length(time_to) >= 1) AND (char_length(time_to) <= 64))),
    CONSTRAINT saved_searches_title_check CHECK (((char_length(title) >= 1) AND (char_length(title) <= 120)))
);

CREATE TABLE service_account_keys (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    service_account_id uuid NOT NULL,
    name text NOT NULL,
    display_prefix text NOT NULL,
    token_hash bytea NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone,
    last_used_at timestamp with time zone,
    revoked_at timestamp with time zone,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT service_account_keys_name_check CHECK (((length(name) >= 1) AND (length(name) <= 64))),
    CONSTRAINT service_account_keys_token_hash_check CHECK ((length(token_hash) = 32))
);

CREATE TABLE service_accounts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    role text DEFAULT 'editor'::text NOT NULL,
    provisioned boolean DEFAULT false NOT NULL,
    takes_runs boolean DEFAULT false NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    takes_a2a_tasks boolean DEFAULT false NOT NULL,
    CONSTRAINT service_accounts_description_check CHECK ((length(description) <= 256)),
    CONSTRAINT service_accounts_name_check CHECK ((name ~ '^[a-z0-9][a-z0-9-]{0,62}$'::text)),
    CONSTRAINT service_accounts_role_check CHECK ((role = ANY (ARRAY['superuser'::text, 'admin'::text, 'editor'::text, 'commenter'::text, 'viewer'::text])))
);

CREATE TABLE sessions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    token_hash bytea NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    kind text DEFAULT 'browser'::text NOT NULL,
    label text,
    from_link boolean DEFAULT false NOT NULL,
    cli_access text,
    CONSTRAINT sessions_cli_access_check CHECK (((cli_access IS NULL) OR ((kind = 'cli'::text) AND (cli_access = ANY (ARRAY['read'::text, 'write'::text]))))),
    CONSTRAINT sessions_kind_check CHECK ((kind = ANY (ARRAY['browser'::text, 'cli'::text]))),
    CONSTRAINT sessions_label_check CHECK (((label IS NULL) OR ((length(label) >= 1) AND (length(label) <= 256)))),
    CONSTRAINT sessions_token_hash_check CHECK ((length(token_hash) = 32))
);

CREATE TABLE snapshots (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    observation_id uuid NOT NULL,
    panel jsonb NOT NULL,
    query jsonb NOT NULL,
    frames jsonb NOT NULL,
    user_scoped boolean DEFAULT false NOT NULL,
    time_from timestamp with time zone NOT NULL,
    time_to timestamp with time zone NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    datasource_uids text[] DEFAULT '{}'::text[] NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT snapshots_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT snapshots_frames_check CHECK ((jsonb_typeof(frames) = 'object'::text)),
    CONSTRAINT snapshots_origin_check CHECK ((origin = ANY (ARRAY['web'::text, 'cli'::text, 'mcp'::text, 'api'::text]))),
    CONSTRAINT snapshots_origin_client_check CHECK (((origin_client IS NULL) OR ((origin IS NOT NULL) AND (origin = 'mcp'::text) AND ((length(origin_client) >= 1) AND (length(origin_client) <= 64))))),
    CONSTRAINT snapshots_panel_check CHECK ((jsonb_typeof(panel) = 'object'::text)),
    CONSTRAINT snapshots_query_check CHECK ((jsonb_typeof(query) = 'array'::text)),
    CONSTRAINT snapshots_size_check CHECK ((pg_column_size(frames) <= 2097152)),
    CONSTRAINT snapshots_time_check CHECK ((time_from < time_to))
);

CREATE TABLE team_members (
    team_id uuid NOT NULL,
    user_id uuid NOT NULL,
    added_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL
);

CREATE TABLE teams (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    created_by_name text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT teams_name_check CHECK (((char_length(name) >= 1) AND (char_length(name) <= 100)))
);

CREATE TABLE user_preferences (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    user_id uuid NOT NULL,
    time_zone text,
    model text,
    effort text,
    CONSTRAINT user_preferences_time_zone_check CHECK (time_zone <> ''),
    CONSTRAINT user_preferences_model_check CHECK (model <> ''),
    CONSTRAINT user_preferences_effort_check CHECK (effort IS NULL OR (effort <> '' AND model IS NOT NULL))
);

CREATE TABLE webhook_deliveries (
    id bigint NOT NULL,
    webhook_id uuid NOT NULL,
    delivery_id text NOT NULL,
    event_type text NOT NULL,
    activity_seq bigint,
    attempted_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    duration_ms integer NOT NULL,
    status_code integer,
    outcome text NOT NULL,
    error_code text,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT webhook_deliveries_duration_check CHECK ((duration_ms >= 0)),
    CONSTRAINT webhook_deliveries_error_check CHECK ((error_code = ANY (ARRAY['status'::text, 'unreachable'::text, 'blocked_address'::text, 'domain_not_allowed'::text, 'too_large'::text, 'skipped_by_admin'::text, 'expired'::text]))),
    CONSTRAINT webhook_deliveries_error_presence_check CHECK (((outcome = 'delivered'::text) = (error_code IS NULL))),
    CONSTRAINT webhook_deliveries_outcome_check CHECK ((outcome = ANY (ARRAY['delivered'::text, 'failed'::text, 'skipped'::text]))),
    CONSTRAINT webhook_deliveries_status_check CHECK (((status_code >= 100) AND (status_code <= 599))),
    CONSTRAINT webhook_deliveries_test_check CHECK (((event_type = 'webhook.test'::text) = (activity_seq IS NULL)))
);

ALTER TABLE webhook_deliveries ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME webhook_deliveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE webhooks (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    url text NOT NULL,
    secret_ciphertext bytea NOT NULL,
    event_types text[] NOT NULL,
    owner_kind text NOT NULL,
    owner_id uuid NOT NULL,
    cursor_xid xid8 NOT NULL,
    cursor_seq bigint NOT NULL,
    consecutive_failures integer DEFAULT 0 NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    lease_id uuid,
    leased_by text,
    lease_until timestamp with time zone,
    disabled_at timestamp with time zone,
    disabled_reason text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    format text DEFAULT 'generic'::text NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    assigned_to text,
    allow_private boolean DEFAULT false NOT NULL,
    private_granted boolean DEFAULT false NOT NULL,
    CONSTRAINT webhooks_disabled_check CHECK (((disabled_at IS NULL) = (disabled_reason IS NULL))),
    CONSTRAINT webhooks_disabled_reason_check CHECK ((disabled_reason = ANY (ARRAY['manual'::text, 'gone'::text, 'failing'::text, 'owner'::text, 'secret_unreadable'::text]))),
    CONSTRAINT webhooks_event_types_check CHECK ((cardinality(event_types) >= 1)),
    CONSTRAINT webhooks_failures_check CHECK ((consecutive_failures >= 0)),
    CONSTRAINT webhooks_format_check CHECK ((format = ANY (ARRAY['generic'::text, 'slack'::text, 'teams'::text]))),
    CONSTRAINT webhooks_lease_check CHECK ((((lease_id IS NULL) = (lease_until IS NULL)) AND ((lease_id IS NULL) = (leased_by IS NULL)))),
    CONSTRAINT webhooks_name_check CHECK (((char_length(name) >= 1) AND (char_length(name) <= 100))),
    CONSTRAINT webhooks_owner_kind_check CHECK ((owner_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT webhooks_private_check CHECK (allow_private OR NOT private_granted),
    CONSTRAINT webhooks_url_check CHECK (octet_length(url) <= 2048 AND (url LIKE 'https://%' OR (allow_private AND url LIKE 'http://%')))
);

CREATE TABLE workspace_members (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    user_id uuid,
    role text NOT NULL,
    role_source text DEFAULT 'default'::text NOT NULL,
    role_group text,
    manual_role text,
    manual_role_by_id uuid,
    manual_role_by_name text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    state text DEFAULT 'active'::text NOT NULL,
    email text,
    invited_by_kind text,
    invited_by_id uuid,
    invited_by_name text,
    CONSTRAINT workspace_members_manual_role_check CHECK ((manual_role = ANY (ARRAY['admin'::text, 'editor'::text, 'commenter'::text, 'viewer'::text, 'auditor'::text]))),
    CONSTRAINT workspace_members_role_check CHECK ((role = ANY (ARRAY['admin'::text, 'editor'::text, 'commenter'::text, 'viewer'::text, 'auditor'::text]))),
    CONSTRAINT workspace_members_role_source_check CHECK ((role_source = ANY (ARRAY['admin_emails'::text, 'first_user'::text, 'group'::text, 'manual'::text, 'default'::text]))),
    CONSTRAINT workspace_members_state_user_check CHECK (((state = 'active'::text) = (user_id IS NOT NULL)))
);

CREATE TABLE workspace_secret_keys (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    version integer NOT NULL,
    sealed_key bytea NOT NULL,
    state text DEFAULT 'active'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    retired_at timestamp with time zone,
    CONSTRAINT workspace_secret_keys_retired_check CHECK (((state = 'retired'::text) = (retired_at IS NOT NULL))),
    CONSTRAINT workspace_secret_keys_state_check CHECK ((state = ANY (ARRAY['active'::text, 'retired'::text]))),
    CONSTRAINT workspace_secret_keys_version_check CHECK ((version > 0))
);

CREATE TABLE workspace_settings (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    key text NOT NULL,
    value text NOT NULL,
    source text DEFAULT 'workspace'::text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_settings_source_check CHECK ((source = ANY (ARRAY['environment'::text, 'workspace'::text])))
);

CREATE TABLE workspaces (
    id uuid NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    state text DEFAULT 'active'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    state_changed_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspaces_state_check CHECK ((state = ANY (ARRAY['active'::text, 'suspended'::text, 'deleting'::text])))
);

ALTER TABLE ONLY audit_events ALTER COLUMN seq SET DEFAULT nextval('audit_events_seq'::regclass);

CREATE INDEX access_requests_activity_idx ON access_requests USING btree (activity_seq);

CREATE INDEX access_requests_requester_idx ON access_requests USING btree (workspace_id, requester_kind, requester_id) WHERE (decision IS NULL);

CREATE INDEX access_requests_target_idx ON access_requests USING btree (workspace_id, target_kind, target_id, requester_kind, requester_id);

CREATE INDEX activity_created_idx ON activity USING btree (workspace_id, created_at);

CREATE INDEX activity_dashboard_idx ON activity USING btree (dashboard_id, xid, seq) WHERE (dashboard_id IS NOT NULL);

CREATE INDEX answers_ask_dashboard_idx ON answers USING btree (ask_dashboard_id) WHERE (ask_dashboard_id IS NOT NULL);

CREATE INDEX answers_dashboard_idx ON answers USING btree (dashboard_id) WHERE (dashboard_id IS NOT NULL);

CREATE INDEX answers_observation_idx ON answers USING btree (observation_id) WHERE (observation_id IS NOT NULL);

CREATE INDEX answers_root_cause_search_idx ON answers USING gin (answer_root_cause_search_vector(root_cause_component)) WHERE (root_cause_component IS NOT NULL);

CREATE INDEX answers_text_search_idx ON answers USING gin (answer_search_vector(root_cause_component, title, markdown)) WHERE (observation_id IS NOT NULL);

CREATE INDEX activity_finding_idx ON activity USING btree (finding_id) WHERE (finding_id IS NOT NULL);

CREATE INDEX activity_folder_idx ON activity USING btree (folder_id, xid, seq);

CREATE INDEX activity_inbox_idx ON activity USING btree (workspace_id, xid, seq) WHERE (type = ANY (ARRAY['proposal.opened'::text, 'observation.block_added'::text, 'observation.change_suggested'::text, 'thread.mentioned'::text, 'thread.replied'::text, 'run.failed'::text, 'run.succeeded'::text, 'proposal.merged'::text, 'proposal.discarded'::text, 'access_request.opened'::text, 'datasource_access.requested'::text, 'custom_agent.woke'::text, 'custom_agent.wake_refused'::text, 'custom_agent.found'::text, 'run.input_requested'::text]));

CREATE INDEX activity_observation_idx ON activity USING btree (observation_id) WHERE (observation_id IS NOT NULL);

CREATE INDEX activity_position_idx ON activity USING btree (workspace_id, xid, seq);

CREATE INDEX activity_saved_search_idx ON activity USING btree (saved_search_id) WHERE (saved_search_id IS NOT NULL);

CREATE INDEX agent_trigger_firings_agent_idx ON agent_trigger_firings USING btree (workspace_id, agent_id, fired_at DESC, id DESC);

CREATE INDEX agent_trigger_firings_message_idx ON agent_trigger_firings USING btree (message_id) WHERE (message_id IS NOT NULL);

CREATE INDEX agent_trigger_firings_trigger_idx ON agent_trigger_firings USING btree (workspace_id, trigger_id, fired_at DESC, id DESC);

CREATE INDEX agent_triggers_agent_idx ON agent_triggers USING btree (workspace_id, agent_id, created_at, id);

CREATE INDEX agent_triggers_due_idx ON agent_triggers USING btree (workspace_id, next_due_at) WHERE ((state = 'active'::text) AND (next_due_at IS NOT NULL));

CREATE INDEX agents_listing_idx ON agents USING btree (workspace_id, updated_at DESC, id DESC);

CREATE INDEX agents_observation_idx ON agents USING btree (observation_id) WHERE (observation_id IS NOT NULL);

CREATE INDEX annotations_dashboard_time_idx ON annotations USING btree (workspace_id, dashboard_id, time_from);

CREATE INDEX annotations_search_idx ON annotations USING gin (annotation_search_vector(text, tags));

CREATE INDEX annotations_tags_idx ON annotations USING gin (tags);

CREATE INDEX audit_events_action_idx ON ONLY audit_events USING btree (action, occurred_at DESC);

CREATE INDEX audit_events_actor_idx ON ONLY audit_events USING btree (actor_id, occurred_at DESC);

CREATE INDEX audit_events_position_idx ON ONLY audit_events USING btree (xid, seq);

CREATE INDEX audit_events_request_idx ON ONLY audit_events USING btree (request_id);

CREATE INDEX audit_events_run_idx ON ONLY audit_events USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX audit_events_search_idx ON ONLY audit_events USING gin (search);

CREATE INDEX audit_events_scope_idx ON ONLY audit_events USING btree (scope, occurred_at);

CREATE INDEX audit_events_workspace_idx ON ONLY audit_events USING btree (workspace_id, occurred_at DESC, id DESC);

CREATE INDEX audit_events_workspace_target_idx ON ONLY audit_events USING btree (workspace_id, target_kind, target_id, occurred_at DESC);

CREATE INDEX conversations_agent_idx ON conversations USING btree (agent_id) WHERE (agent_id IS NOT NULL);

CREATE INDEX conversations_dashboard_idx ON conversations USING btree (dashboard_id) WHERE (dashboard_id IS NOT NULL);

CREATE INDEX conversations_observation_idx ON conversations USING btree (observation_id) WHERE (observation_id IS NOT NULL);

CREATE INDEX conversations_owner_recent_idx ON conversations USING btree (workspace_id, owner_id, last_message_at DESC, id DESC) WHERE (owner_id IS NOT NULL);

CREATE INDEX conversations_proposal_idx ON conversations USING btree (proposal_id) WHERE (proposal_id IS NOT NULL);

CREATE INDEX conversations_responder_idx ON conversations USING btree (responder_id) WHERE (responder_id IS NOT NULL);

CREATE INDEX dashboard_versions_author_idx ON dashboard_versions USING btree (workspace_id, author_id) WHERE (version = 1);

CREATE INDEX dashboard_versions_datasource_uids_idx ON dashboard_versions USING gin (datasource_uids);

CREATE INDEX dashboard_versions_search_idx ON dashboard_versions USING gin (dashboard_search_vector(spec));

CREATE INDEX dashboard_views_day_idx ON dashboard_views USING btree (workspace_id, day) WHERE (day IS NOT NULL);

CREATE INDEX dashboard_views_user_idx ON dashboard_views USING btree (user_id);

CREATE INDEX dashboards_created_by_idx ON dashboards USING btree (workspace_id, created_by_id);

CREATE INDEX dashboards_deleted_idx ON dashboards USING btree (workspace_id, deleted_at, id) WHERE (deleted_at IS NOT NULL);

CREATE INDEX dashboards_folder_idx ON dashboards USING btree (folder_id);

CREATE INDEX dashboards_folder_title_idx ON dashboards USING btree (workspace_id, folder_id, lower(title));

CREATE INDEX dashboards_health_due_idx ON dashboards USING btree (workspace_id, health_checked_at NULLS FIRST, id);

CREATE INDEX dashboards_tags_idx ON dashboards USING gin (tags);

CREATE INDEX dashboards_updated_at_id_idx ON dashboards USING btree (workspace_id, updated_at DESC, id DESC);

CREATE INDEX folder_permissions_created_by_idx ON folder_permissions USING btree (created_by_id) WHERE (created_by_id IS NOT NULL);

CREATE INDEX folder_permissions_user_id_idx ON folder_permissions USING btree (user_id) WHERE (user_id IS NOT NULL);

CREATE INDEX folder_permissions_workspace_idx ON folder_permissions USING btree (workspace_id, folder_id);

CREATE INDEX folders_owner_user_idx ON folders USING btree (owner_id) WHERE (owner_id IS NOT NULL);

CREATE INDEX grafana_syncs_datasource_idx ON grafana_syncs USING btree (datasource_id, started_at DESC, id DESC);

CREATE INDEX login_states_client_idx ON login_states USING btree (client_id) WHERE (client_id IS NOT NULL);

CREATE INDEX login_states_expires_idx ON login_states USING btree (expires_at);

CREATE INDEX login_states_user_idx ON login_states USING btree (user_id) WHERE (user_id IS NOT NULL);

CREATE INDEX mcp_source_tools_workspace_idx ON mcp_source_tools USING btree (workspace_id, datasource_id);

CREATE INDEX message_reactions_message_idx ON message_reactions USING btree (workspace_id, message_id);

CREATE INDEX messages_agent_idx ON messages USING btree (agent_id) WHERE (agent_id IS NOT NULL);

CREATE INDEX messages_anchor_annotation_idx ON messages USING btree (((refs #>> '{anchor,annotation_id}'::text[]))) WHERE ((refs #>> '{anchor,annotation_id}'::text[]) IS NOT NULL);

CREATE INDEX messages_anchor_block_idx ON messages USING btree (((refs #>> '{anchor,block_id}'::text[]))) WHERE ((refs #>> '{anchor,block_id}'::text[]) IS NOT NULL);

CREATE INDEX messages_anchor_finding_idx ON messages USING btree (((refs #>> '{anchor,finding_id}'::text[]))) WHERE ((refs #>> '{anchor,finding_id}'::text[]) IS NOT NULL);

CREATE INDEX messages_conversation_created_idx ON messages USING btree (workspace_id, conversation_id, created_at);

CREATE INDEX messages_dashboard_idx ON messages USING btree (dashboard_id, dashboard_version) WHERE (dashboard_id IS NOT NULL);

CREATE INDEX messages_mentions_idx ON messages USING gin (((refs -> 'mentions'::text)) jsonb_path_ops);

CREATE INDEX messages_reply_to_idx ON messages USING btree (reply_to_id) WHERE (reply_to_id IS NOT NULL);

CREATE INDEX messages_resolved_run_idx ON messages USING btree (resolved_run_id) WHERE (resolved_run_id IS NOT NULL);

CREATE INDEX messages_run_idx ON messages USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX messages_search_idx ON messages USING gin (message_search_vector(body));

CREATE INDEX messages_thread_created_idx ON messages USING btree (thread_id, created_at, id) WHERE (thread_id IS NOT NULL);

CREATE INDEX messages_top_level_created_idx ON messages USING btree (conversation_id, created_at) WHERE ((thread_id IS NULL) AND (kind = ANY (ARRAY['message'::text, 'run'::text])));

CREATE INDEX messages_top_level_idx ON messages USING btree (workspace_id, conversation_id) WHERE ((thread_id IS NULL) AND (kind = 'message'::text));

CREATE INDEX oauth_clients_registered_idx ON oauth_clients USING btree (registered_at);

CREATE INDEX oauth_codes_client_idx ON oauth_codes USING btree (client_id);

CREATE INDEX oauth_codes_expires_idx ON oauth_codes USING btree (workspace_id, expires_at);

CREATE INDEX oauth_codes_grant_idx ON oauth_codes USING btree (workspace_id, grant_id);

CREATE INDEX oauth_codes_user_idx ON oauth_codes USING btree (user_id);

CREATE INDEX oauth_grants_client_idx ON oauth_grants USING btree (client_id);

CREATE INDEX oauth_grants_created_idx ON oauth_grants USING btree (workspace_id, created_at DESC, id DESC);

CREATE INDEX oauth_grants_revoked_by_idx ON oauth_grants USING btree (revoked_by) WHERE (revoked_by IS NOT NULL);

CREATE INDEX oauth_grants_user_idx ON oauth_grants USING btree (user_id, created_at DESC, id DESC);

CREATE INDEX oauth_tokens_expires_idx ON oauth_tokens USING btree (workspace_id, expires_at);

CREATE INDEX oauth_tokens_grant_idx ON oauth_tokens USING btree (grant_id);

CREATE INDEX observation_blocks_run_idx ON observation_blocks USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX observation_blocks_search_idx ON observation_blocks USING gin (observation_block_search_vector(body)) WHERE ((kind = 'text'::text) AND (state = 'live'::text));

CREATE INDEX observation_blocks_snapshot_idx ON observation_blocks USING btree (snapshot_id) WHERE (snapshot_id IS NOT NULL);

CREATE INDEX observation_links_annotation_idx ON observation_links USING btree (annotation_id) WHERE (annotation_id IS NOT NULL);

CREATE INDEX observation_links_block_idx ON observation_links USING btree (block_id) WHERE (block_id IS NOT NULL);

CREATE INDEX observation_links_dashboard_idx ON observation_links USING btree (dashboard_id);

CREATE INDEX observation_links_observation_idx ON observation_links USING btree (observation_id);

CREATE INDEX observation_rcas_deleted_idx ON observation_rcas USING btree (workspace_id, deleted_at, id) WHERE (deleted_at IS NOT NULL);

CREATE INDEX observation_rcas_run_idx ON observation_rcas USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX observations_deleted_idx ON observations USING btree (workspace_id, deleted_at, id) WHERE (deleted_at IS NOT NULL);

CREATE INDEX observations_folder_idx ON observations USING btree (folder_id, updated_at DESC, id DESC);

CREATE INDEX observations_run_idx ON observations USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX observations_search_idx ON observations USING gin (observation_search_vector(title, summary));

CREATE INDEX observations_updated_idx ON observations USING btree (workspace_id, updated_at DESC, id DESC);

CREATE INDEX outbound_domains_created_by_idx ON outbound_domains USING btree (created_by_id) WHERE (created_by_id IS NOT NULL);

CREATE INDEX user_bookmarks_list_idx ON user_bookmarks USING btree (workspace_id, user_id, kind);

CREATE INDEX user_bookmarks_user_idx ON user_bookmarks USING btree (user_id);

CREATE INDEX user_inbox_cursors_user_idx ON user_inbox_cursors USING btree (user_id);

CREATE INDEX user_inbox_items_seq_idx ON user_inbox_items USING btree (workspace_id, seq);

CREATE INDEX user_inbox_items_user_idx ON user_inbox_items USING btree (user_id);

CREATE INDEX user_recent_searches_user_idx ON user_recent_searches USING btree (user_id);

CREATE INDEX presence_seen_idx ON presence USING btree (kind, seen_at);

CREATE INDEX proposal_revisions_workspace_idx ON proposal_revisions USING btree (workspace_id, proposal_id);

CREATE INDEX proposals_dashboard_idx ON proposals USING btree (dashboard_id, created_at);

CREATE INDEX proposals_run_idx ON proposals USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX public_links_dashboard_id_idx ON public_links USING btree (dashboard_id);

CREATE INDEX public_links_rca_idx ON public_links USING btree (rca_id) WHERE (rca_id IS NOT NULL);

CREATE INDEX public_links_workspace_idx ON public_links USING btree (workspace_id, created_at DESC);

CREATE INDEX query_terms_dashboard_idx ON query_terms USING btree (dashboard_id) WHERE (dashboard_id IS NOT NULL);

CREATE INDEX query_terms_metrics ON query_terms USING gin (metrics);

CREATE INDEX query_terms_observation_idx ON query_terms USING btree (observation_id) WHERE (observation_id IS NOT NULL);

CREATE INDEX query_terms_prefixes ON query_terms USING gin (metric_prefixes);

CREATE INDEX query_terms_selectors ON query_terms USING gin (selectors);

CREATE INDEX query_terms_services ON query_terms USING gin (services);

CREATE INDEX run_events_workspace_idx ON run_events USING btree (workspace_id, at);

CREATE INDEX run_outputs_placed_by_idx ON run_outputs USING btree (placed_by_id) WHERE (placed_by_id IS NOT NULL);

CREATE INDEX run_outputs_ref_idx ON run_outputs USING btree (workspace_id, ref_kind, ref_id) WHERE (ref_id IS NOT NULL);

CREATE INDEX run_tokens_expires_idx ON run_tokens USING btree (workspace_id, expires_at);

CREATE INDEX run_tokens_run_idx ON run_tokens USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX runs_active_idx ON runs USING btree (workspace_id, created_at, id) WHERE (state = ANY (ARRAY['queued'::text, 'running'::text, 'canceling'::text]));

CREATE INDEX runs_agent_idx ON runs USING btree (agent_id) WHERE (agent_id IS NOT NULL);

CREATE INDEX runs_applies_run_idx ON runs USING btree (applies_run_id) WHERE (applies_run_id IS NOT NULL);

CREATE INDEX runs_claimable_idx ON runs USING btree (workspace_id, created_at, id) WHERE ((state = ANY (ARRAY['queued'::text, 'running'::text, 'canceling'::text])) AND (cancel_requested_at IS NULL));

CREATE INDEX runs_comment_idx ON runs USING btree (((input ->> 'comment_id'::text)), created_at DESC) WHERE (input ? 'comment_id'::text);

CREATE INDEX runs_conversation_idx ON runs USING btree (conversation_id, created_at, id) WHERE (conversation_id IS NOT NULL);

CREATE INDEX runs_dashboard_idx ON runs USING btree (dashboard_id, created_at DESC, id DESC) WHERE (dashboard_id IS NOT NULL);

CREATE INDEX runs_finished_idx ON runs USING btree (workspace_id, finished_at DESC, id) WHERE (finished_at IS NOT NULL);

CREATE INDEX runs_listed_idx ON runs USING btree (workspace_id, created_at DESC, id DESC) WHERE (intent <> 'suggest'::text);

CREATE INDEX runs_message_idx ON runs USING btree (message_id) WHERE (message_id IS NOT NULL);

CREATE INDEX runs_requester_idx ON runs USING btree (workspace_id, requested_by_id, created_at DESC, id DESC);

CREATE INDEX runs_rerun_of_idx ON runs USING btree (rerun_of) WHERE (rerun_of IS NOT NULL);

CREATE INDEX runs_started_idx ON runs USING btree (workspace_id, started_at) WHERE (started_at IS NOT NULL);

CREATE INDEX runs_observation_idx ON runs USING btree (observation_id) WHERE (observation_id IS NOT NULL);

CREATE INDEX runs_subject_observation_idx ON runs USING btree (subject_observation_id) WHERE (subject_observation_id IS NOT NULL);

CREATE INDEX runs_thread_idx ON runs USING btree (thread_id, created_at, id) WHERE (thread_id IS NOT NULL);

CREATE INDEX runs_thread_message_idx ON runs USING btree (((input ->> 'thread_message_id'::text))) WHERE (input ? 'thread_message_id'::text);

CREATE INDEX saved_prompts_owner_idx ON saved_prompts USING btree (owner_id);

CREATE INDEX saved_prompts_shared_idx ON saved_prompts USING btree (workspace_id) WHERE shared;

CREATE INDEX saved_searches_folder_idx ON saved_searches USING btree (folder_id, updated_at DESC, id DESC);

CREATE INDEX saved_searches_search_idx ON saved_searches USING gin (saved_search_search_vector(title, query, filters));

CREATE INDEX saved_searches_updated_idx ON saved_searches USING btree (workspace_id, updated_at DESC, id DESC);

CREATE INDEX service_account_keys_created_by_idx ON service_account_keys USING btree (created_by, workspace_id);

CREATE INDEX service_account_keys_service_account_id_idx ON service_account_keys USING btree (workspace_id, service_account_id);

CREATE INDEX service_accounts_created_by_idx ON service_accounts USING btree (created_by) WHERE (created_by IS NOT NULL);

CREATE INDEX sessions_expires_at_idx ON sessions USING btree (expires_at);

CREATE INDEX sessions_user_id_idx ON sessions USING btree (user_id);

CREATE INDEX sessions_user_kind_idx ON sessions USING btree (user_id, kind);

CREATE INDEX snapshots_observation_idx ON snapshots USING btree (observation_id);

CREATE INDEX snapshots_run_idx ON snapshots USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX team_members_user_idx ON team_members USING btree (user_id);

CREATE INDEX team_members_workspace_idx ON team_members USING btree (workspace_id, team_id);

CREATE INDEX users_created_idx ON users USING btree (created_at DESC, id DESC);

CREATE INDEX users_groups_idx ON users USING gin (groups);

CREATE INDEX webhook_deliveries_attempted_idx ON webhook_deliveries USING btree (workspace_id, attempted_at);

CREATE INDEX webhook_deliveries_webhook_idx ON webhook_deliveries USING btree (webhook_id, id DESC);

CREATE INDEX webhooks_due_idx ON webhooks USING btree (workspace_id, next_attempt_at) WHERE (disabled_at IS NULL);

CREATE INDEX workspace_members_invited_idx ON workspace_members USING btree (workspace_id, created_at DESC, id DESC) WHERE (state = 'invited'::text);

CREATE INDEX workspace_members_manual_role_by_idx ON workspace_members USING btree (manual_role_by_id) WHERE (manual_role_by_id IS NOT NULL);

CREATE INDEX workspace_members_user_idx ON workspace_members USING btree (user_id);

CREATE INDEX draft_jobs_unfinished_idx ON draft_jobs (workspace_id, created_at) WHERE state IN ('queued', 'running');

CREATE INDEX draft_jobs_finished_idx ON draft_jobs (workspace_id, finished_at) WHERE finished_at IS NOT NULL;

CREATE INDEX draft_jobs_run_idx ON draft_jobs (workspace_id, run_id) WHERE run_id IS NOT NULL;

CREATE INDEX user_preferences_user_idx ON user_preferences (user_id);

CREATE TRIGGER audit_events_append_only BEFORE DELETE OR UPDATE ON audit_events FOR EACH ROW EXECUTE FUNCTION audit_events_refuse_change();

CREATE TRIGGER audit_events_no_truncate BEFORE TRUNCATE ON audit_events FOR EACH STATEMENT EXECUTE FUNCTION audit_events_refuse_change();

CREATE TRIGGER dashboards_mark_runs_kept_by_it BEFORE DELETE ON dashboards FOR EACH ROW EXECUTE FUNCTION mark_runs_kept_by_deleted_subject();

CREATE TRIGGER observation_rcas_immutable BEFORE UPDATE ON observation_rcas FOR EACH ROW EXECUTE FUNCTION observation_rcas_immutable();

CREATE TRIGGER observations_mark_runs_kept_by_it BEFORE DELETE ON observations FOR EACH ROW EXECUTE FUNCTION mark_runs_kept_by_deleted_subject();

CREATE TRIGGER answers_delete_messages AFTER DELETE ON answers FOR EACH ROW EXECUTE FUNCTION delete_answer_messages();

CREATE TRIGGER runs_keep_copies BEFORE DELETE ON runs FOR EACH ROW EXECUTE FUNCTION keep_copies_of_deleted_run();

CREATE TRIGGER runs_unsaved_answers BEFORE DELETE ON runs FOR EACH ROW EXECUTE FUNCTION delete_unsaved_answers();

CREATE TRIGGER snapshots_immutable BEFORE UPDATE ON snapshots FOR EACH ROW EXECUTE FUNCTION snapshots_immutable();

CREATE TRIGGER users_personal_folder_contents BEFORE DELETE ON users FOR EACH ROW EXECUTE FUNCTION delete_personal_folder_contents();

CREATE TRIGGER workspace_members_personal_folder AFTER INSERT ON workspace_members FOR EACH ROW EXECUTE FUNCTION create_personal_folder();

CREATE TRIGGER workspace_members_personal_folder_on_accept AFTER UPDATE OF user_id ON workspace_members FOR EACH ROW WHEN (((old.user_id IS NULL) AND (new.user_id IS NOT NULL))) EXECUTE FUNCTION create_personal_folder();

CREATE TRIGGER runs_dashboard_id_insert AFTER INSERT ON runs FOR EACH ROW WHEN (NEW.dashboard_id IS NOT NULL) EXECUTE FUNCTION refuse_missing_parent('dashboards', 'dashboard_id');

CREATE TRIGGER runs_dashboard_id_update AFTER UPDATE ON runs FOR EACH ROW WHEN (NEW.dashboard_id IS NOT NULL AND NEW.dashboard_id IS DISTINCT FROM OLD.dashboard_id) EXECUTE FUNCTION refuse_missing_parent('dashboards', 'dashboard_id');

CREATE TRIGGER answers_dashboard_id_insert AFTER INSERT ON answers FOR EACH ROW WHEN (NEW.dashboard_id IS NOT NULL) EXECUTE FUNCTION refuse_missing_parent('dashboards', 'dashboard_id');

CREATE TRIGGER answers_dashboard_id_update AFTER UPDATE ON answers FOR EACH ROW WHEN (NEW.dashboard_id IS NOT NULL AND NEW.dashboard_id IS DISTINCT FROM OLD.dashboard_id) EXECUTE FUNCTION refuse_missing_parent('dashboards', 'dashboard_id');

CREATE TRIGGER answers_observation_id_insert AFTER INSERT ON answers FOR EACH ROW WHEN (NEW.observation_id IS NOT NULL) EXECUTE FUNCTION refuse_missing_parent('observations', 'observation_id');

CREATE TRIGGER answers_observation_id_update AFTER UPDATE ON answers FOR EACH ROW WHEN (NEW.observation_id IS NOT NULL AND NEW.observation_id IS DISTINCT FROM OLD.observation_id) EXECUTE FUNCTION refuse_missing_parent('observations', 'observation_id');

CREATE TRIGGER activity_folder_id_insert AFTER INSERT ON activity FOR EACH ROW WHEN (NEW.folder_id IS NOT NULL) EXECUTE FUNCTION refuse_missing_parent('folders', 'folder_id');

CREATE TRIGGER activity_folder_id_update AFTER UPDATE ON activity FOR EACH ROW WHEN (NEW.folder_id IS NOT NULL AND NEW.folder_id IS DISTINCT FROM OLD.folder_id) EXECUTE FUNCTION refuse_missing_parent('folders', 'folder_id');

CREATE TRIGGER messages_keep_prompt BEFORE DELETE ON messages FOR EACH ROW EXECUTE FUNCTION keep_prompt_of_deleted_message();

CREATE TRIGGER conversations_keep_runs BEFORE DELETE ON conversations FOR EACH ROW EXECUTE FUNCTION keep_runs_of_deleted_conversation();

CREATE TRIGGER dashboards_delete_answers_without_run BEFORE DELETE ON dashboards FOR EACH ROW EXECUTE FUNCTION delete_answers_without_run();

CREATE TRIGGER observations_delete_answers_without_run BEFORE DELETE ON observations FOR EACH ROW EXECUTE FUNCTION delete_answers_without_run();

CREATE TRIGGER agent_trigger_firings_trigger_id_insert AFTER INSERT ON agent_trigger_firings FOR EACH ROW EXECUTE FUNCTION refuse_missing_parent('agent_triggers', 'trigger_id');

CREATE TRIGGER runs_agent_id_insert AFTER INSERT ON runs FOR EACH ROW WHEN (NEW.agent_id IS NOT NULL) EXECUTE FUNCTION refuse_missing_agent('agent_id');

CREATE TRIGGER runs_agent_id_update AFTER UPDATE ON runs FOR EACH ROW WHEN (NEW.agent_id IS NOT NULL AND NEW.agent_id IS DISTINCT FROM OLD.agent_id) EXECUTE FUNCTION refuse_missing_agent('agent_id');

CREATE TRIGGER agent_trigger_firings_agent_id_insert AFTER INSERT ON agent_trigger_firings FOR EACH ROW EXECUTE FUNCTION refuse_missing_agent('agent_id');

CREATE TRIGGER custom_agent_versions_agent_id_insert AFTER INSERT ON custom_agent_versions FOR EACH ROW EXECUTE FUNCTION refuse_missing_agent('agent_id');

CREATE TRIGGER runs_delete_text AFTER UPDATE OF state ON runs FOR EACH ROW WHEN (OLD.state IN ('running', 'canceling') AND NEW.state NOT IN ('running', 'canceling')) EXECUTE FUNCTION delete_text_of_unheld_run();

ALTER TABLE ONLY access_requests
    ADD CONSTRAINT access_requests_pkey PRIMARY KEY (id);

ALTER TABLE ONLY activity
    ADD CONSTRAINT activity_pkey PRIMARY KEY (seq);

ALTER TABLE ONLY annotations
    ADD CONSTRAINT annotations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY audit_events
    ADD CONSTRAINT audit_events_pkey PRIMARY KEY (occurred_at, id);

ALTER TABLE ONLY dashboard_versions
    ADD CONSTRAINT dashboard_versions_pkey PRIMARY KEY (dashboard_id, version);

ALTER TABLE ONLY dashboards
    ADD CONSTRAINT dashboards_pkey PRIMARY KEY (id);

ALTER TABLE ONLY datasources
    ADD CONSTRAINT datasources_pkey PRIMARY KEY (id);

ALTER TABLE ONLY answers
    ADD CONSTRAINT answers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY folders
    ADD CONSTRAINT folders_pkey PRIMARY KEY (id);

ALTER TABLE ONLY grafana_syncs
    ADD CONSTRAINT grafana_syncs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY instance
    ADD CONSTRAINT instance_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY jobs
    ADD CONSTRAINT jobs_pkey PRIMARY KEY (name);

ALTER TABLE ONLY oauth_clients
    ADD CONSTRAINT oauth_clients_pkey PRIMARY KEY (id);

ALTER TABLE ONLY oauth_codes
    ADD CONSTRAINT oauth_codes_pkey PRIMARY KEY (code_hash);

ALTER TABLE ONLY oauth_grants
    ADD CONSTRAINT oauth_grants_pkey PRIMARY KEY (id);

ALTER TABLE ONLY oauth_tokens
    ADD CONSTRAINT oauth_tokens_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY observation_blocks
    ADD CONSTRAINT observation_blocks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY observation_blocks
    ADD CONSTRAINT observation_blocks_position_key UNIQUE (observation_id, "position") DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE ONLY observation_rcas
    ADD CONSTRAINT observation_rcas_pkey PRIMARY KEY (id);

ALTER TABLE ONLY observation_rcas
    ADD CONSTRAINT observation_rcas_revision_key UNIQUE (observation_id, revision);

ALTER TABLE ONLY observations
    ADD CONSTRAINT observations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY proposal_revisions
    ADD CONSTRAINT proposal_revisions_pkey PRIMARY KEY (proposal_id, revision);

ALTER TABLE ONLY proposals
    ADD CONSTRAINT proposals_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public_links
    ADD CONSTRAINT public_links_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public_links
    ADD CONSTRAINT public_links_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY run_tokens
    ADD CONSTRAINT run_tokens_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY saved_prompts
    ADD CONSTRAINT saved_prompts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY saved_searches
    ADD CONSTRAINT saved_searches_pkey PRIMARY KEY (id);

ALTER TABLE ONLY service_account_keys
    ADD CONSTRAINT service_account_keys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY service_account_keys
    ADD CONSTRAINT service_account_keys_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY service_accounts
    ADD CONSTRAINT service_accounts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sessions
    ADD CONSTRAINT sessions_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY snapshots
    ADD CONSTRAINT snapshots_pkey PRIMARY KEY (id);

ALTER TABLE ONLY team_members
    ADD CONSTRAINT team_members_pkey PRIMARY KEY (team_id, user_id);

ALTER TABLE ONLY teams
    ADD CONSTRAINT teams_pkey PRIMARY KEY (id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_oidc_issuer_oidc_subject_key UNIQUE (oidc_issuer, oidc_subject);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);

ALTER TABLE ONLY webhook_deliveries
    ADD CONSTRAINT webhook_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY webhooks
    ADD CONSTRAINT webhooks_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX audit_events_activity_key ON ONLY audit_events USING btree (activity_seq, occurred_at);

CREATE UNIQUE INDEX dashboard_versions_merged_proposal_key ON dashboard_versions USING btree (merged_proposal_id) WHERE (merged_proposal_id IS NOT NULL);

CREATE UNIQUE INDEX folder_permissions_group_idx ON folder_permissions USING btree (folder_id, group_name) WHERE (group_name IS NOT NULL);

CREATE UNIQUE INDEX folder_permissions_user_idx ON folder_permissions USING btree (folder_id, user_id) WHERE (user_id IS NOT NULL);

CREATE UNIQUE INDEX proposals_open_author_key ON proposals USING btree (dashboard_id, author_kind, author_id) WHERE ((state = 'open'::text) AND (run_id IS NULL));

CREATE UNIQUE INDEX proposals_open_run_key ON proposals USING btree (dashboard_id, run_id) WHERE ((state = 'open'::text) AND (run_id IS NOT NULL));

CREATE UNIQUE INDEX users_first_user_idx ON users USING btree (first_user) WHERE first_user;

ALTER TABLE ONLY workspaces
    ADD CONSTRAINT workspaces_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workspaces
    ADD CONSTRAINT workspaces_slug_key UNIQUE (slug);

CREATE UNIQUE INDEX saved_prompts_owner_name_key ON saved_prompts USING btree (workspace_id, owner_id, lower(name));

CREATE UNIQUE INDEX saved_prompts_shared_name_key ON saved_prompts USING btree (workspace_id, lower(name)) WHERE shared;

CREATE UNIQUE INDEX teams_name_idx ON teams USING btree (workspace_id, lower(name));

ALTER TABLE ONLY teams
    ADD CONSTRAINT teams_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY service_accounts
    ADD CONSTRAINT service_accounts_name_key UNIQUE (workspace_id, name);

ALTER TABLE ONLY service_accounts
    ADD CONSTRAINT service_accounts_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY datasources
    ADD CONSTRAINT datasources_uid_key UNIQUE (workspace_id, uid);

ALTER TABLE ONLY datasources
    ADD CONSTRAINT datasources_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY outbound_domains
    ADD CONSTRAINT outbound_domains_pkey PRIMARY KEY (workspace_id, domain);

ALTER TABLE ONLY draft_query_spend
    ADD CONSTRAINT draft_query_spend_pkey PRIMARY KEY (workspace_id, principal_key, window_start);

ALTER TABLE ONLY workspace_settings
    ADD CONSTRAINT workspace_settings_pkey PRIMARY KEY (workspace_id, key);

ALTER TABLE ONLY grafana_syncs
    ADD CONSTRAINT grafana_syncs_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY webhooks
    ADD CONSTRAINT webhooks_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_pkey PRIMARY KEY (id);

ALTER TABLE ONLY custom_agent_versions
    ADD CONSTRAINT custom_agent_versions_pkey PRIMARY KEY (agent_id, version);

ALTER TABLE ONLY folders
    ADD CONSTRAINT folders_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX folders_general_idx ON folders USING btree (workspace_id) WHERE general;

CREATE UNIQUE INDEX folders_owner_idx ON folders USING btree (workspace_id, owner_id) WHERE (owner_id IS NOT NULL);

CREATE UNIQUE INDEX folders_title_idx ON folders USING btree (workspace_id, lower(title)) WHERE (NOT personal);

CREATE UNIQUE INDEX query_terms_subject_key ON query_terms USING btree (workspace_id, subject_id);

ALTER TABLE ONLY dashboards
    ADD CONSTRAINT dashboards_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY observations
    ADD CONSTRAINT observations_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY observation_blocks
    ADD CONSTRAINT observation_blocks_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY observation_rcas
    ADD CONSTRAINT observation_rcas_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY snapshots
    ADD CONSTRAINT snapshots_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY annotations
    ADD CONSTRAINT annotations_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY agent_triggers
    ADD CONSTRAINT agent_triggers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agent_trigger_firings
    ADD CONSTRAINT agent_trigger_firings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY proposals
    ADD CONSTRAINT proposals_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY answers
    ADD CONSTRAINT answers_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY workspace_secret_keys
    ADD CONSTRAINT workspace_secret_keys_pkey PRIMARY KEY (workspace_id, version);

CREATE UNIQUE INDEX workspace_secret_keys_one_active ON workspace_secret_keys USING btree (workspace_id) WHERE (state = 'active'::text);

ALTER TABLE ONLY activity
    ADD CONSTRAINT activity_workspace_id_seq_key UNIQUE (workspace_id, seq);

ALTER TABLE ONLY model_providers
    ADD CONSTRAINT model_providers_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX model_providers_uid_key ON model_providers USING btree (workspace_id, uid);

CREATE UNIQUE INDEX model_providers_label_key ON model_providers USING btree (workspace_id, lower(label));

ALTER TABLE ONLY oauth_grants
    ADD CONSTRAINT oauth_grants_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX oauth_grants_live_idx ON oauth_grants USING btree (workspace_id, client_id, user_id) WHERE (revoked_at IS NULL);

ALTER TABLE ONLY dashboard_versions
    ADD CONSTRAINT dashboard_versions_workspace_id_dashboard_id_version_key UNIQUE (workspace_id, dashboard_id, version);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY agent_triggers
    ADD CONSTRAINT agent_triggers_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX agents_observer_key ON agents USING btree (workspace_id) WHERE (builtin AND (owner_id IS NULL));

CREATE UNIQUE INDEX agents_grant_key ON agents USING btree (workspace_id, grant_id) WHERE (grant_id IS NOT NULL);

CREATE UNIQUE INDEX agents_service_account_key ON agents USING btree (workspace_id, service_account_id) WHERE (service_account_id IS NOT NULL);

CREATE UNIQUE INDEX agents_name_key ON agents USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE UNIQUE INDEX dashboards_import_grafana_uid_key ON dashboards USING btree (workspace_id, ((import ->> 'grafana_uid'::text)));

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX conversations_shared_subject_key ON conversations USING btree (subject_kind, COALESCE(dashboard_id, observation_id, proposal_id, agent_id)) WHERE ((visibility = 'shared'::text) AND (COALESCE(dashboard_id, observation_id, proposal_id, agent_id) IS NOT NULL));

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_workspace_id_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_workspace_id_conversation_id_id_key UNIQUE (workspace_id, conversation_id, id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_client_key UNIQUE (workspace_id, author_kind, author_id, client_id);

CREATE UNIQUE INDEX messages_queued_key ON messages USING btree (conversation_id, thread_id) NULLS NOT DISTINCT WHERE (state = 'queued'::text);

CREATE UNIQUE INDEX messages_page_key ON messages USING btree (conversation_id) WHERE (kind = 'page'::text);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX runs_applies_run_key ON runs USING btree (applies_run_id) WHERE ((applies_run_id IS NOT NULL) AND (state = ANY (ARRAY['queued'::text, 'running'::text, 'canceling'::text, 'input_required'::text, 'succeeded'::text])));

CREATE UNIQUE INDEX runs_continues_key ON runs USING btree (continues_id) WHERE (continues_id IS NOT NULL);

ALTER TABLE ONLY run_events
    ADD CONSTRAINT run_events_pkey PRIMARY KEY (run_id, seq, at);

ALTER TABLE ONLY run_outputs
    ADD CONSTRAINT run_outputs_pkey PRIMARY KEY (run_id, seq);

ALTER TABLE ONLY run_drafts
    ADD CONSTRAINT run_drafts_pkey PRIMARY KEY (run_id);

CREATE UNIQUE INDEX answers_answer_id_key ON answers USING btree (answer_id);

CREATE UNIQUE INDEX answers_run_key ON answers USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX run_drafts_agent_idx ON run_drafts USING btree (agent_id) WHERE (agent_id IS NOT NULL);

CREATE INDEX run_drafts_dashboard_idx ON run_drafts USING btree (dashboard_id) WHERE (dashboard_id IS NOT NULL);

CREATE INDEX run_drafts_workspace_idx ON run_drafts USING btree (workspace_id, run_id);

CREATE INDEX custom_agent_versions_run_idx ON custom_agent_versions USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX custom_agent_versions_workspace_idx ON custom_agent_versions USING btree (workspace_id, agent_id);

ALTER TABLE ONLY message_reactions
    ADD CONSTRAINT message_reactions_pkey PRIMARY KEY (message_id, actor_kind, actor_id, emoji);

ALTER TABLE ONLY login_states
    ADD CONSTRAINT login_states_pkey PRIMARY KEY (id);

ALTER TABLE ONLY login_states
    ADD CONSTRAINT login_states_state_hash_key UNIQUE (state_hash);

ALTER TABLE ONLY login_states
    ADD CONSTRAINT login_states_code_hash_key UNIQUE (code_hash);

ALTER TABLE ONLY presence
    ADD CONSTRAINT presence_pkey PRIMARY KEY (id);

ALTER TABLE ONLY datasources
    ADD CONSTRAINT datasources_workspace_id_id_kind_key UNIQUE (workspace_id, id, kind);

CREATE UNIQUE INDEX grafana_syncs_datasource_running_idx ON grafana_syncs USING btree (datasource_id) WHERE (state = 'running'::text);

ALTER TABLE ONLY provisioned_files
    ADD CONSTRAINT provisioned_files_pkey PRIMARY KEY (workspace_id, path, kind);

CREATE UNIQUE INDEX provisioned_files_dashboard_key ON provisioned_files USING btree (workspace_id, dashboard_id, kind) WHERE (dashboard_id IS NOT NULL);

ALTER TABLE ONLY user_bookmarks
    ADD CONSTRAINT user_bookmarks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY user_inbox_cursors
    ADD CONSTRAINT user_inbox_cursors_pkey PRIMARY KEY (workspace_id, user_id);

ALTER TABLE ONLY user_inbox_items
    ADD CONSTRAINT user_inbox_items_pkey PRIMARY KEY (workspace_id, user_id, seq);

ALTER TABLE ONLY user_recent_searches
    ADD CONSTRAINT user_recent_searches_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX user_bookmarks_home_key ON user_bookmarks USING btree (workspace_id, user_id) WHERE (kind = 'home'::text);

ALTER TABLE ONLY observation_links
    ADD CONSTRAINT observation_links_pkey PRIMARY KEY (id);

ALTER TABLE ONLY observation_links
    ADD CONSTRAINT observation_links_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX observation_links_pin_key ON observation_links USING btree (observation_id, dashboard_id) WHERE (kind = 'pin'::text);

CREATE UNIQUE INDEX observation_links_observation_key ON observation_links USING btree (observation_id, created_by_kind, created_by_id) WHERE ((kind = 'link'::text) AND (block_id IS NULL));

CREATE UNIQUE INDEX observation_links_block_key ON observation_links USING btree (block_id, created_by_kind, created_by_id) WHERE ((kind = 'link'::text) AND (block_id IS NOT NULL));

ALTER TABLE ONLY access_requests
    ADD CONSTRAINT access_requests_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX access_requests_datasource_open_key ON access_requests USING btree (workspace_id, target_id, requester_id) WHERE ((target_kind = 'datasource'::text) AND (decision IS NULL));

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE UNIQUE INDEX workspace_members_invited_email_key ON workspace_members USING btree (workspace_id, lower(email)) WHERE (state = 'invited'::text);

CREATE UNIQUE INDEX user_bookmarks_dashboard_key ON user_bookmarks USING btree (dashboard_id, user_id, kind) WHERE (dashboard_id IS NOT NULL);

CREATE UNIQUE INDEX user_bookmarks_conversation_key ON user_bookmarks USING btree (conversation_id, user_id, kind) WHERE (conversation_id IS NOT NULL);

CREATE UNIQUE INDEX user_bookmarks_run_key ON user_bookmarks USING btree (run_id, user_id, kind) WHERE (run_id IS NOT NULL);

CREATE UNIQUE INDEX user_bookmarks_message_key ON user_bookmarks USING btree (message_id, user_id, kind) WHERE (message_id IS NOT NULL);

ALTER TABLE ONLY dashboard_views
    ADD CONSTRAINT dashboard_views_pkey PRIMARY KEY (dashboard_id, user_id, day);

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_workspace_id_user_id_key UNIQUE (workspace_id, user_id);

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mcp_source_tools
    ADD CONSTRAINT mcp_source_tools_pkey PRIMARY KEY (datasource_id, name);

CREATE UNIQUE INDEX runs_running_dashboard_key ON runs USING btree (workspace_id, dashboard_id) WHERE ((state = ANY (ARRAY['running'::text, 'canceling'::text])) AND (kind = ANY (ARRAY['revise'::text, 'build'::text])) AND (intent <> 'suggest'::text));

CREATE UNIQUE INDEX runs_successor_key ON runs USING btree (COALESCE(continues_id, rerun_of)) WHERE ((continues_id IS NOT NULL) OR ((rerun_of IS NOT NULL) AND (input ? 'retry'::text)));

CREATE UNIQUE INDEX dashboard_versions_run_id_key ON dashboard_versions USING btree (run_id);

CREATE INDEX user_recent_searches_conversation_idx ON user_recent_searches USING btree (conversation_id) WHERE (conversation_id IS NOT NULL);

CREATE UNIQUE INDEX user_recent_searches_key ON user_recent_searches USING btree (workspace_id, user_id, signal, datasource_uid, md5(query));

ALTER TABLE ONLY draft_jobs
    ADD CONSTRAINT draft_jobs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY run_texts
    ADD CONSTRAINT run_texts_pkey PRIMARY KEY (workspace_id, run_id);

ALTER TABLE ONLY user_preferences
    ADD CONSTRAINT user_preferences_pkey PRIMARY KEY (workspace_id, user_id);

ALTER TABLE ONLY draft_jobs
    ADD CONSTRAINT draft_jobs_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY draft_jobs
    ADD CONSTRAINT draft_jobs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_texts
    ADD CONSTRAINT run_texts_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY run_texts
    ADD CONSTRAINT run_texts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY user_preferences
    ADD CONSTRAINT user_preferences_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_preferences
    ADD CONSTRAINT user_preferences_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY access_requests
    ADD CONSTRAINT access_requests_activity_seq_fkey FOREIGN KEY (workspace_id, activity_seq) REFERENCES activity(workspace_id, seq) ON DELETE SET NULL (activity_seq);

ALTER TABLE ONLY access_requests
    ADD CONSTRAINT access_requests_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY access_requests
    ADD CONSTRAINT access_requests_datasource_id_fkey FOREIGN KEY (workspace_id, datasource_id, datasource_kind) REFERENCES datasources(workspace_id, id, kind) ON DELETE CASCADE;

ALTER TABLE ONLY access_requests
    ADD CONSTRAINT access_requests_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY access_requests
    ADD CONSTRAINT access_requests_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY activity
    ADD CONSTRAINT activity_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY agent_trigger_firings
    ADD CONSTRAINT agent_trigger_firings_message_id_fkey FOREIGN KEY (workspace_id, message_id) REFERENCES messages(workspace_id, id) ON DELETE SET NULL (message_id);

ALTER TABLE ONLY agent_trigger_firings
    ADD CONSTRAINT agent_trigger_firings_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY agent_triggers
    ADD CONSTRAINT agent_triggers_agent_id_fkey FOREIGN KEY (workspace_id, agent_id) REFERENCES agents(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_triggers
    ADD CONSTRAINT agent_triggers_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY custom_agent_versions
    ADD CONSTRAINT custom_agent_versions_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY custom_agent_versions
    ADD CONSTRAINT custom_agent_versions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_grant_id_fkey FOREIGN KEY (workspace_id, grant_id) REFERENCES oauth_grants(workspace_id, id) ON DELETE SET NULL (grant_id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE SET NULL (observation_id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_service_account_id_fkey FOREIGN KEY (workspace_id, service_account_id) REFERENCES service_accounts(workspace_id, id) ON DELETE SET NULL (service_account_id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY annotations
    ADD CONSTRAINT annotations_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY annotations
    ADD CONSTRAINT annotations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_agent_id_fkey FOREIGN KEY (workspace_id, agent_id) REFERENCES agents(workspace_id, id) ON DELETE SET NULL (agent_id);

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE SET NULL (dashboard_id);

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE SET NULL (observation_id);

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_proposal_id_fkey FOREIGN KEY (workspace_id, proposal_id) REFERENCES proposals(workspace_id, id) ON DELETE SET NULL (proposal_id);

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_responder_id_fkey FOREIGN KEY (workspace_id, responder_id) REFERENCES agents(workspace_id, id) ON DELETE SET NULL (responder_id);

ALTER TABLE ONLY conversations
    ADD CONSTRAINT conversations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY dashboard_versions
    ADD CONSTRAINT dashboard_versions_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY dashboard_versions
    ADD CONSTRAINT dashboard_versions_merged_proposal_id_fkey FOREIGN KEY (workspace_id, merged_proposal_id) REFERENCES proposals(workspace_id, id) ON DELETE SET NULL (merged_proposal_id);

ALTER TABLE ONLY dashboard_versions
    ADD CONSTRAINT dashboard_versions_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY dashboard_versions
    ADD CONSTRAINT dashboard_versions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY dashboard_views
    ADD CONSTRAINT dashboard_views_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY dashboard_views
    ADD CONSTRAINT dashboard_views_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY dashboard_views
    ADD CONSTRAINT dashboard_views_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY dashboards
    ADD CONSTRAINT dashboards_created_run_id_fkey FOREIGN KEY (workspace_id, created_run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (created_run_id);

ALTER TABLE ONLY dashboards
    ADD CONSTRAINT dashboards_folder_id_fkey FOREIGN KEY (workspace_id, folder_id) REFERENCES folders(workspace_id, id) ON DELETE RESTRICT;

ALTER TABLE ONLY dashboards
    ADD CONSTRAINT dashboards_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY datasources
    ADD CONSTRAINT datasources_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY draft_query_spend
    ADD CONSTRAINT draft_query_spend_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY answers
    ADD CONSTRAINT answers_ask_dashboard_id_fkey FOREIGN KEY (workspace_id, ask_dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE SET NULL (ask_dashboard_id);

ALTER TABLE ONLY answers
    ADD CONSTRAINT answers_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY answers
    ADD CONSTRAINT answers_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY folder_permissions
    ADD CONSTRAINT folder_permissions_created_by_id_fkey FOREIGN KEY (created_by_id) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY folder_permissions
    ADD CONSTRAINT folder_permissions_folder_id_fkey FOREIGN KEY (workspace_id, folder_id) REFERENCES folders(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY folder_permissions
    ADD CONSTRAINT folder_permissions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY folder_permissions
    ADD CONSTRAINT folder_permissions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY folders
    ADD CONSTRAINT folders_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY folders
    ADD CONSTRAINT folders_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY grafana_syncs
    ADD CONSTRAINT grafana_syncs_datasource_id_fkey FOREIGN KEY (workspace_id, datasource_id, datasource_kind) REFERENCES datasources(workspace_id, id, kind) ON DELETE CASCADE;

ALTER TABLE ONLY grafana_syncs
    ADD CONSTRAINT grafana_syncs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY login_states
    ADD CONSTRAINT login_states_client_id_fkey FOREIGN KEY (client_id) REFERENCES oauth_clients(id) ON DELETE CASCADE;

ALTER TABLE ONLY login_states
    ADD CONSTRAINT login_states_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_source_tools
    ADD CONSTRAINT mcp_source_tools_datasource_id_fkey FOREIGN KEY (workspace_id, datasource_id, datasource_kind) REFERENCES datasources(workspace_id, id, kind) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_source_tools
    ADD CONSTRAINT mcp_source_tools_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY message_reactions
    ADD CONSTRAINT message_reactions_message_id_fkey FOREIGN KEY (workspace_id, message_id) REFERENCES messages(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY message_reactions
    ADD CONSTRAINT message_reactions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_agent_id_fkey FOREIGN KEY (workspace_id, agent_id) REFERENCES agents(workspace_id, id) ON DELETE SET NULL (agent_id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_conversation_id_fkey FOREIGN KEY (workspace_id, conversation_id) REFERENCES conversations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_dashboard_version_fkey FOREIGN KEY (workspace_id, dashboard_id, dashboard_version) REFERENCES dashboard_versions(workspace_id, dashboard_id, version) ON DELETE CASCADE;

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_reply_to_id_fkey FOREIGN KEY (workspace_id, reply_to_id) REFERENCES messages(workspace_id, id) ON DELETE SET NULL (reply_to_id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_resolved_by_version_fkey FOREIGN KEY (workspace_id, dashboard_id, resolved_by_version) REFERENCES dashboard_versions(workspace_id, dashboard_id, version) ON DELETE SET NULL (resolved_by_version);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_resolved_run_id_fkey FOREIGN KEY (workspace_id, resolved_run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (resolved_run_id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_thread_id_fkey FOREIGN KEY (workspace_id, conversation_id, thread_id) REFERENCES messages(workspace_id, conversation_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY messages
    ADD CONSTRAINT messages_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY model_providers
    ADD CONSTRAINT model_providers_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY oauth_codes
    ADD CONSTRAINT oauth_codes_client_id_fkey FOREIGN KEY (client_id) REFERENCES oauth_clients(id) ON DELETE CASCADE;

ALTER TABLE ONLY oauth_codes
    ADD CONSTRAINT oauth_codes_grant_id_fkey FOREIGN KEY (workspace_id, grant_id) REFERENCES oauth_grants(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY oauth_codes
    ADD CONSTRAINT oauth_codes_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY oauth_codes
    ADD CONSTRAINT oauth_codes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY oauth_grants
    ADD CONSTRAINT oauth_grants_client_id_fkey FOREIGN KEY (client_id) REFERENCES oauth_clients(id) ON DELETE CASCADE;

ALTER TABLE ONLY oauth_grants
    ADD CONSTRAINT oauth_grants_revoked_by_fkey FOREIGN KEY (revoked_by) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY oauth_grants
    ADD CONSTRAINT oauth_grants_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY oauth_grants
    ADD CONSTRAINT oauth_grants_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY oauth_tokens
    ADD CONSTRAINT oauth_tokens_grant_id_fkey FOREIGN KEY (workspace_id, grant_id) REFERENCES oauth_grants(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY oauth_tokens
    ADD CONSTRAINT oauth_tokens_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY observation_blocks
    ADD CONSTRAINT observation_blocks_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY observation_blocks
    ADD CONSTRAINT observation_blocks_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY observation_blocks
    ADD CONSTRAINT observation_blocks_snapshot_id_fkey FOREIGN KEY (workspace_id, snapshot_id) REFERENCES snapshots(workspace_id, id);

ALTER TABLE ONLY observation_blocks
    ADD CONSTRAINT observation_blocks_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY observation_links
    ADD CONSTRAINT observation_links_annotation_id_fkey FOREIGN KEY (workspace_id, annotation_id) REFERENCES annotations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY observation_links
    ADD CONSTRAINT observation_links_block_id_fkey FOREIGN KEY (workspace_id, block_id) REFERENCES observation_blocks(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY observation_links
    ADD CONSTRAINT observation_links_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY observation_links
    ADD CONSTRAINT observation_links_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY observation_links
    ADD CONSTRAINT observation_links_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY observation_rcas
    ADD CONSTRAINT observation_rcas_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY observation_rcas
    ADD CONSTRAINT observation_rcas_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY observation_rcas
    ADD CONSTRAINT observation_rcas_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY observations
    ADD CONSTRAINT observations_folder_id_fkey FOREIGN KEY (workspace_id, folder_id) REFERENCES folders(workspace_id, id) ON DELETE RESTRICT;

ALTER TABLE ONLY observations
    ADD CONSTRAINT observations_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY observations
    ADD CONSTRAINT observations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY outbound_domains
    ADD CONSTRAINT outbound_domains_created_by_id_fkey FOREIGN KEY (created_by_id) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY outbound_domains
    ADD CONSTRAINT outbound_domains_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY user_bookmarks
    ADD CONSTRAINT user_bookmarks_conversation_id_fkey FOREIGN KEY (workspace_id, conversation_id) REFERENCES conversations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY user_bookmarks
    ADD CONSTRAINT user_bookmarks_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY user_bookmarks
    ADD CONSTRAINT user_bookmarks_message_id_fkey FOREIGN KEY (workspace_id, message_id) REFERENCES messages(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY user_bookmarks
    ADD CONSTRAINT user_bookmarks_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY user_bookmarks
    ADD CONSTRAINT user_bookmarks_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_bookmarks
    ADD CONSTRAINT user_bookmarks_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY user_inbox_cursors
    ADD CONSTRAINT user_inbox_cursors_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_inbox_cursors
    ADD CONSTRAINT user_inbox_cursors_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY user_inbox_items
    ADD CONSTRAINT user_inbox_items_seq_fkey FOREIGN KEY (workspace_id, seq) REFERENCES activity(workspace_id, seq) ON DELETE CASCADE;

ALTER TABLE ONLY user_inbox_items
    ADD CONSTRAINT user_inbox_items_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_inbox_items
    ADD CONSTRAINT user_inbox_items_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY user_recent_searches
    ADD CONSTRAINT user_recent_searches_conversation_id_fkey FOREIGN KEY (workspace_id, conversation_id) REFERENCES conversations(workspace_id, id) ON DELETE SET NULL (conversation_id);

ALTER TABLE ONLY user_recent_searches
    ADD CONSTRAINT user_recent_searches_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_recent_searches
    ADD CONSTRAINT user_recent_searches_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY proposal_revisions
    ADD CONSTRAINT proposal_revisions_proposal_id_fkey FOREIGN KEY (workspace_id, proposal_id) REFERENCES proposals(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY proposal_revisions
    ADD CONSTRAINT proposal_revisions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY proposals
    ADD CONSTRAINT proposals_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY proposals
    ADD CONSTRAINT proposals_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY proposals
    ADD CONSTRAINT proposals_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY provisioned_files
    ADD CONSTRAINT provisioned_files_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY provisioned_files
    ADD CONSTRAINT provisioned_files_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY public_links
    ADD CONSTRAINT public_links_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY public_links
    ADD CONSTRAINT public_links_rca_id_fkey FOREIGN KEY (workspace_id, rca_id) REFERENCES observation_rcas(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY public_links
    ADD CONSTRAINT public_links_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY query_terms
    ADD CONSTRAINT query_terms_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY query_terms
    ADD CONSTRAINT query_terms_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY query_terms
    ADD CONSTRAINT query_terms_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE run_events
    ADD CONSTRAINT run_events_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE run_events
    ADD CONSTRAINT run_events_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_outputs
    ADD CONSTRAINT run_outputs_placed_by_id_fkey FOREIGN KEY (placed_by_id) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY run_outputs
    ADD CONSTRAINT run_outputs_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY run_outputs
    ADD CONSTRAINT run_outputs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_drafts
    ADD CONSTRAINT run_drafts_agent_id_fkey FOREIGN KEY (workspace_id, agent_id) REFERENCES agents(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY run_drafts
    ADD CONSTRAINT run_drafts_dashboard_id_fkey FOREIGN KEY (workspace_id, dashboard_id) REFERENCES dashboards(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY run_drafts
    ADD CONSTRAINT run_drafts_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY run_drafts
    ADD CONSTRAINT run_drafts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_tokens
    ADD CONSTRAINT run_tokens_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY run_tokens
    ADD CONSTRAINT run_tokens_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_applies_run_id_fkey FOREIGN KEY (workspace_id, applies_run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (applies_run_id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_continues_id_fkey FOREIGN KEY (workspace_id, continues_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (continues_id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_conversation_id_fkey FOREIGN KEY (workspace_id, conversation_id) REFERENCES conversations(workspace_id, id) ON DELETE SET NULL (conversation_id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_message_id_fkey FOREIGN KEY (workspace_id, message_id) REFERENCES messages(workspace_id, id) ON DELETE SET NULL (message_id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE SET NULL (observation_id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_rerun_of_fkey FOREIGN KEY (workspace_id, rerun_of) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (rerun_of);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_subject_observation_id_fkey FOREIGN KEY (workspace_id, subject_observation_id) REFERENCES observations(workspace_id, id) ON DELETE SET NULL (subject_observation_id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_thread_id_fkey FOREIGN KEY (workspace_id, conversation_id, thread_id) REFERENCES messages(workspace_id, conversation_id, id) ON DELETE SET NULL (thread_id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY saved_prompts
    ADD CONSTRAINT saved_prompts_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY saved_prompts
    ADD CONSTRAINT saved_prompts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY saved_searches
    ADD CONSTRAINT saved_searches_folder_id_fkey FOREIGN KEY (workspace_id, folder_id) REFERENCES folders(workspace_id, id) ON DELETE RESTRICT;

ALTER TABLE ONLY saved_searches
    ADD CONSTRAINT saved_searches_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY service_account_keys
    ADD CONSTRAINT service_account_keys_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY service_account_keys
    ADD CONSTRAINT service_account_keys_service_account_id_fkey FOREIGN KEY (workspace_id, service_account_id) REFERENCES service_accounts(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY service_account_keys
    ADD CONSTRAINT service_account_keys_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY service_accounts
    ADD CONSTRAINT service_accounts_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY service_accounts
    ADD CONSTRAINT service_accounts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY sessions
    ADD CONSTRAINT sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY snapshots
    ADD CONSTRAINT snapshots_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY snapshots
    ADD CONSTRAINT snapshots_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id);

ALTER TABLE ONLY snapshots
    ADD CONSTRAINT snapshots_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY team_members
    ADD CONSTRAINT team_members_team_id_fkey FOREIGN KEY (workspace_id, team_id) REFERENCES teams(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY team_members
    ADD CONSTRAINT team_members_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY team_members
    ADD CONSTRAINT team_members_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY teams
    ADD CONSTRAINT teams_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_deactivated_by_id_fkey FOREIGN KEY (deactivated_by_id) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY webhook_deliveries
    ADD CONSTRAINT webhook_deliveries_webhook_id_fkey FOREIGN KEY (workspace_id, webhook_id) REFERENCES webhooks(workspace_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY webhook_deliveries
    ADD CONSTRAINT webhook_deliveries_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY webhooks
    ADD CONSTRAINT webhooks_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_manual_role_by_id_fkey FOREIGN KEY (manual_role_by_id) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_secret_keys
    ADD CONSTRAINT workspace_secret_keys_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_settings
    ADD CONSTRAINT workspace_settings_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE access_requests ENABLE ROW LEVEL SECURITY;

CREATE POLICY access_requests_workspace ON access_requests USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE activity ENABLE ROW LEVEL SECURITY;

CREATE POLICY activity_workspace ON activity USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE agent_trigger_firings ENABLE ROW LEVEL SECURITY;

CREATE POLICY agent_trigger_firings_workspace ON agent_trigger_firings USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE agent_triggers ENABLE ROW LEVEL SECURITY;

CREATE POLICY agent_triggers_workspace ON agent_triggers USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE custom_agent_versions ENABLE ROW LEVEL SECURITY;

CREATE POLICY custom_agent_versions_workspace ON custom_agent_versions USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE agents ENABLE ROW LEVEL SECURITY;

CREATE POLICY agents_workspace ON agents USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE annotations ENABLE ROW LEVEL SECURITY;

CREATE POLICY annotations_workspace ON annotations USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;

CREATE POLICY audit_events_install_insert ON audit_events FOR INSERT WITH CHECK (((scope = 'install'::text) AND (workspace_id IS NULL)));

CREATE POLICY audit_events_workspace ON audit_events USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE conversations ENABLE ROW LEVEL SECURITY;

CREATE POLICY conversations_workspace ON conversations USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE dashboard_versions ENABLE ROW LEVEL SECURITY;

CREATE POLICY dashboard_versions_workspace ON dashboard_versions USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE dashboard_views ENABLE ROW LEVEL SECURITY;

CREATE POLICY dashboard_views_workspace ON dashboard_views USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE dashboards ENABLE ROW LEVEL SECURITY;

CREATE POLICY dashboards_workspace ON dashboards USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE datasources ENABLE ROW LEVEL SECURITY;

CREATE POLICY datasources_workspace ON datasources USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE draft_jobs ENABLE ROW LEVEL SECURITY;

CREATE POLICY draft_jobs_workspace ON draft_jobs USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

ALTER TABLE draft_query_spend ENABLE ROW LEVEL SECURITY;

CREATE POLICY draft_query_spend_workspace ON draft_query_spend USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE answers ENABLE ROW LEVEL SECURITY;

CREATE POLICY answers_workspace ON answers USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE folder_permissions ENABLE ROW LEVEL SECURITY;

CREATE POLICY folder_permissions_workspace ON folder_permissions USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE folders ENABLE ROW LEVEL SECURITY;

CREATE POLICY folders_workspace ON folders USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE grafana_syncs ENABLE ROW LEVEL SECURITY;

CREATE POLICY grafana_syncs_workspace ON grafana_syncs USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE mcp_source_tools ENABLE ROW LEVEL SECURITY;

CREATE POLICY mcp_source_tools_workspace ON mcp_source_tools USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE message_reactions ENABLE ROW LEVEL SECURITY;

CREATE POLICY message_reactions_workspace ON message_reactions USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE messages ENABLE ROW LEVEL SECURITY;

CREATE POLICY messages_workspace ON messages USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE model_providers ENABLE ROW LEVEL SECURITY;

CREATE POLICY model_providers_workspace ON model_providers USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE oauth_codes ENABLE ROW LEVEL SECURITY;

CREATE POLICY oauth_codes_workspace ON oauth_codes USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE oauth_grants ENABLE ROW LEVEL SECURITY;

CREATE POLICY oauth_grants_workspace ON oauth_grants USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE oauth_tokens ENABLE ROW LEVEL SECURITY;

CREATE POLICY oauth_tokens_workspace ON oauth_tokens USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE observation_blocks ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_blocks_workspace ON observation_blocks USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE observation_links ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_links_workspace ON observation_links USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE observation_rcas ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_rcas_workspace ON observation_rcas USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE observations ENABLE ROW LEVEL SECURITY;

CREATE POLICY observations_workspace ON observations USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE outbound_domains ENABLE ROW LEVEL SECURITY;

CREATE POLICY outbound_domains_workspace ON outbound_domains USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE user_bookmarks ENABLE ROW LEVEL SECURITY;

CREATE POLICY user_bookmarks_workspace ON user_bookmarks USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE user_inbox_cursors ENABLE ROW LEVEL SECURITY;

CREATE POLICY user_inbox_cursors_workspace ON user_inbox_cursors USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE user_inbox_items ENABLE ROW LEVEL SECURITY;

CREATE POLICY user_inbox_items_workspace ON user_inbox_items USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE user_recent_searches ENABLE ROW LEVEL SECURITY;

CREATE POLICY user_recent_searches_workspace ON user_recent_searches USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE user_preferences ENABLE ROW LEVEL SECURITY;

CREATE POLICY user_preferences_workspace ON user_preferences USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

ALTER TABLE proposal_revisions ENABLE ROW LEVEL SECURITY;

CREATE POLICY proposal_revisions_workspace ON proposal_revisions USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE proposals ENABLE ROW LEVEL SECURITY;

CREATE POLICY proposals_workspace ON proposals USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE provisioned_files ENABLE ROW LEVEL SECURITY;

CREATE POLICY provisioned_files_workspace ON provisioned_files USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE public_links ENABLE ROW LEVEL SECURITY;

CREATE POLICY public_links_workspace ON public_links USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE query_terms ENABLE ROW LEVEL SECURITY;

CREATE POLICY query_terms_workspace ON query_terms USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE run_events ENABLE ROW LEVEL SECURITY;

CREATE POLICY run_events_workspace ON run_events USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE run_drafts ENABLE ROW LEVEL SECURITY;

CREATE POLICY run_drafts_workspace ON run_drafts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE run_outputs ENABLE ROW LEVEL SECURITY;

CREATE POLICY run_outputs_workspace ON run_outputs USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE run_texts ENABLE ROW LEVEL SECURITY;

CREATE POLICY run_texts_workspace ON run_texts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE run_tokens ENABLE ROW LEVEL SECURITY;

CREATE POLICY run_tokens_workspace ON run_tokens USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE runs ENABLE ROW LEVEL SECURITY;

CREATE POLICY runs_workspace ON runs USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE saved_prompts ENABLE ROW LEVEL SECURITY;

CREATE POLICY saved_prompts_workspace ON saved_prompts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE saved_searches ENABLE ROW LEVEL SECURITY;

CREATE POLICY saved_searches_workspace ON saved_searches USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE service_account_keys ENABLE ROW LEVEL SECURITY;

CREATE POLICY service_account_keys_workspace ON service_account_keys USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE service_accounts ENABLE ROW LEVEL SECURITY;

CREATE POLICY service_accounts_workspace ON service_accounts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE snapshots ENABLE ROW LEVEL SECURITY;

CREATE POLICY snapshots_workspace ON snapshots USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE team_members ENABLE ROW LEVEL SECURITY;

CREATE POLICY team_members_workspace ON team_members USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE teams ENABLE ROW LEVEL SECURITY;

CREATE POLICY teams_workspace ON teams USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE webhook_deliveries ENABLE ROW LEVEL SECURITY;

CREATE POLICY webhook_deliveries_workspace ON webhook_deliveries USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE webhooks ENABLE ROW LEVEL SECURITY;

CREATE POLICY webhooks_workspace ON webhooks USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE workspace_members ENABLE ROW LEVEL SECURITY;

CREATE POLICY workspace_members_workspace ON workspace_members USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE workspace_secret_keys ENABLE ROW LEVEL SECURITY;

CREATE POLICY workspace_secret_keys_workspace ON workspace_secret_keys USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE workspace_settings ENABLE ROW LEVEL SECURITY;

CREATE POLICY workspace_settings_workspace ON workspace_settings USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

CREATE TABLE alerts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    source_kind text NOT NULL,
    source_id uuid NOT NULL,
    source_name text NOT NULL,
    fingerprint text NOT NULL,
    title text NOT NULL,
    summary text DEFAULT ''::text NOT NULL,
    severity text DEFAULT ''::text NOT NULL,
    service text DEFAULT ''::text NOT NULL,
    labels jsonb NOT NULL,
    annotations jsonb NOT NULL,
    url text DEFAULT ''::text NOT NULL,
    state text DEFAULT 'firing'::text NOT NULL,
    started_at timestamp with time zone NOT NULL,
    ended_at timestamp with time zone,
    received_at timestamp with time zone DEFAULT now() NOT NULL,
    count integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    recovery text,
    recovery_at timestamp with time zone,
    CONSTRAINT alerts_pkey PRIMARY KEY (id),
    CONSTRAINT alerts_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT alerts_fingerprint_key UNIQUE (workspace_id, source_id, fingerprint),
    CONSTRAINT alerts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT alerts_state_check CHECK ((state = ANY (ARRAY['firing'::text, 'resolved'::text]))),
    CONSTRAINT alerts_ended_check CHECK (((state = 'resolved'::text) = (ended_at IS NOT NULL))),
    CONSTRAINT alerts_count_check CHECK ((count >= 1)),
    CONSTRAINT alerts_labels_check CHECK ((jsonb_typeof(labels) = 'object'::text)),
    CONSTRAINT alerts_annotations_check CHECK ((jsonb_typeof(annotations) = 'object'::text)),
    CONSTRAINT alerts_source_kind_check CHECK ((source_kind = ANY (ARRAY['user'::text, 'service_account'::text, 'alert_rule'::text]))),
    CONSTRAINT alerts_recovery_check CHECK ((recovery = ANY (ARRAY['pending'::text, 'recovered'::text, 'not_recovered'::text, 'unknown'::text]))),
    CONSTRAINT alerts_recovery_at_check CHECK (((recovery IS NULL) = (recovery_at IS NULL)))
);

CREATE INDEX alerts_started_idx ON alerts USING btree (workspace_id, started_at DESC, id DESC);

CREATE INDEX alerts_received_idx ON alerts USING btree (workspace_id, received_at);

ALTER TABLE alerts ENABLE ROW LEVEL SECURITY;

CREATE POLICY alerts_workspace ON alerts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE ONLY folder_permissions
    ADD CONSTRAINT folder_permissions_team_id_fkey FOREIGN KEY (workspace_id, team_id) REFERENCES teams(workspace_id, id) ON DELETE CASCADE;

CREATE UNIQUE INDEX folder_permissions_team_idx ON folder_permissions USING btree (folder_id, team_id) WHERE (team_id IS NOT NULL);

CREATE INDEX folder_permissions_team_id_idx ON folder_permissions USING btree (workspace_id, team_id) WHERE (team_id IS NOT NULL);

CREATE TABLE services (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    name text NOT NULL,
    declared boolean DEFAULT false NOT NULL,
    owner_user_id uuid,
    owner_team_id uuid,
    links jsonb DEFAULT '[]'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT services_pkey PRIMARY KEY (id),
    CONSTRAINT services_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT services_name_check CHECK (char_length(name) >= 1 AND char_length(name) <= 200),
    CONSTRAINT services_owner_check CHECK (owner_user_id IS NULL OR owner_team_id IS NULL),
    CONSTRAINT services_links_check CHECK (jsonb_typeof(links) = 'array'),
    CONSTRAINT services_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT services_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT services_owner_team_id_fkey FOREIGN KEY (workspace_id, owner_team_id) REFERENCES teams(workspace_id, id) ON DELETE SET NULL (owner_team_id)
);

CREATE UNIQUE INDEX services_name_key ON services (workspace_id, lower(name));

CREATE INDEX services_owner_user_idx ON services (owner_user_id) WHERE owner_user_id IS NOT NULL;

CREATE INDEX services_owner_team_idx ON services (workspace_id, owner_team_id) WHERE owner_team_id IS NOT NULL;

CREATE TABLE service_sources (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    service_id uuid NOT NULL,
    datasource_uid text NOT NULL,
    signal text NOT NULL,
    first_seen_at timestamp with time zone NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    CONSTRAINT service_sources_pkey PRIMARY KEY (workspace_id, service_id, datasource_uid, signal),
    CONSTRAINT service_sources_signal_check CHECK (signal = ANY (ARRAY['logs'::text, 'traces'::text, 'metrics'::text])),
    CONSTRAINT service_sources_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT service_sources_service_id_fkey FOREIGN KEY (workspace_id, service_id) REFERENCES services(workspace_id, id) ON DELETE CASCADE
);

CREATE TABLE service_dependencies (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    caller_id uuid NOT NULL,
    callee_id uuid NOT NULL,
    datasource_uid text NOT NULL,
    first_seen_at timestamp with time zone NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    CONSTRAINT service_dependencies_pkey PRIMARY KEY (workspace_id, caller_id, callee_id, datasource_uid),
    CONSTRAINT service_dependencies_ends_check CHECK (caller_id <> callee_id),
    CONSTRAINT service_dependencies_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT service_dependencies_caller_id_fkey FOREIGN KEY (workspace_id, caller_id) REFERENCES services(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT service_dependencies_callee_id_fkey FOREIGN KEY (workspace_id, callee_id) REFERENCES services(workspace_id, id) ON DELETE CASCADE
);

CREATE INDEX service_dependencies_callee_idx ON service_dependencies (workspace_id, callee_id);

ALTER TABLE services ENABLE ROW LEVEL SECURITY;

CREATE POLICY services_workspace ON services USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE service_sources ENABLE ROW LEVEL SECURITY;

CREATE POLICY service_sources_workspace ON service_sources USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

ALTER TABLE service_dependencies ENABLE ROW LEVEL SECURITY;

CREATE POLICY service_dependencies_workspace ON service_dependencies USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

CREATE TABLE knowledge (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    kind text NOT NULL,
    title text NOT NULL,
    body text NOT NULL,
    services text[] DEFAULT '{}'::text[] NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    approved_by_id uuid,
    approved_by_name text,
    source_path text,
    source_gone boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT knowledge_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT knowledge_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id),
    CONSTRAINT knowledge_kind_check CHECK (kind IN ('runbook', 'lesson')),
    CONSTRAINT knowledge_title_check CHECK (char_length(title) BETWEEN 1 AND 120),
    CONSTRAINT knowledge_body_check CHECK (char_length(body) BETWEEN 1 AND 8000),
    CONSTRAINT knowledge_services_check CHECK (cardinality(services) <= 10),
    CONSTRAINT knowledge_version_check CHECK (version >= 1),
    CONSTRAINT knowledge_approved_by_check CHECK ((approved_by_id IS NULL) = (approved_by_name IS NULL)),
    CONSTRAINT knowledge_source_check CHECK (source_path IS NOT NULL OR (NOT source_gone AND approved_by_id IS NOT NULL)),
    CONSTRAINT knowledge_created_by_kind_check CHECK (created_by_kind IN ('user', 'service_account')),
    CONSTRAINT knowledge_origin_check CHECK (origin IN ('web', 'cli', 'mcp', 'api')),
    CONSTRAINT knowledge_origin_client_check CHECK (origin_client IS NULL OR (origin IS NOT NULL AND origin = 'mcp' AND length(origin_client) BETWEEN 1 AND 64))
);

CREATE INDEX knowledge_updated_idx ON knowledge USING btree (workspace_id, updated_at DESC, id DESC);

CREATE UNIQUE INDEX knowledge_source_key ON knowledge USING btree (workspace_id, source_path) WHERE source_path IS NOT NULL;

CREATE INDEX knowledge_run_idx ON knowledge USING btree (run_id) WHERE run_id IS NOT NULL;

CREATE INDEX knowledge_search_idx ON knowledge USING gin (search_vector(title, search_words(services), body, ''));

ALTER TABLE knowledge ENABLE ROW LEVEL SECURITY;

CREATE POLICY knowledge_workspace ON knowledge USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

ALTER TABLE ONLY proposals
    ADD CONSTRAINT proposals_knowledge_id_fkey FOREIGN KEY (workspace_id, knowledge_id) REFERENCES knowledge(workspace_id, id) ON DELETE CASCADE;

CREATE INDEX proposals_knowledge_idx ON proposals USING btree (knowledge_id) WHERE knowledge_id IS NOT NULL;

CREATE INDEX proposals_knowledge_list_idx ON proposals USING btree (workspace_id, state, created_at DESC, id DESC) WHERE subject_kind = 'knowledge';

CREATE TABLE alert_rules (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    kind text NOT NULL,
    source jsonb NOT NULL,
    comparison text NOT NULL,
    threshold double precision NOT NULL,
    hold_seconds integer NOT NULL,
    interval_seconds integer NOT NULL,
    severity text DEFAULT ''::text NOT NULL,
    state text NOT NULL,
    status text DEFAULT 'ok'::text NOT NULL,
    problem text DEFAULT ''::text NOT NULL,
    series jsonb DEFAULT '[]'::jsonb NOT NULL,
    checked_at timestamp with time zone,
    next_due_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by_kind text NOT NULL,
    created_by_id uuid NOT NULL,
    created_by_name text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT alert_rules_pkey PRIMARY KEY (id),
    CONSTRAINT alert_rules_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT alert_rules_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT alert_rules_comparison_check CHECK ((comparison = ANY (ARRAY['above'::text, 'below'::text]))),
    CONSTRAINT alert_rules_state_check CHECK ((state = ANY (ARRAY['active'::text, 'paused'::text]))),
    CONSTRAINT alert_rules_status_check CHECK ((status = ANY (ARRAY['ok'::text, 'pending'::text, 'firing'::text, 'no_data'::text, 'error'::text]))),
    CONSTRAINT alert_rules_created_by_kind_check CHECK ((created_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT alert_rules_source_check CHECK ((jsonb_typeof(source) = 'object'::text)),
    CONSTRAINT alert_rules_series_check CHECK ((jsonb_typeof(series) = 'array'::text))
);

CREATE INDEX alert_rules_due_idx ON alert_rules USING btree (workspace_id, next_due_at) WHERE (state = 'active'::text);

ALTER TABLE alert_rules ENABLE ROW LEVEL SECURITY;

CREATE POLICY alert_rules_workspace ON alert_rules USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

CREATE TABLE mail_servers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    host text NOT NULL,
    port integer NOT NULL,
    security text NOT NULL,
    username text,
    password_ciphertext bytea,
    from_address text NOT NULL,
    allow_private boolean DEFAULT false NOT NULL,
    private_granted boolean DEFAULT false NOT NULL,
    updated_by_name text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT mail_servers_pkey PRIMARY KEY (id),
    CONSTRAINT mail_servers_workspace_id_key UNIQUE (workspace_id),
    CONSTRAINT mail_servers_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT mail_servers_port_check CHECK (port >= 1 AND port <= 65535),
    CONSTRAINT mail_servers_security_check CHECK (security = ANY (ARRAY['starttls'::text, 'tls'::text, 'none'::text])),
    CONSTRAINT mail_servers_credentials_check CHECK ((username IS NULL) = (password_ciphertext IS NULL)),
    CONSTRAINT mail_servers_clear_credentials_check CHECK (security <> 'none' OR username IS NULL),
    CONSTRAINT mail_servers_private_check CHECK (allow_private OR NOT private_granted)
);

ALTER TABLE mail_servers ENABLE ROW LEVEL SECURITY;

CREATE POLICY mail_servers_workspace ON mail_servers USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

CREATE TABLE notifications (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    channel text NOT NULL,
    kind text NOT NULL,
    state text DEFAULT 'waiting'::text NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    lease_id uuid,
    lease_until timestamp with time zone,
    error_code text,
    status_code integer,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    alert_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    question_id uuid,
    CONSTRAINT notifications_pkey PRIMARY KEY (id),
    CONSTRAINT notifications_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT notifications_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT notifications_channel_check CHECK (channel = ANY (ARRAY['email'::text])),
    CONSTRAINT notifications_state_check CHECK (state = ANY (ARRAY['waiting'::text, 'sent'::text, 'failed'::text])),
    CONSTRAINT notifications_finished_check CHECK ((state = 'waiting'::text) = (finished_at IS NULL)),
    CONSTRAINT notifications_error_check CHECK (state <> 'sent'::text OR error_code IS NULL),
    CONSTRAINT notifications_alert_ids_check CHECK ((kind = 'alert'::text) = (cardinality(alert_ids) > 0)),
    CONSTRAINT notifications_kind_check CHECK (kind = ANY (ARRAY['test'::text, 'alert'::text, 'question'::text])),
    CONSTRAINT notifications_question_id_check CHECK ((kind = 'question'::text) = (question_id IS NOT NULL))
);

CREATE INDEX notifications_waiting_idx ON notifications USING btree (workspace_id, next_attempt_at, id) WHERE (state = 'waiting'::text);

CREATE INDEX notifications_created_idx ON notifications USING btree (workspace_id, created_at DESC, id DESC);

CREATE INDEX notifications_finished_idx ON notifications USING btree (finished_at) WHERE (finished_at IS NOT NULL);

CREATE INDEX notifications_user_idx ON notifications USING btree (user_id);

ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;

CREATE POLICY notifications_workspace ON notifications USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

CREATE TABLE action_requests (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    source_id uuid NOT NULL,
    source_uid text NOT NULL,
    source_name text NOT NULL,
    source_url text NOT NULL,
    source_audience text NOT NULL,
    tool text NOT NULL,
    tool_hash text NOT NULL,
    arguments text NOT NULL,
    digest text NOT NULL,
    reason text NOT NULL,
    requested_by_kind text NOT NULL,
    requested_by_id uuid NOT NULL,
    requested_by_name text NOT NULL,
    origin text,
    origin_client text,
    run_id uuid,
    state text DEFAULT 'waiting'::text NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    decided_at timestamp with time zone,
    decided_by_id uuid,
    decided_by_name text,
    finished_at timestamp with time zone,
    failure text,
    result text,
    result_cut boolean DEFAULT false NOT NULL,
    destructive boolean DEFAULT false NOT NULL,
    CONSTRAINT action_requests_pkey PRIMARY KEY (id),
    CONSTRAINT action_requests_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT action_requests_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT action_requests_requested_by_kind_check CHECK ((requested_by_kind = ANY (ARRAY['user'::text, 'service_account'::text]))),
    CONSTRAINT action_requests_hash_check CHECK (((tool_hash ~ '^[0-9a-f]{64}$'::text) AND (digest ~ '^[0-9a-f]{64}$'::text))),
    CONSTRAINT action_requests_state_check CHECK ((state = ANY (ARRAY['waiting'::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text, 'rejected'::text, 'expired'::text]))),
    CONSTRAINT action_requests_decided_check CHECK ((((state = ANY (ARRAY['waiting'::text, 'expired'::text])) = (decided_by_id IS NULL)) AND ((decided_by_id IS NULL) = (decided_at IS NULL)) AND ((decided_by_id IS NULL) = (decided_by_name IS NULL)))),
    CONSTRAINT action_requests_finished_check CHECK (((state = ANY (ARRAY['succeeded'::text, 'failed'::text, 'unknown'::text])) = (finished_at IS NOT NULL)))
);

CREATE INDEX action_requests_created_idx ON action_requests USING btree (workspace_id, created_at DESC, id DESC);

CREATE INDEX action_requests_open_idx ON action_requests USING btree (workspace_id, requested_by_id) WHERE (state = ANY (ARRAY['waiting'::text, 'running'::text]));

ALTER TABLE action_requests ENABLE ROW LEVEL SECURITY;

CREATE POLICY action_requests_workspace ON action_requests USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

CREATE TABLE alert_verdicts (
    run_id uuid NOT NULL,
    alert_id uuid NOT NULL,
    verdict text NOT NULL,
    reason text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT alert_verdicts_pkey PRIMARY KEY (run_id),
    CONSTRAINT alert_verdicts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT alert_verdicts_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT alert_verdicts_alert_id_fkey FOREIGN KEY (workspace_id, alert_id) REFERENCES alerts(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT alert_verdicts_verdict_check CHECK ((verdict = ANY (ARRAY['act_now'::text, 'act_later'::text, 'fix_alert'::text]))),
    CONSTRAINT alert_verdicts_reason_check CHECK (((char_length(reason) >= 1) AND (char_length(reason) <= 300)))
);

CREATE INDEX alert_verdicts_alert_idx ON alert_verdicts USING btree (workspace_id, alert_id, created_at DESC);

ALTER TABLE alert_verdicts ENABLE ROW LEVEL SECURITY;

CREATE POLICY alert_verdicts_workspace ON alert_verdicts USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

CREATE TABLE observation_entries (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    observation_id uuid NOT NULL,
    kind text NOT NULL,
    happened_at timestamp with time zone NOT NULL,
    text text DEFAULT ''::text NOT NULL,
    outcome text,
    severity text DEFAULT ''::text NOT NULL,
    service text DEFAULT ''::text NOT NULL,
    alert_id uuid,
    run_id uuid,
    key text NOT NULL,
    created_by_kind text,
    created_by_id uuid,
    created_by_name text,
    origin text,
    origin_client text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT observation_entries_key_key UNIQUE (workspace_id, observation_id, key),
    CONSTRAINT observation_entries_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT observation_entries_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id),
    CONSTRAINT observation_entries_kind_check CHECK (CASE kind
        WHEN 'verdict' THEN alert_id IS NOT NULL AND outcome IS NOT NULL AND outcome IN ('act_now', 'act_later', 'fix_alert')
        WHEN 'recovery' THEN alert_id IS NOT NULL AND outcome IS NOT NULL AND outcome IN ('recovered', 'not_recovered', 'unknown')
        WHEN 'alert_opened' THEN alert_id IS NOT NULL AND outcome IS NULL
        WHEN 'alert_resolved' THEN alert_id IS NOT NULL AND outcome IS NULL
        WHEN 'resolved' THEN alert_id IS NULL AND outcome IS NULL
        WHEN 'reopened' THEN alert_id IS NULL AND outcome IS NULL
        ELSE false END),
    CONSTRAINT observation_entries_text_check CHECK (char_length(text) <= 500),
    CONSTRAINT observation_entries_created_by_check CHECK ((created_by_kind IS NULL) = (created_by_id IS NULL) AND (created_by_kind IS NULL) = (created_by_name IS NULL)),
    CONSTRAINT observation_entries_created_by_kind_check CHECK (created_by_kind IN ('user', 'service_account', 'alert_rule')),
    CONSTRAINT observation_entries_origin_check CHECK (origin IN ('web', 'cli', 'mcp', 'api')),
    CONSTRAINT observation_entries_origin_client_check CHECK (origin_client IS NULL OR (origin IS NOT NULL AND origin = 'mcp' AND length(origin_client) BETWEEN 1 AND 64))
);

CREATE FUNCTION observation_entry_key(kind text, alert uuid, since timestamp with time zone) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT kind || ':' || alert || ':' || extract(epoch FROM since) $$;

CREATE INDEX observation_entries_alert_idx ON observation_entries USING btree (workspace_id, alert_id) WHERE alert_id IS NOT NULL;

CREATE INDEX observation_entries_run_idx ON observation_entries USING btree (run_id) WHERE run_id IS NOT NULL;

ALTER TABLE observation_entries ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_entries_workspace ON observation_entries USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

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

CREATE INDEX alerts_recovery_due_idx ON alerts USING btree (workspace_id, recovery_at) WHERE (recovery = 'pending'::text);

CREATE TABLE action_request_approvals (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    action_request_id uuid NOT NULL,
    user_id uuid NOT NULL,
    user_name text NOT NULL,
    approved_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT action_request_approvals_pkey PRIMARY KEY (action_request_id, user_id),
    CONSTRAINT action_request_approvals_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT action_request_approvals_request_fkey FOREIGN KEY (workspace_id, action_request_id) REFERENCES action_requests(workspace_id, id) ON DELETE CASCADE
);

CREATE INDEX action_request_approvals_workspace_idx ON action_request_approvals USING btree (workspace_id, action_request_id);

ALTER TABLE action_request_approvals ENABLE ROW LEVEL SECURITY;

CREATE POLICY action_request_approvals_workspace ON action_request_approvals USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));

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

CREATE UNIQUE INDEX conversations_private_agent_key ON conversations USING btree (owner_kind, owner_id, agent_id)
WHERE ((visibility = 'private'::text) AND (subject_kind = 'agent'::text) AND (agent_id IS NOT NULL));

CREATE TABLE observation_suggestions (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    observation_id uuid NOT NULL,
    block_id uuid NOT NULL,
    base_version integer NOT NULL,
    kind text NOT NULL,
    action text NOT NULL,
    body jsonb,
    agent_text boolean NOT NULL,
    state text DEFAULT 'open' NOT NULL,
    thread_id uuid,
    run_id uuid,
    author_kind text NOT NULL,
    author_id uuid NOT NULL,
    author_name text NOT NULL,
    origin text,
    origin_client text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    decided_at timestamp with time zone,
    decided_by_kind text,
    decided_by_id uuid,
    decided_by_name text,
    accepted_version integer,
    CONSTRAINT observation_suggestions_observation_id_fkey FOREIGN KEY (workspace_id, observation_id) REFERENCES observations(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT observation_suggestions_thread_id_fkey FOREIGN KEY (workspace_id, thread_id) REFERENCES messages(workspace_id, id) ON DELETE SET NULL (thread_id),
    CONSTRAINT observation_suggestions_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (run_id),
    CONSTRAINT observation_suggestions_base_version_check CHECK (base_version >= 1),
    CONSTRAINT observation_suggestions_action_check CHECK (action IN ('replace', 'remove')),
    CONSTRAINT observation_suggestions_body_check CHECK ((action = 'replace') = (body IS NOT NULL) AND (body IS NULL OR jsonb_typeof(body) = 'object')),
    CONSTRAINT observation_suggestions_state_check CHECK (state IN ('open', 'accepted', 'rejected', 'withdrawn')),
    CONSTRAINT observation_suggestions_decided_check CHECK ((state = 'open') = (decided_at IS NULL) AND num_nonnulls(decided_at, decided_by_kind, decided_by_id, decided_by_name) IN (0, 4)),
    CONSTRAINT observation_suggestions_accepted_check CHECK ((state = 'accepted') = (accepted_version IS NOT NULL)),
    CONSTRAINT observation_suggestions_author_kind_check CHECK (author_kind IN ('user', 'service_account'))
);

CREATE INDEX observation_suggestions_observation_idx ON observation_suggestions USING btree (workspace_id, observation_id, state, created_at);

CREATE UNIQUE INDEX observation_suggestions_accepted_key ON observation_suggestions USING btree (block_id, accepted_version) WHERE accepted_version IS NOT NULL;

CREATE INDEX observation_suggestions_thread_idx ON observation_suggestions USING btree (thread_id) WHERE thread_id IS NOT NULL;

CREATE INDEX observation_suggestions_run_idx ON observation_suggestions USING btree (run_id) WHERE run_id IS NOT NULL;

ALTER TABLE observation_suggestions ENABLE ROW LEVEL SECURITY;

CREATE POLICY observation_suggestions_workspace ON observation_suggestions USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

CREATE TABLE run_questions (
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL REFERENCES workspaces(id),
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    run_id uuid NOT NULL,
    message_id uuid,
    state text DEFAULT 'open' NOT NULL,
    questions jsonb NOT NULL,
    answers jsonb,
    reply text,
    conversation bytea,
    asked_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    settled_at timestamp with time zone,
    answered_by_id uuid,
    answered_by_name text,
    CONSTRAINT run_questions_pkey PRIMARY KEY (id),
    CONSTRAINT run_questions_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT run_questions_run_id_fkey FOREIGN KEY (workspace_id, run_id) REFERENCES runs(workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT run_questions_message_id_fkey FOREIGN KEY (workspace_id, message_id) REFERENCES messages(workspace_id, id) ON DELETE SET NULL (message_id),
    CONSTRAINT run_questions_state_check CHECK (state IN ('open', 'answered', 'withdrawn', 'expired')),
    CONSTRAINT run_questions_questions_check CHECK (jsonb_typeof(questions) = 'array'),
    CONSTRAINT run_questions_answered_check CHECK ((state = 'answered') = (answered_by_id IS NOT NULL) AND (state = 'answered') = (answers IS NOT NULL OR reply IS NOT NULL)),
    CONSTRAINT run_questions_settled_check CHECK ((state = 'open') = (settled_at IS NULL))
);

CREATE UNIQUE INDEX run_questions_open_key ON run_questions USING btree (run_id) WHERE state = 'open';

CREATE INDEX run_questions_expiry_idx ON run_questions USING btree (workspace_id, expires_at) WHERE state = 'open';

CREATE INDEX run_questions_run_idx ON run_questions USING btree (workspace_id, run_id, asked_at);

CREATE INDEX run_questions_message_idx ON run_questions USING btree (message_id) WHERE message_id IS NOT NULL;

ALTER TABLE run_questions ENABLE ROW LEVEL SECURITY;

CREATE POLICY run_questions_workspace ON run_questions USING (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid) WITH CHECK (workspace_id = (current_setting('observebase.workspace_id'::text))::uuid);

CREATE FUNCTION close_questions_of_ended_run() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  UPDATE run_questions SET conversation = NULL,
    state = CASE WHEN state = 'open' THEN 'withdrawn' ELSE state END,
    settled_at = coalesce(settled_at, clock_timestamp())
  WHERE workspace_id = NEW.workspace_id AND run_id = NEW.id AND (state = 'open' OR conversation IS NOT NULL);
  RETURN NULL;
END
$$;

CREATE TRIGGER runs_close_questions AFTER UPDATE OF state ON runs FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state AND NEW.state IN ('succeeded', 'failed', 'canceled')) EXECUTE FUNCTION close_questions_of_ended_run();

ALTER TABLE ONLY notifications
    ADD CONSTRAINT notifications_question_id_fkey FOREIGN KEY (workspace_id, question_id) REFERENCES run_questions(workspace_id, id) ON DELETE CASCADE;

CREATE INDEX notifications_question_idx ON notifications USING btree (question_id) WHERE question_id IS NOT NULL;

CREATE FUNCTION drop_notifications_of_settled_question() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  DELETE FROM notifications WHERE workspace_id = NEW.workspace_id AND question_id = NEW.id AND state = 'waiting';
  RETURN NULL;
END
$$;

CREATE TRIGGER run_questions_drop_notifications AFTER UPDATE OF state ON run_questions FOR EACH ROW WHEN (OLD.state = 'open' AND NEW.state <> 'open') EXECUTE FUNCTION drop_notifications_of_settled_question();

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_parent_id_fkey FOREIGN KEY (workspace_id, parent_id) REFERENCES runs(workspace_id, id) ON DELETE SET NULL (parent_id);

CREATE INDEX runs_parent_idx ON runs USING btree (parent_id) WHERE (parent_id IS NOT NULL);

CREATE FUNCTION run_in_private_thread(r runs) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$ SELECT r.thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM conversations c WHERE c.id = r.conversation_id AND c.visibility = 'private') $$;

INSERT INTO instance DEFAULT VALUES;

INSERT INTO workspaces (id, slug, name) VALUES ('00000000-0000-0000-0000-000000000001', 'default', 'Default');

INSERT INTO folders (workspace_id, title, general) VALUES ('00000000-0000-0000-0000-000000000001', 'General', true);

INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, builtin, kind) VALUES ('00000000-0000-0000-0000-000000000001', 'Observer', 'user', 1, true, 'builtin');

DO $$
DECLARE
  day DATE;
BEGIN
  FOR day IN SELECT generate_series(((now() - interval '1 hour') AT TIME ZONE 'UTC')::date, (now() AT TIME ZONE 'UTC')::date + 14, interval '1 day')::date LOOP
    PERFORM audit_events_add_partition(day);
  END LOOP;
END
$$;

DO $$
DECLARE
  month date;
BEGIN
  FOR month IN SELECT generate_series(date_trunc('month', (now() - interval '1 hour') AT TIME ZONE 'UTC'), date_trunc('month', now() AT TIME ZONE 'UTC') + interval '2 months', interval '1 month')::date LOOP
    PERFORM run_events_add_partition(month);
  END LOOP;
END
$$;
-- +goose StatementEnd
