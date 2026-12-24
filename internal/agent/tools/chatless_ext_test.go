package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

const chatOwnership = `SELECT c.owner_kind || ':' || c.owner_id::text || ':' || c.subject_kind || ':' || c.visibility
FROM conversations c JOIN runs r ON r.conversation_id = c.id WHERE r.id = $1 AND c.id = $2`

func TestARunStartedWithoutAChatOpensAPrivateHomeChatOwnedByWhoRunsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)

	started := w.ok(w.editor, "start_run", map[string]any{"prompt": "why is checkout slow"})
	chat, run := started.str("chat_id"), started.str("id")
	if chat == "" {
		t.Fatalf("a run without a chat has none after it starts: %s", started.raw)
	}
	if got, want := w.text(chatOwnership, run, chat), "user:"+w.editor.ID+":home:private"; got != want {
		t.Errorf("the user's chat = %s, want %s", got, want)
	}

	account := w.text(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('runner', 'editor', '00000000-0000-0000-0000-000000000001') RETURNING id::text`)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: account, Name: "runner", Role: auth.RoleEditor}
	byKey := w.ok(key, "start_run", map[string]any{"prompt": "why is cart slow"})
	keyChat := byKey.str("chat_id")
	agent := w.text(`SELECT id::text FROM agents WHERE service_account_id = $1`, account)
	if got, want := w.text(chatOwnership, byKey.str("id"), keyChat), "agent:"+agent+":home:private"; got != want {
		t.Errorf("the service account's chat = %s, want %s", got, want)
	}

	mine := w.ok(w.editor, "list_chats", nil)
	wantTotalCount(t, mine, 1)
	wantIn(t, mine, chat)
	for name, other := range map[string]auth.Principal{"an admin": w.admin, "a viewer": w.viewer} {
		listed := w.ok(other, "list_chats", nil)
		wantTotalCount(t, listed, 0)
		if strings.Contains(listed.raw, chat) || strings.Contains(listed.raw, keyChat) {
			t.Errorf("%s sees a private chat: %s", name, listed.raw)
		}
	}
}
