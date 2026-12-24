package conversations_test

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func (w *world) parkedInPrivateChat(t *testing.T, owner auth.Principal, name string) parked {
	t.Helper()
	agent := w.a2aAgent(t, owner, name)
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id, responder_id) VALUES (`+workspaceLiteral+`, 'home', 'private', 'user', $1, $2) RETURNING id`, owner.ID, agent)
	root := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, $3, $4, 'Why is checkout slow?') RETURNING id`, chat, string(owner.Kind), owner.ID, owner.Name)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, 'agent', $3, $4, 'Which region?')`, chat, root, agent, name)
	run := w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, attempt, claim_epoch)
		VALUES (`+workspaceLiteral+`, $1, $2, $2, 'ask', 'ask', $3, $4, $5, 'user', 'input_required', $6, 1, 1) RETURNING id`, chat, root, string(owner.Kind), owner.ID, owner.Name, agent)
	return parked{chat: chat, thread: root, run: run, path: "/api/v1/chats/" + chat.String() + "/messages"}
}

func (w *world) openToA2A(t *testing.T, only auth.Principal) *switchableA2A {
	t.Helper()
	gate := &switchableA2A{}
	gate.may.Store(true)
	gate.active.Store(true)
	gate.only.Store(only.ID)
	w.svc.A2AAgentsWith(gate)
	w.queue.A2ARunnersWith(gate)
	return gate
}

func TestAReplyInAPrivateChatThreadWhileItsA2AAgentAsksAnswersAndResumesTheRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	body := `{"body":"eu-west","thread_id":"` + p.thread.String() + `","client_id":"0190a5c0-0000-7000-8000-0000000000d1"}`

	posted := w.postTo(t, "Ada", p.chat.String(), body, http.StatusCreated)
	if posted.ChatID != p.chat.String() || posted.ThreadID == nil || *posted.ThreadID != p.thread.String() || posted.To != "agent" ||
		posted.Run == nil || posted.Run.ID != p.run.String() || posted.Run.Status != "queued" || posted.Replayed {
		t.Fatalf("posted = %+v", posted)
	}
	for _, c := range []struct{ query, want string }{
		{`SELECT state FROM runs WHERE id = $1`, "queued"},
		{`SELECT session -> 'reply' ->> 'text' FROM runs WHERE id = $1`, "eu-west"},
		{`SELECT session -> 'reply' ->> 'message_id' FROM runs WHERE id = $1`, posted.MessageID},
	} {
		if got := w.text(t, c.query, p.run); got != c.want {
			t.Errorf("%s = %q, want %q", c.query, got, c.want)
		}
	}
	if got := w.text(t, `SELECT author_id::text || ' ' || thread_id::text || ' ' || body FROM messages WHERE id = $1`, id(t, posted.MessageID)); got != ada.ID+" "+p.thread.String()+" eu-west" {
		t.Errorf("the answer = %q", got)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("runs after the answer = %d, want the resumed one only", n)
	}

	again := w.api.do(t, "Ada", http.MethodPost, p.path, body)
	wantStatus(t, again, http.StatusOK)
	if replay := decode[deliveredBody](t, again); !replay.Replayed || replay.MessageID != posted.MessageID {
		t.Errorf("a repeated answer = %+v, want the first one replayed", replay)
	}
	if n, runs := w.count(t, `SELECT count(*) FROM messages WHERE thread_id = $1 AND body = 'eu-west'`, p.thread), w.count(t, `SELECT count(*) FROM runs`); n != 1 || runs != 1 {
		t.Errorf("after the repeat: %d answers and %d runs, want one each", n, runs)
	}
}

func TestAReplyInAPrivateChatThreadStartsATurnWhenNothingWasAsked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	w.exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, p.run)

	rec := w.api.do(t, "Ada", http.MethodPost, p.path, `{"body":"and carts?","thread_id":"`+p.thread.String()+`"}`)
	wantStatus(t, rec, http.StatusCreated)
	started := decode[deliveredBody](t, rec)
	if started.Run == nil || started.Run.ID == p.run.String() {
		t.Errorf("a reply while nothing was asked = %+v, want a new run", started)
	}
	if got := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run); got != "succeeded" {
		t.Errorf("the finished run is %s, want it left alone", got)
	}
}

