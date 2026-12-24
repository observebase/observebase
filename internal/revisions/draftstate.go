package revisions

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/health/repairprompt"
	"github.com/observebase/observebase/internal/lifecycle"
)

func KeepsDraft(ctx context.Context, requestedByKind, prompt string) bool {
	return requestedByKind == string(auth.KindUser) && grantmode.From(ctx) != grantmode.Propose && !repairprompt.Any(prompt)
}

type DraftState string

const (
	DraftOpen      DraftState = "open"
	DraftCarried   DraftState = "carried"
	DraftSaved     DraftState = "saved"
	DraftProposed  DraftState = "proposed"
	DraftDiscarded DraftState = "discarded"
)

var DraftStates = lifecycle.Derived{Name: "draft", States: []lifecycle.DerivedState{
	{Name: string(DraftOpen), When: "The run has finished and holds its requester's unsaved draft of the dashboard, shown only to them on the dashboard until they save or discard it."},
	{Name: string(DraftCarried), When: "A later run of the same requester on the dashboard took the draft and builds on it (`carried_to` names that run)."},
	{Name: string(DraftSaved), When: "The requester saved the draft as the version in `version`."},
	{Name: string(DraftProposed), When: "The requester, who may only propose, saved the draft as the proposal in `proposal_id`."},
	{Name: string(DraftDiscarded), When: "The requester discarded the draft, or the server deleted it with the run's build after `build.expires_at`."},
}}

type draftFacts struct {
	run       State
	marked    bool
	kept      bool
	held      bool
	carriedTo pgtype.UUID
	committed pgtype.Text
	version   pgtype.Int4
	proposal  pgtype.UUID
}

func draftFactsOf(row dbsqlc.ListAgentRequestBuildStateRow) draftFacts {
	return draftFacts{
		run:       State(row.RunState),
		marked:    row.CommittedKind.String == committedDraft,
		kept:      row.DraftKept,
		held:      row.DraftHeld,
		carriedTo: row.DraftCarriedTo,
		committed: row.CommittedKind,
		version:   row.CommittedVersion,
		proposal:  row.ProposalID,
	}
}

func draftStateOf(f draftFacts) (DraftState, bool) {
	switch {
	case f.held && (f.run.Terminal() || f.marked):
		return DraftOpen, true
	case f.carriedTo.Valid:
		return DraftCarried, true
	case !f.kept:
		return "", false
	case f.committed.String == committedVersion && f.version.Valid:
		return DraftSaved, true
	case f.committed.String == committedProposal && f.proposal.Valid:
		return DraftProposed, true
	}
	return DraftDiscarded, true
}

type draftJSON struct {
	State      DraftState `json:"state"`
	Summary    string     `json:"summary"`
	CarriedTo  *string    `json:"carried_to"`
	Version    *int       `json:"version"`
	ProposalID *string    `json:"proposal_id"`
}

func newDraftJSON(row dbsqlc.ListAgentRequestBuildStateRow) *draftJSON {
	f := draftFactsOf(row)
	state, ok := draftStateOf(f)
	if !ok {
		return nil
	}
	out := &draftJSON{State: state, Summary: row.DraftSummary}
	switch state {
	case DraftCarried:
		out.CarriedTo = optionalUUID(f.carriedTo)
	case DraftSaved:
		out.Version = new(int(f.version.Int32))
	case DraftProposed:
		out.ProposalID = optionalUUID(f.proposal)
	}
	return out
}
