package db_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	installLevelVersion = 58
	insertInstallAudit  = `INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES (NULL, 'install', gen_random_uuid(), now(), 'auth', 'login.refused', 'denied', 'anonymous', 'user', 'api', 's1', 'v1')`
	insertWorkspaceAudit = `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES ($1, gen_random_uuid(), now(), 'system', 'server.start', 'success', 'system', 'system', 'job', 's1', 'v1')`
)

func refusedBy(t *testing.T, raw *dbtest.Database, code, constraint, sql string, args ...any) {
	t.Helper()
	_, err := raw.SQLDB(t).ExecContext(t.Context(), sql, args...)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code || pgErr.ConstraintName != constraint {
		t.Errorf("%s = %v, want %s on %s", sql, err, code, constraint)
	}
}

func TestALoginStateIsFoundByItsHashesAndGoesWithItsClientAndUser(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	hash := func(b byte) []byte { return []byte(strings.Repeat(string(b), 32)) }
	raw.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ('client', 'Claude Code', ARRAY['https://a.example/cb'])`)
	user := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'ada', 'ada@example.com', 'Ada') RETURNING id::text`)
	soon := `now() + interval '1 minute'`

	raw.Exec(t, `INSERT INTO login_states (kind, state_hash, data, expires_at) VALUES ('oidc', $1, '{"nonce": "n", "return_to": "/"}', `+soon+`)`, hash('a'))
	raw.Exec(t, `INSERT INTO login_states (kind, client_id, data, expires_at) VALUES ('oauth', 'client', '{"state": "echoed"}', `+soon+`)`)
	raw.Exec(t, `INSERT INTO login_states (kind, user_id, code_hash, data, expires_at) VALUES ('cli', $1, $2, '{"state": "s"}', `+soon+`)`, user, hash('d'))
	if got := rawScalar[string](t, raw, `SELECT data->>'state' FROM login_states WHERE kind = 'oauth'`); got != "echoed" {
		t.Errorf("the OAuth state reads %q, want it kept raw in data", got)
	}

	refusedBy(t, raw, uniqueViolation, "login_states_state_hash_key", `INSERT INTO login_states (kind, state_hash, expires_at) VALUES ('oidc', $1, `+soon+`)`, hash('a'))
	refusedBy(t, raw, uniqueViolation, "login_states_code_hash_key", `INSERT INTO login_states (kind, user_id, code_hash, expires_at) VALUES ('cli', $1, $2, `+soon+`)`, user, hash('d'))
	refusedBy(t, raw, foreignKeyViolation, "login_states_client_id_fkey", `INSERT INTO login_states (kind, client_id, expires_at) VALUES ('oauth', 'missing', `+soon+`)`)

	raw.Exec(t, `DELETE FROM users WHERE id = $1`, user)
	raw.Exec(t, `DELETE FROM oauth_clients WHERE id = 'client'`)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM login_states`); n != 1 {
		t.Errorf("%d login states survive their user and their client, want the OIDC one only", n)
	}
}

func TestPresenceIsKeyedByItsId(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	raw.Exec(t, `INSERT INTO presence (id, kind, version) VALUES ('server-1', 'server', 'v1')`)
	raw.Exec(t, `INSERT INTO presence (id, kind, principal_kind, client) VALUES ('mcp:one', 'worker', 'mcp', 'harness')`)
	refusedBy(t, raw, uniqueViolation, "presence_pkey", `INSERT INTO presence (id, kind) VALUES ('server-1', 'server')`)
}

func TestAJobStartsWithAnEmptyState(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	raw.Exec(t, `INSERT INTO jobs (name, every_seconds, next_run_at) VALUES ('audit_export', 60, now())`)
	if got := rawScalar[string](t, raw, `SELECT state::text FROM jobs WHERE name = 'audit_export'`); got != "{}" {
		t.Errorf("a new job's state reads %s, want {}", got)
	}
	raw.Exec(t, `UPDATE jobs SET state = '{"xid": "7", "seq": 3}' WHERE name = 'audit_export'`)
}

func TestAnAuditEventIsInstallScopedIfAndOnlyIfItHasNoWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	raw.Exec(t, `SELECT audit_events_add_partition(current_date)`)
	raw.Exec(t, insertInstallAudit)
	raw.Exec(t, insertWorkspaceAudit, workspace.DefaultID)
	refusedBy(t, raw, checkViolation, "audit_events_scope_check", `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES (NULL, gen_random_uuid(), now(), 'auth', 'login.refused', 'denied', 'anonymous', 'user', 'api', 's1', 'v1')`)
	refusedBy(t, raw, checkViolation, "audit_events_scope_check", `INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES ($1, 'install', gen_random_uuid(), now(), 'auth', 'login.refused', 'denied', 'anonymous', 'user', 'api', 's1', 'v1')`, workspace.DefaultID)
	if got := rawScalar[string](t, raw, `SELECT scope FROM audit_events WHERE action = 'server.start'`); got != "workspace" {
		t.Errorf("a workspace event has scope %q", got)
	}
}

func TestAWorkspaceWritesInstallAuditRowsButOnlyTheOwnerPathReadsThem(t *testing.T) {
	t.Parallel()
	raw, d := oneConnection(t, "")
	if !enforced(t, d) {
		t.Fatal("row security reads as not enforced")
	}
	raw.Exec(t, `SELECT audit_events_add_partition(current_date)`)
	raw.Exec(t, insertInstallAudit)
	raw.Exec(t, insertWorkspaceAudit, workspace.DefaultID)

	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM audit_events WHERE action = 'login.refused'`); n != 1 {
		t.Errorf("the owner path reads %d install rows, want 1", n)
	}
	ctx := workspace.With(t.Context(), workspace.Default())
	scoped := db.ScopedPool(d)
	var n int
	if err := scoped.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'login.refused'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a workspace reads %d install rows, %v, want none", n, err)
	}
	if err := scoped.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'server.start'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("a workspace reads %d of its own audit rows, %v, want 1", n, err)
	}
	if _, err := scoped.Exec(ctx, insertInstallAudit); err != nil {
		t.Errorf("a workspace's transaction recording an install event = %v", err)
	}
	if err := scoped.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'login.refused'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a workspace reads %d install rows after writing one, %v, want none", n, err)
	}
	for _, refused := range []string{
		`INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES (gen_random_uuid(), 'workspace', gen_random_uuid(), now(), 'auth', 'login.refused', 'denied', 'anonymous', 'user', 'api', 's1', 'v1')`,
		`INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES (gen_random_uuid(), 'install', gen_random_uuid(), now(), 'auth', 'login.refused', 'denied', 'anonymous', 'user', 'api', 's1', 'v1')`,
	} {
		_, err := scoped.Exec(ctx, refused)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != insufficientPrivilege {
			t.Errorf("a workspace inserting a row of another workspace = %v, want a row-level security refusal", err)
		}
	}
	tag, err := scoped.Exec(ctx, `UPDATE audit_events SET reason = 'x' WHERE action = 'login.refused'`)
	if err != nil || tag.RowsAffected() != 0 {
		t.Errorf("a workspace updated install rows: %v, %v", tag, err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM audit_events WHERE scope = 'install' AND reason IS NULL`); n != 2 {
		t.Errorf("the owner path reads %d unchanged install rows, want 2", n)
	}
}
