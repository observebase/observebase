package conversations_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/revisions"
)

type viewRecordingGate struct {
	*revisions.Service
	viewed []pgtype.UUID
}

func (g *viewRecordingGate) RecordSharedChatView(ctx context.Context, chat pgtype.UUID) {
	g.viewed = append(g.viewed, chat)
	g.Service.RecordSharedChatView(ctx, chat)
}

func (w *world) readAgentChatsAsTheirOwnersAdminsAndObservationReaders(t testing.TB) {
	t.Helper()
	w.svc.ReadAgentChatsWith(func(ctx context.Context, by auth.Principal, agent pgtype.UUID) (conversations.Place, error) {
		kept := conversations.Place{ReadOnly: w.count(t, `SELECT count(*) FROM agents WHERE id = $1 AND deleted_at IS NOT NULL`, agent) == 1}
		if by.Role == auth.RoleAdmin || w.text(t, `SELECT owner_id::text FROM agents WHERE id = $1`, agent) == by.ID {
			return kept, nil
		}
		if w.count(t, `SELECT count(*) FROM agents WHERE id = $1 AND observation_id IS NOT NULL`, agent) == 0 {
			return conversations.Place{}, conversations.ErrNotFound
		}
		observation := w.uuid(t, `SELECT observation_id FROM agents WHERE id = $1`, agent)
		placed, err := w.obs.Access(ctx, by, observation)
		if err != nil || !placed.Abilities.View {
			return conversations.Place{}, conversations.ErrNotFound
		}
		return kept, nil
	})
}

func (w *world) sharedMessage(t *testing.T, chat pgtype.UUID, author auth.Principal, body string) {
	t.Helper()
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'user', $2, $3, $4)`, chat, id(t, author.ID), author.Name, body)
}

func TestASharedChatReadsAsMessagesForWhoeverReadsItsSubjectAndNobodyElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor, "sre")
	w.user(t, "Bob", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	secret := w.restricted(t, "Secret", "sre")
	board := w.dashboard(t, ada, secret, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	dashboardChat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root)

	_, agentChat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, secret, "Watcher"))
	w.sharedMessage(t, agentChat, ada, "What moved overnight?")

	for name, chat := range map[string]pgtype.UUID{"a dashboard's chat": dashboardChat, "a custom agent's chat": agentChat} {
		path := "/api/v1/chats/" + chat.String() + "/messages"
		read := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path, ""))
		if read.ChatID != chat.String() || read.ReadOnly || read.total() != 1 || len(read.Messages) != 1 {
			t.Errorf("Ada reads %s as %+v", name, read)
		}
		if got := decode[chatMessagesBody](t, w.api.do(t, "Root", http.MethodGet, path, "")); got.ReadOnly || len(got.Messages) != 1 {
			t.Errorf("an Admin reads %s as %+v", name, got)
		}
		wantError(t, w.api.do(t, "Bob", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "")
	}
	if got := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, "/api/v1/chats/"+agentChat.String()+"/messages", "")); got.Messages[0].Body != "What moved overnight?" {
		t.Errorf("the agent chat's message = %+v", got.Messages[0])
	}
}

func TestAPrivateChatOfSomeoneElseStaysClosedToANonAdminEvenWithItsSubjectReadable(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	_, agentChat := w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	private := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id) VALUES (`+workspaceLiteral+`, 'agent', (SELECT agent_id FROM conversations WHERE id = $1), 'private', 'user', $2) RETURNING id`, agentChat, id(t, ada.ID))

	wantError(t, w.api.do(t, "Grace", http.MethodGet, "/api/v1/chats/"+private.String()+"/messages", ""), http.StatusNotFound, "not_found", "")
}

func TestASharedChatWhoseSubjectIsGoneReadsAsNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root)
	path := "/api/v1/chats/" + chat.String() + "/messages"
	if read := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path, "")); len(read.Messages) != 1 {
		t.Fatalf("the chat reads as %+v before its dashboard goes", read)
	}

	w.exec(t, `DELETE FROM dashboards WHERE id = $1`, board)

	wantError(t, w.api.do(t, "Ada", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "")
}

func TestReadingASharedChatIsRecordedAsAViewOfThatChatOnlyWhenItIsRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor, "sre")
	w.user(t, "Bob", auth.RoleEditor)
	secret := w.restricted(t, "Secret", "sre")
	board := w.dashboard(t, ada, secret, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root)
	gate := &viewRecordingGate{Service: w.queue}
	w.svc.ReadChatsWith(gate)
	path := "/api/v1/chats/" + chat.String() + "/messages"

	wantError(t, w.api.do(t, "Bob", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "")
	if len(gate.viewed) != 0 {
		t.Fatalf("a refused read was recorded as a view of %v", gate.viewed)
	}
	w.api.do(t, "Ada", http.MethodGet, path, "")
	if len(gate.viewed) != 1 || gate.viewed[0] != chat {
		t.Errorf("recorded views = %v, want the chat %v once", gate.viewed, chat)
	}
}

func TestASharedChatCarriesNoQueuedTurnOnAThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	board := w.dashboard(t, ada, w.general, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, state, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, 'queued', 'user', $3, 'Ada', 'Held back')`,
		chat, root, id(t, ada.ID))
	path := "/api/v1/chats/" + chat.String() + "/messages"

	for _, reader := range []string{"Ada", "Root"} {
		read := decode[chatMessagesBody](t, w.api.do(t, reader, http.MethodGet, path, ""))
		if len(read.Messages) != 1 {
			t.Fatalf("%s reads %+v", reader, read)
		}
		if thread := read.Messages[0].Thread; thread != nil && thread.QueuedTurn != nil {
			t.Errorf("%s reads a queued turn %+v in a shared chat", reader, thread.QueuedTurn)
		}
	}
}
