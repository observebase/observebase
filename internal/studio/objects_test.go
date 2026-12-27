package studio

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
)

func TestACustomAgentsInstructionsAreDescribedOnlyToThoseWhoCanViewItsObservation(t *testing.T) {
	e := newEnv(t)
	mine := e.create("Ed", Input{Name: "Checkout watch", Instructions: strings.Repeat("Watch checkout for errors and report a spike. ", 20), DatasourceUIDs: []string{"prom"}})
	r := objects.New(e.service.Objects()...)
	ref := objects.Ref{Kind: "custom_agent", ID: mine.ID}

	card, err := r.Card(t.Context(), e.users["Ed"], ref, 0)
	if err != nil || card.Title != "Checkout watch" || !strings.HasPrefix(card.Text, "Custom agent, active, owned by Ed.") || !strings.Contains(card.Text, "Instructions: Watch checkout") {
		t.Fatalf("card = %+v, %v", card, err)
	}
	if len(card.Links) != 2 || card.Links[0] != (objects.Ref{Kind: "observation", ID: mine.ObservationID}) || card.Links[1] != (objects.Ref{Kind: "datasource", ID: "prom"}) {
		t.Errorf("the agent links its observation and datasources: %v", card.Links)
	}
	if view, err := r.State(t.Context(), e.users["Ed"], ref); err != nil || view.State != "active" || !strings.Contains(strings.Join(view.Actions, ","), "pause") {
		t.Errorf("state = %+v, %v", view, err)
	}
	if cut, err := r.Card(t.Context(), e.users["Ed"], ref, objects.MinBudget); err != nil || cut.Size() > objects.MinBudget || cut.Title != "Checkout watch" {
		t.Errorf("cut card = %d bytes %+v, %v", cut.Size(), cut, err)
	}

	summary, err := r.Card(t.Context(), e.users["Vic"], ref, 0)
	if err != nil || summary.Title != "Checkout watch" || summary.Text != "Custom agent, active, owned by Ed.\n" || len(summary.Links) != 0 || summary.Folder != "" {
		t.Errorf("the card of a member who cannot view the observation = %+v, %v", summary, err)
	}
	if view, err := r.State(t.Context(), e.users["Vic"], ref); err != nil || view.State != "active" || len(view.Actions) != 0 {
		t.Errorf("the state such a member reads = %+v, %v", view, err)
	}
	for name, id := range map[string]string{"unknown": "0190a5c0-0000-7000-8000-00000000abcd", "not a uuid": "nope"} {
		if _, err := r.Card(t.Context(), e.users["Vic"], objects.Ref{Kind: "custom_agent", ID: id}, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(t.Context(), e.users["Vic"], objects.Ref{Kind: "custom_agent", ID: id}); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}

	audit := foldertest.AdminsOnly(t, e.d, "Audit")
	payroll := e.create("Ada", Input{Name: "Payroll watch", Instructions: "Watch the payroll run."})
	var obs pgtype.UUID
	_ = obs.Scan(payroll.ObservationID)
	if _, err := e.notes.Move(t.Context(), e.users["Ada"], obs, audit); err != nil {
		t.Fatalf("move the observation: %v", err)
	}
	restricted := objects.Ref{Kind: "custom_agent", ID: payroll.ID}
	if card, err := r.Card(t.Context(), e.users["Ada"], restricted, 0); err != nil || !card.AdminsOnly || card.Folder != audit.String() {
		t.Errorf("an admin reads the agent: %+v, %v", card, err)
	}
	leaveOut := objects.WithTitles(t.Context(), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	if card, err := r.Card(leaveOut, e.users["Ada"], restricted, 0); err != nil || card.Title != "" || strings.Contains(card.Text, "payroll") {
		t.Errorf("a run leaving restricted titles out reads %+v, %v", card, err)
	}
}

func TestADeletedCustomAgentIsNotDescribed(t *testing.T) {
	e := newEnv(t)
	gone := e.create("Ed", Input{Name: "Checkout watch", Instructions: "Watch checkout."})
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(gone)); err != nil {
		t.Fatalf("delete the agent: %v", err)
	}
	r := objects.New(e.service.Objects()...)
	ref := objects.Ref{Kind: "custom_agent", ID: gone.ID}
	if card, err := r.Card(t.Context(), e.users["Ed"], ref, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("the card of a deleted agent = %+v, %v, want not found", card, err)
	}
	if view, err := r.State(t.Context(), e.users["Ed"], ref); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("the state of a deleted agent = %+v, %v, want not found", view, err)
	}
}
