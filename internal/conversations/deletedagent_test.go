package conversations_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) deleteAgent(t *testing.T, agent pgtype.UUID) {
	t.Helper()
	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		if _, err := q.DeleteCustomAgent(t.Context(), agent); err != nil {
			return err
		}
		if err := q.UnlinkChatsOfDeletedAgent(t.Context(), agent); err != nil {
			return err
		}
		return q.UnlinkThreadsOfDeletedAgent(t.Context(), agent)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func wantDeletedAgent(t *testing.T, site string, got actorOut) {
	t.Helper()
	if got.Agent == nil || got.Agent.Kind != "custom" || got.Agent.Name != "Watcher" || !got.Agent.Deleted || got.Label != "Watcher" {
		t.Errorf("%s after the agent was deleted: %+v %+v, want custom %q marked deleted", site, got, got.Agent, "Watcher")
	}
}

func TestADeletedCustomAgentsReplyInAThreadKeepsItsNameMarkedDeletedAndNothingAsksItAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"`+savedToken("Watcher", saved)+` why is it slow?"}`)
	if first.Message.Run == nil {
		t.Fatalf("first = %+v", first.Message)
	}
	run := id(t, first.Message.Run.ID)
	w.exec(t, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run)
	w.ended(t, run)
	reply := w.text(t, `SELECT id::text FROM messages WHERE run_id = $1`, run)

	w.deleteAgent(t, saved)

	var kept *message
	for _, m := range w.list(t, "ed", "target=dashboard:"+board.String()).Messages {
		if m.ID == reply {
			kept = &m
		}
	}
	if kept == nil {
		t.Fatal("the deleted agent's reply is gone from its thread")
	}
	wantDeletedAgent(t, "its reply", kept.Actor)

	threads := "/api/v1/threads"
	wantError(t, w.api.do(t, "ed", http.MethodPost, threads, `{"target":"dashboard:`+board.String()+`","body":"`+savedToken("Watcher", saved)+` again?"}`), http.StatusUnprocessableEntity, "invalid_mention", "")
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, id(t, first.Message.ID)).String()
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi","agent":{"kind":"custom","id":"`+saved.String()+`"}}`, http.StatusUnprocessableEntity, "invalid_responder")
	plain := w.reply(t, "ed", first.Thread.ID, `{"body":"hello?"}`)
	if plain.Message.Run != nil || plain.Thread.Agent != nil {
		t.Errorf("a plain reply after the delete = %+v %+v", plain.Thread, plain.Message)
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE input ->> 'agent_id' = $1::uuid::text`, saved); n != 1 {
		t.Errorf("the deleted agent was asked again: %d picked runs, want its first", n)
	}
}

func TestADeletedCustomAgentsAnswerInAPrivateChatKeepsItsNameAndItCannotBePickedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	first, err := w.queue.Start(ctxAs(t, ed), ed, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()
	picked := w.postTo(t, "ed", chat, `{"body":"And payments?","agent":{"kind":"custom","id":"`+saved.String()+`"}}`, http.StatusCreated)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, run_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, 'message', 'user', $3, 'ed', 'It is the cache.')`,
		first.ChatID, id(t, picked.Run.ID), id(t, ed.ID))
	wantStatus(t, w.setResponder(t, "ed", chat, agentRefBody("custom", saved)), http.StatusOK)

	w.deleteAgent(t, saved)

	read := decode[chatMessagesBody](t, w.api.do(t, "ed", http.MethodGet, "/api/v1/chats/"+chat+"/messages", ""))
	var found bool
	for _, m := range read.Messages {
		if m.Body == "It is the cache." {
			found = true
			wantDeletedAgent(t, "its answer in a chat", m.Actor)
		}
	}
	if !found {
		t.Fatalf("no answer in %+v", read.Messages)
	}
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"And carts?","agent":{"kind":"custom","id":"`+saved.String()+`"}}`, http.StatusUnprocessableEntity, "invalid_responder")
	if got := w.text(t, `SELECT coalesce(responder_id::text, '-') FROM conversations WHERE id = $1`, first.ChatID); got != "-" {
		t.Errorf("the chat still answers through the deleted agent %s", got)
	}
}

func TestADeletedCustomAgentsOwnChatTakesNoQuestion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	agent, chat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	w.deleteAgent(t, agent)
	path := "/api/v1/chats/" + chat.String() + "/messages"
	wantCode(t, w, "Ada", path, `{"body":"hi"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	wantCode(t, w, "Root", path, `{"body":"hi"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	if n := w.count(t, `SELECT count(*) FROM runs`) + w.count(t, `SELECT count(*) FROM messages WHERE kind = 'message'`); n != 0 {
		t.Errorf("rows written by refused posts = %d, want 0", n)
	}
}

func TestADeletedCustomAgentsChatStaysReadableReadOnlyToWhoReadItBefore(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	w.readAgentChatsAsTheirOwnersAdminsAndObservationReaders(t)
	ada := w.user(t, "Ada", auth.RoleEditor, "sre")
	w.user(t, "Bob", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	agent, chat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.restricted(t, "Secret", "sre"), "Watcher"))
	w.sharedMessage(t, chat, ada, "What moved overnight?")
	w.deleteAgent(t, agent)
	path := "/api/v1/chats/" + chat.String() + "/messages"
	for _, who := range []string{"Ada", "Root"} {
		if got := decode[chatMessagesBody](t, w.api.do(t, who, http.MethodGet, path, "")); !got.ReadOnly || len(got.Messages) != 1 {
			t.Errorf("%s reads the deleted agent's chat as %+v, want its message, read only", who, got)
		}
	}
	if got := w.api.do(t, "Bob", http.MethodGet, path, ""); got.Code != http.StatusNotFound {
		t.Errorf("Bob, who could not read it before, gets %d", got.Code)
	}
}
