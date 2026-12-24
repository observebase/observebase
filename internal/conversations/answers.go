package conversations

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type Answer struct {
	RunID           string
	FindingID       string
	Title           string
	Markdown        string
	EvidencePanels  int
	SuggestedChange string
	ObservationID   string
	CanSave         bool
	Finding         json.RawMessage
	Run             *revisions.RunSummary
}

type RunGate interface {
	ShownAnswers(ctx context.Context, runs []pgtype.UUID, by auth.Principal) (map[pgtype.UUID]revisions.RunSummary, error)
}

type AnswerReader interface {
	RunAnswers(ctx context.Context, by auth.Principal, runs []pgtype.UUID) (map[pgtype.UUID]Answer, error)
}

type answerReads struct {
	runs    RunGate
	answers AnswerReader
}

func (s *Service) ReadAnswersWith(runs RunGate, answers AnswerReader) {
	s.answers = &answerReads{runs: runs, answers: answers}
}

func (s *Service) answersOf(ctx context.Context, by auth.Principal, messages []threadMessage) (map[pgtype.UUID]Answer, error) {
	if s.answers == nil {
		return nil, nil
	}
	runs, err := s.answeredRuns(ctx, messages)
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	shown, err := s.answers.runs.ShownAnswers(ctx, runs, by)
	if err != nil || len(shown) == 0 {
		return nil, err
	}
	answers, err := s.answers.answers.RunAnswers(ctx, by, slices.Collect(maps.Keys(shown)))
	if err != nil {
		return nil, err
	}
	for run, answer := range answers {
		summary := shown[run]
		answer.Run = &summary
		answers[run] = answer
	}
	return answers, nil
}

func (s *Service) answeredRuns(ctx context.Context, messages []threadMessage) ([]pgtype.UUID, error) {
	var replied []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, m := range messages {
		if run := m.RunID; run.Valid && !seen[run] {
			seen[run] = true
			replied = append(replied, run)
		}
	}
	if len(replied) == 0 {
		return nil, nil
	}
	answered, err := s.db.Queries().ListAnsweredRuns(ctx, replied)
	if err != nil {
		return nil, fmt.Errorf("list the page's runs that saved an answer: %w", err)
	}
	return answered, nil
}

func answerOf(answers map[pgtype.UUID]Answer, row threadMessage) *Answer {
	if !row.RunID.Valid {
		return nil
	}
	if a, ok := answers[row.RunID]; ok {
		return &a
	}
	return nil
}

func messagesOf(rows []listedMessage) []threadMessage {
	out := make([]threadMessage, len(rows))
	for i, r := range rows {
		out[i] = r.ThreadMessage
	}
	return out
}
