package observations_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/observations"
)

func note(markdown string) observations.BlockInput {
	body, _ := json.Marshal(observations.TextBody{Markdown: markdown})
	return observations.BlockInput{Kind: observations.KindText, Body: body}
}

func TestAnObservationAndItsBlocksAreDescribedOnlyToTheirReaders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, ed := w.user(t, "ada", auth.RoleAdmin), w.user(t, "ed", auth.RoleEditor)
	audit := foldertest.AdminsOnly(t, w.db, "Audit")
	open := w.create(t, ed, w.general, "Checkout latency", note("p99 doubled after the deploy"), note("cart is fine"))
	payroll := w.create(t, ada, audit, "Payroll run", note("salaries"))
	r := objects.New(w.svc.Objects()...)
	observation := objects.Ref{Kind: "observation", ID: open.ID}
	block := objects.Ref{Kind: "block", ID: open.Blocks[0].ID, Parent: open.ID}

	card, err := r.Card(ctxAs(t, ed), ed, observation, 0)
	if err != nil || card.Title != "Checkout latency" || !strings.HasPrefix(card.Text, "Observation, open, in folder General.") || len(card.Links) != 2 || card.Links[0] != block {
		t.Fatalf("observation card = %+v, %v", card, err)
	}
	card, err = r.Card(ctxAs(t, ed), ed, block, 0)
	if err != nil || card.Title != "text block" || !strings.Contains(card.Text, "p99 doubled after the deploy") || card.Links[0] != observation {
		t.Errorf("block card = %+v, %v", card, err)
	}
	if view, err := r.State(ctxAs(t, ed), ed, observation); err != nil || view.State != "open" || strings.Join(view.Actions, ",") != "update,move,resolve,publish,delete" {
		t.Errorf("observation state = %+v, %v", view, err)
	}
	if view, err := r.State(ctxAs(t, ed), ed, block); err != nil || view.State != "live" {
		t.Errorf("block state = %+v, %v", view, err)
	}

	for name, ref := range map[string]objects.Ref{
		"hidden observation": {Kind: "observation", ID: payroll.ID},
		"unknown":            {Kind: "observation", ID: "0190a0b0-0000-7000-8000-000000000001"},
		"not a uuid":         {Kind: "observation", ID: "checkout"},
		"hidden block":       {Kind: "block", ID: payroll.Blocks[0].ID, Parent: payroll.ID},
		"block elsewhere":    {Kind: "block", ID: payroll.Blocks[0].ID, Parent: open.ID},
		"no parent":          {Kind: "block", ID: open.Blocks[0].ID},
	} {
		if _, err := r.Card(ctxAs(t, ed), ed, ref, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(ctxAs(t, ed), ed, ref); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}

	leaveOut := objects.WithTitles(ctxAs(t, ada), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	for _, ref := range []objects.Ref{{Kind: "observation", ID: payroll.ID}, {Kind: "block", ID: payroll.Blocks[0].ID, Parent: payroll.ID}} {
		if card, err := r.Card(ctxAs(t, ada), ada, ref, 0); err != nil || !card.AdminsOnly || card.Folder != audit.String() {
			t.Errorf("an admin reads the %s: %+v, %v", ref.Kind, card, err)
		}
		if card, err := r.Card(leaveOut, ada, ref, 0); err != nil || card.Title != "" || strings.Contains(card.Text, "alar") || strings.Contains(card.Text, "Payroll") {
			t.Errorf("a run leaving restricted titles out reads the %s as %+v, %v", ref.Kind, card, err)
		}
	}

	long := w.create(t, ed, w.general, "Long", note(strings.Repeat("latency ", 400)), note("b"), note("c"))
	for _, ref := range []objects.Ref{{Kind: "observation", ID: long.ID}, {Kind: "block", ID: long.Blocks[0].ID, Parent: long.ID}} {
		if card, err := r.Card(ctxAs(t, ed), ed, ref, objects.MinBudget); err != nil || card.Size() > objects.MinBudget || card.Title == "" {
			t.Errorf("the %s card cut to its budget = %d bytes %+v, %v", ref.Kind, card.Size(), card, err)
		}
	}
}

func TestAnObservationsCardNamesItsRangeItsSummaryAndItsDashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	run := w.run(t, ed, board, "why")
	o := w.create(t, ed, w.general, "Checkout latency")
	w.db.Exec(t, `UPDATE observations SET run_id = $2, summary = 'The deploy doubled p99', time_from = '2026-11-01T09:00:00Z', time_to = '2026-11-01T10:00:00Z' WHERE id = $1`, o.ID, run)

	card, err := objects.New(w.svc.Objects()...).Card(ctxAs(t, ed), ed, objects.Ref{Kind: "observation", ID: o.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Observation, open, in folder General, from 2026-11-01 09:00 UTC to 2026-11-01 10:00 UTC.\nSummary: The deploy doubled p99"; card.Text != want {
		t.Errorf("text = %q, want %q", card.Text, want)
	}
	if want := (objects.Ref{Kind: "dashboard", ID: board.String()}); len(card.Links) != 1 || card.Links[0] != want {
		t.Errorf("links = %+v, want %+v", card.Links, want)
	}
}
