package answers_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
)

func TestAnAnswerNamesTheThreadsOfItsOwnChatOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi := w.user(t, "vi", auth.RoleViewer)
	run, other := w.chatRun(t, vi), w.chatRun(t, vi)
	thread := func(of pgtype.UUID) pgtype.UUID {
		root := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) SELECT workspace_id, conversation_id, 'user', $2, 'vi', 'Look' FROM runs WHERE id = $1 RETURNING id`, of, vi.ID)
		w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) SELECT workspace_id, conversation_id, id, 'user', $2, 'vi', 'Found' FROM messages WHERE id = $1`, root, vi.ID)
		return root
	}
	mine, elsewhere := thread(run), thread(other)
	for name, ids := range map[string][]pgtype.UUID{
		"another chat's thread":      {mine, elsewhere},
		"a message without a thread": {run},
	} {
		_, _, err := w.svc.Save(ctxAs(t, vi), vi, answers.SaveInput{AgentRequestID: run, Title: "t", Markdown: "m", From: from, To: to, Threads: ids})
		if !errors.Is(err, answers.ErrThreadNotInChat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	saved := w.save(t, vi, answers.SaveInput{AgentRequestID: run, Threads: []pgtype.UUID{mine}})
	if !slices.Equal(saved.Threads, []string{mine.String()}) || !slices.Equal(answers.JSONOf(saved, "").Threads, saved.Threads) {
		t.Errorf("threads = %v", saved.Threads)
	}
}
