package revisions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) pastRun(by auth.Principal, chat, state string, minutesAgo int) string {
	w.t.Helper()
	var id string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO runs (workspace_id, conversation_id, kind, intent, input, state, cancel_requested_at, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin, created_at)
VALUES ('00000000-0000-0000-0000-000000000001', $1, 'ask', 'ask', jsonb_build_object('prompt', $2::text), $2::text, CASE WHEN $2::text = 'canceling' THEN now() END, (SELECT id FROM agents WHERE builtin AND owner_id IS NULL), 'user', $3, $4, 'user', now() - make_interval(mins => $5)) RETURNING id::text`,
		chat, state, by.ID, by.Name, minutesAgo).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) finishedRuns(by auth.Principal, chat string, count int) {
	w.t.Helper()
	w.d.Exec(w.t, `INSERT INTO runs (workspace_id, conversation_id, kind, intent, input, state, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin, created_at, finished_at)
SELECT '00000000-0000-0000-0000-000000000001', $1, 'ask', 'ask', '{"prompt": "Why is it slow?"}', 'succeeded', (SELECT id FROM agents WHERE builtin AND owner_id IS NULL), 'user', $2, $3, 'user', now() - make_interval(mins => n), now()
FROM generate_series(1, $4::integer) AS n`, chat, by.ID, by.Name, count)
}

func (w *world) homeChat(by auth.Principal) string {
	w.t.Helper()
	started := w.start(by, map[string]any{"prompt": "Now?"})
	w.d.Exec(w.t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, started["id"])
	return started["chat_id"].(string)
}

func TestALimitedChatHoldsItsNewestTurnsAndEveryTurnThatHasNotEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.homeChat(ada)
	w.pastRun(ada, chat, "failed", 90)
	var want []string
	for i, state := range []string{"queued", "running", "canceling", "input_required"} {
		want = append(want, w.pastRun(ada, chat, state, 80-i))
	}
	w.pastRun(ada, chat, "succeeded", 70)
	w.pastRun(ada, chat, "canceled", 60)
	want = append(want, w.pastRun(ada, chat, "succeeded", 50))

	whole := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)
	all := turnIDs(whole)
	if len(all) != 9 {
		t.Fatalf("a chat read without a limit holds %d turns", len(all))
	}
	want = append(want, all[len(all)-1])

	recent := w.want(ada, http.MethodGet, "/chats/"+chat+"?limit=2", nil, http.StatusOK)
	if got := turnIDs(recent); !slices.Equal(got, want) {
		t.Errorf("the turns of a limited chat = %v, want %v", got, want)
	}
	for name, read := range map[string]map[string]any{"whole": whole, "limited": recent} {
		shown := read["chat"].(map[string]any)
		if shown["turns"] != 9.0 || shown["title"] != "failed" || shown["last_turn"].(map[string]any)["prompt"] != "Now?" {
			t.Errorf("the %s chat = %v", name, shown)
		}
	}
	for _, limit := range []string{"0", "201", "x", ""} {
		w.want(ada, http.MethodGet, "/chats/"+chat+"?limit="+limit, nil, http.StatusBadRequest)
	}
}

func turnIDs(detail map[string]any) []string {
	var ids []string
	for _, turn := range detail["turns"].([]any) {
		ids = append(ids, turn.(map[string]any)["id"].(string))
	}
	return ids
}

func TestReadingTheNewestTurnsCostsTheSameHoweverLongTheChatIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	short, long := w.homeChat(ada), w.homeChat(ada)
	w.finishedRuns(ada, short, 9)
	w.finishedRuns(ada, long, 200)
	cost := func(path string) (statements, rows int64) {
		w.want(ada, http.MethodGet, path, nil, http.StatusOK)
		statements, rows = w.d.Statements(), w.d.Rows()
		w.want(ada, http.MethodGet, path, nil, http.StatusOK)
		return w.d.Statements() - statements, w.d.Rows() - rows
	}
	wantStatements, wantRows := cost("/chats/" + short + "?limit=10")
	statements, rows := cost("/chats/" + long + "?limit=10")
	if statements != wantStatements || rows != wantRows {
		t.Errorf("10 turns of a chat with 201 cost %d statements and %d rows, want the %d and %d of a chat with 10", statements, rows, wantStatements, wantRows)
	}
	allStatements, allRows := cost("/chats/" + long)
	pageStatements, pageRows := cost("/chats/" + long + "?limit=50")
	t.Logf("a chat with 201 turns: %d statements and %d rows for all, %d and %d for the newest 50", allStatements, allRows, pageStatements, pageRows)
	if pageStatements != statements {
		t.Errorf("50 turns cost %d statements, want the %d of 10", pageStatements, statements)
	}
}
