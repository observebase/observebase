package dashboards

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/pkg/spec"
)

var ErrNotADraft = errors.New("the build is not an unsaved draft")

type DraftSaving string

const (
	DraftSavesVersion  DraftSaving = "version"
	DraftSavesProposal DraftSaving = "proposal"
)

type Draft struct {
	RunID         pgtype.UUID
	Saves         int
	BaseVersion   int
	Summary       string
	PanelsChanged []string
	CanSave       DraftSaving
}

type SavedDraft struct {
	Dashboard Dashboard
	Version   Version
	Proposal  *ProposalRef
	Replayed  bool
}

func (s *Service) DraftOf(ctx context.Context, by auth.Principal, access folders.DashboardAccess, dashboardID pgtype.UUID) (*Draft, error) {
	requester, err := db.ParseUUID(by.ID)
	if err != nil {
		return nil, fmt.Errorf("draft requester id: %w", err)
	}
	row, err := s.store.db.Queries().GetDraftBuildOf(ctx, dbsqlc.GetDraftBuildOfParams{DashboardID: dashboardID, RequestedByKind: string(by.Kind), RequestedByID: requester})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get draft build: %w", err)
	}
	built, err := decodeSpec(row.Spec)
	if err != nil {
		return nil, err
	}
	base, err := s.VersionSpec(ctx, dashboardID, int(row.BaseVersion.Int32))
	if err != nil {
		return nil, err
	}
	return &Draft{
		RunID:         row.RunID,
		Saves:         int(row.Saves),
		BaseVersion:   int(row.BaseVersion.Int32),
		Summary:       row.Summary,
		PanelsChanged: changedPanels(base, built),
		CanSave:       draftSavingFor(ctx, access.Abilities),
	}, nil
}

