package revisions

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/health/repairprompt"
)

func TestADraftReadsOpenWhileAFinishedRunHoldsItHoweverTheRunEnded(t *testing.T) {
	t.Parallel()
	next := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	for _, tc := range []struct {
		name  string
		facts draftFacts
		want  DraftState
		shown bool
	}{
		{"a succeeded run that kept it", draftFacts{run: StateSucceeded, marked: true, kept: true, held: true}, DraftOpen, true},
		{"a failed follow-up that took it", draftFacts{run: StateFailed, held: true}, DraftOpen, true},
		{"a canceled follow-up that took it", draftFacts{run: StateCanceled, held: true}, DraftOpen, true},
		{"a follow-up still building on it", draftFacts{run: StateRunning, held: true}, "", false},
		{"a marked run before its success", draftFacts{run: StateRunning, marked: true, kept: true, held: true}, DraftOpen, true},
		{"a run whose draft a later run took", draftFacts{run: StateSucceeded, marked: true, kept: true, carriedTo: next}, DraftCarried, true},
		{"a failed run whose draft its retry took", draftFacts{run: StateFailed, carriedTo: next}, DraftCarried, true},
		{"a saved draft", draftFacts{run: StateSucceeded, kept: true, committed: pgtype.Text{String: committedVersion, Valid: true}, version: pgtype.Int4{Int32: 3, Valid: true}}, DraftSaved, true},
		{"a proposed draft", draftFacts{run: StateSucceeded, kept: true, committed: pgtype.Text{String: committedProposal, Valid: true}, proposal: next}, DraftProposed, true},
		{"a discarded draft", draftFacts{run: StateSucceeded, marked: true, kept: true, committed: pgtype.Text{String: committedDraft, Valid: true}}, DraftDiscarded, true},
		{"a run that never kept one", draftFacts{run: StateFailed}, "", false},
	} {
		if got, shown := draftStateOf(tc.facts); got != tc.want || shown != tc.shown {
			t.Errorf("%s = %q %v, want %q %v", tc.name, got, shown, tc.want, tc.shown)
		}
	}
}

func TestOnlyAUsersOwnReviseOutsideProposeModeAndRepairsKeepsADraft(t *testing.T) {
	t.Parallel()
	direct, propose := t.Context(), grantmode.With(t.Context(), grantmode.Propose)
	user, key := string(auth.KindUser), string(auth.KindServiceAccount)
	for _, tc := range []struct {
		name  string
		keeps bool
		got   bool
	}{
		{"a user's revise", true, KeepsDraft(direct, user, "add a latency row")},
		{"a service account's revise", false, KeepsDraft(direct, key, "add a latency row")},
		{"a revise under a propose-mode grant", false, KeepsDraft(propose, user, "add a latency row")},
		{"a health repair", false, KeepsDraft(direct, user, repairprompt.Prefix+"\n- panel up fails")},
		{"a repair of unverified panels", false, KeepsDraft(direct, user, repairprompt.Unverified)},
	} {
		if tc.got != tc.keeps {
			t.Errorf("%s keeps a draft = %v, want %v", tc.name, tc.got, tc.keeps)
		}
	}
}
