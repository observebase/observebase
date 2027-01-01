package revisions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestProposingAnAnswerTellsWhetherItWasNewAndIsLeftToWhoAsked(t *testing.T) {
	t.Parallel()
	var outcome error
	var replayed bool
	var proposedBy pgtype.UUID
	w := newWorldWith(t, ObservebaseOptions{ProposeAnswer: func(_ context.Context, _ auth.Principal, _, agent pgtype.UUID) (ProposedAnswer, error) {
		proposedBy = agent
		return ProposedAnswer{ObservationID: "o1", BlockID: "b1", State: "requested", Replayed: replayed}, outcome
	}})
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	run, _ := w.answered(ada, map[string]any{"prompt": "Why is checkout slow?"}, nil)
	agent := mustUUID(t, w.customAgent(ada, "Checkout watcher"))
	w.assignTo(agent, run.ID.String())
	path := "/runs/" + run.ID.String() + "/proposal"
	for name, tc := range map[string]struct {
		by       auth.Principal
		replayed bool
		outcome  error
		status   int
		code     any
	}{
		"new":                      {ada, false, nil, http.StatusCreated, nil},
		"proposed before":          {ada, true, nil, http.StatusOK, nil},
		"no answer":                {ada, false, ErrNoAnswer, http.StatusConflict, "no_answer"},
		"no room":                  {ada, false, ErrObservationFull, http.StatusConflict, "observation_full"},
		"a store that is down":     {ada, false, errors.New("down"), http.StatusInternalServerError, "internal"},
		"a reader who didn't ask":  {root, false, nil, http.StatusForbidden, "forbidden"},
		"someone who can't see it": {grace, false, nil, http.StatusNotFound, "not_found"},
	} {
		outcome, replayed, proposedBy = tc.outcome, tc.replayed, pgtype.UUID{}
		got := w.want(tc.by, http.MethodPost, path, nil, tc.status)
		if got["code"] != tc.code {
			t.Errorf("%s = %v, want code %v", name, got, tc.code)
		}
		if tc.code == nil && (got["block_id"] != "b1" || got["replayed"] != tc.replayed) {
			t.Errorf("%s = %v", name, got)
		}
		if asked := tc.by.ID == ada.ID; asked != (proposedBy == agent) {
			t.Errorf("%s: proposed for agent %v", name, proposedBy)
		}
	}
}

func TestAProposedAnswerIsReadByEditorsOfItsObservationAndByViewersOnceKept(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, ed, vic := w.user("Ada", auth.RoleEditor), w.user("Ed", auth.RoleEditor), w.user("Vic", auth.RoleViewer)
	run, _ := w.answered(ada, map[string]any{"prompt": "Why is checkout slow?"}, nil)
	private := w.row(w.ask(ada, "And payments?")).ID
	reads := func(when string, by auth.Principal, want bool) {
		t.Helper()
		got, err := w.svc.ReadableRuns(t.Context(), by, []pgtype.UUID{run.ID, private})
		if err != nil || got[run.ID] != want || got[private] {
			t.Errorf("%s %s reads %v, %v; want the proposed run %v and never the other", when, by.Name, got, err, want)
		}
	}
	reads("before the proposal", ed, false)

	w.d.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, body, created_by_kind, created_by_id, created_by_name, run_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'run', 'requested', 0, jsonb_build_object('run_id', $2::text), 'user', $3, 'Ada', $2::uuid)`, w.observation(pgtype.UUID{}, ada), run.ID, mustUUID(t, ada.ID))
	reads("once proposed", ed, true)
	reads("once proposed", vic, false)
	if whole, err := w.svc.MayReadRuns(t.Context(), ed, []pgtype.UUID{run.ID}); err != nil || whole[run.ID] {
		t.Errorf("a proposed answer opens the whole run: %v, %v", whole, err)
	}

	w.d.Exec(t, `UPDATE observation_blocks SET state = 'live' WHERE run_id = $1`, run.ID)
	reads("once kept", vic, true)
}
