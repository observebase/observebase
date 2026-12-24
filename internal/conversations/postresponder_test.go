package conversations_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type deliveredBody struct {
	postedBody
	ContextDropped int `json:"context_dropped"`
	Run            *struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		AssignedKind string `json:"assigned_kind"`
	} `json:"run"`
	Delivery *string `json:"delivery"`
	Agent    *struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"agent"`
}

func (b deliveredBody) delivery() string {
	if b.Delivery == nil {
		return "-"
	}
	return *b.Delivery
}

func (w *world) postTo(t *testing.T, as, chat, body string, status int) deliveredBody {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, "/api/v1/chats/"+chat+"/messages", body)
	wantStatus(t, rec, status)
	return decode[deliveredBody](t, rec)
}

func (w *world) privateChat(t *testing.T, by auth.Principal) (chat string, turn pgtype.UUID) {
	t.Helper()
	turn = w.chatAsk(t, by, nil, nil)
	return w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, turn).String(), turn
}

func TestAMessageToAPrivateChatWithNoAgentToAnswerIsStoredWithoutARun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.superuser(t, "ad")
	chat, turn := w.privateChat(t, ed)
	const body = `{"body":"Why did the checkout error rate change today?","client_id":"0190a5c0-0000-7000-8000-0000000000e1"}`

	posted := w.postTo(t, "ed", chat, body, http.StatusCreated)
	if posted.ChatID != chat || posted.ThreadID != nil || posted.To != "agent" || posted.Run != nil || posted.Replayed ||
		posted.delivery() != "no_run" || posted.Agent != nil || posted.RunRefusal == nil || posted.RunRefusal.Code != "no_responder" {
		t.Fatalf("posted = %+v", posted)
	}
	if got := w.text(t, `SELECT concat_ws('|', body, author_id::text, refs #>> '{run_refusal,code}') FROM messages WHERE id = $1`, id(t, posted.MessageID)); got != "Why did the checkout error rate change today?|"+ed.ID+"|no_responder" {
		t.Errorf("stored message = %q", got)
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE conversation_id = $1`, id(t, chat)); n != 1 {
		t.Errorf("runs in the chat = %d, want only the earlier turn's", n)
	}

	again := w.postTo(t, "ed", chat, body, http.StatusOK)
	if !again.Replayed || again.MessageID != posted.MessageID || again.delivery() != "no_run" || again.RunRefusal == nil {
		t.Errorf("replayed = %+v", again)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE conversation_id = $1`, id(t, chat)); n != 2 {
		t.Errorf("messages in the chat = %d, want the turn and one post", n)
	}

	inThread := w.postTo(t, "ed", chat, `{"body":"Same for payments","thread_id":"`+turn.String()+`"}`, http.StatusCreated)
	if inThread.ThreadID == nil || *inThread.ThreadID != turn.String() || inThread.delivery() != "no_run" {
		t.Errorf("post in a thread = %+v", inThread)
	}
	if got := w.uuid(t, `SELECT thread_id FROM messages WHERE id = $1`, id(t, inThread.MessageID)); got != turn {
		t.Errorf("the reply sits in thread %s, want %s", got, turn)
	}

	for _, field := range []string{`"kind":"ask"`, `"model":"model-a"`, `"effort":"low"`} {
		wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi",`+field+`}`, http.StatusUnprocessableEntity, "field_not_allowed")
	}
	dropped := w.postTo(t, "ed", chat, `{"body":"With a chip","context":[{"kind":"dashboard","id":"0190a5c0-0000-7000-8000-0000000000e4"}]}`, http.StatusCreated)
	if dropped.ContextDropped != 1 || dropped.delivery() != "no_run" {
		t.Errorf("a message with a reference and no run = %+v", dropped)
	}
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi","thread_id":"0190a5c0-0000-7000-8000-0000000000e2"}`, http.StatusUnprocessableEntity, "invalid_thread")
	wantCode(t, w, "bo", "/api/v1/chats/"+chat+"/messages", `{"body":"hi"}`, http.StatusNotFound, "not_found")
	wantCode(t, w, "ad", "/api/v1/chats/"+chat+"/messages", `{"body":"hi"}`, http.StatusForbidden, revisions.CodeChatReadOnly)
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":" "}`, http.StatusBadRequest, "invalid_request")
}

