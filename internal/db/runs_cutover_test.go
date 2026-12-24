package db_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestARunCommitsAtMostOneVersion(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	user := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp.example', 'ed', 'ed@example.com', 'Ed') RETURNING id::text`)
	dash := rawScalar[string](t, raw, `INSERT INTO dashboards (workspace_id, title, folder_id, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
		VALUES ($1, 'Board', (SELECT id FROM folders WHERE general), 1, 'user', $2, 'Ed', 'direct') RETURNING id::text`, workspace.DefaultID, user)
	run := rawScalar[string](t, raw, `INSERT INTO runs (workspace_id, dashboard_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ($1, $2, 'revise', 'apply', 'user', $3, 'Ed', 'user') RETURNING id::text`, workspace.DefaultID, dash, user)
	version := `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, spec, summary, author_kind, author_id, author_name, run_id) VALUES ($1, $2, $3, '{}', 's', 'user', $4, 'Ed', $5)`
	raw.Exec(t, version, workspace.DefaultID, dash, 1, user, run)
	_, err := raw.SQLDB(t).ExecContext(t.Context(), version, workspace.DefaultID, dash, 2, user, run)
	if err == nil || !strings.Contains(err.Error(), "dashboard_versions_run_id_key") {
		t.Errorf("a second version of one run = %v, want dashboard_versions_run_id_key", err)
	}
}

func TestAGranterKeepsAClosedRequestOnlyWhenTheirInboxItemIsDone(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	granter := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp.example', 'ann', 'ann@example.com', 'Ann') RETURNING id::text`)
	asker := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp.example', 'bob', 'bob@example.com', 'Bob') RETURNING id::text`)
	dash := rawScalar[string](t, raw, `INSERT INTO dashboards (workspace_id, title, folder_id, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
		VALUES ($1, 'Board', (SELECT id FROM folders WHERE general), 1, 'user', $2, 'Ann', 'direct') RETURNING id::text`, workspace.DefaultID, granter)
	request := rawScalar[string](t, raw, `SELECT gen_random_uuid()::text`)
	seq := rawScalar[int64](t, raw, `INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name)
		VALUES ($1, 'access_request.opened', 'access_request', $2, 'user', $3, 'Bob') RETURNING seq`, workspace.DefaultID, request, asker)
	raw.Exec(t, `INSERT INTO access_requests (workspace_id, id, dashboard_id, requester_kind, requester_id, requester_name, granters, activity_seq, created_at)
		VALUES ($1, $2, $3, 'user', $4, 'Bob', ARRAY[$5::uuid], $6, now() - interval '31 days')`, workspace.DefaultID, request, dash, asker, granter, seq)
	reason := func() string {
		return rawScalar[string](t, raw, `SELECT coalesce(inbox_reason(a, $2::uuid, '{}', 'repair'), 'none') FROM activity a WHERE seq = $1`, seq, granter)
	}

	if got := reason(); got != "none" {
		t.Errorf("an expired request nobody marked reads %s, want none", got)
	}
	raw.Exec(t, `INSERT INTO user_inbox_items (workspace_id, user_id, seq, unread, done) VALUES ($1, $2, $3, false, true)`, workspace.DefaultID, granter, seq)
	if got := reason(); got != "access_request" {
		t.Errorf("a request the granter marked done reads %s, want access_request", got)
	}
}
