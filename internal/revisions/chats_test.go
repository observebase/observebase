package revisions

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(20 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestAChatHoldsItsOwnersTurnsAndIsReadOnlyToAdmins(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithDatasourceCheck(func(_ context.Context, _ auth.Principal, uid string) bool { return uid != "secret" }))
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat := first["chat_id"].(string)
	second := w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": chat})
	if second["chat_id"] != chat || second["queue_position"] != 2.0 {
		t.Fatalf("second turn = %v", second)
	}

	list := w.want(ada, http.MethodGet, "/chats", nil, http.StatusOK)["chats"].([]any)
	if len(list) != 1 {
		t.Fatalf("chats = %v", list)
	}
	listed := list[0].(map[string]any)
	if listed["id"] != chat || listed["turns"] != 2.0 || listed["title"] != "Why is checkout slow?" || listed["read_only"] != false ||
		listed["last_turn"].(map[string]any)["prompt"] != "And payments?" {
		t.Errorf("listed chat = %v", listed)
	}
	if got := w.want(grace, http.MethodGet, "/chats", nil, http.StatusOK)["chats"].([]any); len(got) != 0 {
		t.Errorf("another user lists %v", got)
	}
	if got := w.want(root, http.MethodGet, "/chats?scope=all", nil, http.StatusOK)["chats"].([]any); len(got) != 1 {
		t.Errorf("an Admin lists %v", got)
	}
	detail := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)
	if turns := detail["turns"].([]any); len(turns) != 2 || turns[0].(map[string]any)["id"] != first["id"] {
		t.Errorf("chat turns = %v", turns)
	}
	w.want(grace, http.MethodGet, "/chats/"+chat, nil, http.StatusNotFound)
	if got := w.want(root, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any); got["read_only"] != true {
		t.Errorf("an Admin's view = %v", got)
	}
	if got := w.want(root, http.MethodPut, "/chats/"+chat+"/scope", map[string]any{}, http.StatusForbidden); got["code"] != CodeChatReadOnly {
		t.Errorf("an Admin sets scope = %v", got)
	}
	w.want(grace, http.MethodPut, "/chats/"+chat+"/scope", map[string]any{}, http.StatusNotFound)
	w.want(root, http.MethodPost, "/chats/"+chat+"/archive", nil, http.StatusForbidden)

	scope := w.want(ada, http.MethodPut, "/chats/"+chat+"/scope", map[string]any{
		"from": "now-6h", "to": "now", "time_zone": "Europe/Berlin", "services": []string{" cart ", "cart", "payments"}, "datasource_uids": []string{"prom"},
	}, http.StatusOK)["scope"].(map[string]any)
	if scope["from"] != "now-6h" || scope["time_zone"] != "Europe/Berlin" || len(scope["services"].([]any)) != 2 || len(scope["datasource_uids"].([]any)) != 1 {
		t.Errorf("scope = %v", scope)
	}
	third := w.start(ada, map[string]any{"prompt": "And search?", "chat_id": chat})
	if s := third["scope"].(map[string]any); s["from"] != "now-6h" || s["time_zone"] != "Europe/Berlin" || third["from"] == nil {
		t.Errorf("a turn does not take its chat's scope: %v", s)
	}
	for _, bad := range []map[string]any{
		{"from": "now-1h"},
		{"from": "now", "to": "now-1h"},
		{"time_zone": "Mars/Olympus"},
		{"datasource_uids": []string{"secret"}},
		{"services": []string{""}},
		{"as_of": "2026-01-01T00:00:00Z"},
	} {
		if code, body := w.do(ada, http.MethodPut, "/chats/"+chat+"/scope", bad); code != http.StatusBadRequest && code != http.StatusForbidden {
			t.Errorf("scope %v = %d %v", bad, code, body)
		}
	}

	for _, q := range []string{"?scope=all", "?scope=x", "?pinned=x", "?dashboard_id=x", "?observation_id=x", "?q=" + strings.Repeat("a", 300)} {
		code, _ := w.do(ada, http.MethodGet, "/chats"+q, nil)
		if code != http.StatusBadRequest && code != http.StatusForbidden {
			t.Errorf("GET /chats%s = %d", q, code)
		}
	}
	if got := w.want(ada, http.MethodGet, "/chats?q=inventory&pinned=false&limit=1", nil, http.StatusOK)["chats"].([]any); len(got) != 0 {
		t.Errorf("a search for an unasked word finds %v", got)
	}
	if got := w.want(ada, http.MethodGet, "/chats?q=checkout", nil, http.StatusOK)["chats"].([]any); len(got) != 1 {
		t.Errorf("a search for the title finds %v", got)
	}

	w.want(ada, http.MethodPost, "/chats/"+chat+"/archive", nil, http.StatusNoContent)
	if got := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any); got["archived"] != true || got["read_only"] != false {
		t.Errorf("the owner reads the archived chat as %v", got)
	}
	w.want(root, http.MethodGet, "/chats/"+chat, nil, http.StatusNotFound)
	w.want(ada, http.MethodPost, "/chats/"+chat+"/archive", nil, http.StatusNoContent)
	w.want(root, http.MethodPost, "/chats/"+chat+"/archive", nil, http.StatusNotFound)
	w.want(ada, http.MethodGet, "/chats/nope", nil, http.StatusBadRequest)
}

