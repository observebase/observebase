package conversations_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/revisions"
)

type postedBody struct {
	ChatID    string  `json:"chat_id"`
	MessageID string  `json:"message_id"`
	ThreadID  *string `json:"thread_id"`
	To        string  `json:"to"`
	Run       *struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"run"`
	RunRefusal *struct {
		Code string `json:"code"`
	} `json:"run_refusal"`
	Replayed bool `json:"replayed"`
}

func wantCode(t *testing.T, w *world, as, path, body string, status int, code string) {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, path, body)
	if rec.Code != status || !strings.Contains(rec.Body.String(), `"`+code+`"`) {
		t.Errorf("POST %s %s = %d %s, want %d %s", path, body, rec.Code, rec.Body, status, code)
	}
}

func TestAPostInAPrivateChatIsATurnForItsResponder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	w.superuser(t, "Root")
	first, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()
	path := "/api/v1/chats/" + chat + "/messages"
	const body = `{"body":"And payments?","client_id":"0190a5c0-0000-7000-8000-0000000000b1"}`

	rec := w.api.do(t, "Ada", http.MethodPost, path, body)
	wantStatus(t, rec, http.StatusCreated)
	posted := decode[postedBody](t, rec)
	if posted.ChatID != chat || posted.ThreadID != nil || posted.To != "agent" || posted.Run == nil || posted.Run.Status != "queued" || posted.Replayed {
		t.Fatalf("posted = %+v", posted)
	}
	if got := w.uuid(t, `SELECT message_id FROM runs WHERE id = $1`, id(t, posted.Run.ID)).String(); got != posted.MessageID {
		t.Errorf("run message = %s, posted %s", got, posted.MessageID)
	}
	if got := w.text(t, `SELECT body FROM messages WHERE id = $1`, id(t, posted.MessageID)); got != "And payments?" {
		t.Errorf("message body = %q", got)
	}
	rec = w.api.do(t, "Ada", http.MethodPost, path, body)
	wantStatus(t, rec, http.StatusOK)
	if again := decode[postedBody](t, rec); !again.Replayed || again.Run == nil || again.Run.ID != posted.Run.ID {
		t.Errorf("replayed = %+v", again)
	}

	wantCode(t, w, "Grace", path, `{"body":"hi"}`, http.StatusNotFound, "not_found")
	wantCode(t, w, "Root", path, `{"body":"hi"}`, http.StatusForbidden, revisions.CodeChatReadOnly)
	wantCode(t, w, "Ada", path, `{"body":"hi","block_id":"0190a5c0-0000-7000-8000-0000000000b2"}`, http.StatusUnprocessableEntity, "field_not_allowed")
	wantCode(t, w, "Ada", path, `{"body":"hi","thread_id":"nope"}`, http.StatusBadRequest, "invalid_request")
	wantCode(t, w, "Ada", path, `{"body":"hi","kind":"build"}`, http.StatusBadRequest, "invalid_request")
	wantCode(t, w, "Ada", "/api/v1/chats/0190a5c0-0000-7000-8000-0000000000b3/messages", `{"body":"hi"}`, http.StatusNotFound, "not_found")
	wantCode(t, w, "Ada", "/api/v1/chats/nope/messages", `{"body":"hi"}`, http.StatusBadRequest, "invalid_request")

	root := w.uuid(t, `SELECT message_id FROM runs WHERE id = $1`, first.ID)
	rec = w.api.do(t, "Ada", http.MethodPost, path, `{"body":"Look closer","kind":"investigate","thread_id":"`+root.String()+`"}`)
	wantStatus(t, rec, http.StatusCreated)
	inThread := decode[postedBody](t, rec)
	if inThread.ThreadID == nil || *inThread.ThreadID != root.String() || inThread.Run == nil {
		t.Fatalf("post in thread = %+v", inThread)
	}
	if got := w.text(t, `SELECT kind FROM runs WHERE id = $1`, id(t, inThread.Run.ID)); got != "investigate" {
		t.Errorf("run kind = %q", got)
	}
}

func TestAPostInASharedChatOpensOrRepliesToOneOfItsThreads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada, grace := w.user(t, "Ada", auth.RoleEditor), w.user(t, "Grace", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root).String()
	path := "/api/v1/chats/" + chat + "/messages"

	rec := w.api.do(t, "Grace", http.MethodPost, path, `{"body":"Second thought"}`)
	wantStatus(t, rec, http.StatusCreated)
	top := decode[postedBody](t, rec)
	if top.ChatID != chat || top.ThreadID != nil || top.To != "everyone" || top.Run != nil || top.RunRefusal != nil {
		t.Errorf("top-level post = %+v", top)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE thread_id IS NULL AND kind = 'message' AND dashboard_id = $1`, board); n != 2 {
		t.Errorf("threads on the dashboard = %d, want 2", n)
	}

	rec = w.api.do(t, "Grace", http.MethodPost, path, `{"body":"Agreed","thread_id":"`+root.String()+`","to":"agent"}`)
	wantStatus(t, rec, http.StatusCreated)
	reply := decode[postedBody](t, rec)
	if reply.ThreadID == nil || *reply.ThreadID != root.String() || reply.To != "agent" || reply.RunRefusal == nil || reply.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("reply = %+v", reply)
	}
	if got := w.uuid(t, `SELECT thread_id FROM messages WHERE id = $1`, id(t, reply.MessageID)); got != root {
		t.Errorf("reply sits in thread %s, want %s", got, root)
	}
	_ = grace

	other := w.open(t, "Ada", `{"target":"dashboard:`+w.dashboard(t, ada, w.general, "Payments").String()+`","body":"Elsewhere"}`)
	elsewhere := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, other.Thread.ID))
	wantCode(t, w, "Grace", path, `{"body":"hi","thread_id":"`+elsewhere.String()+`"}`, http.StatusUnprocessableEntity, "invalid_thread")
	rec = w.api.do(t, "Grace", http.MethodPost, path, `{"body":"Again","thread_id":"`+id(t, reply.MessageID).String()+`"}`)
	wantStatus(t, rec, http.StatusCreated)
	again := decode[postedBody](t, rec)
	if again.ThreadID == nil || *again.ThreadID != root.String() {
		t.Errorf("a post by a reply's id answers thread %v, want its root %s", again.ThreadID, root)
	}
	if got := w.uuid(t, `SELECT thread_id FROM messages WHERE id = $1`, id(t, again.MessageID)); got != root {
		t.Errorf("a post by a reply's id sits in thread %s, want %s", got, root)
	}
	wantCode(t, w, "Grace", path, `{"body":"hi","kind":"investigate"}`, http.StatusUnprocessableEntity, "field_not_allowed")

	home := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'shared') RETURNING id`)
	wantCode(t, w, "Grace", "/api/v1/chats/"+home.String()+"/messages", `{"body":"hi"}`, http.StatusUnprocessableEntity, "chat_not_postable")
}

func TestAPostByThreadAloneFindsItsChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))

	zone := "Asia/Kolkata"
	posted, err := w.asks.Post(ctxAs(t, ada), ada, conversations.PostInput{ThreadID: root, Body: "Still off", TimeZone: &zone, To: conversations.ToEveryone})
	if err != nil {
		t.Fatal(err)
	}
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root).String()
	if posted.ChatID != chat || posted.ThreadID != root.String() {
		t.Errorf("posted = %+v, want chat %s thread %s", posted, chat, root)
	}
	if _, err := w.asks.Post(ctxAs(t, ada), ada, conversations.PostInput{ThreadID: id(t, "0190a5c0-0000-7000-8000-0000000000f1"), Body: "x"}); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("unknown thread: err = %v, want not found", err)
	}
	if _, err := w.asks.Post(ctxAs(t, ada), ada, conversations.PostInput{ChatID: id(t, "0190a5c0-0000-7000-8000-0000000000f2"), Body: "x"}); !errors.Is(err, revisions.ErrChatNotFound) {
		t.Errorf("unknown chat: err = %v, want not found", err)
	}

	model := "model-z"
	_, err = w.asks.Post(ctxAs(t, ada), ada, conversations.PostInput{ThreadID: root, Body: "@observer why", Model: &model})
	var start *conversations.StartFailure
	if !errors.As(err, &start) || start.Error() == "" || errors.Unwrap(start) == nil {
		t.Errorf("an unknown model: err = %v, want a start failure", err)
	}
	path := "/api/v1/chats/" + chat + "/messages"
	wantCode(t, w, "Ada", path, `{"body":"@observer why","model":"model-z"}`, http.StatusBadRequest, "model_not_allowed")
	wantCode(t, w, "Ada", path, `{"body":"hi","to":"nobody"}`, http.StatusUnprocessableEntity, "invalid_to")
	wantCode(t, w, "Ada", path, `{"body":"hi","client_id":"x"}`, http.StatusUnprocessableEntity, "invalid_client_id")

	obs := w.observation(t, ada, w.general, "Checkout latency")
	page := w.open(t, "Ada", `{"target":"observation:`+obs.String()+`","body":"On the page"}`)
	obsChat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, id(t, page.Thread.ID)).String()
	rec := w.api.do(t, "Ada", http.MethodPost, "/api/v1/chats/"+obsChat+"/messages", `{"body":"And here"}`)
	wantStatus(t, rec, http.StatusCreated)
}

func TestPostingToAChatTheCallerCannotReadAnswersLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	private, _ := w.privateChat(t, ada)
	root := w.user(t, "Root", auth.RoleAdmin)
	board := w.dashboard(t, root, w.restricted(t, "Payroll", "finance"), "Payroll")
	opened := w.open(t, "Root", `{"target":"dashboard:`+board.String()+`","body":"Check"}`)
	shared := w.conversationOf(t, w.rootOf(t, opened.Thread.ID)).String()
	const unknown = "0190a5c0-0000-7000-8000-0000000000c1"

	for _, body := range []string{
		`{"body":"hi"}`,
		`{"body":"hi","kind":"ask"}`,
		`{"body":"hi","thread_id":"` + unknown + `"}`,
	} {
		want := w.api.do(t, "Grace", http.MethodPost, "/api/v1/chats/"+unknown+"/messages", body)
		wantError(t, want, http.StatusNotFound, "not_found", "chat not found")
		for name, chat := range map[string]string{"private": private, "shared": shared} {
			got := w.api.do(t, "Grace", http.MethodPost, "/api/v1/chats/"+chat+"/messages", body)
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s chat, %s = %d %s, an unknown chat = %d %s", name, body, got.Code, got.Body, want.Code, want.Body)
			}
		}
	}
}
