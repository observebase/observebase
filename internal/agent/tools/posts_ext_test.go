package tools_test

import "testing"

func TestPostMessagePostsATurnInAPrivateChatAndAThreadInASharedOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	started := w.ok(w.editor, "start_run", map[string]any{"prompt": "why is checkout slow", "new_chat": true})
	chat, _ := started.body["chat_id"].(string)

	posted := w.ok(w.editor, "post_message", map[string]any{"chat_id": chat, "body": "and payments?"})
	if posted.str("chat_id") != chat || posted.str("to") != "agent" || posted.body["run"] == nil || posted.body["thread_id"] != nil {
		t.Errorf("post_message in a private chat = %s", posted.raw)
	}
	wantCode(t, w.call(w.viewer, "post_message", map[string]any{"chat_id": chat, "body": "hi"}), "not_found")

	board := w.dashboard(w.editor, w.general, "Shop")
	opened := w.ok(w.editor, "open_thread", map[string]any{"target": "dashboard:" + board, "body": "looks off"})
	comment, _ := opened.body["comment"].(map[string]any)
	root, _ := comment["id"].(string)
	reply := w.ok(w.editor, "post_message", map[string]any{"thread_id": root, "body": "agreed"})
	if reply.str("thread_id") != root || reply.str("to") != "everyone" || reply.body["run"] != nil || reply.str("chat_id") == "" {
		t.Errorf("post_message in a thread = %s", reply.raw)
	}
	top := w.ok(w.editor, "post_message", map[string]any{"chat_id": reply.str("chat_id"), "body": "another thing"})
	if top.body["thread_id"] != nil || top.str("message_id") == "" {
		t.Errorf("post_message at a shared chat's top level = %s", top.raw)
	}

	for _, tc := range []struct {
		name  string
		input map[string]any
		says  string
	}{
		{"no chat or thread", map[string]any{"body": "hi"}, "chat_id or thread_id is required"},
		{"a chat id", map[string]any{"chat_id": "x", "body": "hi"}, "chat_id must be a UUID"},
		{"a thread id", map[string]any{"thread_id": "x", "body": "hi"}, "thread_id must be a UUID"},
		{"a kind in a shared chat", map[string]any{"thread_id": root, "body": "hi", "kind": "ask"}, "kind applies only to a private chat"},
		{"a block in a private chat", map[string]any{"chat_id": chat, "body": "hi", "block_id": board}, "block_id and reply_to_id apply only"},
		{"a kind that is not a turn", map[string]any{"chat_id": chat, "body": "hi", "kind": "build"}, "kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.call(w.editor, "post_message", tc.input)
			wantCode(t, o, "invalid_request")
			wantIn(t, o, tc.says)
		})
	}
}
