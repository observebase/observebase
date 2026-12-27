package conversations_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

const workspaceLiteral = `'00000000-0000-0000-0000-000000000001'`

func (w *world) customAgent(t *testing.T, name string, owner auth.Principal, observation pgtype.UUID) (agent, chat pgtype.UUID) {
	t.Helper()
	agent = w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, observation_id, kind) VALUES (`+workspaceLiteral+`, $1, 'user', $2, 'Find the first service that moved.', 1, $3, 'custom') RETURNING id`, name, owner.ID, observation)
	chat = w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES (`+workspaceLiteral+`, 'agent', $1, 'shared', $1) RETURNING id`, agent)
	return agent, chat
}

func (w *world) ownAgentChat(t *testing.T, as string, agent pgtype.UUID) string {
	t.Helper()
	rec := w.observebase.do(t, as, http.MethodPost, "/api/v1/chats", `{"subject":{"kind":"agent","id":"`+agent.String()+`"}}`)
	wantStatus(t, rec, http.StatusCreated)
	return decode[struct {
		ID string `json:"id"`
	}](t, rec).ID
}

func messagesOf(chat string) string { return "/api/v1/chats/" + chat + "/messages" }

func (w *world) wantNothingWritten(t *testing.T) {
	t.Helper()
	if n := w.count(t, `SELECT count(*) FROM runs`) + w.count(t, `SELECT count(*) FROM messages WHERE kind = 'message'`); n != 0 {
		t.Errorf("rows written by refused questions = %d, want 0", n)
	}
}

