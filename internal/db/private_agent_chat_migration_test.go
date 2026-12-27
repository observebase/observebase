package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestOlderPrivateChatsWithOneAgentBecomeHomeChatsAndKeepTheirMessages(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	body, err := os.ReadFile("migrations/00038_one_private_chat_per_agent.sql")
	if err != nil {
		t.Fatal(err)
	}
	const ada, bo = "0190a5c0-0000-7000-8000-00000000000a", "0190a5c0-0000-7000-8000-00000000000b"
	d.Exec(t, `DROP INDEX conversations_private_agent_key`)
	d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES ($1, 'Watcher', 'user', $2, 'x', 1, 'custom')`, workspace.DefaultID, ada)
	d.Exec(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id, title, last_message_at)
		SELECT $1, 'agent', a.id, c.visibility, c.owner_kind, c.owner_id::uuid, c.title, c.last_message_at::timestamptz
		FROM agents a, (VALUES
			('private', 'user', $2, 'older', '2026-01-01'),
			('private', 'user', $2, 'newer', '2026-01-02'),
			('private', 'user', $3, 'of another person', '2026-01-01'),
			('shared', NULL, NULL, 'the shared one', '2026-01-03')) AS c(visibility, owner_kind, owner_id, title, last_message_at)
		WHERE a.name = 'Watcher'`, workspace.DefaultID, ada, bo)
	d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) SELECT $1, id, 'message', 'user', $2, 'Ada', 'About ' || title FROM conversations`, workspace.DefaultID, ada)

	for _, statement := range strings.Split(strings.TrimPrefix(string(body), "-- +goose Up"), ";") {
		if strings.TrimSpace(statement) != "" {
			d.Exec(t, statement)
		}
	}

	var got string
	err = d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(concat_ws(' ', c.title, c.subject_kind, a.name, r.name, m.body), ', ' ORDER BY c.title)
		FROM conversations c LEFT JOIN agents a ON a.id = c.agent_id LEFT JOIN agents r ON r.id = c.responder_id JOIN messages m ON m.conversation_id = c.id`).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if want := "newer agent Watcher Watcher About newer, of another person agent Watcher Watcher About of another person, older home About older, the shared one agent Watcher About the shared one"; got != want {
		t.Errorf("chats = %s\nwant %s", got, want)
	}
}
