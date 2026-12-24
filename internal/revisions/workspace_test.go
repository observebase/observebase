package revisions

import (
	"context"
	"database/sql"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

func (w *world) otherWorkspace() workspace.Workspace {
	w.t.Helper()
	other := workspace.Workspace{ID: uuid.New()}
	w.d.Exec(w.t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'Other')`, other.ID, "w-"+other.ID.String()[:8])
	w.d.Exec(w.t, `INSERT INTO folders (workspace_id, title, general) VALUES ($1, 'General', true)`, other.ID)
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, user_id, role FROM workspace_members WHERE workspace_id = '00000000-0000-0000-0000-000000000001'`, other.ID)
	return other
}

func (w *world) queuedBehindARun(ctx context.Context, by auth.Principal) string {
	w.t.Helper()
	prompt := "Why is checkout slow?"
	started, err := w.svc.Start(ctx, by, StartRequest{Prompt: &prompt})
	if err != nil {
		w.t.Fatal(err)
	}
	chat := started.ChatID
	next := "Then compare to last week"
	if _, err := w.svc.QueueTurn(ctx, by, chat, QueueTurnInput{Prompt: &next}); err != nil {
		w.t.Fatal(err)
	}
	claimed, found, err := w.svc.Claim(ctx, builtin)
	if err != nil || !found {
		w.t.Fatalf("claim in the workspace of the chat = %v, %v", found, err)
	}
	if _, err := w.svc.End(ctx, claimed.Row, Ending{Failure: FailureProviderError}); err != nil {
		w.t.Fatal(err)
	}
	return chat.String()
}

func (w *world) startedTurns(sqlDB *sql.DB, chat string) (n int, workspaceID string) {
	w.t.Helper()
	if err := sqlDB.QueryRowContext(w.t.Context(), `SELECT count(*), coalesce(min(workspace_id::text), '') FROM runs WHERE conversation_id = $1 AND run_prompt(input, message_id) = 'Then compare to last week'`, chat).Scan(&n, &workspaceID); err != nil {
		w.t.Fatal(err)
	}
	return n, workspaceID
}

func TestAQueuedTurnOfAnotherWorkspaceStartsInThatWorkspaceWhenItsPreviousRunEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	other := w.otherWorkspace()
	ada := w.user("Ada", auth.RoleEditor)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.svc.RunQueuedTurns(ctx, workspace.NewServed(workspace.Default(), other)) }()
	defer func() { cancel(); <-done }()

	chat := w.queuedBehindARun(workspace.With(t.Context(), other), ada)
	sqlDB := w.d.SQLDB(t)
	eventually(t, "the queued turn to start", func() bool {
		n, _ := w.startedTurns(sqlDB, chat)
		return n == 1
	})
	if _, got := w.startedTurns(sqlDB, chat); got != other.ID.String() {
		t.Errorf("the queued turn started in workspace %s, want its chat's workspace %s", got, other.ID)
	}
}

func TestDueQueuedTurnsOfEveryServedWorkspaceStartOnTheTick(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	other := w.otherWorkspace()
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.queuedBehindARun(workspace.With(t.Context(), other), ada)
	<-w.svc.queuedKick

	if err := w.svc.startDueIn(workspace.NewServed(workspace.Default(), other))(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n, got := w.startedTurns(w.d.SQLDB(t), chat); n != 1 || got != other.ID.String() {
		t.Errorf("the tick started %d turns in workspace %s, want one in %s", n, got, other.ID)
	}
}
