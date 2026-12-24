package revisions

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
)

func TestARunAsksInTheThreadItNames(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat := first["chat_id"].(string)
	var root string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT id::text FROM messages WHERE conversation_id = $1 AND thread_id IS NULL AND body = 'Why is checkout slow?'`, chat).Scan(&root); err != nil {
		t.Fatal(err)
	}

	asked := w.start(ada, map[string]any{"prompt": "And payments?", "thread_id": root})
	if asked["chat_id"] != chat {
		t.Errorf("a run in a thread lands in chat %v, want its chat %s", asked["chat_id"], chat)
	}
	if got := w.row(asked["id"].(string)).ThreadID; !got.Valid || uuid.UUID(got.Bytes).String() != root {
		t.Errorf("a run in a thread has thread %v, want %s", got, root)
	}
	if got := w.start(ada, map[string]any{"prompt": "And search?", "chat_id": chat, "thread_id": root}); got["chat_id"] != chat {
		t.Errorf("a run naming its chat and thread lands in chat %v", got["chat_id"])
	}

	other := w.start(grace, map[string]any{"prompt": "Inventory?"})["chat_id"].(string)
	for name, req := range map[string]map[string]any{
		"another chat":  {"prompt": "x", "chat_id": other, "thread_id": root},
		"a new chat":    {"prompt": "x", "new_chat": true, "thread_id": root},
		"not a message": {"prompt": "x", "thread_id": uuid.NewString()},
		"not an id":     {"prompt": "x", "thread_id": "nope"},
	} {
		if code, body := w.do(ada, http.MethodPost, "/runs", req); code != http.StatusBadRequest {
			t.Errorf("%s: POST /runs = %d %v", name, code, body)
		}
	}
	if code, body := w.do(grace, http.MethodPost, "/runs", map[string]any{"prompt": "x", "thread_id": root}); code < 400 {
		t.Errorf("another user asks in Ada's thread: %d %v", code, body)
	}
}
