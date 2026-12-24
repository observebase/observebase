package revisions

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestAnA2ATaskIsARunOfItsCallerInItsOwnThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	ctx := WithA2ATask(t.Context())
	prompt, fresh := "Why is checkout slow?", true
	first, err := w.svc.Start(ctx, ada, StartRequest{Prompt: &prompt, NewChat: &fresh})
	if err != nil {
		t.Fatal(err)
	}
	if first.RunOrigin != runOriginA2A || first.ThreadID != first.MessageID || !first.ThreadID.Valid {
		t.Fatalf("an A2A task has origin %q, thread %v and message %v", first.RunOrigin, first.ThreadID, first.MessageID)
	}
	thread := first.ThreadID.String()
	follow := "And payments?"
	second, err := w.svc.Start(ctx, ada, StartRequest{Prompt: &follow, ThreadID: &thread})
	if err != nil {
		t.Fatal(err)
	}
	if second.ThreadID != first.ThreadID || second.ChatID != first.ChatID {
		t.Errorf("a follow-up lands in thread %v of chat %v, want %v of %v", second.ThreadID, second.ChatID, first.ThreadID, first.ChatID)
	}
	other := "Inventory?"
	asked, err := w.svc.Start(t.Context(), ada, StartRequest{Prompt: &other})
	if err != nil {
		t.Fatal(err)
	}

	page, err := w.svc.ListA2ATasks(t.Context(), ada, A2AQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Runs) != 1 || page.Runs[0].ID != second.ID || page.Next == "" {
		t.Fatalf("first page = %d of %d, next %q", len(page.Runs), page.Total, page.Next)
	}
	page, err = w.svc.ListA2ATasks(t.Context(), ada, A2AQuery{Limit: 1, Cursor: page.Next})
	if err != nil || len(page.Runs) != 1 || page.Runs[0].ID != first.ID || page.Next != "" {
		t.Fatalf("second page = %+v, %v", page, err)
	}
	if page, err := w.svc.ListA2ATasks(t.Context(), ada, A2AQuery{ThreadID: first.ThreadID, States: []string{"succeeded"}, Limit: 10}); err != nil || page.Total != 0 {
		t.Errorf("succeeded tasks of the thread = %+v, %v", page, err)
	}
	if page, err := w.svc.ListA2ATasks(t.Context(), grace, A2AQuery{Limit: 10}); err != nil || page.Total != 0 {
		t.Errorf("another user lists %+v, %v", page, err)
	}
	if _, err := w.svc.ListA2ATasks(t.Context(), ada, A2AQuery{Limit: 10, Cursor: "nope!"}); err == nil {
		t.Error("a forged page token is taken")
	}

	if got, err := w.svc.GetA2ATask(t.Context(), ada, first.ID); err != nil || got.ID != first.ID {
		t.Errorf("the caller reads its task: %v", err)
	}
	for name, read := range map[string]struct {
		by auth.Principal
		id pgtype.UUID
	}{
		"another user":  {grace, first.ID},
		"a missing run": {ada, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}},
		"a web run":     {ada, asked.ID},
	} {
		if _, err := w.svc.GetA2ATask(t.Context(), read.by, read.id); !errors.Is(err, ErrNotA2ATask) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if canceled, err := w.svc.Cancel(t.Context(), second.ID, ada); err != nil || canceled.State != string(StateCanceled) && canceled.State != string(StateCanceling) {
		t.Errorf("cancel = %v, %v", canceled.State, err)
	}
}

func TestAFinishedA2ATaskWithAPushConfigIsDueUntilItIsDone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	prompt, fresh := "Why is checkout slow?", true
	run, err := w.svc.Start(WithA2ATask(t.Context()), ada, StartRequest{Prompt: &prompt, NewChat: &fresh})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.SetA2APush(t.Context(), grace, run.ID, []byte("sealed")); !errors.Is(err, ErrNotA2ATask) {
		t.Fatalf("another user sets a push: %v", err)
	}
	if err := w.svc.SetA2APush(t.Context(), ada, run.ID, []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if got, err := w.svc.A2APush(t.Context(), ada, run.ID); err != nil || string(got) != "sealed" {
		t.Fatalf("push = %q, %v", got, err)
	}
	if _, err := w.svc.A2APush(t.Context(), grace, run.ID); !errors.Is(err, ErrNotA2ATask) {
		t.Fatalf("another user reads the push: %v", err)
	}
	since := time.Now().Add(-time.Hour)
	if due, err := w.svc.DueA2APushes(t.Context(), since, 10); err != nil || len(due) != 0 {
		t.Fatalf("a queued task is due: %v %v", due, err)
	}
	if err := w.exec("UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1", run.ID.String()); err != nil {
		t.Fatal(err)
	}
	due, err := w.svc.DueA2APushes(t.Context(), since, 10)
	if err != nil || len(due) != 1 || due[0].RunID != run.ID || string(due[0].Sealed) != "sealed" {
		t.Fatalf("due = %+v, %v", due, err)
	}
	by, row, err := w.svc.DuePushTask(t.Context(), due[0])
	if err != nil || by.ID != ada.ID || row.ID != run.ID {
		t.Fatalf("due task = %v %v, %v", by.ID, row.ID, err)
	}
	if err := w.svc.SetA2APush(t.Context(), ada, run.ID, []byte("replaced")); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.A2APushDone(t.Context(), due[0]); err != nil {
		t.Fatal(err)
	}
	again, err := w.svc.DueA2APushes(t.Context(), since, 10)
	if err != nil || len(again) != 1 || string(again[0].Sealed) != "replaced" {
		t.Fatalf("a push replaced while it was delivered is due again: %+v, %v", again, err)
	}
	if err := w.svc.A2APushDone(t.Context(), again[0]); err != nil {
		t.Fatal(err)
	}
	if left, err := w.svc.DueA2APushes(t.Context(), since, 10); err != nil || len(left) != 0 {
		t.Fatalf("a delivered push is due: %+v, %v", left, err)
	}
	if got, err := w.svc.A2APush(t.Context(), ada, run.ID); err != nil || got != nil {
		t.Fatalf("push after delivery = %q, %v", got, err)
	}
}
