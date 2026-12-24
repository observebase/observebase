package tools_test

import "testing"

func TestReadThreadPagesOneThreadOldestFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	board := w.dashboard(w.editor, w.general, "Shop")
	opened := w.ok(w.editor, "open_thread", map[string]any{"target": "dashboard:" + board, "body": "looks off"})
	comment, _ := opened.body["comment"].(map[string]any)
	root, _ := comment["id"].(string)
	w.ok(w.editor, "open_thread", map[string]any{"target": "dashboard:" + board, "body": "another thread"})
	reply := w.ok(w.editor, "post_message", map[string]any{"thread_id": root, "body": "agreed"})

	read := w.ok(w.viewer, "read_thread", map[string]any{"thread_id": root})
	comments, _ := read.body["comments"].([]any)
	if len(comments) != 2 || read.body["next_cursor"] != nil || read.str("target") != "dashboard:"+board {
		t.Fatalf("read_thread = %s", read.raw)
	}
	wantIn(t, read, "looks off")
	wantIn(t, read, "agreed")

	first := w.ok(w.viewer, "read_thread", map[string]any{"thread_id": reply.str("message_id"), "limit": 1})
	cursor := first.str("next_cursor")
	if cursor == "" {
		t.Fatalf("read_thread limit 1 = %s", first.raw)
	}
	wantIn(t, first, "looks off")
	second := w.ok(w.viewer, "read_thread", map[string]any{"thread_id": root, "limit": 1, "cursor": cursor})
	wantIn(t, second, "agreed")
	if second.body["next_cursor"] != nil {
		t.Errorf("the last page = %s", second.raw)
	}

	wantCode(t, w.call(w.viewer, "read_thread", map[string]any{"thread_id": board}), "not_found")
	wantCode(t, w.call(w.viewer, "read_thread", map[string]any{"thread_id": "x"}), "invalid_request")
	wantCode(t, w.call(w.viewer, "read_thread", map[string]any{"thread_id": root, "limit": 0}), "invalid_request")
}
