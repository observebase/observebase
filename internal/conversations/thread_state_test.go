package conversations_test

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestResolvingAndReopeningAThreadWritesItsRootMessageOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "co", `{"target":"dashboard:`+board.String()+`","body":"Broken"}`)
	reply := w.reply(t, "ed", th.Thread.ID, `{"body":"Looking"}`)
	state := `SELECT concat_ws('|', resolved_at IS NOT NULL, resolved_by_kind, resolved_by_name, refs ? 'resolution') FROM messages WHERE id = $1`

	wantStatus(t, w.api.do(t, "co", "POST", "/api/v1/threads/"+th.Thread.ID+"/resolve", ""), http.StatusOK)
	if got := w.text(t, state, th.Message.ID); got != "t|user|co|f" {
		t.Errorf("the root after resolving = %q", got)
	}
	if got := w.text(t, state, reply.Message.ID); got != "f|f" {
		t.Errorf("a reply after resolving = %q, want it untouched", got)
	}
	if got := w.text(t, `SELECT CASE WHEN resolved_at IS NULL THEN 'open' ELSE 'resolved' END FROM messages WHERE id = $1`, th.Thread.ID); got != "resolved" {
		t.Errorf("status of the thread = %q", got)
	}

	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/reopen", ""), http.StatusOK)
	if got := w.text(t, state, th.Message.ID); got != "f|f" {
		t.Errorf("the root after reopening = %q", got)
	}
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/reopen", ""), http.StatusOK)
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.reopened'`); n != 1 {
		t.Errorf("reopening twice appended %d events", n)
	}
}

func TestAThreadsAgentIsKeptOnItsRootMessage(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@observer why is it slow?"}`)
	agent := `SELECT concat_ws('|', agent_id IS NOT NULL, agent_off) FROM messages WHERE id = $1`

	if got := w.text(t, agent, first.Message.ID); got != "t|f" {
		t.Errorf("the root after the mention = %q", got)
	}
	w.reply(t, "ed", first.Thread.ID, `{"to":"everyone","body":"I am on it"}`)
	if got := w.text(t, agent, first.Message.ID); got != "t|t" {
		t.Errorf("the root after a message to everyone = %q", got)
	}
	w.reply(t, "ed", first.Thread.ID, `{"to":"agent","body":"one more"}`)
	if got := w.text(t, agent, first.Message.ID); got != "t|f" {
		t.Errorf("the root after a message to the agent = %q", got)
	}
}

func TestDeletingAThreadLeavesNoMessageOfIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Mine"}`)
	other := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Kept"}`)

	wantStatus(t, w.api.do(t, "ed", "DELETE", "/api/v1/messages/"+th.Message.ID, ""), http.StatusNoContent)

	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1 OR thread_id = $1`, th.Message.ID); n != 0 {
		t.Errorf("messages left of the deleted thread = %d", n)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1`, other.Message.ID); n != 1 {
		t.Errorf("messages of the other thread = %d, want 1", n)
	}
}
