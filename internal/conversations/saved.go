package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (s *Service) mayRunSaved(ctx context.Context, by auth.Principal, m Mention) (bool, error) {
	if s.choices == nil {
		return false, nil
	}
	may, err := s.choices.MayChoose(ctx, by, nil, agentsview.PurposeCommentAgent, m.CustomAgentID)
	if err != nil {
		return false, fmt.Errorf("check who may run the mentioned custom agent: %w", err)
	}
	return may, nil
}

func (s *Service) mentionableSaved(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, m Mention, lock bool) (string, error) {
	may, err := s.mayRunSaved(ctx, by, m)
	if err != nil {
		return "", err
	}
	if !may {
		return "", errInvalidMention
	}
	row, err := readMentionedAgent(ctx, q, m.CustomAgentID, lock)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !row.saved {
		return "", errInvalidMention
	}
	if err != nil {
		return "", fmt.Errorf("read the mentioned custom agent: %w", err)
	}
	return row.name, nil
}

func (r *ask) savedReach(q *dbsqlc.Queries, agent revisions.Assignee) (reach, error) {
	row, err := q.MentionableAgentRow(r.ctx, agent.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !row.Saved {
		return reachGone, nil
	}
	if err != nil {
		return reachGone, fmt.Errorf("read the thread's agent: %w", err)
	}
	may, err := r.asks.service.mayRunSaved(r.ctx, r.by, Mention{CustomAgentID: agent.ID})
	if err != nil {
		return reachGone, err
	}
	if !may {
		return reachNotYours, nil
	}
	return reachable, nil
}
