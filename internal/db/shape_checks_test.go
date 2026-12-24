package db_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAnObservationLinkIsAPinOrALinkWithTheColumnsItsWriterSets(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	ops := folderIn(w.a, t, q, "Ops")
	board := dashboardIn(w.a, t, q, ops.ID, w.user, "Board")
	obs := observationIn(w.a, t, q, ops.ID, w.user, "Outage")
	if err := blockIn(w.a, q, obs.ID, w.user, pgtype.UUID{}, 0); err != nil {
		t.Fatal(err)
	}
	_, err := q.InsertAnnotation(w.a, dbsqlc.InsertAnnotationParams{DashboardID: board.ID, TimeFrom: pgtype.Timestamptz{Time: time.Now(), Valid: true}, Text: "deploy", Tags: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	scalar := func(query string) any { return rawScalar[string](t, raw, query, w.aID) }
	base := []any{
		w.aID,
		scalar(`SELECT id::text FROM observations WHERE workspace_id = $1::uuid`),
		scalar(`SELECT id::text FROM dashboards WHERE workspace_id = $1::uuid AND title = 'Board'`),
	}
	block := scalar(`SELECT id::text FROM observation_blocks WHERE workspace_id = $1::uuid`)
	pinned := scalar(`SELECT id::text FROM annotations WHERE workspace_id = $1::uuid`)
	user := rawScalar[string](t, raw, `SELECT id::text FROM users LIMIT 1`)
	with := func(extra ...any) []any { return append(append([]any{}, base...), extra...) }
	insert := func(columns, values string) string {
		return `INSERT INTO observation_links (workspace_id, observation_id, dashboard_id, ` + columns + `) VALUES ($1::uuid, $2::uuid, $3::uuid, ` + values + `)`
	}
	const shape = "observation_links_shape_check"
	refusedBy(t, raw, checkViolation, shape, insert("kind", `'bogus'`), base...)
	refusedBy(t, raw, checkViolation, shape, insert("kind", `'pin'`), base...)
	refusedBy(t, raw, checkViolation, shape, insert("kind, annotation_id, block_id", `'pin', $4::uuid, $5::uuid`), with(pinned, block)...)
	refusedBy(t, raw, checkViolation, shape, insert("kind, annotation_id, created_by_kind, created_by_id", `'pin', $4::uuid, 'user', $5::uuid`), with(pinned, user)...)
	refusedBy(t, raw, checkViolation, shape, insert("kind", `'link'`), base...)
	refusedBy(t, raw, checkViolation, shape, insert("kind, annotation_id, created_by_kind, created_by_id", `'link', $4::uuid, 'user', $5::uuid`), with(pinned, user)...)
	refusedBy(t, raw, checkViolation, "observation_links_created_by_kind_check", insert("kind, created_by_kind, created_by_id", `'link', 'agent', $4::uuid`), with(user)...)
	raw.Exec(t, insert("kind, annotation_id", `'pin', $4::uuid`), with(pinned)...)
	raw.Exec(t, insert("kind, created_by_kind, created_by_id, block_id", `'link', 'service_account', $4::uuid, $5::uuid`), with(user, block)...)
}

func TestALoginStateHoldsOnlyTheKeyOfItsKind(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	raw.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ('client', 'Agent', ARRAY['https://a.example/cb'])`)
	user := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'ada', 'ada@example.com', 'Ada') RETURNING id::text`)
	const shape = "login_states_shape_check"
	soon := `now() + interval '1 minute'`
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO login_states (kind, state_hash, expires_at) VALUES ('other', sha256('a'::bytea), `+soon+`)`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO login_states (kind, expires_at) VALUES ('oidc', `+soon+`)`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO login_states (kind, state_hash, client_id, expires_at) VALUES ('oidc', sha256('a'::bytea), 'client', `+soon+`)`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO login_states (kind, expires_at) VALUES ('oauth', `+soon+`)`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO login_states (kind, client_id, code_hash, expires_at) VALUES ('oauth', 'client', sha256('b'::bytea), `+soon+`)`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO login_states (kind, expires_at) VALUES ('cli', `+soon+`)`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO login_states (kind, user_id, state_hash, expires_at) VALUES ('cli', $1::uuid, sha256('c'::bytea), `+soon+`)`, user)
	raw.Exec(t, `INSERT INTO login_states (kind, state_hash, expires_at) VALUES ('oidc', sha256('a'::bytea), `+soon+`)`)
	raw.Exec(t, `INSERT INTO login_states (kind, client_id, expires_at) VALUES ('oauth', 'client', `+soon+`)`)
	raw.Exec(t, `INSERT INTO login_states (kind, user_id, code_hash, expires_at) VALUES ('cli', $1::uuid, sha256('d'::bytea), `+soon+`)`, user)
}

func TestPresenceIsAServerWithNoPrincipalOrAWorkerOfAGrantOrAServiceAccount(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	const shape = "presence_shape_check"
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO presence (id, kind) VALUES ('a', 'other')`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO presence (id, kind, principal_kind) VALUES ('b', 'server', 'mcp')`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO presence (id, kind, principal_id) VALUES ('c', 'server', gen_random_uuid())`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO presence (id, kind) VALUES ('d', 'worker')`)
	refusedBy(t, raw, checkViolation, shape, `INSERT INTO presence (id, kind, principal_kind) VALUES ('e', 'worker', 'builtin')`)
	raw.Exec(t, `INSERT INTO presence (id, kind) VALUES ('f', 'server')`)
	raw.Exec(t, `INSERT INTO presence (id, kind, principal_kind, principal_id) VALUES ('g', 'worker', 'service_account', gen_random_uuid())`)
}
