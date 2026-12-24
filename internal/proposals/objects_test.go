package proposals_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
)

func TestAProposalIsDescribedOnlyToReadersOfItsDashboard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	prop := e.propose(t, e.commenter, 1, "Rename the first panel", "a=uno", "b=two")
	r := objects.New(e.svc.Objects()...)
	ref := objects.Ref{Kind: "proposal", ID: prop.ID}

	card, err := r.Card(ctxAs(t, e.viewer), e.viewer, ref, 0)
	if err != nil || card.Title == "" || !strings.Contains(card.Text, "open, revision 1 on version 1 of 1, by cy") || !strings.Contains(card.Text, "Summary: Rename the first panel") || !strings.Contains(card.Text, "1 changed") {
		t.Fatalf("proposal card = %+v, %v", card, err)
	}
	if len(card.Links) != 1 || card.Links[0] != (objects.Ref{Kind: "dashboard", ID: e.board.String()}) {
		t.Errorf("the proposal links its dashboard: %v", card.Links)
	}
	if view, err := r.State(ctxAs(t, e.editor), e.editor, ref); err != nil || view.State != "open" || strings.Join(view.Actions, ",") != "merge,discard" {
		t.Errorf("editor state = %+v, %v", view, err)
	}

	if card, err := r.Card(ctxAs(t, e.viewer), e.viewer, ref, objects.MinBudget); err != nil || card.Size() > objects.MinBudget {
		t.Errorf("cut card = %d bytes, %v", card.Size(), err)
	}

	audit := foldertest.AdminsOnly(t, e.db, "Audit")
	foldertest.Move(t, e.db, e.board, audit)
	for name, id := range map[string]string{"hidden": prop.ID, "unknown": "0190a5c0-0000-7000-8000-00000000abcd", "not a uuid": "nope"} {
		if _, err := r.Card(ctxAs(t, e.editor), e.editor, objects.Ref{Kind: "proposal", ID: id}, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(ctxAs(t, e.editor), e.editor, objects.Ref{Kind: "proposal", ID: id}); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}
	if card, err := r.Card(ctxAs(t, e.admin), e.admin, ref, 0); err != nil || !card.AdminsOnly || card.Folder != audit.String() {
		t.Errorf("an admin reads the proposal: %+v, %v", card, err)
	}
	leaveOut := objects.WithTitles(ctxAs(t, e.admin), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	if card, err := r.Card(leaveOut, e.admin, ref, 0); err != nil || card.Title != "" || strings.Contains(card.Text, "Rename") {
		t.Errorf("a run leaving restricted titles out reads %+v, %v", card, err)
	}
}
