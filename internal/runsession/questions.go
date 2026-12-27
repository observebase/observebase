package runsession

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/agent/brief"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/revisions"
)

func (sess *session) settledQuestions(ctx context.Context) ([]tools.BriefQuestion, error) {
	asked, err := revisions.AskedByRun(ctx, sess.q, sess.id)
	if err != nil {
		return nil, err
	}
	out := make([]tools.BriefQuestion, 0, len(asked))
	for _, a := range asked {
		if a.State == revisions.QuestionOpen {
			continue
		}
		question := tools.BriefQuestion{State: a.State, Questions: a.Questions, Answers: a.Answers, WaitedSeconds: int(a.Waited().Seconds())}
		if a.Answers == nil {
			question.Answers = []revisions.QuestionAnswer{}
		}
		if a.Reply != "" {
			question.Reply = &a.Reply
		}
		if a.AnsweredByName != "" {
			question.AnsweredBy = &a.AnsweredByName
		}
		out = append(out, question)
	}
	return out, nil
}

func (sess *session) savedConversation(ctx context.Context, why brief.Reason) (*tools.BriefResume, error) {
	if why != brief.Answered {
		return nil, nil
	}
	saved, err := sess.q.SavedRunConversation(ctx, sess.id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(saved) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the saved conversation of a run: %w", err)
	}
	return &tools.BriefResume{Conversation: saved}, nil
}

func (sess *session) dropUsedConversation(ctx context.Context) error {
	if !sess.state.Resumes || sess.state.Usage.ModelCalls == 0 {
		return nil
	}
	sess.state.Resumes = false
	if err := sess.q.DropSavedRunConversation(ctx, sess.id); err != nil {
		return fmt.Errorf("drop the saved conversation of a run: %w", err)
	}
	return nil
}