func TestOnlyTheOwnerOfAPrivateChatAnswersItsAgentsQuestion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.user(t, "Grace", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	body := `{"body":"eu-west","thread_id":"` + p.thread.String() + `"}`

	for _, as := range []string{"Grace", "Root"} {
		if rec := w.api.do(t, as, http.MethodPost, p.path, body); rec.Code < 400 {
			t.Errorf("%s answered Ada's private chat: %d %s", as, rec.Code, rec.Body)
		}
	}
	if state, n := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run), w.count(t, `SELECT count(*) FROM messages WHERE thread_id = $1`, p.thread); state != "input_required" || n != 1 {
		t.Fatalf("after answers from others: state %s with %d messages in the thread, want input_required with the question only", state, n)
	}
}

func TestTwoAnswersToAPrivateChatsQuestionResumeItOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")

	var resumed atomic.Int32
	var done sync.WaitGroup
	for _, text := range []string{"eu-west", "us-east"} {
		done.Add(1)
		go func() {
			defer done.Done()
			rec := w.api.do(t, "Ada", http.MethodPost, p.path, `{"body":"`+text+`","thread_id":"`+p.thread.String()+`"}`)
			if rec.Code != http.StatusCreated {
				return
			}
			if posted := decode[deliveredBody](t, rec); posted.Run != nil && posted.Run.ID == p.run.String() {
				resumed.Add(1)
			}
		}()
	}
	done.Wait()

	if n := resumed.Load(); n != 1 {
		t.Errorf("%d answers resumed the waiting run, want exactly one", n)
	}
}

func TestAnAnswerAndACancelOfAPrivateChatsWaitingRunEndTheRunOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.openToA2A(t, ada)
	held := &heldCancels{}
	w.queue.HeldTasksWith(held)
	p := w.parkedInPrivateChat(t, ada, "Triage")

	var done sync.WaitGroup
	done.Add(2)
	go func() {
		defer done.Done()
		rec := w.api.do(t, "Ada", http.MethodPost, p.path, `{"body":"eu-west","thread_id":"`+p.thread.String()+`"}`)
		if rec.Code >= http.StatusInternalServerError {
			t.Errorf("answer = %d %s, want it taken, refused or started as a turn", rec.Code, rec.Body)
		}
	}()
	go func() {
		defer done.Done()
		if _, err := w.queue.Cancel(t.Context(), p.run, ada); err != nil {
			t.Errorf("cancel: %v", err)
		}
	}()
	done.Wait()

	if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run); state != "canceled" {
		t.Errorf("the waiting run is %s, want canceled", state)
	}
	if n := held.canceled.Load(); n != 1 {
		t.Errorf("the agent was told to cancel its task %d times, want once", n)
	}
}

func TestAPrivateChatsThreadCarriesTheQuestionItsAgentWaitsOnOnlyWhileItWaits(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.superuser(t, "Ada")
	w.user(t, "Grace", auth.RoleEditor)
	w.openToA2A(t, ada)
	w.superuser(t, "Root")
	waiting := w.parkedInPrivateChat(t, ada, "Triage")
	finished := w.parkedInPrivateChat(t, ada, "Closer")
	w.exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, finished.run)
	questionOf := func(as string, p parked) string {
		t.Helper()
		got := decode[chatMessagesBody](t, w.api.do(t, as, http.MethodGet, "/api/v1/chats/"+p.chat.String()+"/messages", ""))
		for _, m := range got.Messages {
			if m.ID != p.thread.String() {
				continue
			}
			if m.Thread == nil || m.Thread.Question == nil {
				return "-"
			}
			q := m.Thread.Question
			return q.Agent.Kind + "|" + q.Agent.ID + "|" + q.Agent.Name + "|" + q.Text
		}
		return "no such message"
	}

	if got, want := questionOf("Ada", waiting), "a2a|"+w.text(t, `SELECT agent_id::text FROM runs WHERE id = $1`, waiting.run)+"|Triage|Which region?"; got != want {
		t.Errorf("the question of the waiting thread = %q, want %q", got, want)
	}
	if got, want := questionOf("Root", waiting), questionOf("Ada", waiting); got != want {
		t.Errorf("an Admin reading the chat sees the question as %q, want what the owner sees: %q", got, want)
	}
	if got := questionOf("Ada", finished); got != "-" {
		t.Errorf("the question of a thread whose run finished = %q, want none", got)
	}
	wantError(t, w.api.do(t, "Grace", http.MethodGet, waiting.path, ""), http.StatusNotFound, "not_found", "")

	w.postTo(t, "Ada", waiting.chat.String(), `{"body":"eu-west","thread_id":"`+waiting.thread.String()+`"}`, http.StatusCreated)
	if got := questionOf("Ada", waiting); got != "-" {
		t.Errorf("the question of the thread after the answer = %q, want none", got)
	}
}

