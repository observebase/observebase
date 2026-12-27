package dbtest

import (
	"testing"

	"github.com/google/uuid"
)

type Seed struct {
	Table string
	SQL   string
}

const (
	ws     = "$1::uuid"
	wsText = "$1::uuid::text"
	user   = "(SELECT id FROM users WHERE oidc_subject = " + wsText + ")"
	digest = "sha256(" + wsText + "::bytea)"
	hex64  = "repeat('ab', 32)"
)

func its(table string) string {
	return "(SELECT id FROM " + table + " WHERE workspace_id = " + ws + ")"
}

func itsSeq() string {
	return "(SELECT seq FROM activity WHERE workspace_id = " + ws + ")"
}

var coreSeeds = []Seed{
	{"users", `INSERT INTO users (oidc_issuer, oidc_subject, email) VALUES ('seed', ` + wsText + `, ` + wsText + ` || '@seed.test')`},
	{"oauth_clients", `INSERT INTO oauth_clients (id, redirect_uris) VALUES (` + wsText + `, ARRAY['https://seed.test/callback'])`},
	{"folders", `INSERT INTO folders (workspace_id, title) VALUES (` + ws + `, 'Seed')`},
	{"dashboards", `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
		VALUES (` + ws + `, ` + its("folders") + `, 'Seed', 1, 'user', ` + user + `, 'Seed', 'direct')`},
	{"dashboard_versions", `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, spec, summary, author_kind, author_id, author_name)
		VALUES (` + ws + `, ` + its("dashboards") + `, 1, '{}', 'Seed', 'user', ` + user + `, 'Seed')`},
	{"observations", `INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name)
		VALUES (` + ws + `, ` + its("folders") + `, 'Seed', 'user', ` + user + `, 'Seed')`},
	{"conversations", `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES (` + ws + `, 'home', 'private', 'user', ` + user + `)`},
	{"messages", `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body)
		VALUES (` + ws + `, ` + its("conversations") + `, 'user', ` + user + `, 'Seed', 'Seed')`},
	{"runs", `INSERT INTO runs (workspace_id, conversation_id, message_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES (` + ws + `, ` + its("conversations") + `, ` + its("messages") + `, 'ask', 'ask', 'user', ` + user + `, 'Seed', 'user')`},
	{"activity", `INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name)
		VALUES (` + ws + `, 'dashboard.created', 'dashboard', ` + its("dashboards") + `, 'user', ` + user + `, 'Seed')`},
	{"access_requests", `INSERT INTO access_requests (workspace_id, id, dashboard_id, requester_kind, requester_id, requester_name, granters)
		VALUES (` + ws + `, gen_random_uuid(), ` + its("dashboards") + `, 'user', ` + user + `, 'Seed', ARRAY[` + user + `])`},
	{"datasources", `INSERT INTO datasources (workspace_id, uid, type, name, config) VALUES (` + ws + `, 'seed', 'prometheus', 'Seed', '{}')`},
	{"alert_rules", `INSERT INTO alert_rules (workspace_id, name, kind, source, comparison, threshold, hold_seconds, interval_seconds, state, created_by_kind, created_by_id, created_by_name)
		VALUES (` + ws + `, 'Seed', 'service_signal', '{}', 'above', 1, 0, 60, 'paused', 'user', ` + user + `, 'Seed')`},
	{"alerts", `INSERT INTO alerts (workspace_id, source_kind, source_id, source_name, fingerprint, title, labels, annotations, started_at)
		VALUES (` + ws + `, 'user', ` + user + `, 'Seed', 'seed', 'Seed', '{}', '{}', now())`},
	{"alert_verdicts", `INSERT INTO alert_verdicts (workspace_id, run_id, alert_id, verdict, reason) VALUES (` + ws + `, ` + its("runs") + `, ` + its("alerts") + `, 'act_now', 'Seed')`},
	{"action_requests", `INSERT INTO action_requests (workspace_id, source_id, source_uid, source_name, source_url, source_audience, tool, tool_hash, arguments, digest, reason, requested_by_kind, requested_by_id, requested_by_name, expires_at)
		VALUES (` + ws + `, gen_random_uuid(), 'seed', 'Seed', 'https://seed.example/mcp', 'everyone', 'seed', repeat('0', 64), '{}', repeat('0', 64), 'Seed', 'user', ` + user + `, 'Seed', now() + interval '1 hour')`},
	{"action_request_approvals", `INSERT INTO action_request_approvals (workspace_id, action_request_id, user_id, user_name) VALUES (` + ws + `, ` + its("action_requests") + `, ` + user + `, 'Seed')`},
	{"annotations", `INSERT INTO annotations (workspace_id, dashboard_id, time_from, text) VALUES (` + ws + `, ` + its("dashboards") + `, now(), 'Seed')`},
	{"agents", `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind)
		VALUES (` + ws + `, 'Seed', 'user', ` + user + `, 'Seed', 1, 'custom')`},
	{"agent_triggers", `INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter) VALUES (` + ws + `, ` + its("agents") + `, 'event', '{}')`},
	{"custom_agent_versions", `INSERT INTO custom_agent_versions (workspace_id, agent_id, version, definition, author_kind, author_id, author_name)
		VALUES (` + ws + `, ` + its("agents") + `, 1, '{}', 'user', ` + user + `, 'Seed')`},
	{"agent_trigger_firings", `INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, outcome, summary)
		VALUES (` + ws + `, ` + its("agents") + `, ` + its("agent_triggers") + `, 'event', 'woke', 'Seed')`},
	{"dashboard_views", `INSERT INTO dashboard_views (workspace_id, user_id, dashboard_id) VALUES (` + ws + `, ` + user + `, ` + its("dashboards") + `)`},
	{"draft_query_spend", `INSERT INTO draft_query_spend (workspace_id, principal_key, window_start, calls) VALUES (` + ws + `, 'seed', now(), 1)`},
	{"draft_jobs", `INSERT INTO draft_jobs (workspace_id, kind, request, requested_by_kind, requested_by_id, requested_by_name, requested_role)
		VALUES (` + ws + `, 'query', '{}', 'user', ` + user + `, 'Seed', 'viewer')`},
	{"observation_blocks", `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, created_by_kind, created_by_id, created_by_name)
		VALUES (` + ws + `, ` + its("observations") + `, 'text', 0, '{}', 'user', ` + user + `, 'Seed')`},
	{"observation_block_versions", `INSERT INTO observation_block_versions (workspace_id, observation_id, block_id, version, kind, state, body, position, width, agent_text, author_kind, author_id, author_name)
		VALUES (` + ws + `, ` + its("observations") + `, ` + its("observation_blocks") + `, 1, 'text', 'live', '{}', 0, 'full', false, 'user', ` + user + `, 'Seed')`},
	{"observation_suggestions", `INSERT INTO observation_suggestions (workspace_id, observation_id, block_id, base_version, kind, action, agent_text, author_kind, author_id, author_name)
		VALUES (` + ws + `, ` + its("observations") + `, ` + its("observation_blocks") + `, 1, 'text', 'remove', false, 'user', ` + user + `, 'Seed')`},
	{"answers", `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		VALUES (` + ws + `, ` + its("runs") + `, ` + its("runs") + `, 'Seed', 'Seed', now() - interval '1 hour', now(), 'user', ` + user + `, 'Seed')`},
	{"folder_permissions", `INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES (` + ws + `, ` + its("folders") + `, ` + user + `, 'view')`},
	{"grafana_syncs", `WITH d AS (
			INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES (` + ws + `, 'seed-import', 'import', 'grafana', 'Seed', '{}')
			RETURNING id)
		INSERT INTO grafana_syncs (workspace_id, datasource_id, state, finished_at) VALUES (` + ws + `, (SELECT id FROM d), 'finished', now())`},
	{"user_bookmarks", `INSERT INTO user_bookmarks (workspace_id, user_id, kind, dashboard_id) VALUES (` + ws + `, ` + user + `, 'star', ` + its("dashboards") + `)`},
	{"user_inbox_items", `INSERT INTO user_inbox_items (workspace_id, user_id, seq, unread, done) VALUES (` + ws + `, ` + user + `, ` + itsSeq() + `, true, false)`},
	{"user_inbox_cursors", `INSERT INTO user_inbox_cursors (workspace_id, user_id, read_xid, read_seq) VALUES (` + ws + `, ` + user + `, '1'::xid8, 0)`},
	{"user_preferences", `INSERT INTO user_preferences (workspace_id, user_id, time_zone) VALUES (` + ws + `, ` + user + `, 'Asia/Kolkata')`},
	{"user_recent_searches", `INSERT INTO user_recent_searches (workspace_id, user_id, signal, datasource_uid, language, query)
		VALUES (` + ws + `, ` + user + `, 'logs', 'seed', 'logql', 'seed')`},
	{"mcp_source_tools", `WITH d AS (
			INSERT INTO datasources (workspace_id, uid, kind, type, name, config) VALUES (` + ws + `, 'seed-tools', 'tools', 'mcp', 'Seed', '{}')
			RETURNING id)
		INSERT INTO mcp_source_tools (workspace_id, datasource_id, name, state, description, input_schema, hash)
		VALUES (` + ws + `, (SELECT id FROM d), 'seed', 'offered', 'Seed', '{}', ` + hex64 + `)`},
	{"model_providers", `INSERT INTO model_providers (workspace_id, id, uid, kind, label, models) VALUES (` + ws + `, gen_random_uuid(), 'seed', 'anthropic', 'Seed', ARRAY['seed'])`},
	{"oauth_grants", `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at)
		VALUES (` + ws + `, ` + wsText + `, ` + user + `, 'https://seed.test/mcp', now() + interval '1 hour')`},
	{"oauth_codes", `INSERT INTO oauth_codes (workspace_id, code_hash, client_id, user_id, redirect_uri, code_challenge, resource, expires_at)
		VALUES (` + ws + `, ` + digest + `, ` + wsText + `, ` + user + `, 'https://seed.test/callback', 'seed', 'https://seed.test/mcp', now() + interval '1 hour')`},
	{"oauth_tokens", `INSERT INTO oauth_tokens (workspace_id, token_hash, grant_id, kind, expires_at)
		VALUES (` + ws + `, ` + digest + `, ` + its("oauth_grants") + `, 'access', now() + interval '1 hour')`},
	{"observation_entries", `INSERT INTO observation_entries (workspace_id, observation_id, kind, happened_at, key) VALUES (` + ws + `, ` + its("observations") + `, 'reopened', now(), 'seed')`},
	{"observation_links", `INSERT INTO observation_links (workspace_id, observation_id, kind, dashboard_id, annotation_id)
		VALUES (` + ws + `, ` + its("observations") + `, 'pin', ` + its("dashboards") + `, ` + its("annotations") + `)`},
	{"observation_rcas", `INSERT INTO observation_rcas (workspace_id, observation_id, revision, title, observation_state, content, created_by_kind, created_by_id, created_by_name)
		VALUES (` + ws + `, ` + its("observations") + `, 1, 'Seed', 'open', '{}', 'user', ` + user + `, 'Seed')`},
	{"outbound_domains", `INSERT INTO outbound_domains (workspace_id, domain, created_by_name) VALUES (` + ws + `, 'seed.test', 'Seed')`},
	{"proposals", `INSERT INTO proposals (workspace_id, dashboard_id, title, author_kind, author_id, author_name)
		VALUES (` + ws + `, ` + its("dashboards") + `, 'Seed', 'user', ` + user + `, 'Seed')`},
	{"proposal_revisions", `INSERT INTO proposal_revisions (workspace_id, proposal_id, revision, base_version, spec, summary)
		VALUES (` + ws + `, ` + its("proposals") + `, 1, 1, '{}', 'Seed')`},
	{"provisioned_files", `INSERT INTO provisioned_files (workspace_id, path, kind, dashboard_id, content_sha256, folder_title)
		VALUES (` + ws + `, 'seed.json', 'provisioned', ` + its("dashboards") + `, ` + hex64 + `, 'Seed')`},
	{"public_links", `INSERT INTO public_links (workspace_id, dashboard_id, token_hash, display_prefix, variables, created_by_kind, created_by_id)
		VALUES (` + ws + `, ` + its("dashboards") + `, ` + digest + `, 'seed', 'frozen', 'user', ` + user + `)`},
	{"query_terms", `INSERT INTO query_terms (workspace_id, dashboard_id, subject_kind, version, extractor, datasource_uids, datasource_types, metrics, metric_prefixes, selectors, services, tables, data_panels, unparsed, truncated)
		VALUES (` + ws + `, ` + its("dashboards") + `, 'dashboard', 1, 1, '{}', '{}', '{}', '{}', '{}', '{}', '{}', 0, 0, false)`},
	{"run_tokens", `INSERT INTO run_tokens (workspace_id, token_hash, run_id, attempt, expires_at, claim_epoch)
		VALUES (` + ws + `, ` + digest + `, ` + its("runs") + `, 1, now() + interval '1 hour', 1)`},
	{"knowledge", `INSERT INTO knowledge (workspace_id, kind, title, body, created_by_kind, created_by_id, created_by_name, approved_by_id, approved_by_name) VALUES (` + ws + `, 'lesson', 'Seed', 'Seed', 'user', ` + user + `, 'Seed', ` + user + `, 'Seed')`},
	{"saved_prompts", `INSERT INTO saved_prompts (workspace_id, owner_id, name, body) VALUES (` + ws + `, ` + user + `, 'Seed', 'Seed')`},
	{"saved_searches", `INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
		VALUES (` + ws + `, 'logs', 'Seed', 'seed', 'seed', 'now-1h', 'now', ` + its("folders") + `, 'user', ` + user + `, 'Seed')`},
	{"observation_follow_ups", `INSERT INTO observation_follow_ups (workspace_id, observation_id, title) VALUES (` + ws + `, ` + its("observations") + `, 'Seed')`},
	{"services", `INSERT INTO services (workspace_id, name) VALUES (` + ws + `, 'seed')`},
	{"service_sources", `INSERT INTO service_sources (workspace_id, service_id, datasource_uid, signal, first_seen_at, last_seen_at)
		VALUES (` + ws + `, ` + its("services") + `, 'seed', 'traces', now(), now())`},
	{"service_dependencies", `WITH callee AS (INSERT INTO services (workspace_id, name) VALUES (` + ws + `, 'seed-callee') RETURNING id)
		INSERT INTO service_dependencies (workspace_id, caller_id, callee_id, datasource_uid, first_seen_at, last_seen_at)
		SELECT ` + ws + `, ` + its("services") + `, id, 'seed', now(), now() FROM callee`},
	{"service_accounts", `INSERT INTO service_accounts (workspace_id, name) VALUES (` + ws + `, 'seed')`},
	{"service_account_keys", `INSERT INTO service_account_keys (workspace_id, service_account_id, name, display_prefix, token_hash)
		VALUES (` + ws + `, ` + its("service_accounts") + `, 'seed', 'seed', ` + digest + `)`},
	{"snapshots", `INSERT INTO snapshots (workspace_id, observation_id, panel, query, frames, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		VALUES (` + ws + `, ` + its("observations") + `, '{}', '[]', '{}', now() - interval '1 hour', now(), 'user', ` + user + `, 'Seed')`},
	{"teams", `INSERT INTO teams (workspace_id, name) VALUES (` + ws + `, 'Seed')`},
	{"team_members", `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES (` + ws + `, ` + its("teams") + `, ` + user + `)`},
	{"run_events", `INSERT INTO run_events (workspace_id, run_id, seq, kind) VALUES (` + ws + `, ` + its("runs") + `, 1, 'step')`},
	{"run_outputs", `INSERT INTO run_outputs (workspace_id, run_id, seq, kind) VALUES (` + ws + `, ` + its("runs") + `, 1, 'result')`},
	{"run_questions", `INSERT INTO run_questions (workspace_id, run_id, questions, expires_at) VALUES (` + ws + `, ` + its("runs") + `, '[]', now() + interval '7 days')`},
	{"run_drafts", `INSERT INTO run_drafts (workspace_id, run_id, kind, body) VALUES (` + ws + `, ` + its("runs") + `, 'build', '{"spec": {}}')`},
	{"run_texts", `INSERT INTO run_texts (workspace_id, run_id, claim_epoch, ends_at, text) VALUES (` + ws + `, ` + its("runs") + `, 1, 4, 'Seed')`},
	{"message_reactions", `INSERT INTO message_reactions (workspace_id, message_id, actor_kind, actor_id, actor_name, emoji)
		VALUES (` + ws + `, ` + its("messages") + `, 'user', ` + user + `, 'Seed', 'seed')`},
	{"webhooks", `INSERT INTO webhooks (workspace_id, name, url, secret_ciphertext, event_types, owner_kind, owner_id, cursor_xid, cursor_seq)
		VALUES (` + ws + `, 'Seed', 'https://hooks.seed.test', '\x01', ARRAY['dashboard.created'], 'user', ` + user + `, '1'::xid8, 0)`},
	{"webhook_deliveries", `INSERT INTO webhook_deliveries (workspace_id, webhook_id, delivery_id, event_type, duration_ms, outcome)
		VALUES (` + ws + `, ` + its("webhooks") + `, 'seed', 'webhook.test', 1, 'delivered')`},
	{"mail_servers", `INSERT INTO mail_servers (workspace_id, host, port, security, from_address, updated_by_name)
		VALUES (` + ws + `, 'mail.seed.test', 587, 'starttls', 'seed@seed.test', 'Seed')`},
	{"notifications", `INSERT INTO notifications (workspace_id, user_id, channel, kind) VALUES (` + ws + `, ` + user + `, 'email', 'test')`},
	{"workspace_secret_keys", `INSERT INTO workspace_secret_keys (workspace_id, version, sealed_key) VALUES (` + ws + `, 1, '\x01')`},
	{"workspace_settings", `INSERT INTO workspace_settings (workspace_id, key, value) VALUES (` + ws + `, 'seed', 'seed')`},
	{"audit_events", `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES (` + ws + `, gen_random_uuid(), now(), 'auth', 'seed.done', 'success', 'system', 'system', 'api', 'seed', 'seed')`},
	{"workspace_members", `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES (` + ws + `, ` + user + `, 'editor')`},
}

func SeedEveryTable(t testing.TB, d *Database, w uuid.UUID) {
	t.Helper()
	for _, seed := range coreSeeds {
		d.Exec(t, seed.SQL, w)
	}
}
