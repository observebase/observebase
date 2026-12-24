package db_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestARunThreadIsKeptInItsOwnConversationAndGoesWhenItsRootOrConversationIsDeleted(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board")
	threaded := func(key string) (run, root, conversation pgtype.UUID) {
		t.Helper()
		chat, err := chatIn(w.a, q, w.user, board.ID, pgtype.UUID{})
		if err != nil {
			t.Fatal(err)
		}
		turn, err := chatTurnIn(w.a, q, chat, w.user, key)
		if err != nil {
			t.Fatal(err)
		}
		run, err = q.InsertRun(w.a, dbsqlc.InsertRunParams{
			ConversationID: chat, MessageID: turn.MessageID, ThreadID: turn.MessageID, DashboardID: board.ID, Kind: "build", Intent: "ask",
			RequestedByKind: "user", RequestedByID: w.user, RequestedByName: "Ada", Origin: "mention", Input: []byte(`{}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		return run, turn.MessageID, chat
	}
	run, root, _ := threaded("9a000000-0000-4000-8000-000000000001")
	_, foreign, otherConversation := threaded("9a000000-0000-4000-8000-000000000002")

	_, err := raw.SQLDB(t).ExecContext(t.Context(), `UPDATE runs SET thread_id = $2 WHERE id = $1`, run, foreign)
	if sqlState(err) != foreignKeyViolation {
		t.Errorf("a run naming a thread of another conversation = %v, want a foreign key refusal", err)
	}
	_, err = raw.SQLDB(t).ExecContext(t.Context(), `UPDATE runs SET conversation_id = NULL WHERE id = $1`, run)
	if sqlState(err) != checkViolation {
		t.Errorf("a run losing its conversation but keeping its thread = %v, want a check refusal", err)
	}

	raw.Exec(t, `DELETE FROM messages WHERE id = $1`, root)
	if got := rawScalar[string](t, raw, `SELECT concat_ws('|', thread_id IS NULL, conversation_id IS NOT NULL) FROM runs WHERE id = $1`, run); got != "t|t" {
		t.Errorf("a run after its thread root was deleted has thread null and conversation kept = %s", got)
	}

	raw.Exec(t, `DELETE FROM conversations WHERE id = $1`, otherConversation)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM runs WHERE conversation_id IS NULL AND thread_id IS NOT NULL`); n != 0 {
		t.Errorf("%d runs kept the thread of a deleted conversation", n)
	}
}