func TestAChatStartedFromASignalHomeKeepsItsSignalInTheScope(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Which pods log timeouts?", "signal": "logs"})["chat_id"].(string)
	scope := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any)["scope"].(map[string]any)
	if scope["signal"] != "logs" {
		t.Errorf("the chat's scope = %v", scope)
	}
	later := w.start(ada, map[string]any{"prompt": "And the retries?", "chat_id": chat, "signal": "traces"})
	if got := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any)["scope"].(map[string]any); got["signal"] != "logs" || later["chat_id"] != chat {
		t.Errorf("a later turn changed the chat's scope: %v", got)
	}
	plain := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "datasource_uids": []string{"prom"}})["chat_id"].(string)
	if got := w.want(ada, http.MethodGet, "/chats/"+plain, nil, http.StatusOK)["chat"].(map[string]any)["scope"].(map[string]any); got["signal"] != nil {
		t.Errorf("a chat from elsewhere has the signal %v", got["signal"])
	}
	set := w.want(ada, http.MethodPut, "/chats/"+plain+"/scope", map[string]any{"signal": "metrics"}, http.StatusOK)["scope"].(map[string]any)
	if set["signal"] != "metrics" {
		t.Errorf("a set scope = %v", set)
	}
	for _, bad := range []string{"", "audit", "LOGS"} {
		if code, body := w.do(ada, http.MethodPut, "/chats/"+plain+"/scope", map[string]any{"signal": bad}); code != http.StatusBadRequest {
			t.Errorf("signal %q = %d %v", bad, code, body)
		}
		if code, body := w.do(ada, http.MethodPost, "/runs", map[string]any{"prompt": "Anything", "signal": bad}); code != http.StatusBadRequest {
			t.Errorf("a request with the signal %q = %d %v", bad, code, body)
		}
	}
}