func TestTheAgentAnswersInAPersonsOwnChatWithItAsThatPerson(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	grace := w.user(t, "Grace", auth.RoleEditor)
	agent, shared := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	chat := w.ownAgentChat(t, "Grace", agent)
	const body = `{"body":"What moved overnight?","client_id":"0190a5c0-0000-7000-8000-0000000000c1"}`

	posted := w.postTo(t, "Grace", chat, body, http.StatusCreated)
	if posted.Run == nil || posted.Agent == nil || posted.Agent.ID != agent.String() {
		t.Fatalf("posted = %+v", posted)
	}
	w.wantPickedRun(t, posted.Run.ID, agent, grace)
	if again := w.postTo(t, "Grace", chat, body, http.StatusOK); again.Run == nil || again.Run.ID != posted.Run.ID {
		t.Errorf("replayed = %+v", again)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE conversation_id = $1`, shared); n != 0 {
		t.Errorf("the question left %d messages in the agent's shared chat, want none", n)
	}

	wantCode(t, w, "Ada", messagesOf(chat), `{"body":"hi"}`, http.StatusNotFound, "not_found")
	if got := w.api.do(t, "Ada", http.MethodGet, messagesOf(chat), ""); got.Code != http.StatusNotFound {
		t.Errorf("the agent's owner reads another person's chat with it: %d", got.Code)
	}
}

func TestOnlyItsOwnAgentAnswersInAChatWithAnAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	agent, _ := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	other, _ := w.customAgent(t, "Other", ada, w.observation(t, ada, w.general, "Other"))
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	chat := w.ownAgentChat(t, "Ada", agent)

	wantCode(t, w, "Ada", messagesOf(chat), `{"body":"hi","agent":{"kind":"custom","id":"`+other.String()+`"}}`, http.StatusUnprocessableEntity, "responder_not_allowed")
	wantCode(t, w, "Ada", messagesOf(chat), `{"body":"hi","agent":{"kind":"builtin","id":"`+observer.String()+`"}}`, http.StatusUnprocessableEntity, "responder_not_allowed")
	wantError(t, w.setResponder(t, "Ada", chat, agentRefBody("custom", other)), http.StatusUnprocessableEntity, "responder_not_allowed", "")
	wantError(t, w.setResponder(t, "Ada", chat, `{"responder":null}`), http.StatusUnprocessableEntity, "responder_not_allowed", "")
	wantStatus(t, w.setResponder(t, "Ada", chat, agentRefBody("custom", agent)), http.StatusOK)
	w.wantNothingWritten(t)
	w.wantPickedRun(t, w.postTo(t, "Ada", chat, `{"body":"hi","agent":{"kind":"custom","id":"`+agent.String()+`"}}`, http.StatusCreated).Run.ID, agent, ada)
}

func TestAQuestionInAChatWithAnAgentIsRefusedWhileTheAgentIsNotActive(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	agent, _ := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	chat := w.ownAgentChat(t, "Ada", agent)
	w.exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, agent)

	wantCode(t, w, "Ada", messagesOf(chat), `{"body":"What moved?"}`, http.StatusUnprocessableEntity, "responder_not_allowed")
	w.wantNothingWritten(t)
	w.exec(t, `UPDATE agents SET state = 'active' WHERE id = $1`, agent)
	w.postTo(t, "Ada", chat, `{"body":"What moved?"}`, http.StatusCreated)
}

func TestACustomAgentsSharedChatIsReadOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	root := w.user(t, "Root", auth.RoleAdmin)
	agent, open := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	_, hidden := w.customAgent(t, "Hidden watcher", root, w.observation(t, root, w.restricted(t, "Platform", "sre"), "Hidden watcher"))
	wake := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'wake', 'agent', $2, 'Watcher', 'Woken by its schedule trigger') RETURNING id`, open, agent)

	for _, who := range []string{"Ada", "Grace", "Root"} {
		wantCode(t, w, who, messagesOf(open.String()), `{"body":"What moved?"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	}
	wantCode(t, w, "Ada", messagesOf(open.String()), `{"body":"hi","thread_id":"`+wake.String()+`"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	wantCode(t, w, "Grace", messagesOf(hidden.String()), `{"body":"hi"}`, http.StatusNotFound, "not_found")
	w.wantNothingWritten(t)
}

func TestAMemberWhoCannotViewTheObservationAsksTheAgentButReadsNoneOfItsRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	root := w.user(t, "Root", auth.RoleAdmin)
	vic := w.user(t, "Vic", auth.RoleViewer)
	agent, shared := w.customAgent(t, "Watcher", root, w.observation(t, root, w.restricted(t, "Platform", "sre"), "Watcher"))

	chat := w.ownAgentChat(t, "Vic", agent)
	posted := w.postTo(t, "Vic", chat, `{"body":"What moved overnight?"}`, http.StatusCreated)
	if posted.Run == nil {
		t.Fatalf("posted = %+v, want a run", posted)
	}
	w.wantPickedRun(t, posted.Run.ID, agent, vic)

	wantStatus(t, w.api.do(t, "Vic", http.MethodGet, messagesOf(chat), ""), http.StatusOK)
	wantStatus(t, w.api.do(t, "Vic", http.MethodGet, messagesOf(shared.String()), ""), http.StatusNotFound)
	wantCode(t, w, "Vic", messagesOf(shared.String()), `{"body":"hi"}`, http.StatusNotFound, "not_found")
}

func TestAMessageTakesAChatWithAnAgentOutOfTheArchive(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	agent, _ := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Payments"))
	chat := w.ownAgentChat(t, "Ada", agent)
	archived := func() int {
		return w.count(t, `SELECT count(*) FROM user_bookmarks WHERE kind = 'archive' AND conversation_id = $1`, id(t, chat))
	}
	if err := w.queue.ArchiveChat(ctxAs(t, ada), ada, id(t, chat)); err != nil {
		t.Fatal(err)
	}

	wantStatus(t, w.api.do(t, "Ada", http.MethodGet, messagesOf(chat), ""), http.StatusOK)
	if archived() != 1 {
		t.Error("reading the archived chat took it out of the archive")
	}
	w.postTo(t, "Ada", chat, `{"body":"What moved?"}`, http.StatusCreated)
	if archived() != 0 {
		t.Error("the chat is still archived after its owner wrote in it")
	}
}
