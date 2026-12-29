package conversations_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

type chatMessagesBody struct {
	ChatID     string  `json:"chat_id"`
	ReadOnly   bool    `json:"read_only"`
	NextCursor *string `json:"next_cursor"`
	TotalCount *int    `json:"total_count"`
	QueuedTurn *struct {
		Prompt string `json:"prompt"`
	} `json:"queued_turn"`
	Messages []struct {
		ID      string            `json:"id"`
		Kind    string            `json:"kind"`
		Body    string            `json:"body"`
		Context []json.RawMessage `json:"context"`
		Actor   actorOut          `json:"actor"`
		Run     *struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			State string `json:"state"`
		} `json:"run"`
		Thread *struct {
			Replies     int     `json:"replies"`
			LastReplyAt *string `json:"last_reply_at"`
			ResolvedAt  *string `json:"resolved_at"`
			QueuedTurn  *struct {
				ThreadID string `json:"thread_id"`
				Prompt   string `json:"prompt"`
				State    string `json:"state"`
			} `json:"queued_turn"`
			Question *struct {
				Agent struct {
					Kind string `json:"kind"`
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"agent"`
				Text string `json:"text"`
			} `json:"question"`
			Digest *struct {
				Root string `json:"root"`
				Run  *struct {
					State string `json:"state"`
				} `json:"run"`
			} `json:"digest"`
		} `json:"thread"`
	} `json:"messages"`
}

func (b chatMessagesBody) total() int {
	if b.TotalCount == nil {
		return -1
	}
	return *b.TotalCount
}

func TestAChatReadsAsItsMessagesNewestFirstWithEachThreadsCount(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada, grace := w.user(t, "Ada", auth.RoleEditor), w.user(t, "Grace", auth.RoleEditor)
	w.superuser(t, "Root")
	first, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()
	second, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("And payments?"), ChatID: &chat})
	if err != nil {
		t.Fatal(err)
	}
	firstMessage := w.uuid(t, `SELECT message_id FROM runs WHERE id = $1`, first.ID)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'user', $3, 'Grace', 'A reply')`,
		first.ChatID, firstMessage, id(t, grace.ID))
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, state, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'queued', 'user', $3, 'Ada', 'Not sent yet')`,
		first.ChatID, firstMessage, id(t, ada.ID))
	w.exec(t, `UPDATE messages SET last_reply_at = now(), digest = '{"v":1,"root":"Why is checkout slow?","run":{"id":"r","state":"succeeded","result_kind":"answer"}}' WHERE id = $1`, firstMessage)

	w.exec(t, `UPDATE messages SET refs = '{"objects":[{"kind":"dashboard","id":"d1","name":"Shop"}]}' WHERE id = $1`, firstMessage)

	path := "/api/v1/chats/" + chat + "/messages"
	read := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path, ""))
	if read.ChatID != chat || read.ReadOnly || read.total() != 2 || read.NextCursor != nil || len(read.Messages) != 2 {
		t.Fatalf("chat messages = %+v", read)
	}
	newest, oldest := read.Messages[0], read.Messages[1]
	if newest.Body != "And payments?" || newest.Kind != "message" || newest.Actor.Name != "Ada" || newest.Actor.RunID != nil ||
		newest.Run == nil || newest.Run.ID != second.ID.String() || newest.Run.State != "queued" || newest.Thread != nil || len(newest.Context) != 0 {
		t.Errorf("newest message = %+v", newest)
	}
	if len(oldest.Context) != 1 || !strings.Contains(string(oldest.Context[0]), `"parent_id":null`) {
		t.Errorf("the context of the oldest message = %s", oldest.Context)
	}
	if oldest.ID != firstMessage.String() || oldest.Run == nil || oldest.Run.ID != first.ID.String() || oldest.Thread == nil ||
		oldest.Thread.Replies != 1 || oldest.Thread.LastReplyAt == nil || oldest.Thread.ResolvedAt != nil ||
		oldest.Thread.Digest == nil || oldest.Thread.Digest.Root != "Why is checkout slow?" || oldest.Thread.Digest.Run.State != "succeeded" {
		t.Errorf("oldest message = %+v", oldest)
	}
	if queued := oldest.Thread.QueuedTurn; queued == nil || queued.ThreadID != firstMessage.String() || queued.Prompt != "Not sent yet" || queued.State != "waiting" {
		t.Errorf("the queued turn of the thread = %+v", oldest.Thread.QueuedTurn)
	}

	page := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path+"?limit=1", ""))
	if len(page.Messages) != 1 || page.Messages[0].ID != newest.ID || page.NextCursor == nil || page.total() != 2 {
		t.Fatalf("first page = %+v", page)
	}
	rest := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path+"?limit=1&cursor="+*page.NextCursor, ""))
	if len(rest.Messages) != 1 || rest.Messages[0].ID != oldest.ID || rest.NextCursor != nil || rest.TotalCount != nil {
		t.Errorf("second page = %+v", rest)
	}

	replies := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path+"?thread_id="+firstMessage.String(), ""))
	if replies.total() != 1 || len(replies.Messages) != 1 || replies.Messages[0].Body != "A reply" || replies.Messages[0].Actor.Name != "Grace" || replies.Messages[0].Thread != nil {
		t.Errorf("the replies of the thread = %+v", replies)
	}
	if none := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path+"?thread_id="+newest.ID, "")); len(none.Messages) != 0 || none.total() != 0 {
		t.Errorf("a message with no replies lists %+v", none)
	}
	wantError(t, w.api.do(t, "Ada", http.MethodGet, path+"?thread_id=nope", ""), http.StatusBadRequest, "invalid_request", "")
	wantError(t, w.api.do(t, "Grace", http.MethodGet, path+"?thread_id="+firstMessage.String(), ""), http.StatusNotFound, "not_found", "")

	if got := decode[chatMessagesBody](t, w.api.do(t, "Root", http.MethodGet, path, "")); !got.ReadOnly || len(got.Messages) != 2 {
		t.Errorf("a Superuser reads %+v", got)
	}
	w.user(t, "Linus", auth.RoleAdmin)
	wantError(t, w.api.do(t, "Linus", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "")
	wantError(t, w.api.do(t, "Grace", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "")
	wantError(t, w.api.do(t, "Ada", http.MethodGet, "/api/v1/chats/not-a-chat/messages", ""), http.StatusNotFound, "not_found", "")
	wantError(t, w.api.do(t, "Ada", http.MethodGet, path+"?cursor=nope", ""), http.StatusBadRequest, "invalid_request", "")
	wantError(t, w.api.do(t, "Ada", http.MethodGet, path+"?limit=201", ""), http.StatusBadRequest, "invalid_request", "")

	if err := w.queue.ArchiveChat(ctxAs(t, ada), ada, first.ChatID); err != nil {
		t.Fatal(err)
	}
	if got := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path, "")); !got.ReadOnly || len(got.Messages) != 2 {
		t.Errorf("the owner reads the archived chat as %+v", got)
	}
	wantError(t, w.api.do(t, "Root", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "")
}

func TestChatMessagesNeedAChatGate(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor)
	bare := conversations.NewService(w.db.DB, folders.NewAccess(w.db.DB), w.dash, w.ann, w.obs, w.props)
	if _, err := bare.ChatMessages(ctxAs(t, ada), ada, w.general, 10, ""); !errors.Is(err, conversations.ErrChatsUnreadable) {
		t.Errorf("err = %v", err)
	}
}

func TestAnAdminReadsTheQueuedTurnOfAThreadInSomeoneElsesPrivateChatAsTheChatShowsItAndNobodyElseDoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	grace := w.user(t, "Grace", auth.RoleEditor)
	w.superuser(t, "Root")
	first, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	root := w.uuid(t, `SELECT message_id FROM runs WHERE id = $1`, first.ID)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, state, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'queued', 'user', $3, 'Ada', 'Then check payments')`,
		first.ChatID, root, id(t, ada.ID))
	path := "/api/v1/chats/" + first.ChatID.String() + "/messages"
	if got := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path, "")); got.Messages[0].Thread != nil {
		t.Fatalf("a root with no thread is given one by its queued turn: %+v", got.Messages[0].Thread)
	}
	inThread := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path+"?thread_id="+root.String(), ""))
	if inThread.QueuedTurn == nil || inThread.QueuedTurn.Prompt != "Then check payments" {
		t.Errorf("a thread without replies hides its queued turn: %+v", inThread.QueuedTurn)
	}
	own, err := w.queue.Start(ctxAs(t, grace), grace, revisions.StartRequest{Prompt: new("Why is cart slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	foreign := decode[chatMessagesBody](t, w.api.do(t, "Grace", http.MethodGet, "/api/v1/chats/"+own.ChatID.String()+"/messages?thread_id="+root.String(), ""))
	if foreign.QueuedTurn != nil {
		t.Errorf("a chat shows the queued turn of a thread in someone else's chat: %+v", foreign.QueuedTurn)
	}
	w.exec(t, `UPDATE messages SET digest = '{"v":1,"root":"Why is checkout slow?"}' WHERE id = $1`, root)

	for _, reader := range []string{"Ada", "Root"} {
		read := decode[chatMessagesBody](t, w.api.do(t, reader, http.MethodGet, path, ""))
		thread := read.Messages[0].Thread
		if thread == nil || thread.QueuedTurn == nil || thread.QueuedTurn.Prompt != "Then check payments" || thread.QueuedTurn.ThreadID != root.String() {
			t.Errorf("%s reads the thread as %+v", reader, thread)
		}
	}
	wantError(t, w.api.do(t, "Grace", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "")
}

func TestAThreadReadCountsItsRepliesOnTheFirstPageAndListsNothingForAnotherChatsThreadOrAReply(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	rootA := w.chatAsk(t, ada, nil, nil)
	rootB := w.chatAsk(t, ada, nil, nil)
	chatA := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, rootA)
	chatB := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, rootB)
	var firstReply string
	for i, body := range []string{"one", "two", "three"} {
		reply := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body, created_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'user', $3, 'Ada', $4, now() + $5::int * interval '1 second') RETURNING id`,
			chatA, rootA, id(t, ada.ID), body, i)
		if i == 0 {
			firstReply = reply.String()
		}
	}
	path := "/api/v1/chats/" + chatA.String() + "/messages?thread_id=" + rootA.String()

	first := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path+"&limit=2", ""))
	if first.total() != 3 || len(first.Messages) != 2 || first.NextCursor == nil || first.Messages[0].Body != "three" || first.Messages[1].Body != "two" {
		t.Fatalf("first page of the thread = %+v", first)
	}
	rest := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, path+"&limit=2&cursor="+*first.NextCursor, ""))
	if rest.TotalCount != nil || len(rest.Messages) != 1 || rest.NextCursor != nil || rest.Messages[0].Body != "one" {
		t.Errorf("second page of the thread = %+v", rest)
	}

	for name, thread := range map[string]string{"another chat's thread": rootB.String(), "a reply": firstReply} {
		got := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, "/api/v1/chats/"+chatA.String()+"/messages?thread_id="+thread, ""))
		if len(got.Messages) != 0 || got.total() != 0 || got.NextCursor != nil {
			t.Errorf("%s lists %+v, want nothing", name, got)
		}
	}
	if got := decode[chatMessagesBody](t, w.api.do(t, "Ada", http.MethodGet, "/api/v1/chats/"+chatB.String()+"/messages?thread_id="+rootA.String(), "")); len(got.Messages) != 0 || got.total() != 0 {
		t.Errorf("a thread read through another chat lists %+v, want nothing", got)
	}
}
