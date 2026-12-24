package conversations_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestADeletedSubjectTakesItsSharedConversationAndKeepsPrivateChats(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	proposal := w.proposal(t, ed, board)
	obs := w.observation(t, ed, w.general, "Cold cache")
	other := w.dashboard(t, ed, w.general, "Payments")

	discussed := func(target string) (conversation, root pgtype.UUID) {
		root = id(t, w.open(t, "ed", `{"target":"`+target+`","body":"Look"}`).Message.ID)
		w.reply(t, "ed", root.String(), `{"body":"Looking"}`)
		w.exec(t, `INSERT INTO message_reactions (workspace_id, message_id, actor_kind, actor_id, actor_name, emoji) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'ed', '👀')`, root, ed.ID)
		conversation = w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root)
		w.exec(t, `INSERT INTO user_bookmarks (workspace_id, user_id, kind, message_id, conversation_id) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'read', $2, NULL), ('00000000-0000-0000-0000-000000000001', $1, 'read', NULL, $3) ON CONFLICT DO NOTHING`, ed.ID, root, conversation)
		return conversation, root
	}
	onBoard, _ := discussed("dashboard:" + board.String())
	onProposal, _ := discussed("proposal:" + proposal.String())
	onObs, _ := discussed("observation:" + obs.String())
	kept, _ := discussed("dashboard:" + other.String())
	note := w.annotation(t, ed, other)
	_, noteRoot := discussed("annotation:" + note.String())
	private := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility, owner_kind, owner_id) VALUES ('00000000-0000-0000-0000-000000000001', 'observation', $1, 'private', 'user', $2) RETURNING id`, obs, ed.ID)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'ed', 'Why?')`, private, ed.ID)

	if err := w.dash.Delete(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}
	if err := w.obs.Delete(ctxAs(t, ed), ed, obs); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM conversations WHERE id = ANY($1::uuid[])`, []pgtype.UUID{onBoard, onProposal, onObs}); n != 3 {
		t.Errorf("the trash kept %d of the 3 shared conversations", n)
	}
	if err := w.dash.Purge(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}
	if err := w.obs.Purge(ctxAs(t, ed), ed, obs); err != nil {
		t.Fatal(err)
	}
	if err := w.ann.Delete(ctxAs(t, ed), ed, note); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM user_bookmarks WHERE $1 IN (message_id, conversation_id)`, noteRoot); n != 0 {
		t.Errorf("the deleted annotation's read mark = %d, want 0", n)
	}

	gone := []pgtype.UUID{onBoard, onProposal, onObs}
	for _, q := range []string{
		`SELECT count(*) FROM conversations WHERE id = ANY($1::uuid[])`,
		`SELECT count(*) FROM messages WHERE conversation_id = ANY($1::uuid[])`,
		`SELECT count(*) FROM messages WHERE thread_id IS NULL AND conversation_id = ANY($1::uuid[])`,
		`SELECT count(*) FROM user_bookmarks WHERE message_id = ANY($1::uuid[]) OR conversation_id = ANY($1::uuid[])`,
	} {
		if n := w.count(t, q, gone); n != 0 {
			t.Errorf("%s = %d, want 0", q, n)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM user_bookmarks WHERE kind = 'read' AND user_id = $1`, ed.ID); n != 2 {
		t.Errorf("read marks left = %d, want the kept discussion's 2: %s", n, w.text(t, `SELECT string_agg(coalesce(message_id, conversation_id)::text, ', ') FROM user_bookmarks WHERE kind = 'read'`))
	}
	if n := w.count(t, `SELECT count(*) FROM message_reactions`); n != 1 {
		t.Errorf("reactions left = %d, want the kept discussion's 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE conversation_id = $1`, kept); n != 2 {
		t.Errorf("the other dashboard's discussion = %d messages, want 2", n)
	}
	if n := w.count(t, `SELECT count(*) FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.id = $1 AND c.observation_id IS NULL`, private); n != 1 {
		t.Errorf("the private chat about the observation = %d messages, want 1", n)
	}
}

func TestADeletedCustomAgentKeepsItsWakesRunRepliesAndReadMarksAndUnlinksPrivateChats(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	const ws = `'00000000-0000-0000-0000-000000000001'`
	agent := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+ws+`, 'Watcher', 'user', $1, 'x', 1, 'custom') RETURNING id`, ed.ID)
	shared := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES (`+ws+`, 'agent', $1, 'shared', $1) RETURNING id`, agent)
	private := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id) VALUES (`+ws+`, 'agent', $1, 'private', 'user', $2) RETURNING id`, agent, ed.ID)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES (`+ws+`, $1, 'user', $2, 'ed', 'Why?')`, private, ed.ID)
	wake := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+ws+`, $1, 'wake', 'agent', $2, 'Watcher', 'Woken by its schedule trigger') RETURNING id`, shared, agent)
	run := w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, kind, intent, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES (`+ws+`, $1, $2, 'ask', 'ask', $3, 'agent', $3, 'Watcher', 'agent') RETURNING id`, shared, wake, agent)
	reply := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, reply_to_id, run_id, kind, author_kind, author_id, author_name, body) VALUES (`+ws+`, $1, $2, $2, $3, 'run', 'agent', $4, 'Watcher', 'The run finished.') RETURNING id`, shared, wake, run, agent)
	w.exec(t, `INSERT INTO message_reactions (workspace_id, message_id, actor_kind, actor_id, actor_name, emoji) VALUES (`+ws+`, $1, 'user', $2, 'ed', '👀')`, reply, ed.ID)
	w.exec(t, `INSERT INTO user_bookmarks (workspace_id, user_id, kind, message_id, conversation_id) VALUES (`+ws+`, $1, 'read', $2, NULL), (`+ws+`, $1, 'read', NULL, $3)`, ed.ID, reply, shared)

	w.deleteAgent(t, agent)

	for _, c := range []struct {
		query string
		want  int
	}{
		{`SELECT count(*) FROM conversations WHERE id = $1 AND agent_id IS NOT NULL`, 1},
		{`SELECT count(*) FROM messages WHERE conversation_id = $1`, 2},
		{`SELECT count(*) FROM runs WHERE conversation_id = $1`, 1},
		{`SELECT count(*) FROM user_bookmarks WHERE $1 IN (message_id, conversation_id)`, 1},
	} {
		if n := w.count(t, c.query, shared); n != c.want {
			t.Errorf("%s = %d, want %d", c.query, n, c.want)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM message_reactions`); n != 1 {
		t.Errorf("reactions left = %d, want 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM user_bookmarks WHERE user_id = $1 AND message_id = $2`, ed.ID, reply); n != 1 {
		t.Errorf("read marks on the reply = %d, want 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.id = $1 AND c.agent_id IS NULL`, private); n != 1 {
		t.Errorf("the private chat about the agent = %d messages with the agent unlinked, want 1", n)
	}
}
