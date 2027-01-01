package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestExistingPrivateDashboardChatsCountAsStartedAtHome(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile("migrations/00047_chats_from_home.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, update, found := strings.Cut(string(body), "UPDATE conversations")
	if !found {
		t.Fatal("the migration no longer marks the existing chats")
	}
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id, title) VALUES
		($1, 'dashboard', 'private', 'user', gen_random_uuid(), 'about a dashboard'), ($1, 'home', 'private', 'user', gen_random_uuid(), 'home'), ($1, 'dashboard', 'shared', NULL, NULL, 'discussion')`, workspace.DefaultID)

	d.Exec(t, "UPDATE conversations"+update)

	var marked string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(title, ', ') FROM conversations WHERE was_home_chat`).Scan(&marked); err != nil {
		t.Fatal(err)
	}
	if marked != "about a dashboard" {
		t.Errorf("marked %s, want only the private dashboard chat", marked)
	}
}
