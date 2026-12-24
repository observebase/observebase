package conversations_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

type startedBody struct {
	Request struct {
		ID string `json:"id"`
	} `json:"request"`
	Delivery string `json:"delivery"`
	Agent    *struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"agent"`
}

func TestAnAgentPickOnANewObservebaseRequestAssignsItAndMakesItTheNewChatsResponder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	connected := w.agentOfKind(t, ed, bylineCase{kind: "mcp", agent: "claude-code"})
	other := w.agentOfKind(t, w.user(t, "bo2", auth.RoleEditor), bylineCase{kind: "mcp", agent: "cursor"})
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	observer := w.uuid(t, `SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	post := func(body string) *httptest.ResponseRecorder {
		return w.observebase.do(t, "ed", http.MethodPost, "/api/v1/runs", body)
	}

	rec := post(`{"prompt":"Review the release checklist","agent":{"kind":"mcp","id":"` + connected.String() + `"}}`)
	wantStatus(t, rec, http.StatusAccepted)
	started := decode[startedBody](t, rec)
	if started.Delivery != "waits_for_agent" || started.Agent == nil || started.Agent.Kind != "mcp" || started.Agent.ID != connected.String() || started.Agent.Name != "claude-code" {
		t.Fatalf("started = %+v", started)
	}
	if got := w.text(t, `SELECT coalesce(responder_id::text, '-') FROM conversations WHERE id = (SELECT conversation_id FROM runs WHERE id = $1)`, id(t, started.Request.ID)); got != connected.String() {
		t.Errorf("the new chat's responder = %s, want %s", got, connected)
	}
	if got := w.text(t, `SELECT agent_id::text FROM runs WHERE id = $1`, id(t, started.Request.ID)); got != connected.String() {
		t.Errorf("the run's agent = %s, want %s", got, connected)
	}

	chat := w.text(t, `SELECT conversation_id::text FROM runs WHERE id = $1`, id(t, started.Request.ID))
	follow := post(`{"prompt":"And rotate the keys","chat_id":"` + chat + `","agent":{"kind":"builtin","id":"` + observer.String() + `"}}`)
	wantError(t, follow, http.StatusServiceUnavailable, "agent_unavailable", "")
	if got := w.text(t, `SELECT responder_id::text FROM conversations WHERE id = $1`, id(t, chat)); got != connected.String() {
		t.Errorf("a pick on an existing chat changed its responder to %s", got)
	}

	wantError(t, post(`{"prompt":"hi","agent":{"kind":"mcp","id":"`+other.String()+`"}}`), http.StatusUnprocessableEntity, "invalid_responder", "")
	wantError(t, post(`{"prompt":"hi","agent":{"kind":"custom","id":"`+saved.String()+`"}}`), http.StatusServiceUnavailable, "agent_unavailable", "")
	wantError(t, post(`{"prompt":"hi","agent":{"kind":"mcp","id":"nope"}}`), http.StatusUnprocessableEntity, "invalid_responder", "")
	wantError(t, post(`{"prompt":"hi","kind":"revise","dashboard_id":"`+w.dashboard(t, ed, w.general, "Checkout").String()+`","agent":{"kind":"mcp","id":"`+connected.String()+`"}}`), http.StatusBadRequest, "invalid_request", "")
	wantError(t, post(`{"prompt":"hi"}`), http.StatusServiceUnavailable, "agent_unavailable", "")

	obs := w.observation(t, ed, w.general, "Checkout 5xx")
	about := post(`{"prompt":"Who owns this?","kind":"ask","observation_id":"` + obs.String() + `","agent":{"kind":"mcp","id":"` + connected.String() + `"}}`)
	wantStatus(t, about, http.StatusAccepted)
	aboutStarted := decode[startedBody](t, about)
	if aboutStarted.Delivery != "waits_for_agent" {
		t.Errorf("an ask about an observation = %+v", aboutStarted)
	}
	if got := w.text(t, `SELECT concat_ws('|', c.visibility, coalesce(c.responder_id::text, '-'), coalesce(r.observation_id::text, '-')) FROM runs r JOIN conversations c ON c.id = r.conversation_id WHERE r.id = $1`, id(t, aboutStarted.Request.ID)); got != "private|"+connected.String()+"|-" {
		t.Errorf("the chat of an ask about an observation = %q, want private with the agent as responder and no observation opened", got)
	}
	if n := w.count(t, `SELECT count(*) FROM conversations WHERE visibility = 'shared' AND responder_id IS NOT NULL`); n != 0 {
		t.Errorf("%d shared chats have a responder", n)
	}
}