func TestTheChatListPagesByOffsetAndCountsWhatMatches(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	w.failWith(w.ask(ada, "alpha one"), FailureRunTimeout)
	for _, prompt := range []string{"alpha two", "alpha three", "beta"} {
		w.ask(ada, prompt)
	}
	w.start(grace, map[string]any{"prompt": "alpha grace"})

	first := w.want(ada, http.MethodGet, "/chats?limit=2", nil, http.StatusOK)
	if got := len(first["chats"].([]any)); got != 2 || first["total_count"] != 4.0 || first["next_cursor"] == nil {
		t.Fatalf("first page = %d chats, total %v, cursor %v", got, first["total_count"], first["next_cursor"])
	}
	second := w.want(ada, http.MethodGet, "/chats?limit=2&offset=2", nil, http.StatusOK)
	if got := len(second["chats"].([]any)); got != 2 || second["total_count"] != 4.0 || second["next_cursor"] != nil {
		t.Errorf("offset page = %d chats, total %v, cursor %v", got, second["total_count"], second["next_cursor"])
	}
	seen := map[any]bool{}
	for _, page := range []map[string]any{first, second} {
		for _, c := range page["chats"].([]any) {
			seen[c.(map[string]any)["id"]] = true
		}
	}
	if len(seen) != 4 {
		t.Errorf("two pages hold %d distinct chats, want 4", len(seen))
	}
	byCursor := w.want(ada, http.MethodGet, "/chats?limit=2&cursor="+first["next_cursor"].(string), nil, http.StatusOK)
	if got := len(byCursor["chats"].([]any)); got != 2 || byCursor["total_count"] != 4.0 {
		t.Errorf("cursor page = %d chats, total %v", got, byCursor["total_count"])
	}
	beyond := w.want(ada, http.MethodGet, "/chats?limit=2&offset=40", nil, http.StatusOK)
	if len(beyond["chats"].([]any)) != 0 || beyond["total_count"] != 4.0 {
		t.Errorf("past the end = %v", beyond)
	}
	if got := w.want(ada, http.MethodGet, "/chats?q=alpha&limit=1", nil, http.StatusOK); got["total_count"] != 3.0 {
		t.Errorf("a search counts %v, want 3", got["total_count"])
	}
	if got := w.want(ada, http.MethodGet, "/chats?q=nothing", nil, http.StatusOK); got["total_count"] != 0.0 {
		t.Errorf("an empty search counts %v", got["total_count"])
	}
	if got := w.want(w.superuser("Root"), http.MethodGet, "/chats?scope=all&limit=250", nil, http.StatusOK); got["total_count"] != 5.0 {
		t.Errorf("everyone's chats count %v, want 5", got["total_count"])
	}
	for _, bad := range []string{"?limit=251", "?offset=100001", "?offset=-1", "?offset=1&cursor=" + first["next_cursor"].(string)} {
		if code, _ := w.do(ada, http.MethodGet, "/chats"+bad, nil); code != http.StatusBadRequest {
			t.Errorf("GET /chats%s = %d, want 400", bad, code)
		}
	}
}

func TestAQueuedTurnStartsWhenTheChatsLastTurnEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	path := "/chats/" + chat + "/queued-turn"
	for _, bad := range []map[string]any{{}, {"prompt": " "}, {"prompt": "x", "kind": "draw"}, {"prompt": "x", "kind": "revise"}} {
		w.want(ada, http.MethodPut, path, bad, http.StatusBadRequest)
	}
	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "first draft"}, http.StatusOK)
	queued := w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Then compare to last week", "kind": "investigate"}, http.StatusOK)["queued_turn"].(map[string]any)
	if queued["prompt"] != "Then compare to last week" || queued["state"] != string(QueuedTurnWaiting) || queued["kind"] != "investigate" {
		t.Fatalf("queued = %v", queued)
	}
	w.want(w.user("Grace", auth.RoleEditor), http.MethodPut, path, map[string]any{"prompt": "x"}, http.StatusNotFound)
	w.want(ada, http.MethodDelete, path, nil, http.StatusNoContent)
	if got := w.want(ada, http.MethodDelete, path, nil, http.StatusNotFound); got["code"] != "not_found" {
		t.Errorf("removing twice = %v", got)
	}
	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Then compare"}, http.StatusOK)
	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Then compare to last week"}, http.StatusOK)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.svc.RunQueuedTurns(ctx, workspace.NewServed(workspace.Default())) }()
	defer func() { cancel(); <-done }()
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	var turns []any
	eventually(t, "the queued turn to start", func() bool {
		detail := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)
		turns = detail["turns"].([]any)
		return len(turns) == 2 && detail["chat"].(map[string]any)["queued_turn"] == nil
	})
	if next := turns[1].(map[string]any); next["prompt"] != "Then compare to last week" || next["state"] != "queued" {
		t.Errorf("started turn = %v", next)
	}
	var leftover int
	if err := w.d.SQLDB(t).QueryRow(`SELECT count(*) FROM messages WHERE conversation_id = $1 AND (state = 'queued' OR edited_at IS NOT NULL OR due_at IS NOT NULL
		OR starting_until IS NOT NULL OR start_attempts <> 0 OR refs ? 'run_kind')`, chat).Scan(&leftover); err != nil || leftover != 0 {
		t.Errorf("messages still carrying the queued turn's fields = %d %v", leftover, err)
	}
	if got := w.want(ada, http.MethodPut, path, map[string]any{"prompt": "x"}, http.StatusOK); got["queued_turn"] == nil {
		t.Errorf("a turn queued behind the started one = %v", got)
	}
}

