package conversations_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type runPlaceBody struct {
	Request struct {
		ChatID     *string `json:"chat_id"`
		ThreadID   *string `json:"thread_id"`
		SharedChat *struct {
			ID            string  `json:"id"`
			ThreadID      string  `json:"thread_id"`
			CustomAgentID *string `json:"custom_agent_id"`
		} `json:"shared_chat"`
	} `json:"request"`
}

func (w *world) runPlace(t *testing.T, as, run string) (runPlaceBody, int) {
	t.Helper()
	rec := w.observebase.do(t, as, http.MethodGet, "/api/v1/runs/"+run, "")
	if rec.Code != http.StatusOK {
		return runPlaceBody{}, rec.Code
	}
	return decode[runPlaceBody](t, rec), rec.Code
}

func TestARunInADashboardsSharedChatNamesThatChatAndThreadToWhoeverReadsTheDashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor, "sre")
	bob := w.user(t, "Bob", auth.RoleEditor, "sre")
	eve := w.user(t, "Eve", auth.RoleEditor)
	board := w.dashboard(t, ada, w.restricted(t, "SRE", "sre"), "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"@observer why is it slow?"}`)
	if first.Message.Run == nil {
		t.Fatalf("the mention started no run: %+v", first.Message)
	}
	chat := w.text(t, `SELECT conversation_id::text FROM messages WHERE id = $1`, first.Thread.ID)

	for _, reader := range []string{"Ada", "Bob"} {
		got, status := w.runPlace(t, reader, first.Message.Run.ID)
		if status != http.StatusOK {
			t.Fatalf("%s reads the run with %d", reader, status)
		}
		shared := got.Request.SharedChat
		if shared == nil || shared.ID != chat || shared.ThreadID != first.Thread.ID || shared.CustomAgentID != nil {
			t.Errorf("%s sees the run's shared chat as %+v, want %s thread %s", reader, shared, chat, first.Thread.ID)
		}
		if got.Request.ChatID != nil {
			t.Errorf("%s sees a private chat id %s on a shared run", reader, *got.Request.ChatID)
		}
	}
	if got, status := w.runPlace(t, "Eve", first.Message.Run.ID); status == http.StatusOK && got.Request.SharedChat != nil {
		t.Errorf("Eve, who cannot view the dashboard, sees its shared chat %+v", got.Request.SharedChat)
	}
	if _, err := w.svc.SharedChatAgent(t.Context(), bob, id(t, chat)); err != nil {
		t.Errorf("Bob, who views the dashboard, is refused its shared chat: %v", err)
	}
	if _, err := w.svc.SharedChatAgent(t.Context(), eve, id(t, chat)); !errors.Is(err, revisions.ErrChatNotFound) {
		t.Errorf("Eve, who cannot view the dashboard, reads its shared chat: %v", err)
	}
}

func TestARunInACustomAgentsChatNamesTheAgentToWhoeverReadsItsChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor, "sre")
	eve := w.user(t, "Eve", auth.RoleEditor)
	agent, chat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.restricted(t, "SRE", "sre"), "Watcher"))
	wake := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'wake', 'agent', $2, 'Watcher', 'Woken by its schedule trigger') RETURNING id`, chat, agent).String()
	run := w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id)
		VALUES (`+workspaceLiteral+`, $1, $2, $2, 'ask', 'ask', 'user', $3, 'Ada', 'user', 'queued', $4) RETURNING id`, chat, id(t, wake), ada.ID, agent).String()

	got, status := w.runPlace(t, "Ada", run)
	if status != http.StatusOK {
		t.Fatalf("Ada reads her run with %d", status)
	}
	shared := got.Request.SharedChat
	if shared == nil || shared.ID != chat.String() || shared.ThreadID != wake || shared.CustomAgentID == nil || *shared.CustomAgentID != agent.String() {
		t.Errorf("the run's shared chat = %+v, want %s thread %s agent %s", shared, chat, wake, agent)
	}
	if got, status := w.runPlace(t, "Eve", run); status == http.StatusOK && got.Request.SharedChat != nil {
		t.Errorf("Eve, who cannot read the agent's chat, sees it as %+v", got.Request.SharedChat)
	}
	if _, err := w.svc.SharedChatAgent(t.Context(), eve, chat); !errors.Is(err, revisions.ErrChatNotFound) {
		t.Errorf("Eve, who cannot read the agent's observation, reads its chat: %v", err)
	}
}

func TestARunInAPrivateChatNamesNoSharedChatAndHidesItsChatFromAnAdmin(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	rec := w.observebase.do(t, "Ada", http.MethodPost, "/api/v1/runs", `{"prompt":"Why is checkout slow?"}`)
	wantStatus(t, rec, http.StatusAccepted)
	run := decode[startedBody](t, rec).Request.ID

	own, status := w.runPlace(t, "Ada", run)
	if status != http.StatusOK || own.Request.ChatID == nil || own.Request.SharedChat != nil {
		t.Errorf("the requester reads %d %+v, want her chat and no shared chat", status, own.Request)
	}
	if got, status := w.runPlace(t, "Root", run); status == http.StatusOK && (got.Request.ChatID != nil || got.Request.SharedChat != nil) {
		t.Errorf("an Admin who did not ask sees the run's place as %+v", got.Request)
	}
	if _, err := w.svc.SharedChatAgent(t.Context(), ada, id(t, *own.Request.ChatID)); !errors.Is(err, revisions.ErrChatNotFound) {
		t.Errorf("a private chat reads as a shared one to its owner: %v", err)
	}
}
