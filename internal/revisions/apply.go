package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

const (
	appliesFindingIndex = "runs_applies_run_key"
	CodeAlreadyApplied  = "already_applied"
)

var (
	ErrFindingApplied  = errors.New("the suggested change of this answer is already being applied")
	ErrFindingNotFound = errors.New("finding not found")
)

type ApplyParams struct {
	FindingID       pgtype.UUID
	DashboardID     pgtype.UUID
	Answered        Run
	Change          string
	CommentID       pgtype.UUID
	PanelID         string
	ThreadMessageID pgtype.UUID
	Point           Point
	By              auth.Principal
}

func (s *Service) EnqueueApply(ctx context.Context, q *dbsqlc.Queries, p ApplyParams) (Run, error) {
	assignee := assigneeOf(p.Answered)
	if assignee.builtin() && !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	if err := s.checkAssignee(ctx, q, assignee, p.By); err != nil {
		return Run{}, err
	}
	latest, err := q.GetDashboardLatestVersion(ctx, p.DashboardID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Run{}, ErrDashboardNotFound
	case err != nil:
		return Run{}, fmt.Errorf("read latest dashboard version: %w", err)
	}
	return s.enqueue(ctx, q, EnqueueParams{
		DashboardID:      p.DashboardID,
		CommentID:        p.CommentID,
		Prompt:           p.Change,
		PanelID:          p.PanelID,
		BaseVersion:      int(latest),
		By:               p.By,
		Assignee:         assignee,
		ThreadMessageID:  p.ThreadMessageID,
		Point:            p.Point,
		AppliesFindingID: p.FindingID,
	})
}

func (s *Service) RunApplying(ctx context.Context, findingID pgtype.UUID) (Run, bool, error) {
	q := s.db.Queries()
	applying, err := q.GetRunApplyingFinding(ctx, findingID)
	row, err := LoadRunOf(ctx, q, applying, err)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Run{}, false, nil
	case err != nil:
		return Run{}, false, fmt.Errorf("read the run applying a finding: %w", err)
	}
	return row, true, nil
}

func (s *Service) suggestedChange(ctx context.Context, by auth.Principal, req StartRequest) (pgtype.UUID, string, error) {
	switch {
	case req.Kind == nil || *req.Kind != KindRevise:
		return pgtype.UUID{}, "", refused("applies_finding_id needs kind revise")
	case req.DashboardID == nil:
		return pgtype.UUID{}, "", refused("kind revise needs dashboard_id")
	}
	findingID, err := uuidField("applies_finding_id", req.AppliesFindingID)
	if err != nil {
		return pgtype.UUID{}, "", err
	}
	dashboardID, err := uuidField("dashboard_id", req.DashboardID)
	if err != nil {
		return pgtype.UUID{}, "", err
	}
	answered, change, findingID, err := s.answerSuggesting(ctx, by, findingID)
	if err != nil {
		return pgtype.UUID{}, "", err
	}
	inChat, err := uuidField("chat_id", req.ChatID)
	if err != nil {
		return pgtype.UUID{}, "", err
	}
	switch {
	case answered.DashboardID != dashboardID:
		return pgtype.UUID{}, "", refused("applies_finding_id must be an answer about dashboard_id")
	case inChat.Valid && answered.ChatID != inChat:
		return pgtype.UUID{}, "", refused("applies_finding_id must be an answer in chat_id")
	case !change.Valid:
		return pgtype.UUID{}, "", refused("the answer applies_finding_id names suggests no change to the dashboard")
	}
	prompt, err := CheckPrompt("suggested_change", change.String)
	if err != nil {
		return pgtype.UUID{}, "", &StartError{Message: err.Error(), Cause: err}
	}
	return findingID, prompt, nil
}

func (s *Service) answerSuggesting(ctx context.Context, by auth.Principal, id pgtype.UUID) (Run, pgtype.Text, pgtype.UUID, error) {
	found, err := s.db.Queries().GetFinding(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Run{}, pgtype.Text{}, pgtype.UUID{}, ErrFindingNotFound
	case err != nil:
		return Run{}, pgtype.Text{}, pgtype.UUID{}, fmt.Errorf("read finding: %w", err)
	case !found.Answer.RunID.Valid:
		return Run{}, pgtype.Text{}, pgtype.UUID{}, ErrFindingNotFound
	}
	answered, err := s.GetObservebase(ctx, found.Answer.RunID, by)
	if err == nil {
		err = s.checkVisible(ctx, answered.DashboardID, by)
	}
	switch {
	case errors.Is(err, ErrRequestNotFound), errors.Is(err, folders.ErrNoAccess):
		return Run{}, pgtype.Text{}, pgtype.UUID{}, ErrFindingNotFound
	case err != nil:
		return Run{}, pgtype.Text{}, pgtype.UUID{}, err
	}
	return answered, found.Answer.SuggestedChange, found.Answer.ID, nil
}

func (s *Service) applyingRun(ctx context.Context, by auth.Principal, findingID pgtype.UUID) (Started, bool, error) {
	row, found, err := s.RunApplying(ctx, findingID)
	switch {
	case err != nil || !found:
		return Started{}, found, err
	case !sameActor(requesterOf(row), by):
		return Started{}, true, ErrFindingApplied
	}
	return Started{Run: row, Replayed: true}, true, nil
}