func TestAQueuedTurnStartsInTheWorkspaceOfTheLoopThatStartsIt(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var checked []workspace.Workspace
	w := newWorld(t, WithDatasourceCheck(func(ctx context.Context, _ auth.Principal, _ string) bool {
		ws, _ := workspace.From(ctx)
		mu.Lock()
		defer mu.Unlock()
		checked = append(checked, ws)
		return true
	}))
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "datasource_uids": []string{"prom"}})["chat_id"].(string)
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare"}, http.StatusOK)
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	checked = nil
	mu.Unlock()

	ws := workspace.Workspace{ID: uuid.MustParse(workspace.DefaultID)}
	if n, err := w.svc.StartDueQueuedTurns(workspace.With(t.Context(), ws)); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	var state string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT state FROM runs WHERE conversation_id = $1 AND run_prompt(input, message_id) = 'Then compare'`, mustUUID(t, chat)).Scan(&state); err != nil || state != "queued" {
		t.Fatalf("the queued turn = %s, %v", state, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(checked) == 0 {
		t.Fatal("the queued turn's start never checked its chat's datasources")
	}
	for _, got := range checked {
		if got != ws {
			t.Errorf("the queued turn's run context had workspace %v, want %v", got, ws)
		}
	}
}

func TestAQueuedTurnThatCannotStartBecomesAFailedTurn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	path := "/chats/" + chat + "/queued-turn"
	w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Then compare"}, http.StatusOK)
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	if got := w.want(ada, http.MethodDelete, path, nil, http.StatusConflict); got["code"] != CodeQueuedTurnStarting {
		t.Errorf("removing a due turn = %v", got)
	}
	w.start(ada, map[string]any{"prompt": "A turn sent meanwhile", "chat_id": chat})
	if got := w.want(ada, http.MethodPut, path, map[string]any{"prompt": "changed"}, http.StatusConflict); got["code"] != CodeQueuedTurnStarting {
		t.Errorf("changing a due turn = %v", got)
	}
	w.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, mustUUID(t, ada.ID))
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	var state, failure string
	if err := w.d.SQLDB(t).QueryRow(`SELECT state, failure_code FROM runs WHERE conversation_id = $1 AND run_prompt(input, message_id) = 'Then compare'`, chat).Scan(&state, &failure); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || failure != string(FailureRequesterGone) {
		t.Errorf("refused turn = %s %s", state, failure)
	}
	var leftover int
	if err := w.d.SQLDB(t).QueryRow(`SELECT count(*) FROM messages WHERE conversation_id = $1 AND (state = 'queued' OR due_at IS NOT NULL
		OR starting_until IS NOT NULL OR start_attempts <> 0 OR refs ? 'run_kind')`, chat).Scan(&leftover); err != nil || leftover != 0 {
		t.Errorf("messages still carrying the refused turn's queued fields = %d %v", leftover, err)
	}
	grace := w.user("Grace", auth.RoleEditor)
	other := w.start(grace, map[string]any{"prompt": "Another chat"})["chat_id"].(string)
	held = w.claim(builtin)
	if held.Request.RequestedBy.ID != grace.ID {
		t.Fatalf("claimed a run of %s", held.Request.RequestedBy.Name)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	if got := w.want(grace, http.MethodPut, "/chats/"+other+"/queued-turn", map[string]any{"prompt": "x"}, http.StatusConflict); got["code"] != CodeNoActiveTurn {
		t.Errorf("queueing in an idle chat = %v", got)
	}
}