func changedPanels(base, next *spec.Dashboard) []string {
	ids := []string{}
	for _, c := range spec.Changes(base, next) {
		if c.Kind == spec.UnitPanel && c.Change != spec.ChangeRemoved && !slices.Contains(ids, c.ID) {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

func draftSavingFor(ctx context.Context, a folders.Abilities) DraftSaving {
	switch {
	case !a.Comment:
		return ""
	case mustPropose(ctx, a):
		return DraftSavesProposal
	}
	return DraftSavesVersion
}

func (s *Service) SaveDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (SavedDraft, error) {
	if saved, replayed, err := s.savedDraft(ctx, by, requestID); err != nil || replayed {
		return saved, err
	}
	build, err := s.ownDraft(ctx, by, requestID)
	if err != nil {
		return SavedDraft{}, err
	}
	access, err := s.need(ctx, by, build.DashboardID, folders.NeedView)
	if err != nil {
		return SavedDraft{}, err
	}
	if access.Provisioned {
		return SavedDraft{}, folders.ErrProvisioned
	}
	if build.origin.Kind != "" {
		ctx = origin.With(ctx, build.origin)
	}
	switch draftSavingFor(ctx, access.Abilities) {
	case DraftSavesProposal:
		return s.proposeDraft(ctx, by, build, access)
	case DraftSavesVersion:
		return s.saveDraftVersion(ctx, by, build)
	}
	return SavedDraft{}, forbidden.Need(folders.ErrForbidden, forbidden.NeedsAccess("comment", access.Folder.Title))
}

func (s *Service) savedDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (SavedDraft, bool, error) {
	dash, ver, saved, err := s.store.savedByRequest(ctx, requestID, pgtype.UUID{})
	if err != nil || saved {
		if saved {
			dash, err = s.placed(ctx, by, dash)
		}
		return SavedDraft{Dashboard: dash, Version: ver, Replayed: saved}, saved, err
	}
	row, err := s.store.db.Queries().GetRunProposal(ctx, requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return SavedDraft{}, false, nil
	}
	if err != nil {
		return SavedDraft{}, false, fmt.Errorf("get run proposal: %w", err)
	}
	access, err := s.need(ctx, by, row.DashboardID, folders.NeedView)
	if err != nil {
		return SavedDraft{}, false, err
	}
	dash, _, err = s.store.latest(ctx, row.DashboardID)
	if err != nil {
		return SavedDraft{}, false, err
	}
	return SavedDraft{Dashboard: dash.WithAccess(access), Proposal: &ProposalRef{ID: row.ID.String(), Revision: int(row.Revision)}, Replayed: true}, true, nil
}

func (s *Service) ownDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (Build, error) {
	build, found, err := s.viewRow(ctx, requestID)
	switch {
	case err != nil:
		return Build{}, err
	case !found, !build.requestedBy(by), !build.DashboardID.Valid:
		return Build{}, ErrBuildNotFound
	case !build.Unsaved:
		return Build{}, ErrNotADraft
	}
	return build, nil
}

func (s *Service) saveDraftVersion(ctx context.Context, by auth.Principal, draft Build) (SavedDraft, error) {
	for try := 1; ; try++ {
		dash, ver, replayed, err := s.saveDraftOnce(ctx, by, draft)
		var conflict *ConflictError
		if errors.As(err, &conflict) && len(conflict.Conflicts) == 0 && try < maxMergeAttempts {
			continue
		}
		return SavedDraft{Dashboard: dash, Version: ver, Replayed: replayed}, err
	}
}

func (s *Service) saveDraftOnce(ctx context.Context, by auth.Principal, draft Build) (Dashboard, Version, bool, error) {
	_, latest, err := s.Get(ctx, draft.DashboardID)
	if err != nil {
		return Dashboard{}, Version{}, false, err
	}
	onto := draft
	if latest.Number != draft.BaseVersion {
		merged, conflicts, err := s.mergedOnto(ctx, by, draft, latest)
		if len(conflicts) > 0 {
			return Dashboard{}, Version{}, false, &ConflictError{Latest: latest.Number, Conflicts: conflicts}
		}
		if err != nil {
			return Dashboard{}, Version{}, false, err
		}
		onto = merged
	}
	note, err := s.describeBuild(ctx, onto)
	if err != nil {
		return Dashboard{}, Version{}, false, err
	}
	return s.commitBuild(ctx, by, onto, note, func(q *dbsqlc.Queries, dashboardID pgtype.UUID, _ int) error {
		if err := settleDraft(ctx, q, draft); err != nil {
			return err
		}
		if _, err := q.SettleSavedDraft(ctx, draft.RequestID); err != nil {
			return fmt.Errorf("settle saved draft: %w", err)
		}
		return nil
	})
}

func (s *Service) proposeDraft(ctx context.Context, by auth.Principal, draft Build, access folders.DashboardAccess) (SavedDraft, error) {
	if s.proposer == nil {
		return SavedDraft{}, folders.ErrForbidden
	}
	if err := s.refuseRemovals(ctx, draft.DashboardID, draft.BaseVersion, draft.Spec); err != nil {
		return SavedDraft{}, err
	}
	base, err := s.VersionSpec(ctx, draft.DashboardID, draft.BaseVersion)
	if err != nil {
		return SavedDraft{}, err
	}
	note, err := s.describeBuild(ctx, draft)
	if err != nil {
		return SavedDraft{}, err
	}
	ref, err := s.proposer(ctx, by, ProposeInput{
		DashboardID: draft.DashboardID,
		BaseVersion: draft.BaseVersion,
		Spec:        draft.Spec,
		Summary:     note.summary,
		RequestID:   draft.RequestID,
		Partial:     true,
		Checked:     true,
		QueryCheck:  CheckOf(base, draft.Spec, draft.Unverified),
		Awaits:      AwaitsEditors,
		InTx:        func(q *dbsqlc.Queries) error { return settleDraft(ctx, q, draft) },
	})
	if err != nil {
		return SavedDraft{}, err
	}
	dash, _, err := s.store.latest(ctx, draft.DashboardID)
	if err != nil {
		return SavedDraft{}, err
	}
	return SavedDraft{Dashboard: dash.WithAccess(access), Proposal: &ref}, nil
}

func (s *Service) DiscardDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) error {
	draft, err := s.ownDraft(ctx, by, requestID)
	if err != nil {
		return err
	}
	return s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		return settleDraft(ctx, q, draft)
	})
}

func settleDraft(ctx context.Context, q *dbsqlc.Queries, draft Build) error {
	err := q.NoteRunDraft(ctx, dbsqlc.NoteRunDraftParams{ID: draft.RequestID, DashboardID: draft.DashboardID, BaseVersion: httpapi.Int32(draft.BaseVersion), Summary: draft.Summary})
	if err != nil {
		return fmt.Errorf("note run draft: %w", err)
	}
	deleted, err := q.DeleteDraftBuild(ctx, draft.RequestID)
	if err != nil {
		return fmt.Errorf("delete draft build: %w", err)
	}
	if deleted != 1 {
		return ErrBuildNotSavable
	}
	ev := events.Event{Type: events.TypeRevisionUpdated, DashboardID: draft.DashboardID.String(), RevisionID: draft.RequestID.String(), Status: draftEventStatus(draft.runState)}
	return events.Notify(ctx, q, 0, &ev)
}

func draftEventStatus(state string) string {
	if state == "succeeded" {
		return state
	}
	return "failed"
}
