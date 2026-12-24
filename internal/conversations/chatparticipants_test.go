package conversations_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type participantsBody struct {
	Messages []struct {
		ID        string        `json:"id"`
		Reactions []reactionOut `json:"reactions"`
		Thread    *struct {
			Digest *struct {
				Participants []struct {
					Kind      string  `json:"kind"`
					ID        string  `json:"id"`
					Name      string  `json:"name"`
					AgentKind *string `json:"agent_kind"`
					Client    *string `json:"client"`
				} `json:"participants"`
			} `json:"digest"`
		} `json:"thread"`
	} `json:"messages"`
}

func (w *world) insertReply(t *testing.T, chat, root pgtype.UUID, kind, author, name string, second int) {
	t.Helper()
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body, created_at)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3, $4, $5, 'A reply', now() + make_interval(secs => $6))`, chat, root, kind, author, name, second)
}

func TestAChatMessageCarriesItsReactionsAndItsThreadsFirstFiveAuthors(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	grace := w.user(t, "grace", auth.RoleEditor)
	bob := w.user(t, "bob", auth.RoleEditor)
	cy := w.user(t, "cy", auth.RoleEditor)
	dee := w.user(t, "dee", auth.RoleEditor)
	w.superuser(t, "ad")
	turn := w.chatAsk(t, ed, nil, nil)
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, turn)
	triage := w.uuid(t, `SELECT gen_random_uuid()`)
	w.insertReply(t, chat, turn, "user", grace.ID, "grace", 1)
	w.insertReply(t, chat, turn, "user", bob.ID, "bob", 2)
	w.insertReply(t, chat, turn, "user", grace.ID, "grace", 3)
	w.insertReply(t, chat, turn, "agent", triage.String(), "Triage", 4)
	w.insertReply(t, chat, turn, "user", cy.ID, "cy", 5)
	w.insertReply(t, chat, turn, "user", dee.ID, "dee", 6)
	w.exec(t, `UPDATE messages SET last_reply_at = now(), digest = '{"v":1,"root":"Why did checkout fail?","run":{"id":"r","state":"succeeded","result_kind":"answer"}}' WHERE id = $1`, turn)
	later := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body, created_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'ed', 'Another question', now() + interval '1 minute') RETURNING id`, chat, ed.ID)
	w.react(t, "ed", "PUT", turn.String(), "👀")
	w.react(t, "ad", "PUT", turn.String(), "👀")
	w.react(t, "ad", "PUT", turn.String(), "✅")

	path := "/api/v1/chats/" + chat.String() + "/messages"
	read := decode[participantsBody](t, w.api.do(t, "ed", http.MethodGet, path, ""))
	byID := map[string]int{}
	for i, m := range read.Messages {
		byID[m.ID] = i
	}
	root := read.Messages[byID[turn.String()]]
	var names []string
	for _, p := range root.Thread.Digest.Participants {
		names = append(names, p.Kind+":"+p.Name)
	}
	if want := []string{"user:ed", "user:grace", "user:bob", "agent:Triage", "user:cy"}; !slices.Equal(names, want) {
		t.Errorf("participants = %v, want %v", names, want)
	}
	if got := summary(root.Reactions); got != "[👀 2* user:ed user:ad][✅ 1 user:ad]" {
		t.Errorf("reactions for ed = %s", got)
	}
	if got := summary(decode[participantsBody](t, w.api.do(t, "ad", http.MethodGet, path, "")).Messages[byID[turn.String()]].Reactions); got != "[👀 2* user:ed user:ad][✅ 1* user:ad]" {
		t.Errorf("reactions for the Admin = %s", got)
	}
	if other := read.Messages[byID[later.String()]]; other.Reactions == nil || len(other.Reactions) != 0 || other.Thread != nil {
		t.Errorf("a message nobody reacted to or answered = %+v", other)
	}
}