func TestAnAnswerWhileTheWaitingRunIsBeingChangedIsRefusedAsStopping(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	agent := w.uuid(t, `SELECT agent_id FROM runs WHERE id = $1`, p.run)

	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		if _, err := q.LockParkedRunInThread(t.Context(), dbsqlc.LockParkedRunInThreadParams{AgentID: agent, ConversationID: p.chat, ThreadID: p.thread}); err != nil {
			return err
		}
		wantCode(t, w, "Ada", p.path, `{"body":"eu-west","thread_id":"`+p.thread.String()+`"}`, http.StatusUnprocessableEntity, "chat_not_postable")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if state, n := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run), w.count(t, `SELECT count(*) FROM messages WHERE thread_id = $1`, p.thread); state != "input_required" || n != 1 {
		t.Errorf("after the refused answer: state %s with %d messages in the thread, want input_required with the question only", state, n)
	}
}

func TestAnAnswerIsRefusedWhenTheAgentCannotTakeItAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	gate := w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	gate.may.Store(false)

	wantCode(t, w, "Ada", p.path, `{"body":"eu-west","thread_id":"`+p.thread.String()+`"}`, http.StatusConflict, "assignee_unavailable")
	if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run); state != "input_required" {
		t.Errorf("run %s, want it left waiting", state)
	}
}

func TestAReplyAnswersTheWaitingAgentWhateverTheChatsResponderIsUnlessItPicksAnother(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	other := w.a2aAgent(t, ada, "Closer")
	w.exec(t, `UPDATE conversations SET responder_id = $1 WHERE id = $2`, other, p.chat)
	waiting := w.text(t, `SELECT agent_id::text FROM runs WHERE id = $1`, p.run)

	picked := w.postTo(t, "Ada", p.chat.String(), `{"body":"and carts?","thread_id":"`+p.thread.String()+`","agent":{"kind":"a2a","id":"`+other.String()+`"}}`, http.StatusCreated)
	if picked.Run == nil || picked.Run.ID == p.run.String() || picked.Agent == nil || picked.Agent.ID != other.String() {
		t.Fatalf("a reply picking another agent = %+v, want that agent's own turn", picked)
	}
	if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run); state != "input_required" {
		t.Fatalf("the waiting run is %s after a reply to another agent, want it still waiting", state)
	}

	answered := w.postTo(t, "Ada", p.chat.String(), `{"body":"eu-west","thread_id":"`+p.thread.String()+`"}`, http.StatusCreated)
	if answered.Run == nil || answered.Run.ID != p.run.String() || answered.Run.Status != "queued" || answered.Agent == nil || answered.Agent.ID != waiting || answered.Agent.Name != "Triage" {
		t.Errorf("a reply with no pick = %+v, want it to answer the waiting agent", answered)
	}
}

func TestAnAnswerReusingAClientIDForAnotherMessageIsAConflictNotAReplay(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	w.openToA2A(t, ada)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body, client_id) VALUES (`+workspaceLiteral+`, $1, $2, $3, 'Ada', 'Something else', '0190a5c0-0000-7000-8000-0000000000d9')`, p.chat, string(ada.Kind), ada.ID)

	wantCode(t, w, "Ada", p.path, `{"body":"eu-west","thread_id":"`+p.thread.String()+`","client_id":"0190a5c0-0000-7000-8000-0000000000d9"}`, http.StatusUnprocessableEntity, "client_id_reused")
	if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run); state != "input_required" {
		t.Errorf("the waiting run is %s, want it left waiting", state)
	}
}
