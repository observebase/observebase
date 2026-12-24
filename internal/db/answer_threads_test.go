package db_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
)

type answerThread struct {
	finding, root, reply uuid.UUID
}

type answerThreads struct {
	t    *testing.T
	raw  *dbtest.Database
	ws   string
	user uuid.UUID
	chat uuid.UUID
}

func newAnswerThreads(t *testing.T) (answerThreads, twoWorkspaces) {
	t.Helper()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	chat := uuid.New()
	raw.Exec(t, `INSERT INTO conversations (id, workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, $2, 'home', 'private', 'user', $3)`, chat, w.aID, w.user)
	return answerThreads{t: t, raw: raw, ws: w.aID, user: uuid.UUID(w.user.Bytes), chat: chat}, w
}

func (a answerThreads) inWorkspace(ws string) answerThreads {
	a.t.Helper()
	chat := uuid.New()
	a.raw.Exec(a.t, `INSERT INTO conversations (id, workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, $2, 'home', 'private', 'user', $3)`, chat, ws, a.user)
	a.ws, a.chat = ws, chat
	return a
}

func (a answerThreads) answer(dashboard, observation any) answerThread {
	a.t.Helper()
	run, finding := uuid.New(), uuid.New()
	a.raw.Exec(a.t, `INSERT INTO runs (id, workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, dashboard_id)
VALUES ($1, $2, 'ask', 'ask', 'user', $3, 'Ada', 'user', $4)`, run, a.ws, a.user, dashboard)
	a.raw.Exec(a.t, `INSERT INTO answers (id, workspace_id, answer_id, run_id, dashboard_id, observation_id, title, markdown, evidence, time_from, time_to, created_by_kind, created_by_id, created_by_name)
VALUES ($1, $2, $3, $3, $4, $5, 'Cause', 'text', '[]', now() - interval '1 hour', now(), 'user', $6, 'Ada')`, finding, a.ws, run, dashboard, observation, a.user)
	return a.thread(finding, run)
}

func (a answerThreads) thread(finding, run uuid.UUID) answerThread {
	a.t.Helper()
	th := answerThread{finding: finding, root: uuid.New(), reply: uuid.New()}
	a.raw.Exec(a.t, `INSERT INTO messages (id, workspace_id, conversation_id, kind, state, author_kind, author_id, author_name, body, refs)
VALUES ($1, $2, $3, 'message', 'sent', 'user', $4, 'Ada', 'Where from?', jsonb_build_object('anchor', jsonb_build_object('kind', 'answer', 'run_id', $5::text, 'finding_id', $6::text)))`,
		th.root, a.ws, a.chat, a.user, run, finding)
	a.raw.Exec(a.t, `INSERT INTO messages (id, workspace_id, conversation_id, thread_id, reply_to_id, kind, state, author_kind, author_id, author_name, body, refs)
VALUES ($1, $2, $3, $4, $4, 'message', 'sent', 'user', $5, 'Ada', 'Here', '{}')`, th.reply, a.ws, a.chat, th.root, a.user)
	a.raw.Exec(a.t, `INSERT INTO message_reactions (workspace_id, message_id, actor_kind, actor_id, actor_name, emoji) VALUES ($1, $2, 'user', $3, 'Ada', 'eyes')`, a.ws, th.reply, a.user)
	return th
}

func (a answerThreads) requireGone(th answerThread) {
	a.t.Helper()
	if got := rawScalar[int](a.t, a.raw, `SELECT count(*)::int FROM messages WHERE id = ANY($1::uuid[]) OR refs #>> '{anchor,finding_id}' = $2`, []string{th.root.String(), th.reply.String()}, th.finding.String()); got != 0 {
		a.t.Errorf("%d messages anchored to the answer %s are left", got, th.finding)
	}
	if got := rawScalar[int](a.t, a.raw, `SELECT count(*)::int FROM message_reactions WHERE message_id = $1`, th.reply); got != 0 {
		a.t.Errorf("%d reactions on the thread of the answer %s are left", got, th.finding)
	}
}

func (a answerThreads) requireKept(th answerThread) {
	a.t.Helper()
	if got := rawScalar[int](a.t, a.raw, `SELECT count(*)::int FROM messages WHERE id = ANY($1::uuid[])`, []string{th.root.String(), th.reply.String()}); got != 2 {
		a.t.Errorf("the thread of the answer %s has %d of its 2 messages, want both", th.finding, got)
	}
}

func TestDeletingARunDeletesTheThreadOfItsUnsavedAnswerOnly(t *testing.T) {
	t.Parallel()
	a, w := newAnswerThreads(t)
	q := a.raw.Queries()
	obs := observationIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Checkout")
	unsaved, saved := a.answer(nil, nil), a.answer(nil, obs.ID)

	a.raw.Exec(t, `DELETE FROM runs WHERE id = (SELECT run_id FROM answers WHERE id = $1)`, unsaved.finding)
	a.raw.Exec(t, `DELETE FROM runs WHERE id = (SELECT run_id FROM answers WHERE id = $1)`, saved.finding)

	a.requireGone(unsaved)
	a.requireKept(saved)
}

func TestAnAnswerOfNoRunGoesWithItsDashboardOrObservation(t *testing.T) {
	t.Parallel()
	a, w := newAnswerThreads(t)
	q := a.raw.Queries()
	ops := folderIn(w.a, t, q, "Ops").ID
	board, obs := dashboardIn(w.a, t, q, ops, w.user, "CPU"), observationIn(w.a, t, q, ops, w.user, "Checkout")
	saved := []answerThread{a.answer(nil, obs.ID), a.answer(board.ID, obs.ID)}
	a.raw.Exec(t, `UPDATE answers SET run_id = NULL`)
	kept := a.answer(board.ID, obs.ID)

	a.raw.Exec(t, `DELETE FROM observations WHERE id = $1`, obs.ID)
	a.raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, board.ID)

	for _, th := range saved {
		a.requireGone(th)
	}
	a.requireKept(kept)
}

func TestPurgingAWorkspaceInBatchesDeletesTheThreadsOfItsAnswers(t *testing.T) {
	t.Parallel()
	a, w := newAnswerThreads(t)
	purged, beside := a.inWorkspace(w.bID), a
	var gone, kept []answerThread
	for range 4 {
		gone = append(gone, purged.answer(nil, nil))
		kept = append(kept, beside.answer(nil, nil))
	}

	for {
		n, err := a.raw.DeleteWorkspaceRows(t.Context(), "answers", uuid.MustParse(w.bID), 3)
		if err != nil {
			t.Fatal(err)
		}
		if n < 3 {
			break
		}
	}

	for i := range gone {
		a.requireGone(gone[i])
		a.requireKept(kept[i])
	}
}
