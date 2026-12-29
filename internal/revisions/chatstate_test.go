package revisions

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) chatIn(p auth.Principal) string {
	w.t.Helper()
	return w.want(p, http.MethodPost, "/chats", map[string]any{"subject": map[string]any{"kind": "home"}}, http.StatusCreated)["id"].(string)
}

func (w *world) listed(p auth.Principal, query string) map[string]map[string]any {
	w.t.Helper()
	out := map[string]map[string]any{}
	for _, c := range w.want(p, http.MethodGet, "/chats"+query, nil, http.StatusOK)["chats"].([]any) {
		chat := c.(map[string]any)
		out[chat["id"].(string)] = chat
	}
	return out
}

func TestAPrivateChatsStateIsItsOwnersToPinArchiveReadAndMute(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleViewer), w.user("Grace", auth.RoleViewer), w.superuser("Root")
	chat := w.chatIn(ada)
	path := "/chats/" + chat + "/state"

	for name, body := range map[string]any{"nothing": map[string]any{}, "an unknown field": map[string]any{"starred": true}, "a number": map[string]any{"pinned": 1}} {
		if code, got := w.do(ada, http.MethodPut, path, body); code != http.StatusBadRequest || got["code"] != "invalid_request" {
			t.Errorf("%s = %d %v", name, code, got)
		}
	}
	if code, _ := w.do(ada, http.MethodPut, "/chats/x/state", map[string]any{"pinned": true}); code != http.StatusBadRequest {
		t.Errorf("a bad id = %d", code)
	}

	state := w.want(ada, http.MethodPut, path, map[string]any{"pinned": true, "read": true, "muted": true}, http.StatusOK)
	if state["id"] != chat || state["pinned_at"] == nil || state["read_at"] == nil || state["muted"] != true || state["archived_at"] != nil {
		t.Errorf("state = %v", state)
	}
	if got := w.listed(ada, "?pinned=true"); got[chat] == nil || got[chat]["pinned_at"] == nil {
		t.Errorf("pinned chats = %v", got)
	}
	again := w.want(ada, http.MethodPut, path, map[string]any{"pinned": true}, http.StatusOK)
	if again["pinned_at"] != state["pinned_at"] || again["read_at"] != state["read_at"] || again["muted"] != true {
		t.Errorf("pinning twice moved the state: %v then %v", state, again)
	}
	cleared := w.want(ada, http.MethodPut, path, map[string]any{"pinned": false, "read": false, "muted": false}, http.StatusOK)
	if cleared["pinned_at"] != nil || cleared["read_at"] != nil || cleared["muted"] != false {
		t.Errorf("cleared state = %v", cleared)
	}
	if got := w.listed(ada, "?pinned=true"); len(got) != 0 {
		t.Errorf("pinned chats after the unpin = %v", got)
	}
	w.want(ada, http.MethodPut, path, map[string]any{"muted": false}, http.StatusOK)

	archived := w.want(ada, http.MethodPut, path, map[string]any{"archived": true}, http.StatusOK)
	if archived["archived_at"] == nil {
		t.Errorf("archived state = %v", archived)
	}
	if got := w.listed(ada, ""); got[chat] != nil {
		t.Errorf("an archived chat is listed: %v", got)
	}
	if got := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any); got["archived"] != true {
		t.Errorf("the owner reads the archived chat as %v", got)
	}
	w.want(ada, http.MethodPut, path, map[string]any{"archived": true}, http.StatusOK)
	restored := w.want(ada, http.MethodPut, path, map[string]any{"archived": false}, http.StatusOK)
	if restored["archived_at"] != nil {
		t.Errorf("restored state = %v", restored)
	}
	if got := w.listed(ada, ""); got[chat] == nil {
		t.Errorf("a restored chat is not listed: %v", got)
	}
	w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)

	w.want(grace, http.MethodPut, path, map[string]any{"pinned": true}, http.StatusNotFound)
	if got := w.want(root, http.MethodPut, path, map[string]any{"pinned": true}, http.StatusForbidden); got["code"] != CodeChatReadOnly {
		t.Errorf("an Admin changing another's chat = %v", got)
	}
	w.want(ada, http.MethodPut, "/chats/"+uuid.NewString()+"/state", map[string]any{"pinned": true}, http.StatusNotFound)
	if got := w.listed(ada, "?pinned=true"); len(got) != 0 {
		t.Errorf("another user's refused pin reached the chat: %v", got)
	}
}

func TestASharedChatsStateIsEachReadersOwn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, vic, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.user("Vic", auth.RoleViewer), w.superuser("Root")
	checkout := w.dashboard("Checkout", pgtype.UUID{})
	shared := w.sharedChat(checkout, ada, grace)
	path := "/chats/" + shared + "/state"

	state := w.want(grace, http.MethodPut, path, map[string]any{"pinned": true, "muted": true, "read": true}, http.StatusOK)
	if state["pinned_at"] == nil || state["muted"] != true || state["read_at"] == nil {
		t.Errorf("state = %v", state)
	}
	if got := w.listed(grace, "?pinned=true"); got[shared] == nil {
		t.Errorf("Grace's pinned chats = %v", got)
	}
	if got := w.listed(ada, ""); got[shared] == nil || got[shared]["pinned_at"] != nil {
		t.Errorf("Ada sees Grace's pin: %v", got[shared])
	}

	w.want(grace, http.MethodPut, path, map[string]any{"archived": true}, http.StatusOK)
	if got := w.listed(grace, ""); got[shared] != nil {
		t.Errorf("Grace lists a chat she archived: %v", got)
	}
	if got := w.listed(ada, ""); got[shared] == nil {
		t.Errorf("Ada lost a chat Grace archived: %v", got)
	}
	if restored := w.want(grace, http.MethodPut, path, map[string]any{"archived": false}, http.StatusOK); restored["archived_at"] != nil {
		t.Errorf("restored = %v", restored)
	}
	if got := w.listed(grace, ""); got[shared] == nil {
		t.Errorf("Grace does not list the chat she restored: %v", got)
	}

	w.want(vic, http.MethodPut, path, map[string]any{"pinned": true}, http.StatusNotFound)
	w.want(root, http.MethodPut, path, map[string]any{"pinned": true}, http.StatusNotFound)
}

