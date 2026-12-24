package conversations_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

func TestThreadsAreListedByTheSharedChatOfTheirSubject(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Vi", auth.RoleViewer)
	board := w.dashboard(t, ada, w.general, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Another thing"}`)
	w.reply(t, "Ada", first.Thread.ID, `{"body":"Still off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root).String()

	byChat := w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads?chat_id="+chat+"&status=all", "")
	wantStatus(t, byChat, http.StatusOK)
	byTarget := w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads?target=dashboard:"+board.String()+"&status=all", "")
	if byChat.Body.String() != byTarget.Body.String() {
		t.Errorf("by chat = %s\nby target = %s", byChat.Body, byTarget.Body)
	}
	if got := decode[page](t, byChat); len(got.Threads) != 2 || len(got.Messages) != 3 {
		t.Errorf("threads of the chat = %s", byChat.Body)
	}

	wantStatus(t, w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads?chat_id="+chat+"&target=dashboard:"+board.String(), ""), http.StatusUnprocessableEntity)
	wantStatus(t, w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads?chat_id=nope", ""), http.StatusBadRequest)
	wantStatus(t, w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads?chat_id=0190a5c0-0000-7000-8000-0000000000f2", ""), http.StatusNotFound)
	wantStatus(t, w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads", ""), http.StatusUnprocessableEntity)

	home := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'shared') RETURNING id`)
	rec := w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads?chat_id="+home.String(), "")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"invalid_target"`) {
		t.Errorf("a chat with no subject to list = %d %s", rec.Code, rec.Body)
	}
}

func TestAPrivateChatHasNoThreadsToList(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	first, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/threads?chat_id=" + first.ChatID.String()

	rec := w.api.do(t, "Ada", http.MethodGet, path, "")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"invalid_target"`) {
		t.Errorf("the owner = %d %s", rec.Code, rec.Body)
	}
	wantStatus(t, w.api.do(t, "Grace", http.MethodGet, path, ""), http.StatusNotFound)
}
