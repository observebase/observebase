package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/livetext"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
)

func textOf(store *livetext.Store) func(context.Context, pgtype.UUID) (string, bool, error) {
	return func(ctx context.Context, runID pgtype.UUID) (string, bool, error) {
		text, found, err := store.Read(ctx, runID)
		return text.Text, found, err
	}
}

func savedFindingURL(base links.Base) func(context.Context, answers.Answer) string {
	return func(ctx context.Context, f answers.Answer) string {
		if !f.Saved() {
			return ""
		}
		return links.Observation(base.For(ctx), f.ObservationID)
	}
}

func findingsOfRuns(service *answers.Service, findingURL func(ctx context.Context, f answers.Answer) string) func(context.Context, auth.Principal, []pgtype.UUID) (map[pgtype.UUID]json.RawMessage, error) {
	return func(ctx context.Context, by auth.Principal, runs []pgtype.UUID) (map[pgtype.UUID]json.RawMessage, error) {
		found, err := service.ForRequests(ctx, by, runs)
		if err != nil {
			return nil, err
		}
		findings := make(map[pgtype.UUID]json.RawMessage, len(found))
		for _, f := range found {
			run, err := db.ParseUUID(f.AgentRequestID)
			if err != nil {
				return nil, fmt.Errorf("answer run id: %w", err)
			}
			if findings[run], err = json.Marshal(answers.JSONOf(f, findingURL(ctx, f))); err != nil {
				return nil, fmt.Errorf("encode the answer of a run: %w", err)
			}
		}
		return findings, nil
	}
}

type threadAnswers struct {
	findings *answers.Service
	url      func(ctx context.Context, f answers.Answer) string
}

func (a threadAnswers) RunAnswers(ctx context.Context, by auth.Principal, runs []pgtype.UUID) (map[pgtype.UUID]conversations.Answer, error) {
	found, err := a.findings.ForRequests(ctx, by, runs)
	if err != nil {
		return nil, err
	}
	read := make(map[pgtype.UUID]conversations.Answer, len(found))
	for _, f := range found {
		run, err := db.ParseUUID(f.AgentRequestID)
		if err != nil {
			return nil, fmt.Errorf("answer run id: %w", err)
		}
		if read[run], err = answerOf(run, f, by, a.url(ctx, f)); err != nil {
			return nil, err
		}
	}
	return read, nil
}

func answerOf(run pgtype.UUID, f answers.Answer, by auth.Principal, url string) (conversations.Answer, error) {
	raw, err := json.Marshal(answers.JSONOf(f, url))
	if err != nil {
		return conversations.Answer{}, err
	}
	return conversations.Answer{
		RunID:           run.String(),
		FindingID:       f.ID,
		Title:           f.Title,
		Markdown:        f.Markdown,
		EvidencePanels:  len(f.Evidence),
		SuggestedChange: f.SuggestedChange,
		ObservationID:   f.ObservationID,
		CanSave:         f.SavableBy(by),
		Finding:         raw,
	}, nil
}

func saveAnswerOf(service *answers.Service) revisions.AnswerSaver {
	return func(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (revisions.SavedAnswer, error) {
		f, outcome, err := service.SaveAsObservation(ctx, by, requestID)
		if err != nil {
			return revisions.SavedAnswer{}, saveAnswerError(err)
		}
		return revisions.SavedAnswer{ObservationID: f.ObservationID, Outcome: string(outcome)}, nil
	}
}

func saveAnswerError(err error) error {
	switch {
	case errors.Is(err, answers.ErrNotFound):
		return revisions.ErrNoAnswer
	case errors.Is(err, answers.ErrRequesterOnly):
		return revisions.ErrNotRequester
	}
	return err
}

func proposeAnswerOf(findings *answers.Service, notes *observations.Service) revisions.AnswerProposer {
	return func(ctx context.Context, by auth.Principal, runID, agentID pgtype.UUID) (revisions.ProposedAnswer, error) {
		if _, found, err := findings.ForRequest(ctx, by, runID); err != nil || !found {
			return revisions.ProposedAnswer{}, cmp.Or(err, revisions.ErrNoAnswer)
		}
		p, err := notes.ProposeAnswer(ctx, by, runID, agentID)
		if errors.Is(err, observations.ErrTooManyBlocks) {
			return revisions.ProposedAnswer{}, revisions.ErrObservationFull
		}
		if err != nil {
			return revisions.ProposedAnswer{}, openObservationError(err)
		}
		return revisions.ProposedAnswer{ObservationID: p.ObservationID.String(), BlockID: p.BlockID.String(), State: string(p.State), Replayed: p.Replayed}, nil
	}
}

type buildStore struct {
	service *dashboards.Service
}

func (b buildStore) ViewBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (revisions.BuildView, error) {
	build, err := b.service.ViewBuild(ctx, by, requestID)
	if err != nil {
		return revisions.BuildView{}, revisionsBuildError(err)
	}
	raw, err := json.Marshal(build.Spec)
	if err != nil {
		return revisions.BuildView{}, fmt.Errorf("marshal build spec: %w", err)
	}
	progress := build.Progress()
	view := revisions.BuildView{
		RequestID:     build.RequestID.String(),
		Saves:         build.Saves,
		PlannedPanels: progress.PlannedPanels,
		Panels:        progress.Panels,
		Spec:          raw,
		UpdatedAt:     httpapi.FormatTime(build.UpdatedAt),
	}
	if build.DashboardID.Valid {
		view.DashboardID, view.BaseVersion = build.DashboardID.String(), build.BaseVersion
	}
	return view, nil
}

func (b buildStore) SaveStoppedBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (revisions.SavedBuild, error) {
	dash, ver, replayed, err := b.service.SaveStoppedBuild(ctx, by, requestID)
	if err != nil {
		return revisions.SavedBuild{}, revisionsBuildError(err)
	}
	return revisions.SavedBuild{DashboardID: dash.ID, Version: ver.Number, Replayed: replayed}, nil
}

func (b buildStore) SaveDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (revisions.SavedBuild, error) {
	saved, err := b.service.SaveDraft(ctx, by, requestID)
	if err != nil {
		return revisions.SavedBuild{}, revisionsBuildError(err)
	}
	out := revisions.SavedBuild{DashboardID: saved.Dashboard.ID, Version: saved.Version.Number, Replayed: saved.Replayed}
	if saved.Proposal != nil {
		out.ProposalID, out.Version = saved.Proposal.ID, 0
	}
	return out, nil
}

func (b buildStore) DiscardDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) error {
	return revisionsBuildError(b.service.DiscardDraft(ctx, by, requestID))
}

