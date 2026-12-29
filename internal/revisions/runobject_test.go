package revisions

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

func (w *world) sharedAgentRun(by auth.Principal, observation pgtype.UUID) pgtype.UUID {
	w.t.Helper()
	agent := w.customAgent(by, "Checkout watcher")
	run := w.startAgentRun(by, observation, AgentScope{ID: agent, Name: "Checkout watcher"}).ID
	w.d.Exec(w.t, `UPDATE runs SET conversation_id = $1, message_id = NULL, thread_id = NULL WHERE id = $2`, w.sharedAgentChat(agent, by), run)
	return run
}

func observationsAsAsked() Option {
	return WithObservations(&observationsFake{open: func(in RunObservationOpen) (pgtype.UUID, error) { return in.ObservationID, nil }})
}

func TestARunReadsAsAnObjectOnlyWhereItIsShared(t *testing.T) {
	t.Parallel()
	w := newWorld(t, observationsAsAsked())
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	kind := w.svc.Objects()[0]
	observation := w.observation(w.restrictedFolder(ada), ada)
	shared := w.sharedAgentRun(ada, observation)
	ref := objects.Ref{Kind: ContextRun, ID: shared.String()}

	card, err := kind.Card(t.Context(), ada, ref, 0)
	if err != nil || !strings.HasPrefix(card.Title, "Run of Checkout watcher, ") || !strings.HasSuffix(card.Text, ", queued.") || card.Folder == "" ||
		!slices.Contains(card.Links, objects.Ref{Kind: ContextObservation, ID: observation.String()}) {
		t.Errorf("the card of a waiting run = %+v, %v", card, err)
	}
	if state, err := kind.State(t.Context(), ada, ref); err != nil || state.State != "queued" {
		t.Errorf("its state = %+v, %v", state, err)
	}

	answer := w.finding(w.row(shared.String()), nil)
	card, err = kind.Card(t.Context(), ada, ref, 0)
	if err != nil || card.Title != "Slow checkout" || !strings.HasSuffix(card.Text, "\nCheckout is slow because the cache is cold.") || !slices.Contains(card.Links, objects.Ref{Kind: "answer", ID: answer.String()}) {
		t.Errorf("the card of an answered run = %+v, %v", card, err)
	}

	for name, tc := range map[string]struct {
		by auth.Principal
		id string
	}{
		"someone who can't open the observation": {grace, ref.ID},
		"the owner of a run in a private chat":   {ada, w.ask(ada, "Why is checkout slow?")},
		"an unknown run":                         {ada, "0190a5c0-0000-7000-8000-000000000001"},
		"a text that is no id":                   {ada, "latest"},
	} {
		hidden := objects.Ref{Kind: ContextRun, ID: tc.id}
		if _, err := kind.Card(t.Context(), tc.by, hidden, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("the card for %s = %v, want %v", name, err, objects.ErrNotFound)
		}
		if _, err := kind.State(t.Context(), tc.by, hidden); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("the state for %s = %v, want %v", name, err, objects.ErrNotFound)
		}
	}
}

func TestARunOnAReadableDashboardNamesNoObservationTheReaderCannotOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t, observationsAsAsked())
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	kind := w.svc.Objects()[0]
	observation := w.observation(w.restrictedFolder(ada), ada)
	run := w.sharedAgentRun(ada, observation)
	w.d.Exec(t, `UPDATE runs SET dashboard_id = $1 WHERE id = $2`, w.dashboard("Checkout", pgtype.UUID{}), run)
	ref := objects.Ref{Kind: ContextRun, ID: run.String()}
	if card, err := kind.Card(t.Context(), grace, ref, 0); err != nil || len(card.Links) != 0 || card.Folder != "" {
		t.Errorf("the card = %+v, %v; want it without the observation", card, err)
	}

	w.d.Exec(t, `UPDATE folders SET admins_only = true WHERE id = (SELECT folder_id FROM observations WHERE id = $1)`, observation)
	if card, err := kind.Card(t.Context(), grace, ref, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("the card of a run kept with Admins = %+v, %v; want %v", card, err, objects.ErrNotFound)
	}
}
