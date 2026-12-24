package answers_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
)

func TestAnAnswerIsDescribedOnlyToItsReaders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, ed, vi, other := w.user(t, "ada", auth.RoleAdmin), w.user(t, "ed", auth.RoleEditor), w.user(t, "vi", auth.RoleViewer), w.user(t, "ov", auth.RoleViewer)
	shop, audit := foldertest.Open(t, w.db, "Shop"), foldertest.AdminsOnly(t, w.db, "Audit")
	saved := w.save(t, ed, answers.SaveInput{FolderID: shop, Evidence: evidence(t, 1)})
	chat := w.save(t, vi, answers.SaveInput{AgentRequestID: w.chatRun(t, vi), Evidence: evidence(t, 1), Markdown: strings.Repeat("The cart pod restarted. ", 100)})
	payroll := w.save(t, ada, answers.SaveInput{FolderID: audit, Evidence: evidence(t, 1), Title: "Payroll errors"})
	r := objects.New(w.svc.Objects()...)

	card, err := r.Card(ctxAs(t, vi), vi, objects.Ref{Kind: "answer", ID: saved.ID}, 0)
	if err != nil || card.Title != "Checkout errors" || !strings.HasPrefix(card.Text, "Answer in its observation") || !strings.Contains(card.Text, "ran out of memory") || card.Folder != shop.String() {
		t.Fatalf("saved answer card = %+v, %v", card, err)
	}
	if len(card.Links) != 1 || card.Links[0] != (objects.Ref{Kind: "observation", ID: saved.ObservationID}) {
		t.Errorf("the saved answer links its observation: %v", card.Links)
	}
	if view, err := r.State(ctxAs(t, vi), vi, objects.Ref{Kind: "answer", ID: saved.ID}); err != nil || view.State != "saved" {
		t.Errorf("saved state = %+v, %v", view, err)
	}
	card, err = r.Card(ctxAs(t, vi), vi, objects.Ref{Kind: "answer", ID: chat.ID}, objects.MinBudget)
	if err != nil || !strings.HasPrefix(card.Text, "Answer in a chat, not saved") || card.Size() > objects.MinBudget || len(card.Links) != 0 {
		t.Errorf("chat answer cut to its budget = %d bytes %+v, %v", card.Size(), card, err)
	}
	if view, err := r.State(ctxAs(t, vi), vi, objects.Ref{Kind: "answer", ID: chat.ID}); err != nil || view.State != "unsaved" {
		t.Errorf("chat state = %+v, %v", view, err)
	}
	if _, err := r.Card(ctxAs(t, vi), vi, objects.Ref{Kind: "answer", ID: chat.RowID}, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("a card read by the answer's row id = %v, want not found", err)
	}

	for name, ref := range map[string]objects.Ref{
		"someone else's chat answer": {Kind: "answer", ID: chat.ID},
		"admins-only answer":         {Kind: "answer", ID: payroll.ID},
		"unknown":                    {Kind: "answer", ID: "0190a5c0-0000-7000-8000-00000000abcd"},
		"not a uuid":                 {Kind: "answer", ID: "nope"},
	} {
		if _, err := r.Card(ctxAs(t, other), other, ref, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(ctxAs(t, other), other, ref); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}

	restricted := objects.Ref{Kind: "answer", ID: payroll.ID}
	if card, err := r.Card(ctxAs(t, ada), ada, restricted, 0); err != nil || !card.AdminsOnly || card.Title != "Payroll errors" {
		t.Errorf("an admin reads the answer: %+v, %v", card, err)
	}
	leaveOut := objects.WithTitles(ctxAs(t, ada), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	if card, err := r.Card(leaveOut, ada, restricted, 0); err != nil || card.Title != "" || strings.Contains(card.Text, "Payroll") || strings.Contains(card.Text, "memory") {
		t.Errorf("a run leaving restricted titles out reads %+v, %v", card, err)
	}
}

func TestDescribingAnUnsavedAnswerRecordsTheRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi, ada := w.user(t, "vi", auth.RoleViewer), w.superuser(t, "ada")
	run := w.chatRun(t, vi)
	chat := w.save(t, vi, answers.SaveInput{AgentRequestID: run, Evidence: evidence(t, 1)})
	var mu sync.Mutex
	var reads []pgtype.UUID
	w.svc.RecordAnswerReadsWith(func(_ context.Context, runID pgtype.UUID) {
		mu.Lock()
		reads = append(reads, runID)
		mu.Unlock()
	})
	r := objects.New(w.svc.Objects()...)
	ref := objects.Ref{Kind: "answer", ID: chat.ID}
	if _, err := r.Card(ctxAs(t, ada), ada, ref, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.State(ctxAs(t, ada), ada, ref); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reads) != 1 || reads[0] != run {
		t.Errorf("an Admin describing another user's answer recorded reads %v, want its run once", reads)
	}
}