type customAgentTools struct{ registry *tools.Registry }

func (t *customAgentTools) Check(ctx context.Context, owner auth.Principal, names []string) error {
	return t.registry.CheckAllowlist(ctx, owner, names)
}

func (t *customAgentTools) Allowable(ctx context.Context, owner auth.Principal) []studio.ToolInfo {
	found := t.registry.AllowableTools(ctx, owner)
	out := make([]studio.ToolInfo, len(found))
	for i, f := range found {
		out[i] = studio.ToolInfo{Name: f.Name, Description: f.Description}
	}
	return out
}

type contextMentionables struct {
	service *conversations.Service
}

func (m contextMentionables) User(ctx context.Context, by auth.Principal, user pgtype.UUID, on revisions.ContextSubject) (string, bool, error) {
	return m.service.ReadableUser(ctx, by, user, on)
}

func (m contextMentionables) Agent(ctx context.Context, by auth.Principal, id string) (string, bool, error) {
	return m.service.ReadableAgent(ctx, by, id)
}

type runObservations struct {
	service *observations.Service
}

func (r runObservations) OpenForRun(ctx context.Context, q *dbsqlc.Queries, in revisions.RunObservationOpen) (pgtype.UUID, error) {
	id, err := r.service.OpenForRun(ctx, q, observations.RunOpen{Run: in.Run, By: in.By, ObservationID: in.ObservationID, Strict: in.Strict})
	return id, openObservationError(err)
}

func openObservationError(err error) error {
	if errors.Is(err, observations.ErrNotFound) {
		return revisions.ErrObservationNotFound
	}
	return err
}

func revisionsBuildError(err error) error {
	var conflict *dashboards.ConflictError
	switch {
	case errors.As(err, &conflict):
		return &revisions.BuildConflictError{Latest: conflict.Latest, Conflicts: conflict.Conflicts}
	case errors.Is(err, dashboards.ErrNoBuild):
		return revisions.ErrNoBuild
	case errors.Is(err, dashboards.ErrBuildNotFound):
		return revisions.ErrBuildNotFound
	case errors.Is(err, dashboards.ErrBuildEmpty):
		return revisions.ErrBuildEmpty
	case errors.Is(err, dashboards.ErrBuildNotSavable):
		return revisions.ErrBuildNotSavable
	case errors.Is(err, dashboards.ErrNotADraft):
		return revisions.ErrNotADraft
	case errors.Is(err, dashboards.ErrNotFound):
		return revisions.ErrDashboardNotFound
	}
	return err
}

func agentChatPlace(agents *studio.Service, places *observations.Service) conversations.AgentChatReader {
	return func(ctx context.Context, by auth.Principal, agent pgtype.UUID) (conversations.Place, error) {
		found, err := agents.Get(ctx, by, agent)
		if errors.Is(err, studio.ErrNotFound) {
			return conversations.Place{}, conversations.ErrNotFound
		}
		if err != nil {
			return conversations.Place{}, err
		}
		unplaced := func() (conversations.Place, error) {
			if by.Role.AtLeast(auth.RoleAdmin) || found.Owner.Kind == by.Kind && found.Owner.ID == by.ID {
				return conversations.Place{ReadOnly: found.DeletedAt != nil}, nil
			}
			return conversations.Place{}, conversations.ErrNotFound
		}
		observation, err := db.ParseUUID(found.ObservationID)
		if err != nil {
			return unplaced()
		}
		placement, err := places.Access(ctx, by, observation)
		switch {
		case errors.Is(err, observations.ErrNotFound), err == nil && !placement.Abilities.View:
			return unplaced()
		case err != nil:
			return conversations.Place{}, err
		}
		return conversations.Place{Folder: placement.Folder.String(), AdminsOnly: placement.AdminsOnly, ReadOnly: found.DeletedAt != nil}, nil
	}
}
