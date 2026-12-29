package conversations_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/events"
)

const resolvedState = `SELECT concat_ws('|', resolved_at IS NOT NULL, resolved_by_kind, resolved_by_name) FROM messages WHERE id = $1`

func (w *world) setThread(t *testing.T, as string, thread pgtype.UUID, action string, status int) ownThread {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, "/api/v1/threads/"+thread.String()+"/"+action, "")
	wantStatus(t, rec, status)
	if status != http.StatusOK {
		return ownThread{}
	}
	return decode[struct {
		Thread ownThread `json:"thread"`
	}](t, rec).Thread
}

type ownThread struct {
	ID             string   `json:"id"`
	ChatID         string   `json:"chat_id"`
	Status         string   `json:"status"`
	AllowedActions []string `json:"allowed_actions"`
	ResolvedAt     *string  `json:"resolved_at"`
}

func TestTheOwnerOfAPrivateChatResolvesAndReopensItsThreads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	root := w.user(t, "root", auth.RoleAdmin)
	parent := w.chatAsk(t, ed, nil, nil)
	chat := w.text(t, `SELECT conversation_id::text FROM runs WHERE id = $1`, parent)
	thread := w.startedThread(t, ed, parent, "Checkout errors")

	var resolved ownThread
	heard := w.chatEventsDuring(t, func() { resolved = w.setThread(t, "ed", thread, "resolve", http.StatusOK) })
	if resolved.ID != thread.String() || resolved.ChatID != chat || resolved.Status != "resolved" || resolved.ResolvedAt == nil || !slices.Equal(resolved.AllowedActions, []string{"reply", "reopen"}) {
		t.Errorf("the resolved thread = %+v", resolved)
	}
	wantChatEvents(t, heard,
		heardChatEvent{Type: events.TypeChatMessage, ChatID: chat, ThreadID: thread.String(), MessageID: thread.String()},
		heardChatEvent{Type: events.TypeThreadDigest, ChatID: chat, ThreadID: thread.String()})
	if got := w.text(t, resolvedState, thread); got != "t|user|ed" {
		t.Errorf("the root after resolving = %q", got)
	}
	if got := w.text(t, `SELECT state FROM runs WHERE id = $1`, thread); got != "queued" {
		t.Errorf("resolving left the thread's run %s", got)
	}
	if again := w.setThread(t, "ed", thread, "resolve", http.StatusOK); again.ResolvedAt == nil || *again.ResolvedAt != *resolved.ResolvedAt {
		t.Errorf("resolving twice = %+v", again)
	}

	if reopened := w.setThread(t, "ed", thread, "reopen", http.StatusOK); reopened.Status != "open" || reopened.ResolvedAt != nil {
		t.Errorf("the reopened thread = %+v", reopened)
	}
	if got := w.text(t, resolvedState, thread); got != "f" {
		t.Errorf("the root after reopening = %q", got)
	}

	if n := w.count(t, `SELECT count(*) FROM activity WHERE type LIKE 'thread.%'`); n != 0 {
		t.Errorf("a private thread left %d activity events", n)
	}
	if n := w.count(t, `SELECT count(*) FROM notifications`); n != 0 {
		t.Errorf("a private thread left %d emails", n)
	}
	if items := w.inbox(t, root); len(items) != 0 {
		t.Errorf("an Admin's inbox = %+v", items)
	}
}

func TestTheOwnerResolvesAThreadUnderAnAnswerAndInAPrivateAgentChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	_, agent := w.agentChat(t, ed, pgtype.UUID{}, "wake")
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id) VALUES (`+workspaceLiteral+`, 'agent', $1, 'private', 'user', $2) RETURNING id`, agent, ed.ID)
	answer := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'run', 'agent', $2, 'watcher', 'It was the cache') RETURNING id`, chat, agent)
	w.setThread(t, "ed", answer, "resolve", http.StatusNotFound)
	empty := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs) VALUES (`+workspaceLiteral+`, $1, 'run', 'agent', $2, 'watcher', 'Opened', '{"thread_title": "Cart checks"}') RETURNING id`, chat, agent)
	if got := w.setThread(t, "ed", empty, "resolve", http.StatusOK); got.Status != "resolved" {
		t.Errorf("the resolved empty thread = %+v", got)
	}

	reply := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, 'user', $3, 'ed', 'Thanks') RETURNING id`, chat, answer, ed.ID)
	if got := w.setThread(t, "ed", reply, "resolve", http.StatusOK); got.ID != answer.String() || got.Status != "resolved" {
		t.Errorf("resolving by a reply's id = %+v", got)
	}

	w.exec(t, `INSERT INTO user_bookmarks (workspace_id, user_id, kind, conversation_id) VALUES (`+workspaceLiteral+`, $1, 'archive', $2)`, ed.ID, chat)
	if got := w.setThread(t, "ed", answer, "reopen", http.StatusOK); got.Status != "open" {
		t.Errorf("reopening in an archived chat with an agent = %+v", got)
	}
}

func TestOnlyTheOwnerOfAPrivateChatResolvesItsThreads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.user(t, "ad", auth.RoleAdmin)
	w.superuser(t, "root")
	w.key(t, "bot", auth.RoleAdmin)
	thread := w.startedThread(t, ed, w.chatAsk(t, ed, nil, nil), "Checkout errors")
	unknown := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	refused := func(t *testing.T, as, action, state string) {
		t.Helper()
		path := func(id pgtype.UUID) string { return "/api/v1/threads/" + id.String() + "/" + action }
		got, want := w.api.do(t, as, http.MethodPost, path(thread), `{}`), w.api.do(t, as, http.MethodPost, path(unknown), `{}`)
		if got.Code != http.StatusNotFound || got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Errorf("%s may tell the thread from an unknown one: %d %s, want %d %s", as, got.Code, got.Body, want.Code, want.Body)
		}
		if now := w.text(t, resolvedState, thread); now != state {
			t.Errorf("after %s tried to %s, the thread is %q, want %q", as, action, now, state)
		}
	}
	others := []string{"bo", "ad", "root", "bot"}
	for _, as := range others {
		refused(t, as, "resolve", "f")
	}
	w.setThread(t, "ed", thread, "resolve", http.StatusOK)
	for _, as := range others {
		refused(t, as, "reopen", "t|user|ed")
	}

	w.exec(t, `INSERT INTO user_bookmarks (workspace_id, user_id, kind, conversation_id) SELECT workspace_id, $1, 'archive', conversation_id FROM messages WHERE id = $2`, ed.ID, thread)
	refused(t, "ed", "reopen", "t|user|ed")
}