func TestAnAgentPickWinsOverTheChatsResponderAndAnObserverResponderWithTheAgentOffAnswersNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	connected := w.agentOfKind(t, ed, bylineCase{kind: "mcp", agent: "claude-code"})
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	chat, _ := w.privateChat(t, ed)
	w.exec(t, `UPDATE conversations SET responder_id = $1 WHERE id = $2`, observer, id(t, chat))

	byResponder := w.postTo(t, "ed", chat, `{"body":"Is it back to baseline?"}`, http.StatusCreated)
	if byResponder.delivery() != "no_run" || byResponder.Agent == nil || byResponder.Agent.Kind != "builtin" || byResponder.Agent.Name != "Observer" {
		t.Errorf("an Observer responder with the agent off = %+v", byResponder)
	}

	noRun := w.postTo(t, "ed", chat, `{"body":"hi","agent":{"kind":"custom","id":"`+saved.String()+`"}}`, http.StatusCreated)
	if noRun.delivery() != "no_run" || noRun.Run != nil || noRun.Agent == nil || noRun.Agent.Kind != "custom" || noRun.Agent.ID != saved.String() {
		t.Errorf("a custom agent's pick with the agent off = %+v", noRun)
	}
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi","agent":{"kind":"mcp","id":"0190a5c0-0000-7000-8000-0000000000e3"}}`, http.StatusUnprocessableEntity, "invalid_responder")
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi","agent":{"kind":"mcp","id":"nope"}}`, http.StatusUnprocessableEntity, "invalid_responder")

	w.exec(t, `UPDATE conversations SET responder_id = $1 WHERE id = $2`, connected, id(t, chat))
	picked := w.postTo(t, "ed", chat, `{"body":"What changed?","agent":{"kind":"builtin","id":"`+observer.String()+`"}}`, http.StatusCreated)
	if picked.delivery() != "no_run" || picked.Agent == nil || picked.Agent.ID != observer.String() {
		t.Errorf("a pick of Observer over a connected agent = %+v", picked)
	}
}

func TestAnOutsideAgentAsResponderOrPickGetsAClaimableRunInAPrivateChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	connected := w.agentOfKind(t, ed, bylineCase{kind: "mcp", agent: "claude-code"})
	notMine := w.agentOfKind(t, w.user(t, "bo2", auth.RoleEditor), bylineCase{kind: "mcp", agent: "cursor"})
	deploy := w.agentOfKind(t, ed, bylineCase{kind: "service_account", agent: "deploy-bot"})
	chat, _ := w.privateChat(t, ed)
	chatID := id(t, chat)

	w.exec(t, `UPDATE conversations SET responder_id = $1 WHERE id = $2`, connected, chatID)
	byResponder := w.postTo(t, "ed", chat, `{"body":"Review the release checklist"}`, http.StatusCreated)
	if byResponder.delivery() != "waits_for_agent" || byResponder.Run == nil || byResponder.Run.AssignedKind != "mcp" || byResponder.Run.Status != "queued" ||
		byResponder.Agent == nil || byResponder.Agent.Kind != "mcp" || byResponder.Agent.ID != connected.String() {
		t.Fatalf("by the chat's responder = %+v", byResponder)
	}
	if got := w.text(t, `SELECT conversation_id::text FROM runs WHERE id = $1`, id(t, byResponder.Run.ID)); got != chat {
		t.Errorf("the run sits in chat %s, want %s", got, chat)
	}

	picked := w.postTo(t, "ed", chat, `{"body":"And rotate the keys","agent":{"kind":"service_account","id":"`+deploy.String()+`"}}`, http.StatusCreated)
	if picked.delivery() != "waits_for_agent" || picked.Run == nil || picked.Run.AssignedKind != "service_account" || picked.Agent == nil || picked.Agent.Name != "deploy-bot" {
		t.Errorf("by a pick over the responder = %+v", picked)
	}
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi","agent":{"kind":"mcp","id":"`+notMine.String()+`"}}`, http.StatusUnprocessableEntity, "invalid_responder")
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi","kind":"revise"}`, http.StatusBadRequest, "invalid_request")
}

func TestWithTheAgentOnAMessageStartsARunForObserverWhetherItIsTheDefaultOrThePick(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	connected := w.agentOfKind(t, ada, bylineCase{kind: "mcp", agent: "claude-code"})
	first, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()

	byDefault := w.postTo(t, "Ada", chat, `{"body":"And payments?"}`, http.StatusCreated)
	if byDefault.delivery() != "run" || byDefault.Run == nil || byDefault.Run.Status != "queued" {
		t.Errorf("by default = %+v", byDefault)
	}
	w.exec(t, `UPDATE conversations SET responder_id = $1 WHERE id = $2`, connected, first.ChatID)
	picked := w.postTo(t, "Ada", chat, `{"body":"And carts?","agent":{"kind":"builtin","id":"`+observer.String()+`"}}`, http.StatusCreated)
	if picked.delivery() != "run" || picked.Run == nil || picked.Agent == nil || picked.Agent.Kind != "builtin" || picked.Agent.Name != "Observer" {
		t.Errorf("a pick over a connected agent's responder = %+v", picked)
	}
}

