package conversations_test

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) parkedInCustomAgentChat(t *testing.T, owner auth.Principal) parked {
	t.Helper()
	observation := w.observation(t, owner, w.general, "Triage")
	agent := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, observation_id, kind) VALUES (`+workspaceLiteral+`, 'Triage', 'user', $1, 1, 'a2a', 'https://a.example', 'https://a.example/a2a', $2, 'a2a') RETURNING id`, owner.ID, observation)
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES (`+workspaceLiteral+`, 'agent', $1, 'shared', $1) RETURNING id`, agent)
	wake := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'wake', 'agent', $2, 'Triage', 'Run now by Ada') RETURNING id`, chat, agent)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, 'agent', $3, 'Triage', 'Which region?')`, chat, wake, agent)
	run := w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, attempt, claim_epoch)
		VALUES (`+workspaceLiteral+`, $1, $2, $2, 'ask', 'ask', 'user', $3, 'Ada', 'user', 'input_required', $4, 1, 1) RETURNING id`, chat, wake, owner.ID, agent)
	return parked{chat: chat, thread: wake, run: run, agent: agent, path: messagesOf(chat.String())}
}

func TestACustomAgentsChatCarriesTheQuestionItsA2AAgentWaitsOnOnlyForWhoMayAnswerItAndOnlyWhileItWaits(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Grace", auth.RoleEditor)
	w.user(t, "Root", auth.RoleAdmin)
	w.openToA2A(t, ada)
	waiting := w.parkedInCustomAgentChat(t, ada)
	questionOf := func(as string) string {
		t.Helper()
		got := decode[chatMessagesBody](t, w.api.do(t, as, http.MethodGet, waiting.path, ""))
		for _, m := range got.Messages {
			if m.ID != waiting.thread.String() {
				continue
			}
			if m.Thread == nil || m.Thread.Question == nil {
				return "-"
			}
			q := m.Thread.Question
			return q.Agent.Kind + "|" + q.Agent.Name + "|" + q.Text
		}
		return "no such message"
	}

	if got, want := questionOf("Ada"), "a2a|Triage|Which region?"; got != want {
		t.Errorf("the question a user who may run the agent reads = %q, want %q", got, want)
	}
	for _, as := range []string{"Grace", "Root"} {
		if got := questionOf(as); got != "-" {
			t.Errorf("the question %s reads, who may not run the agent = %q, want none", as, got)
		}
	}

	w.postTo(t, "Ada", w.ownAgentChat(t, "Ada", waiting.agent), `{"body":"eu-west","thread_id":"`+waiting.thread.String()+`"}`, http.StatusCreated)
	if got := questionOf("Ada"); got != "-" {
		t.Errorf("the question after the answer = %q, want none", got)
	}
}
