package conversations_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
)

func TestAPageOfMessagesCostsTheSameHoweverManyRunsTheChatHas(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	chat, _ := w.privateChat(t, ada)
	path := "/api/v1/chats/" + chat + "/messages"
	cost := func() (statements, rows int64) {
		wantStatus(t, w.api.do(t, "Ada", http.MethodGet, path, ""), http.StatusOK)
		statements, rows = w.db.Statements(), w.db.Rows()
		wantStatus(t, w.api.do(t, "Ada", http.MethodGet, path, ""), http.StatusOK)
		return w.db.Statements() - statements, w.db.Rows() - rows
	}
	wantStatements, wantRows := cost()
	w.exec(t, `INSERT INTO runs (workspace_id, conversation_id, kind, intent, input, state, requested_by_kind, requested_by_id, requested_by_name, origin, created_at, finished_at)
SELECT '00000000-0000-0000-0000-000000000001', $1, 'ask', 'ask', '{"prompt": "Why is it slow?"}', 'succeeded', 'user', $2, 'Ada', 'user', now() - make_interval(mins => n), now()
FROM generate_series(1, 200) AS n`, chat, ada.ID)
	statements, rows := cost()
	t.Logf("a page of messages: %d statements and %d rows with 1 run, %d and %d with 201", wantStatements, wantRows, statements, rows)
	if statements != wantStatements || rows != wantRows {
		t.Errorf("with 200 more runs a page costs %d statements and %d rows, want %d and %d", statements, rows, wantStatements, wantRows)
	}
}

func TestReadingThePagesOfAPrivateChatIsRecordedAsAViewOfIt(t *testing.T) {
	w := newWorld(t, true)
	recorder := audit.New(audit.Config{DB: w.db.DB})
	audit.Install(recorder)
	defer audit.Install(nil)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.superuser(t, "Root")
	chat, _ := w.privateChat(t, ada)
	wantStatus(t, w.api.do(t, "Root", http.MethodGet, "/api/v1/chats/"+chat+"/messages", ""), http.StatusOK)
	flushed, flush := context.WithCancel(t.Context())
	flush()
	recorder.Run(flushed)
	if n := w.count(t, `SELECT count(*) FROM audit_events WHERE action = 'chat.view' AND target_id = $1 AND data ->> 'owner_id' = $2`, chat, ada.ID); n != 1 {
		t.Errorf("the audit trail records %d views of the chat", n)
	}
}
