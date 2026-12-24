package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestCommentToolsKeepAThreadOnADashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	carl := w.user("carl", auth.RoleCommenter)
	id := w.dashboard(w.editor, w.general, "Shop")
	target := "dashboard:" + id

	wantCode(t, w.call(w.viewer, "open_thread", map[string]any{"target": target, "body": "hi"}), "forbidden_role")
	wantCode(t, w.call(carl, "open_thread", map[string]any{"target": id, "body": "hi"}), "invalid_request")
	wantCode(t, w.call(carl, "open_thread", map[string]any{"target": "dashboard:" + unknownID, "body": "hi"}), "not_found")
	created := w.ok(carl, "open_thread", map[string]any{"target": target, "body": "Why is this flat? @eve", "panel_id": "note"})
	cid, _ := created.body["comment"].(map[string]any)["id"].(string)
	if cid == "" {
		t.Fatalf("open_thread = %s", created.raw)
	}
	listed := w.ok(w.viewer, "list_threads", map[string]any{"target": target})
	wantIn(t, listed, cid, "Why is this flat?")
	reply := w.ok(w.editor, "post_message", map[string]any{"thread_id": cid, "body": "Deploy at 10"})
	wantCode(t, w.call(w.editor, "edit_comment", map[string]any{"comment_id": cid, "body": "not mine"}), "not_author")
	w.ok(carl, "edit_comment", map[string]any{"comment_id": cid, "body": "Why is this flat now?"})
	w.ok(carl, "resolve_thread", map[string]any{"comment_id": cid})
	resolved := w.ok(w.viewer, "list_threads", map[string]any{"target": target, "status": "resolved"})
	wantIn(t, resolved, cid, `"body":"Deploy at 10"`)
	_ = reply
	w.ok(carl, "reopen_thread", map[string]any{"comment_id": cid})
	users := w.ok(carl, "list_mentionable_users", map[string]any{"target": target, "query": "ev"})
	wantIn(t, users, "eve")

	var items []any
	eventually(t, "the reply in the inbox", func() bool {
		items = w.ok(carl, "list_inbox", nil).list("items")
		return len(items) > 0
	})
	item := items[0].(map[string]any)
	if item["chat_id"] == nil || item["thread_id"] != item["target"].(map[string]any)["id"] {
		t.Errorf("a reply item names its chat and thread = %v %v, want a chat and the thread it replies in", item["chat_id"], item["thread_id"])
	}
	seq := item["seq"]
	done := w.ok(carl, "set_inbox_item_done", map[string]any{"seq": seq})
	if done.body["done"] != true {
		t.Errorf("set_inbox_item_done = %s", done.raw)
	}
	asked := w.call(carl, "open_thread", map[string]any{"target": target, "body": "agent, look", "to": "agent"})
	if asked.IsError && asked.code() != "agent_unavailable" {
		t.Errorf("an ask to the agent = %s", asked.raw)
	}
}

func TestUserStateToolsPinHomeAndSaveSearches(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.dashboard(w.editor, w.general, "Shop")

	w.ok(w.viewer, "pin_dashboard", map[string]any{"dashboard_id": id})
	pinned := w.ok(w.viewer, "list_pinned_dashboards", nil)
	wantIn(t, pinned, id, `"folder_title":"General"`)
	w.ok(w.viewer, "unpin_dashboard", map[string]any{"dashboard_id": id})
	if o := w.ok(w.viewer, "list_pinned_dashboards", nil); len(o.list("dashboards")) != 0 {
		t.Errorf("after unpin = %s", o.raw)
	}

	set := w.ok(w.viewer, "set_home_dashboard", map[string]any{"dashboard_id": id})
	if set.str("status") != "ok" {
		t.Errorf("set_home_dashboard = %s", set.raw)
	}
	wantIn(t, w.ok(w.viewer, "get_home_dashboard", nil), id)
	if o := w.ok(w.viewer, "clear_home_dashboard", nil); o.str("status") != "none" {
		t.Errorf("clear_home_dashboard = %s", o.raw)
	}

	saved := w.ok(w.viewer, "save_search", map[string]any{"kind": "metrics", "title": "Up", "datasource": "prom", "query": "vector(1)"})
	sid := saved.str("id")
	if !strings.HasPrefix(saved.str("url"), "https://observebase.example.com/explore/metrics/prom?") {
		t.Errorf("save_search = %s", saved.raw)
	}
	wantCode(t, w.call(w.viewer, "save_search", map[string]any{"kind": "metrics", "title": "Up", "datasource": "nope", "query": "x"}), "invalid_request")
	if o := w.ok(w.viewer, "list_saved_searches", map[string]any{"kind": "metrics"}); len(o.list("saved_searches")) != 1 {
		t.Errorf("list_saved_searches = %s", o.raw)
	} else {
		wantTotalCount(t, o, 1)
	}
	w.ok(w.viewer, "update_saved_search", map[string]any{"id": sid, "query": "vector(2)"})
	wantCode(t, w.call(w.editor, "update_saved_search", map[string]any{"id": sid, "query": "vector(3)"}), "not_found")
	if q := w.text(`SELECT query FROM saved_searches WHERE id = $1`, sid); q != "vector(2)" {
		t.Errorf("stored query = %q", q)
	}
}