func TestASharedAgentChatsStateIsForWhoeverMayViewTheAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, vic := w.user("Ada", auth.RoleEditor), w.user("Vic", auth.RoleViewer)
	shared := w.sharedAgentChat(w.customAgent(ada, "Watcher"), ada)
	if err := w.exec(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ($1, $2, 'message', 'user', $3, 'Vic', 'Me too')`, testWorkspace, shared, vic.ID); err != nil {
		t.Fatal(err)
	}
	path := "/chats/" + shared + "/state"
	w.want(ada, http.MethodPut, path, map[string]any{"pinned": true}, http.StatusOK)
	w.want(vic, http.MethodPut, path, map[string]any{"pinned": true}, http.StatusNotFound)
}

func TestTheArchivedFilterListsOnlyWhatTheCallerArchivedAndUnarchivingMovesItBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	open, archived, gracesOpen, gracesArchived := w.chatIn(ada), w.chatIn(ada), w.chatIn(grace), w.chatIn(grace)
	shared := w.sharedChat(w.dashboard("Checkout", pgtype.UUID{}), ada, grace)
	w.want(ada, http.MethodPut, "/chats/"+archived+"/state", map[string]any{"archived": true}, http.StatusOK)
	w.want(grace, http.MethodPut, "/chats/"+gracesArchived+"/state", map[string]any{"archived": true}, http.StatusOK)
	w.want(grace, http.MethodPut, "/chats/"+shared+"/state", map[string]any{"archived": true}, http.StatusOK)

	only := func(p auth.Principal, query string, want ...string) {
		t.Helper()
		page := w.want(p, http.MethodGet, "/chats"+query, nil, http.StatusOK)
		got := map[string]bool{}
		for _, c := range page["chats"].([]any) {
			got[c.(map[string]any)["id"].(string)] = true
		}
		if len(got) != len(want) || page["total_count"] != float64(len(want)) {
			t.Errorf("%s %s = %v, total %v, want %v", p.Name, query, got, page["total_count"], want)
			return
		}
		for _, id := range want {
			if !got[id] {
				t.Errorf("%s %s = %v, want %v", p.Name, query, got, want)
			}
		}
	}
	only(ada, "?archived=true", archived)
	only(ada, "?archived=false", open, shared)
	only(ada, "", open, shared)
	only(grace, "?archived=true", gracesArchived, shared)
	only(grace, "?archived=true&visibility=private", gracesArchived)
	only(grace, "", gracesOpen)
	only(root, "?archived=true")
	only(root, "?archived=true&scope=all", archived, gracesArchived)
	only(root, "?scope=all", open, gracesOpen)
	if code, got := w.do(ada, http.MethodGet, "/chats?archived=yes", nil); code != http.StatusBadRequest || got["code"] != "invalid_request" {
		t.Errorf("archived=yes = %d %v", code, got)
	}

	w.want(ada, http.MethodPut, "/chats/"+archived+"/state", map[string]any{"archived": false}, http.StatusOK)
	only(ada, "?archived=true")
	only(ada, "", open, archived, shared)
	w.want(grace, http.MethodPut, "/chats/"+shared+"/state", map[string]any{"archived": false}, http.StatusOK)
	only(grace, "?archived=true", gracesArchived)
}

func TestReadingAnAgentChatMarksItsAutomatedRunsReadForThatPersonOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleViewer), w.user("Grace", auth.RoleViewer)
	const ws = `'00000000-0000-0000-0000-000000000001'`
	scan := func(out any, query string, args ...any) {
		t.Helper()
		if err := w.d.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(out); err != nil {
			t.Fatal(err)
		}
	}
	var agent, feed, chat string
	scan(&agent, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+ws+`, 'Watcher', 'user', $1, 'Look.', 1, 'custom') RETURNING id::text`, ada.ID)
	scan(&feed, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility) VALUES (`+ws+`, 'agent', $1, 'shared') RETURNING id::text`, agent)
	scan(&chat, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id) VALUES (`+ws+`, 'agent', $1, 'private', 'user', $2) RETURNING id::text`, agent, ada.ID)
	marks := func(p auth.Principal) (n int) {
		t.Helper()
		scan(&n, `SELECT count(*) FROM user_bookmarks WHERE user_id = $1 AND kind = 'read' AND conversation_id IN ($2, $3)`, p.ID, feed, chat)
		return n
	}

	w.want(ada, http.MethodPut, "/chats/"+chat+"/state", map[string]any{"read": true}, http.StatusOK)
	if marks(ada) != 2 || marks(grace) != 0 {
		t.Errorf("read marks = %d for Ada and %d for Grace, want the chat and its runs for Ada only", marks(ada), marks(grace))
	}
	w.want(ada, http.MethodPut, "/chats/"+chat+"/state", map[string]any{"read": false}, http.StatusOK)
	if marks(ada) != 0 {
		t.Errorf("%d read marks are left after marking the chat unread", marks(ada))
	}
}
