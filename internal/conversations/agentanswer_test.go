package conversations_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type mayRun func(auth.Principal) bool

func (m mayRun) MayRunA2A(_ context.Context, by auth.Principal, _ pgtype.UUID) (bool, error) {
	return m(by), nil
}

type parked struct {
	chat, thread, run pgtype.UUID
	path              string
}

func (w *world) parkedRun(t *testing.T, owner auth.Principal) parked {
	t.Helper()
	agent := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES (`+workspaceLiteral+`, 'Remote', 'user', $1, 1, 'a2a', 'https://a.example', 'https://a.example/a2a', 'a2a') RETURNING id`, owner.ID)
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES (`+workspaceLiteral+`, 'agent', $1, 'shared', $1) RETURNING id`, agent)
	wake := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'wake', 'agent', $2, 'Remote', 'Run now by Ada') RETURNING id`, chat, agent)
	run := w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, attempt, claim_epoch)
		VALUES (`+workspaceLiteral+`, $1, $2, $2, 'ask', 'ask', 'user', $3, 'Ada', 'user', 'input_required', $4, 1, 1) RETURNING id`, chat, wake, owner.ID, agent)
	return parked{chat: chat, thread: wake, run: run, path: "/api/v1/chats/" + chat.String() + "/messages"}
}

func TestAReplyInAnA2AAgentsRunThreadWhileItAsksResumesTheRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	w.queue.A2ARunnersWith(mayRun(func(by auth.Principal) bool { return by.ID == ada.ID }))
	p := w.parkedRun(t, ada)
	body := `{"body":"eu-west","thread_id":"` + p.thread.String() + `","client_id":"0190a5c0-0000-7000-8000-0000000000c2"}`

	wantCode(t, w, "Root", p.path, body, http.StatusConflict, "assignee_unavailable")
	wantCode(t, w, "Grace", p.path, body, http.StatusNotFound, "not_found")
	if state, n := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run), w.count(t, `SELECT count(*) FROM messages WHERE thread_id = $1`, p.thread); state != "input_required" || n != 0 {
		t.Fatalf("after replies from users who may not run the agent: state %s with %d messages in the thread, want input_required with none", state, n)
	}

	rec := w.api.do(t, "Ada", http.MethodPost, p.path, body)
	wantStatus(t, rec, http.StatusCreated)
	posted := decode[postedBody](t, rec)
	if posted.ChatID != p.chat.String() || posted.ThreadID == nil || *posted.ThreadID != p.thread.String() || posted.To != "agent" || posted.Run == nil || posted.Run.ID != p.run.String() || posted.Run.Status != "queued" {
		t.Fatalf("posted = %+v", posted)
	}
	for _, c := range []struct{ query, want string }{
		{`SELECT state FROM runs WHERE id = $1`, "queued"},
		{`SELECT attempt::text FROM runs WHERE id = $1`, "0"},
		{`SELECT session -> 'reply' ->> 'text' FROM runs WHERE id = $1`, "eu-west"},
		{`SELECT session -> 'reply' ->> 'message_id' FROM runs WHERE id = $1`, posted.MessageID},
	} {
		if got := w.text(t, c.query, p.run); got != c.want {
			t.Errorf("%s = %q, want %q", c.query, got, c.want)
		}
	}
	if got := w.text(t, `SELECT author_id::text || ' ' || thread_id::text || ' ' || body FROM messages WHERE id = $1`, id(t, posted.MessageID)); got != ada.ID+" "+p.thread.String()+" eu-west" {
		t.Errorf("the reply = %q", got)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("runs after the reply = %d, want the resumed one only", n)
	}

	wantCode(t, w, "Ada", p.path, `{"body":"again","thread_id":"`+p.thread.String()+`"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	if n := w.count(t, `SELECT count(*) FROM messages WHERE thread_id = $1 AND body = 'again'`, p.thread); n != 0 {
		t.Errorf("a reply to a thread that asks nothing wrote %d messages", n)
	}
}

func TestAReplyInAnA2AAgentsRunThreadIsRefusedWhenNothingWasAsked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.queue.A2ARunnersWith(mayRun(func(auth.Principal) bool { return true }))
	p := w.parkedRun(t, ada)
	w.exec(t, `UPDATE runs SET state = 'running', lease_until = now() + interval '1 minute' WHERE id = $1`, p.run)

	wantCode(t, w, "Ada", p.path, `{"body":"hi","thread_id":"`+p.thread.String()+`"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, p.run); state != "running" {
		t.Errorf("run %s, want it left running", state)
	}
}