func TestReadToolsFindWhatTheCallerMaySee(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.dashboard(w.editor, w.general, "Shop")
	w.dashboard(w.editor, w.privateFolder(w.editor), "Shop secret")

	found := w.ok(w.viewer, "search_workspace", map[string]any{"q": "Shop"})
	if results := found.list("results"); len(results) != 1 || results[0].(map[string]any)["id"] != id {
		t.Errorf("search_workspace = %s", found.raw)
	}
	wantCode(t, w.call(w.viewer, "search_workspace", map[string]any{"q": ""}), "invalid_request")

	eventually(t, "the dashboard.created event", func() bool {
		return strings.Contains(w.ok(w.viewer, "list_activity", map[string]any{"dashboard_id": id}).raw, `"type":"dashboard.created"`)
	})
	if o := w.ok(w.viewer, "list_activity", nil); strings.Contains(o.raw, "Shop secret") {
		t.Errorf("list_activity shows a hidden dashboard: %s", o.raw)
	}
	wantIn(t, w.ok(w.viewer, "list_dashboard_viewers", map[string]any{"dashboard_id": id}), `"viewers":[]`)

	asked := w.ok(w.viewer, "request_comment_access", map[string]any{"object_kind": "dashboard", "object_id": id, "note": "please"})
	wantIn(t, asked, `"title":"Shop"`, `"name":"vic"`)
	wantCode(t, w.call(w.viewer, "request_comment_access", map[string]any{"object_kind": "dashboard", "object_id": unknownID}), "not_found")
	requests := w.ok(w.admin, "list_access_requests", nil)
	wantIn(t, requests, asked.str("id"))
	if o := w.ok(w.editor, "list_access_requests", nil); len(o.list("items")) != 0 {
		t.Errorf("an editor of no folder sees requests: %s", o.raw)
	}

	note := w.ok(w.editor, "create_annotation", map[string]any{"text": "deploy", "dashboard_id": id, "time_from": "2026-12-04T00:00:00Z", "tags": []string{"deploy"}})
	listed := w.ok(w.viewer, "list_annotations", map[string]any{"dashboard_id": id, "from": "2026-12-03T00:00:00Z", "to": "2026-12-05T00:00:00Z"})
	wantIn(t, listed, note.str("id"))
	w.ok(w.editor, "update_annotation", map[string]any{"id": note.str("id"), "text": "deploy v2"})
	wantCode(t, w.call(w.viewer, "update_annotation", map[string]any{"id": note.str("id"), "text": "x"}), "not_creator")
}

func TestFolderToolsCreateListAndRename(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	team := w.folder(w.editor, "Team")
	listed := w.ok(w.viewer, "list_folders", nil)
	wantIn(t, listed, `"title":"Team"`, `"kind":"general"`)
	if strings.Contains(listed.raw, w.privateFolder(w.editor).String()) {
		t.Errorf("list_folders shows another user's folder: %s", listed.raw)
	}
	w.ok(w.editor, "rename_folder", map[string]any{"folder_id": team.String(), "title": "Team 2"})
	if title := w.text(`SELECT title FROM folders WHERE id = $1`, team); title != "Team 2" {
		t.Errorf("title = %q", title)
	}
	wantCode(t, w.call(w.viewer, "rename_folder", map[string]any{"folder_id": w.general.String(), "title": "x"}), "forbidden_role")
	wantCode(t, w.call(w.viewer, "create_folder", map[string]any{"title": "Mine"}), "forbidden_role")
	wantCode(t, w.call(w.editor, "rename_folder", map[string]any{"folder_id": unknownID, "title": "x"}), "not_found")
	wantCode(t, w.call(w.editor, "create_folder", map[string]any{"title": " "}), "invalid_request")
}
