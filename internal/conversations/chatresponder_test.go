package conversations_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type responderBody struct {
	ChatID    string `json:"chat_id"`
	ReadOnly  bool   `json:"read_only"`
	Responder *struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"responder"`
}

func (w *world) responderOf(t *testing.T, as, chat string) responderBody {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, "/api/v1/chats/"+chat+"/responder", "")
	wantStatus(t, rec, http.StatusOK)
	return decode[responderBody](t, rec)
}

func (w *world) setResponder(t *testing.T, as, chat, body string) *httptest.ResponseRecorder {
	t.Helper()
	return w.api.do(t, as, http.MethodPut, "/api/v1/chats/"+chat+"/responder", body)
}

func agentRefBody(kind string, id pgtype.UUID) string {
	return `{"responder":{"kind":"` + kind + `","id":"` + id.String() + `"}}`
}

func TestOnlyAPrivateChatsOwnerChoosesItsResponderAmongTheAgentsTheyMayChoose(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	ad := w.superuser(t, "ad")
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	connected := w.agentOfKind(t, ed, bylineCase{kind: "mcp", agent: "claude-code"})
	bos := w.agentOfKind(t, w.user(t, "bo2", auth.RoleEditor), bylineCase{kind: "mcp", agent: "cursor"})
	deploy := w.agentOfKind(t, ed, bylineCase{kind: "service_account", agent: "deploy-bot"})
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	incident := w.a2aAgent(t, ed, "Incident bot")
	chat := w.chatAsk(t, ed, nil, nil)
	chatID := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, chat).String()

	if got := w.responderOf(t, "ed", chatID); got.Responder != nil || got.ReadOnly || got.ChatID != chatID {
		t.Errorf("a chat nobody chose a responder for = %+v", got)
	}
	for _, c := range []struct {
		kind string
		id   pgtype.UUID
		name string
	}{{"builtin", observer, "Observer"}, {"mcp", connected, "claude-code"}, {"service_account", deploy, "deploy-bot"}, {"custom", saved, "Watcher"}} {
		rec := w.setResponder(t, "ed", chatID, agentRefBody(c.kind, c.id))
		wantStatus(t, rec, http.StatusOK)
		set := decode[responderBody](t, rec)
		if set.Responder == nil || set.Responder.Kind != c.kind || set.Responder.ID != c.id.String() || set.Responder.Name != c.name {
			t.Errorf("set %s = %+v", c.kind, set)
		}
		if got := w.responderOf(t, "ed", chatID); got.Responder == nil || got.Responder.ID != c.id.String() {
			t.Errorf("read back %s = %+v", c.kind, got)
		}
	}
	wantError(t, w.setResponder(t, "ed", chatID, agentRefBody("mcp", bos)), http.StatusUnprocessableEntity, "invalid_responder", "")
	wantError(t, w.setResponder(t, "ed", chatID, agentRefBody("custom", connected)), http.StatusUnprocessableEntity, "invalid_responder", "")
	wantError(t, w.setResponder(t, "ed", chatID, agentRefBody("robot", connected)), http.StatusUnprocessableEntity, "invalid_responder", "")
	wantError(t, w.setResponder(t, "ed", chatID, `{"responder":{"kind":"mcp","id":"nope"}}`), http.StatusUnprocessableEntity, "invalid_responder", "")
	wantError(t, w.setResponder(t, "ed", chatID, agentRefBody("mcp", id(t, "0190a5c0-0000-7000-8000-0000000000d1"))), http.StatusUnprocessableEntity, "invalid_responder", "")
	gate := &switchableA2A{}
	w.svc.A2AAgentsWith(gate)
	gate.may.Store(true)
	wantError(t, w.setResponder(t, "ed", chatID, agentRefBody("a2a", incident)), http.StatusUnprocessableEntity, "invalid_responder", "")
	adChat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, w.chatAsk(t, ad, nil, nil)).String()
	gate.may.Store(false)
	wantError(t, w.setResponder(t, "ad", adChat, agentRefBody("a2a", incident)), http.StatusUnprocessableEntity, "invalid_responder", "")
	gate.may.Store(true)
	wantStatus(t, w.setResponder(t, "ad", adChat, agentRefBody("a2a", incident)), http.StatusOK)
	if got := w.text(t, `SELECT responder_id::text FROM conversations WHERE id = $1`, id(t, adChat)); got != incident.String() {
		t.Errorf("responder of an A2A agent = %q", got)
	}

	wantStatus(t, w.setResponder(t, "ed", chatID, `{"responder":null}`), http.StatusOK)
	if got := w.responderOf(t, "ed", chatID); got.Responder != nil {
		t.Errorf("after clearing = %+v", got)
	}
	if got := w.text(t, `SELECT coalesce(responder_id::text, '') FROM conversations WHERE id = $1`, id(t, chatID)); got != "" {
		t.Errorf("stored after clearing = %q", got)
	}

	wantStatus(t, w.setResponder(t, "ed", chatID, agentRefBody("builtin", observer)), http.StatusOK)
	wantError(t, w.setResponder(t, "bo", chatID, agentRefBody("builtin", observer)), http.StatusNotFound, "not_found", "")
	wantError(t, w.setResponder(t, "ad", chatID, `{"responder":null}`), http.StatusForbidden, revisions.CodeChatReadOnly, "")
	if got := w.responderOf(t, "ad", chatID); !got.ReadOnly || got.Responder == nil || got.Responder.Kind != "builtin" {
		t.Errorf("an Admin reads %+v", got)
	}
	wantError(t, w.api.do(t, "bo", http.MethodGet, "/api/v1/chats/"+chatID+"/responder", ""), http.StatusNotFound, "not_found", "")
	wantError(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/chats/nope/responder", ""), http.StatusNotFound, "not_found", "")
	wantError(t, w.setResponder(t, "ed", chatID, `{}`), http.StatusUnprocessableEntity, "invalid_responder", "")
	if got := w.responderOf(t, "ed", chatID); got.Responder == nil || got.Responder.Kind != "builtin" {
		t.Errorf("a body without responder changed it to %+v", got)
	}
}

func TestASharedChatHasNoResponderToSet(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, id(t, first.Message.ID)).String()

	if got := w.responderOf(t, "ed", chat); got.Responder != nil {
		t.Errorf("a shared chat's responder = %+v", got)
	}
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	wantError(t, w.setResponder(t, "ed", chat, agentRefBody("builtin", observer)), http.StatusUnprocessableEntity, "responder_private_only", "")
}
