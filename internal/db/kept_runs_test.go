package db_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
)

const runRecord = `SELECT concat_ws('|', r.state, r.kind, r.dashboard_id, run_prompt(r.input, r.message_id), r.usage ->> 'cost_usd',
  (SELECT a.markdown || a.dashboard_id::text || a.observation_id::text FROM answers a WHERE a.run_id = r.id),
  (SELECT count(*) FROM run_events e WHERE e.run_id = r.id), (SELECT count(*) FROM run_outputs o WHERE o.run_id = r.id))
FROM runs r WHERE r.id = $1`

type recordedRun struct {
	run, board, observation, folder, user string
}

func recordRunIn(t *testing.T, raw *dbtest.Database, visibility string, personal bool) recordedRun {
	t.Helper()
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	user := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups, deactivated_at) VALUES ('test', 'bea', 'bea@example.com', 'Bea', '{}', now()) RETURNING id::text`)
	raw.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, w.aID, user)
	folder := folderIn(w.a, t, q, "Ops").ID
	if personal {
		folder = pgUUID(t, rawScalar[string](t, raw, `SELECT id::text FROM folders WHERE owner_id = $1`, user))
	}
	board, obs := dashboardIn(w.a, t, q, folder, w.user, "CPU"), observationIn(w.a, t, q, folder, w.user, "Checkout")
	chat, message, run := uuid.New(), uuid.New(), uuid.New()
	var owner, ownerKind any
	if visibility == "private" {
		owner, ownerKind = w.user, "user"
	}
	raw.Exec(t, `INSERT INTO conversations (id, workspace_id, subject_kind, dashboard_id, visibility, owner_kind, owner_id) VALUES ($1, $2, 'dashboard', $3, $4, $5, $6)`, chat, w.aID, board.ID, visibility, ownerKind, owner)
	raw.Exec(t, `INSERT INTO messages (id, workspace_id, conversation_id, kind, state, author_kind, author_id, author_name, body, refs) VALUES ($1, $2, $3, 'message', 'sent', 'user', $4, 'Ada', 'Why is CPU high?', '{}')`, message, w.aID, chat, w.user)
	raw.Exec(t, `INSERT INTO runs (id, workspace_id, conversation_id, message_id, thread_id, dashboard_id, kind, intent, state, usage, finished_at, requested_by_kind, requested_by_id, requested_by_name, origin)
VALUES ($1, $2, $3, $4, $4, $5, 'ask', 'ask', 'succeeded', '{"cost_usd": 0.42}', now(), 'user', $6, 'Ada', 'user')`, run, w.aID, chat, message, board.ID, w.user)
	raw.Exec(t, `INSERT INTO answers (workspace_id, answer_id, run_id, dashboard_id, observation_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
VALUES ($1, $2, $2, $3, $4, 'Cause', 'A batch job', now() - interval '1 hour', now(), 'user', $5, 'Ada')`, w.aID, run, board.ID, obs.ID, w.user)
	raw.Exec(t, `INSERT INTO activity (workspace_id, type, target_kind, target_id, dashboard_id, folder_id, actor_kind, actor_id, actor_name, data) VALUES ($1, 'dashboard.created', 'dashboard', $2, $2, $3, 'user', $4, 'Ada', '{}')`, w.aID, board.ID, folder, w.user)
	return recordedRun{run: run.String(), board: board.ID.String(), observation: obs.ID.String(), folder: uuid.UUID(folder.Bytes).String(), user: user}
}

func TestADeleteKeepsTheRunsWithTheirPromptAnswerAndCost(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		visibility string
		personal   bool
		remove     func(t *testing.T, raw *dbtest.Database, r recordedRun)
	}{
		"a dashboard with a private chat": {"private", false, func(t *testing.T, raw *dbtest.Database, r recordedRun) {
			raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, r.board)
		}},
		"a dashboard with a shared chat": {"shared", false, func(t *testing.T, raw *dbtest.Database, r recordedRun) {
			raw.Exec(t, `DELETE FROM conversations WHERE dashboard_id = $1`, r.board)
			raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, r.board)
		}},
		"an observation": {"shared", false, func(t *testing.T, raw *dbtest.Database, r recordedRun) {
			raw.Exec(t, `DELETE FROM observations WHERE id = $1`, r.observation)
		}},
		"one message": {"shared", false, func(t *testing.T, raw *dbtest.Database, _ recordedRun) {
			raw.Exec(t, `DELETE FROM messages`)
		}},
		"a user with a personal dashboard": {"private", true, func(t *testing.T, raw *dbtest.Database, r recordedRun) {
			raw.Exec(t, `DELETE FROM users WHERE id = $1`, r.user)
			if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM dashboards WHERE id = $1`, r.board); n != 0 {
				t.Error("the personal dashboard outlived its owner")
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw := dbtest.New(t)
			r := recordRunIn(t, raw, tc.visibility, tc.personal)
			before := rawScalar[string](t, raw, runRecord, r.run)
			tc.remove(t, raw, r)
			if after := rawScalar[string](t, raw, runRecord, r.run); after != before {
				t.Errorf("the run reads\n%s\nafter the delete, want\n%s", after, before)
			}
		})
	}
}

func TestActivityKeepsTheIdOfItsDeletedFolder(t *testing.T) {
	t.Parallel()
	for _, personal := range []bool{false, true} {
		raw := dbtest.New(t)
		r := recordRunIn(t, raw, "private", personal)
		if personal {
			raw.Exec(t, `DELETE FROM users WHERE id = $1`, r.user)
		} else {
			raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, r.board)
			raw.Exec(t, `DELETE FROM observations WHERE id = $1`, r.observation)
			raw.Exec(t, `DELETE FROM folders WHERE id = $1`, r.folder)
		}
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM folders WHERE id = $1`, r.folder); n != 0 {
			t.Fatal("the folder was not deleted")
		}
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM activity WHERE type = 'dashboard.created' AND folder_id = $1`, r.folder); n != 1 {
			t.Errorf("%d entries keep the id of the deleted folder, want 1 (personal %t)", n, personal)
		}
	}
}

func TestARunStartedWhileItsAgentIsDeletedIsRefused(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	agent := raw.AgentOfKind(t, uuid.UUID(w.user.Bytes).String(), dbtest.AgentCases[1])
	deleting, err := raw.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = deleting.Rollback() }()
	if _, err := deleting.ExecContext(t.Context(), `DELETE FROM agents WHERE id = $1`, agent); err != nil {
		t.Fatal(err)
	}
	inserted := make(chan error, 1)
	go func() {
		_, err := raw.SQLDB(t).ExecContext(t.Context(), `INSERT INTO runs (workspace_id, kind, intent, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin)
VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', $1, 'user', $2, 'Ada', 'user')`, agent, w.user)
		inserted <- err
	}()
	for rawScalar[int](t, raw, `SELECT count(*)::int FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`) == 0 {
		select {
		case err := <-inserted:
			t.Fatalf("the insert did not wait for the delete: %v", err)
		default:
		}
	}
	if err := deleting.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-inserted; sqlState(err) != foreignKeyViolation {
		t.Errorf("a run of an agent deleted meanwhile = %v, want a foreign key refusal", err)
	}
}
