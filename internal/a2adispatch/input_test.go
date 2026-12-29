package a2adispatch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

type mayRun func(auth.Principal) bool

func (m mayRun) MayRunA2A(_ context.Context, by auth.Principal, _ pgtype.UUID) (bool, error) {
	return m(by), nil
}

func (w *world) askInThread(by auth.Principal, prompt string) (revisions.Run, pgtype.UUID) {
	w.t.Helper()
	run := w.ask(by, prompt)
	var chat pgtype.UUID
	err := w.d.InTx(w.t.Context(), func(q *dbsqlc.Queries) error {
		if err := q.AddAgentConversation(w.t.Context(), w.agent); err != nil {
			return err
		}
		var err error
		chat, err = q.GetAgentConversation(w.t.Context(), w.agent)
		return err
	})
	if err != nil {
		w.t.Fatal(err)
	}
	var root pgtype.UUID
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO messages (workspace_id, conversation_id, kind, state, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'system', 'sent', 'agent', $2, 'Pager bot', 'Run now') RETURNING id`, chat, w.agent).Scan(&root); err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `UPDATE runs SET conversation_id = $2, message_id = $3, thread_id = $3 WHERE id = $1`, run.ID, chat, root)
	return w.state(run.ID), chat
}

func (w *world) until(id pgtype.UUID, state revisions.State) revisions.Run {
	w.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		w.later()
		w.pass()
		row := w.state(id)
		if row.State == string(state) || time.Now().After(deadline) {
			return row
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), query, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) reply(by auth.Principal, run revisions.Run, chat pgtype.UUID, text string) error {
	w.t.Helper()
	return w.d.InTx(w.t.Context(), func(q *dbsqlc.Queries) error {
		asked, err := w.runs.LockAsked(w.t.Context(), q, by, w.agent, chat, run.ThreadID)
		if err != nil {
			return err
		}
		var posted string
		insert := `INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, state, author_kind, author_id, author_name, body)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'message', 'sent', 'user', $3, $4, $5) RETURNING id::text`
		if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), insert, chat, run.ThreadID, by.ID, by.Name, text).Scan(&posted); err != nil {
			return err
		}
		var message pgtype.UUID
		if err := message.Scan(posted); err != nil {
			return err
		}
		_, err = w.runs.AnswerAsked(w.t.Context(), q, asked, revisions.Answer{MessageID: message, Text: text})
		return err
	})
}

const question = "Which region should I look at?"

func TestAnA2AAgentThatAsksForInputParksItsRunAndAnAnswerContinuesTheSameTask(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired, a2a.StateWorking, a2a.StateCompleted}, Question: question})
	w.runs.A2ARunnersWith(mayRun(func(by auth.Principal) bool { return by.ID == w.owner.ID }))
	run, chat := w.askInThread(w.owner, "Why is checkout slow?")

	parked := w.until(run.ID, revisions.StateInputRequired)
	if parked.State != string(revisions.StateInputRequired) {
		t.Fatalf("run %s, want input_required", parked.State)
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE id = $1 AND lease_until IS NULL`, run.ID); n != 1 {
		t.Error("a parked run keeps its lease")
	}
	if n := w.tokens(run.ID); n != 0 {
		t.Errorf("a parked run keeps %d tokens", n)
	}
	task := w.taskOf(run)
	if got, err := w.dialFake().Get(t.Context(), task); err != nil || got.State != a2a.StateInputRequired {
		t.Errorf("task %s, %v; want it left waiting, not canceled", got.State, err)
	}
	for range 3 {
		w.later()
		w.pass()
	}
	asked := `SELECT count(*) FROM messages WHERE thread_id = $1 AND author_kind = 'agent' AND author_id = $2 AND body = $3`
	if n := w.count(asked, run.ThreadID, w.agent, question); n != 1 {
		t.Errorf("the thread holds %d copies of the question, want 1", n)
	}
	if n := w.count(`SELECT count(*) FROM activity WHERE type = 'run.input_requested' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("run.input_requested written %d times, want 1", n)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateInputRequired) || len(w.fake.Received()) != 1 {
		t.Errorf("run %s after %d messages to the agent, want it parked with one", got.State, len(w.fake.Received()))
	}

	stranger := w.user("Grace")
	if err := w.reply(stranger, run, chat, "us-east"); !errors.Is(err, revisions.ErrAssigneeUnavailable) {
		t.Fatalf("a reply from someone who may not run the agent: %v", err)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateInputRequired) || len(w.fake.Received()) != 1 {
		t.Errorf("run %s after a refused reply, want it still parked", got.State)
	}

	var atSend record
	w.onCall = func() {
		w.saveFinding(run)
		atSend = w.record(run)
	}
	if err := w.reply(w.owner, run, chat, "eu-west"); err != nil {
		t.Fatal(err)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateQueued) || got.Attempts != parked.Attempts-1 {
		t.Errorf("run %s with attempt %d after the answer, want queued and the attempt handed back", got.State, got.Attempts)
	}
	if err := w.reply(w.owner, run, chat, "again"); !errors.Is(err, revisions.ErrNothingAsked) {
		t.Errorf("a second answer to the same question: %v", err)
	}

	done := w.settled(run.ID)
	if done.State != string(revisions.StateSucceeded) {
		t.Fatalf("run %s (%s), want succeeded", done.State, done.Error.String)
	}
	if atSend.Answered != "" {
		t.Errorf("the answer was marked sent (%q) before it went out", atSend.Answered)
	}
	if w.record(run).Answered == "" {
		t.Error("the answer was not marked sent after it went out")
	}
	received := w.fake.Received()
	if len(received) != 2 {
		t.Fatalf("the agent received %d messages, want the hand-off and the answer", len(received))
	}
	if second := received[1]; second.TaskID != task || second.ContextID != received[0].ContextID || second.Text != "eu-west" || len(second.Data) != 0 {
		t.Errorf("the answer went out as %+v, want a continuation of task %s with the answer as its text", second, task)
	}
	if n := w.count(asked, run.ThreadID, w.agent, question); n != 1 {
		t.Errorf("the thread holds %d copies of the question after the answer, want 1", n)
	}
}

func TestAnAnswerIsNeverSentToTheAgentTwice(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired, a2a.StateWorking}, Question: question})
	w.runs.A2ARunnersWith(mayRun(func(auth.Principal) bool { return true }))
	run, chat := w.askInThread(w.owner, "Why is checkout slow?")
	w.until(run.ID, revisions.StateInputRequired)
	if err := w.reply(w.owner, run, chat, "eu-west"); err != nil {
		t.Fatal(err)
	}
	w.pass()
	for range 3 {
		w.later()
		w.pass()
	}
	if n := len(w.fake.Received()); n != 2 {
		t.Errorf("the agent received %d messages, want the hand-off and one answer", n)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("run %s, want it following the continued task", got.State)
	}
}

func TestCancelingAParkedRunEndsItAndNothingIsSentAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired}, Question: question})
	w.runs.A2ARunnersWith(mayRun(func(auth.Principal) bool { return true }))
	w.runs.HeldTasksWith(w.dispatcher())
	run, chat := w.askInThread(w.owner, "Why is checkout slow?")
	w.until(run.ID, revisions.StateInputRequired)
	task := w.taskOf(run)

	canceled, err := w.runs.Cancel(t.Context(), run.ID, w.owner)
	if err != nil {
		t.Fatal(err)
	}
	if canceled.State != string(revisions.StateCanceled) {
		t.Fatalf("run %s, want canceled at once", canceled.State)
	}
	if got, err := w.dialFake().Get(t.Context(), task); err != nil || got.State != a2a.StateCanceled {
		t.Errorf("task %s, %v; want it canceled with its run", got.State, err)
	}
	_, _ = w.runs.Cancel(t.Context(), run.ID, w.owner)
	if got := w.fake.Canceled(); len(got) != 1 || got[0] != task {
		t.Errorf("the agent was told to cancel %v, want its task once", got)
	}
	for range 3 {
		w.later()
		w.pass()
	}
	if n := len(w.fake.Received()); n != 1 {
		t.Errorf("the agent received %d messages after the cancel, want only the hand-off", n)
	}
	if err := w.reply(w.owner, run, chat, "eu-west"); !errors.Is(err, revisions.ErrNothingAsked) {
		t.Errorf("an answer to a canceled run: %v", err)
	}
}

func TestDeletingAnAgentEndsItsParkedRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired}, Question: question})
	run, _ := w.askInThread(w.owner, "Why is checkout slow?")
	w.until(run.ID, revisions.StateInputRequired)

	err := w.d.InTxWithSavepoints(t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		ended, err := w.runs.EndRunsOfDeletedAgent(t.Context(), q, savepoint, w.agent)
		if err == nil && len(ended) != 1 {
			t.Errorf("ended %d runs, want the parked one", len(ended))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateFailed) {
		t.Errorf("run %s, want failed", got.State)
	}
}

func TestTheSameQuestionOfTheSameClaimIsPostedOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run, _ := w.askInThread(w.owner, "Why is checkout slow?")
	w.pass()
	held := w.state(run.ID)
	runs := conversations.NewRuns()
	for range 2 {
		err := w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			_, err := runs.AgentAsked(t.Context(), q, held, question)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := w.count(`SELECT count(*) FROM messages WHERE thread_id = $1 AND body = $2`, run.ThreadID, question); n != 1 {
		t.Errorf("the thread holds %d copies of the question, want 1", n)
	}
}

func TestARunWithNoThreadFailsWhenItsAgentAsksForInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired}, Question: question})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.d.Exec(t, `UPDATE runs SET conversation_id = NULL, message_id = NULL, thread_id = NULL WHERE id = $1`, run.ID)

	got := w.settled(run.ID)
	if got.State != string(revisions.StateFailed) || got.FailureCode.String != string(revisions.FailureAgentFailed) || got.Error.String != messageInputRequired {
		t.Errorf("run %s with failure %q: %q, want it failed with %q", got.State, got.FailureCode.String, got.Error.String, messageInputRequired)
	}
	if task, err := w.dialFake().Get(t.Context(), w.taskOf(run)); err != nil || task.State != a2a.StateCanceled {
		t.Errorf("task %s, %v; want canceled", task.State, err)
	}
}

func both(first, second func() error) [2]error {
	var out [2]error
	var done sync.WaitGroup
	done.Add(2)
	go func() { defer done.Done(); out[0] = first() }()
	go func() { defer done.Done(); out[1] = second() }()
	done.Wait()
	return out
}

func TestTwoRepliesToOneQuestionSendOneAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired, a2a.StateWorking}, Question: question})
	w.runs.A2ARunnersWith(mayRun(func(auth.Principal) bool { return true }))
	run, chat := w.askInThread(w.owner, "Why is checkout slow?")
	w.until(run.ID, revisions.StateInputRequired)

	ended := both(
		func() error { return w.reply(w.owner, run, chat, "eu-west") },
		func() error { return w.reply(w.owner, run, chat, "us-east") },
	)
	if (ended[0] == nil) == (ended[1] == nil) {
		t.Fatalf("replies ended %v, want exactly one to be taken", ended)
	}
	for _, err := range ended {
		if err != nil && !errors.Is(err, revisions.ErrNothingAsked) {
			t.Errorf("the reply that lost: %v", err)
		}
	}
	for range 3 {
		w.later()
		w.pass()
	}
	received := w.fake.Received()
	if len(received) != 2 || received[1].Text != "eu-west" && received[1].Text != "us-east" {
		t.Errorf("the agent received %+v, want the hand-off and one answer", received)
	}
}

func TestAReplyAndACancelEndInOneCancelAndOneCancelOfTheTask(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired, a2a.StateWorking}, Question: question})
	w.runs.A2ARunnersWith(mayRun(func(auth.Principal) bool { return true }))
	w.runs.HeldTasksWith(w.dispatcher())
	run, chat := w.askInThread(w.owner, "Why is checkout slow?")
	w.until(run.ID, revisions.StateInputRequired)
	task := w.taskOf(run)

	ended := both(
		func() error { return w.reply(w.owner, run, chat, "eu-west") },
		func() error { _, err := w.runs.Cancel(t.Context(), run.ID, w.owner); return err },
	)
	if ended[0] != nil && !errors.Is(ended[0], revisions.ErrNothingAsked) || ended[1] != nil {
		t.Fatalf("reply %v, cancel %v", ended[0], ended[1])
	}
	for range 3 {
		w.later()
		w.pass()
	}
	if got := w.state(run.ID); got.State != string(revisions.StateCanceled) {
		t.Errorf("run %s, want canceled", got.State)
	}
	if got := w.fake.Canceled(); len(got) != 1 || got[0] != task {
		t.Errorf("the agent was told to cancel %v, want its task once", got)
	}
	if n := len(w.fake.Received()); n != 1 {
		t.Errorf("the agent received %d messages, want only the hand-off", n)
	}
}

func TestTwoCancelsOfAParkedRunTellTheAgentOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired}, Question: question})
	w.runs.HeldTasksWith(w.dispatcher())
	run, _ := w.askInThread(w.owner, "Why is checkout slow?")
	w.until(run.ID, revisions.StateInputRequired)
	cancel := func() error { _, err := w.runs.Cancel(t.Context(), run.ID, w.owner); return err }

	if ended := both(cancel, cancel); ended[0] != nil && ended[1] != nil {
		t.Fatalf("both cancels failed: %v", ended)
	}
	if got := w.fake.Canceled(); len(got) != 1 {
		t.Errorf("the agent was told to cancel %v, want one call", got)
	}
}
