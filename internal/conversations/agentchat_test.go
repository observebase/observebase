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

func TestAnInlineQuestionInACustomAgentsChatRunsAsTheAskerWithObserverAndAnswersInline(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	grace := w.user(t, "Grace", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	agent, chat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	path := "/api/v1/chats/" + chat.String() + "/messages"
	const body = `{"body":"What moved overnight?","client_id":"0190a5c0-0000-7000-8000-0000000000c1"}`

	rec := w.api.do(t, "Grace", http.MethodPost, path, body)
	wantStatus(t, rec, http.StatusCreated)
	posted := decode[postedBody](t, rec)
	if posted.ChatID != chat.String() || posted.ThreadID != nil || posted.To != "agent" || posted.Run == nil || posted.Run.Status != "queued" || posted.Replayed {
		t.Fatalf("posted = %+v", posted)
	}
	run := id(t, posted.Run.ID)
	for query, want := range map[string]string{
		`SELECT requested_by_id::text FROM runs WHERE id = $1`:                                                         grace.ID,
		`SELECT origin FROM runs WHERE id = $1`:                                                                        "user",
		`SELECT kind FROM runs WHERE id = $1`:                                                                          "ask",
		`SELECT conversation_id::text FROM runs WHERE id = $1`:                                                         chat.String(),
		`SELECT (agent_id = (SELECT id FROM agents WHERE builtin AND owner_id IS NULL))::text FROM runs WHERE id = $1`: "true",
		`SELECT message_id::text FROM runs WHERE id = $1`:                                                              posted.MessageID,
		`SELECT coalesce(thread_id::text, 'inline') FROM runs WHERE id = $1`:                                           "inline",
	} {
		if got := w.text(t, query, run); got != want {
			t.Errorf("%s = %q, want %q", query, got, want)
		}
	}
	w.wantPickedRun(t, posted.Run.ID, agent, grace)
	if got := w.text(t, `SELECT author_id::text || ' ' || body FROM messages WHERE id = $1`, id(t, posted.MessageID)); got != grace.ID+" What moved overnight?" {
		t.Errorf("the question = %q", got)
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE agent_id = $1`, agent); n != 0 {
		t.Errorf("runs charged to the agent = %d, want 0", n)
	}
	if n := w.count(t, `SELECT count(*) FROM conversations WHERE owner_id = $1`, grace.ID); n != 0 {
		t.Errorf("private chats after the question = %d, want none in anyone's Chats list", n)
	}

	rec = w.api.do(t, "Grace", http.MethodPost, path, body)
	wantStatus(t, rec, http.StatusOK)
	if again := decode[postedBody](t, rec); !again.Replayed || again.Run == nil || again.Run.ID != posted.Run.ID {
		t.Errorf("replayed = %+v", again)
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE conversation_id = $1`, chat); n != 1 {
		t.Errorf("runs after the resend = %d, want 1", n)
	}

	wantStatus(t, w.api.do(t, "Ada", http.MethodPost, path, `{"body":"And the owner asks","to":"agent"}`), http.StatusCreated)
	wantStatus(t, w.api.do(t, "Root", http.MethodPost, path, `{"body":"An Admin asks"}`), http.StatusCreated)
}

func TestAQuestionInACustomAgentsChatIsRefusedWhileTheAgentIsNotActive(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	agent, chat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	path := "/api/v1/chats/" + chat.String() + "/messages"
	w.exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, agent)

	wantCode(t, w, "Grace", path, `{"body":"What moved?"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	wantCode(t, w, "Ada", path, `{"body":"What moved?"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	if n := w.count(t, `SELECT count(*) FROM runs`) + w.count(t, `SELECT count(*) FROM messages WHERE kind = 'message'`); n != 0 {
		t.Errorf("rows written by refused questions = %d, want 0", n)
	}
	w.exec(t, `UPDATE agents SET state = 'active' WHERE id = $1`, agent)
	wantStatus(t, w.api.do(t, "Grace", http.MethodPost, path, `{"body":"What moved?"}`), http.StatusCreated)
}

func TestAQuestionInACustomAgentsChatNeedsAccessToItsObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	w.user(t, "Vic", auth.RoleViewer)
	root := w.user(t, "Root", auth.RoleAdmin)
	_, open := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	_, hidden := w.customAgent(t, "Hidden watcher", root, w.observation(t, root, w.restricted(t, "Platform", "sre"), "Hidden watcher"))
	openPath, hiddenPath := "/api/v1/chats/"+open.String()+"/messages", "/api/v1/chats/"+hidden.String()+"/messages"

	wantCode(t, w, "Grace", hiddenPath, `{"body":"hi"}`, http.StatusNotFound, "not_found")
	wantCode(t, w, "Vic", openPath, `{"body":"hi"}`, http.StatusForbidden, "forbidden_role")
	wantStatus(t, w.api.do(t, "Root", http.MethodPost, hiddenPath, `{"body":"hi"}`), http.StatusCreated)
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("runs = %d, want only the Admin's", n)
	}
}

