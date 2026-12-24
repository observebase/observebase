package tools_test

import (
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestListThreadsTakesTheSharedChatOfASubjectInPlaceOfItsTarget(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	carl := w.user("carl", auth.RoleCommenter)
	target := "dashboard:" + w.dashboard(w.editor, w.general, "Shop")
	created := w.ok(carl, "open_thread", map[string]any{"target": target, "body": "Why is this flat?", "panel_id": "note"})
	cid, _ := created.body["comment"].(map[string]any)["id"].(string)
	chat := w.uuid(`SELECT m.conversation_id FROM messages m WHERE m.id = $1`, cid).String()

	byChat, byTarget := w.ok(w.viewer, "list_threads", map[string]any{"chat_id": chat}), w.ok(w.viewer, "list_threads", map[string]any{"target": target})
	wantIn(t, byChat, cid, "Why is this flat?", `"target":"`+target+`"`)
	if byChat.raw != byTarget.raw {
		t.Errorf("by chat = %s, by target = %s", byChat.raw, byTarget.raw)
	}
	wantCode(t, w.call(w.viewer, "list_threads", map[string]any{"chat_id": chat, "target": target}), "invalid_request")
	wantCode(t, w.call(w.viewer, "list_threads", map[string]any{"chat_id": "0190a5c0-0000-7000-8000-0000000000f2"}), "not_found")

	home := w.uuid(`INSERT INTO conversations (workspace_id, subject_kind, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'shared') RETURNING id`).String()
	wantCode(t, w.call(w.viewer, "list_threads", map[string]any{"chat_id": home}), "invalid_request")
}