func TestAnAgentPickInASharedChatAsksThatAgentAsIfTheBodyMentionedIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	opened := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, id(t, opened.Message.ID)).String()
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	connected := w.agentOfKind(t, ed, bylineCase{kind: "mcp", agent: "claude-code"})
	deploy := w.agentOfKind(t, ed, bylineCase{kind: "service_account", agent: "deploy-bot"})
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	pick := func(kind string, agent pgtype.UUID) string {
		return `{"body":"Which routes carry the 5xx?","agent":{"kind":"` + kind + `","id":"` + agent.String() + `"}}`
	}

	asked := w.postTo(t, "ed", chat, pick("mcp", connected), http.StatusCreated)
	if asked.delivery() != "waits_for_agent" || asked.Run == nil || asked.Run.AssignedKind != "mcp" || asked.To != "agent" ||
		asked.Agent == nil || asked.Agent.Kind != "mcp" || asked.Agent.ID != connected.String() || asked.Agent.Name != "claude-code" {
		t.Fatalf("pick of a connected agent = %+v", asked)
	}
	if got := w.text(t, `SELECT run_prompt(input, message_id) FROM runs WHERE id = $1`, asked.Run.ID); got != "Which routes carry the 5xx?" {
		t.Errorf("the run's prompt = %q", got)
	}
	if got := w.text(t, `SELECT refs #>> '{mentions,0,name}' FROM messages WHERE id = $1`, id(t, asked.MessageID)); got != "claude-code" {
		t.Errorf("the recorded mention = %q", got)
	}

	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", pick("service_account", deploy), http.StatusUnprocessableEntity, "invalid_responder")
	off := w.postTo(t, "ed", chat, pick("builtin", observer), http.StatusCreated)
	if off.delivery() != "no_run" || off.Run != nil || off.RunRefusal == nil || off.RunRefusal.Code != "agent_unavailable" || off.Agent == nil || off.Agent.Name != "Observer" {
		t.Errorf("pick of Observer with the agent off = %+v", off)
	}
	plain := w.postTo(t, "ed", chat, `{"body":"Thanks"}`, http.StatusCreated)
	if plain.delivery() != "-" || plain.Agent != nil || plain.Run != nil {
		t.Errorf("a message that asked nobody = %+v", plain)
	}

	pickedCustom := w.postTo(t, "ed", chat, pick("custom", saved), http.StatusCreated)
	if pickedCustom.delivery() != "no_run" || pickedCustom.Run != nil || pickedCustom.RunRefusal == nil || pickedCustom.RunRefusal.Code != "agent_unavailable" || pickedCustom.Agent == nil || pickedCustom.Agent.Kind != "custom" || pickedCustom.Agent.Name != "Watcher" {
		t.Errorf("pick of a custom agent with the agent off = %+v", pickedCustom)
	}
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi","to":"everyone","agent":{"kind":"mcp","id":"`+connected.String()+`"}}`, http.StatusUnprocessableEntity, "field_not_allowed")
	wantCode(t, w, "bo", "/api/v1/chats/"+chat+"/messages", pick("mcp", connected), http.StatusUnprocessableEntity, "invalid_responder")
}

func TestAStoredResponderThatIsNoLongerChoosableRefusesAPostUntilAnotherIsPicked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	notMine := w.agentOfKind(t, w.user(t, "bo", auth.RoleEditor), bylineCase{kind: "mcp", agent: "cursor"})
	chat, _ := w.privateChat(t, ed)
	w.exec(t, `UPDATE conversations SET responder_id = $1 WHERE id = $2`, notMine, id(t, chat))

	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi"}`, http.StatusUnprocessableEntity, "responder_not_allowed")
	picked := w.postTo(t, "ed", chat, `{"body":"hi","agent":{"kind":"builtin","id":"`+observer.String()+`"}}`, http.StatusCreated)
	if picked.delivery() != "no_run" {
		t.Errorf("a pick over a responder that is no longer allowed = %+v", picked)
	}
}