func TestACustomAgentsChatTakesOnlyTopLevelQuestions(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	agent, chat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	path := "/api/v1/chats/" + chat.String() + "/messages"
	wake := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'wake', 'agent', $2, 'Watcher', 'Woken by its schedule trigger') RETURNING id`, chat, agent)

	wantCode(t, w, "Ada", path, `{"body":"hi","thread_id":"`+wake.String()+`"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	wantCode(t, w, "Ada", path, `{"body":"hi","to":"everyone"}`, http.StatusUnprocessableEntity, "field_not_allowed")
	wantCode(t, w, "Ada", path, `{"body":"hi","block_id":"0190a5c0-0000-7000-8000-0000000000b2"}`, http.StatusUnprocessableEntity, "field_not_allowed")
	wantCode(t, w, "Ada", path, `{"body":"hi","reply_to_id":"0190a5c0-0000-7000-8000-0000000000b2"}`, http.StatusUnprocessableEntity, "field_not_allowed")

	noObservation := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+workspaceLiteral+`, 'Fresh', 'user', $1, 'x', 1, 'custom') RETURNING id`, ada.ID)
	fresh := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES (`+workspaceLiteral+`, 'agent', $1, 'shared', $1) RETURNING id`, noObservation)
	wantCode(t, w, "Ada", "/api/v1/chats/"+fresh.String()+"/messages", `{"body":"hi"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	remote := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES (`+workspaceLiteral+`, 'Remote', 'user', $1, 1, 'a2a', 'https://a.example', 'https://a.example/a2a', 'a2a') RETURNING id`, ada.ID)
	remoteChat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES (`+workspaceLiteral+`, 'agent', $1, 'shared', $1) RETURNING id`, remote)
	wantCode(t, w, "Ada", "/api/v1/chats/"+remoteChat.String()+"/messages", `{"body":"hi"}`, http.StatusUnprocessableEntity, "chat_not_postable")
	if n := w.count(t, `SELECT count(*) FROM runs`) + w.count(t, `SELECT count(*) FROM messages WHERE kind = 'message'`); n != 0 {
		t.Errorf("rows written by refused posts = %d, want 0", n)
	}
}

func TestAQuestionInACustomAgentsChatIsRefusedWithTheBuiltInAgentOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor)
	_, chat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))

	wantCode(t, w, "Ada", "/api/v1/chats/"+chat.String()+"/messages", `{"body":"What moved?"}`, http.StatusServiceUnavailable, "agent_unavailable")
	if n := w.count(t, `SELECT count(*) FROM runs`) + w.count(t, `SELECT count(*) FROM messages WHERE conversation_id = $1`, chat); n != 0 {
		t.Errorf("rows written by a refused question = %d, want 0", n)
	}
}
