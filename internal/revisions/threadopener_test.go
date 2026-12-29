package revisions

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

type openedThread struct {
	author, body, thread, title string
}

func (w *world) openers(chat any) []openedThread {
	w.t.Helper()
	rows, err := w.d.SQLDB(w.t).QueryContext(w.t.Context(), `SELECT m.author_name, m.body, m.refs ->> 'opens_thread', COALESCE(r.refs ->> 'thread_title', '')
		FROM messages m JOIN messages r ON r.id::text = m.refs ->> 'opens_thread' WHERE m.conversation_id = $1 AND m.author_kind = 'agent' AND m.created_at > r.created_at ORDER BY m.created_at`, chat)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var found []openedThread
	for rows.Next() {
		var o openedThread
		if err := rows.Scan(&o.author, &o.body, &o.thread, &o.title); err != nil {
			w.t.Fatal(err)
		}
		found = append(found, o)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return found
}

func TestTheAgentRepliesInTheChatWhenAQuestionMovesToAThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "what is going on here ?", "kind": KindAuto})
	held := w.claim(builtin)
	if got := w.openers(first["chat_id"]); len(got) != 0 {
		t.Fatalf("a question that is still in the chat has the replies %+v", got)
	}
	opener := ThreadOpener{Title: "Checkout errors since 14:00", Message: "I'm starting a thread to check the errors."}
	if err := w.svc.ChangeKind(t.Context(), ada, held.Row.ID, held.Request.ClaimEpoch, KindInvestigate, opener); err != nil {
		t.Fatal(err)
	}
	want := openedThread{author: "Observer", body: opener.Message, thread: held.Row.MessageID.String(), title: opener.Title}
	if got := w.openers(first["chat_id"]); len(got) != 1 || got[0] != want {
		t.Errorf("the replies are %+v, want %+v", got, want)
	}
}

func TestARunThatStartsInAThreadHasAReplyInTheChatToo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "kind": KindInvestigate})
	got := w.openers(first["chat_id"])
	if len(got) != 1 || got[0].body != defaultOpeners[KindInvestigate] || got[0].thread != first["id"] {
		t.Fatalf("the replies are %+v", got)
	}
	w.endNext(t)
	w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": first["chat_id"], "thread_id": first["id"], "kind": KindInvestigate})
	if got := w.openers(first["chat_id"]); len(got) != 1 {
		t.Errorf("a second run in the thread wrote the replies %+v", got)
	}
}

func TestAnOpenerFitsTheChat(t *testing.T) {
	t.Parallel()
	for name, opener := range map[string]ThreadOpener{
		"title":   {Title: strings.Repeat("a", MaxThreadTitleRunes+1)},
		"message": {Message: strings.Repeat("a", maxOpenerRunes+1)},
	} {
		if _, err := opener.checked(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("a %s that is too long = %v", name, err)
		}
	}
}
