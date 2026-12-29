package revisions

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) endNext(t *testing.T) {
	t.Helper()
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
}

func (w *world) end(row Run) {
	w.t.Helper()
	if _, err := w.svc.End(w.t.Context(), row, Ending{Failure: FailureProviderError}); err != nil {
		w.t.Fatal(err)
	}
}

func TestAQueuedTurnInAThreadWaitsForThatThreadAndStartsInIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat, root := first["chat_id"].(string), first["id"].(string)
	other := w.start(grace, map[string]any{"prompt": "Another chat"})
	path := "/chats/" + chat + "/queued-turn"
	w.endNext(t)
	w.endNext(t)

	w.start(ada, map[string]any{"prompt": "An inline question", "chat_id": chat})
	if got := w.want(ada, http.MethodPut, path, map[string]any{"prompt": "x", "thread_id": root}, http.StatusConflict); got["code"] != CodeNoActiveTurn {
		t.Errorf("queueing in an idle thread of a busy chat = %v", got)
	}
	for name, thread := range map[string]string{"an unknown thread": uuid.NewString(), "not an id": "nope", "another chat's thread": other["id"].(string)} {
		if got := w.want(ada, http.MethodPut, path, map[string]any{"prompt": "x", "thread_id": thread}, http.StatusBadRequest); got["code"] != "invalid_request" {
			t.Errorf("%s: %v", name, got)
		}
		w.want(ada, http.MethodDelete, path+"?thread_id="+thread, nil, http.StatusBadRequest)
	}
	w.endNext(t)

	w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": chat, "thread_id": root})
	queued := w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Then compare in the thread", "thread_id": root}, http.StatusOK)["queued_turn"].(map[string]any)
	if queued["prompt"] != "Then compare in the thread" || queued["state"] != "waiting" || queued["thread_id"] != root {
		t.Errorf("the thread's queued turn = %v", queued)
	}
	if detail := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any); detail["queued_turn"] != nil {
		t.Errorf("a thread's queued turn shows as the chat's: %v", detail["queued_turn"])
	}
	w.want(ada, http.MethodDelete, path+"?thread_id="+root, nil, http.StatusNoContent)
	w.want(ada, http.MethodDelete, path+"?thread_id="+root, nil, http.StatusNotFound)
	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Then compare in the thread", "thread_id": root}, http.StatusOK)
	w.want(grace, http.MethodPut, path, map[string]any{"prompt": "x", "thread_id": root}, http.StatusNotFound)
	w.want(grace, http.MethodPut, path, map[string]any{"prompt": "x", "thread_id": "nope"}, http.StatusNotFound)
	w.want(grace, http.MethodDelete, path+"?thread_id=nope", nil, http.StatusNotFound)

	w.endNext(t)
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	var thread, state string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT r.thread_id::text, r.state FROM runs r WHERE r.conversation_id = $1 AND run_prompt(r.input, r.message_id) = 'Then compare in the thread'`, chat).Scan(&thread, &state); err != nil {
		t.Fatal(err)
	}
	if thread != root || state != "queued" {
		t.Errorf("the queued turn started in thread %s as %s, want thread %s", thread, state, root)
	}
	var left int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM messages WHERE conversation_id = $1 AND state = 'queued'`, chat).Scan(&left); err != nil || left != 0 {
		t.Errorf("queued messages left = %d %v", left, err)
	}
}

func TestARunInAThreadLeavesTheChatFree(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat, root := first["chat_id"].(string), first["id"].(string)
	path := "/chats/" + chat + "/queued-turn"
	w.endNext(t)
	inThread := w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": chat, "thread_id": root})["id"]
	if got := w.want(ada, http.MethodPut, path, map[string]any{"prompt": "x"}, http.StatusConflict); got["code"] != CodeNoActiveTurn {
		t.Errorf("queueing in a chat with only a thread running = %v", got)
	}

	inChat := w.start(ada, map[string]any{"prompt": "What is an SLO?", "chat_id": chat})["id"]
	second := w.start(ada, map[string]any{"prompt": "And carts?", "chat_id": chat, "thread_id": root})["id"]
	held := map[any]Run{}
	for range 2 {
		claimed := w.claim(builtin)
		held[claimed.Request.ID] = claimed.Row
	}
	if !held[inThread].ID.Valid || !held[inChat].ID.Valid {
		t.Fatalf("claimed %v, want the thread's run and the chat's run side by side", held)
	}
	w.noClaim(builtin)

	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Then this"}, http.StatusOK)
	w.end(held[inChat.(string)])
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Errorf("the chat's queued turn waited for a thread: started %d, %v", n, err)
	}
	if next := w.claim(builtin).Request.Prompt; next != "Then this" {
		t.Errorf("claimed %q while the thread still ran its first turn", next)
	}
	w.end(held[inThread.(string)])
	if next := w.claim(builtin).Request.ID; next != second {
		t.Errorf("claimed %s after the thread's first turn ended, want its second", next)
	}
}

func TestAQueuedTurnOfAChatAndOneOfItsThreadsAreIndependent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	w.endNext(t)
	root := w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": chat})["id"].(string)
	path := "/chats/" + chat + "/queued-turn"

	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Chat level"}, http.StatusOK)
	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Thread level", "thread_id": root}, http.StatusOK)

	var kinds int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(DISTINCT coalesce(thread_id, conversation_id)) FROM messages WHERE conversation_id = $1 AND state = 'queued'`, chat).Scan(&kinds); err != nil || kinds != 2 {
		t.Errorf("distinct queued scopes = %d %v, want the chat's and the thread's", kinds, err)
	}
	w.want(ada, http.MethodDelete, path+"?thread_id="+root, nil, http.StatusNoContent)
	if detail := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any); detail["queued_turn"] == nil {
		t.Error("removing the thread's queued turn removed the chat's")
	}
}
