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

type runnableAgents map[revisions.Assignee]bool

func (s *Service) runnableAmong(ctx context.Context, by auth.Principal, mentions Mentions) (runnableAgents, error) {
	rows, err := s.agentRowsOf(ctx, s.db.Queries(), mentions)
	if errors.Is(err, errInvalidMention) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	runnable := runnableAgents{}
	for _, m := range rows.resolve(mentions).Agents() {
		agent := assigneeOf(m)
		if runnable[agent], err = s.mayRun(ctx, by, agent); err != nil {
			return nil, err
		}
	}
	return runnable, nil
}

func (s *Service) mayRun(ctx context.Context, by auth.Principal, agent revisions.Assignee) (bool, error) {
	switch agent.Kind {
	case revisions.AssignA2A:
		return s.mayRunA2A(ctx, by, agent.ID)
	case assignCustom:
		return s.mayRunSaved(ctx, by, Mention{CustomAgentID: agent.ID})
	}
	return true, nil
}

func mentionableSaved(ctx context.Context, q *dbsqlc.Queries, m Mention) (string, error) {
	row, err := readMentionedAgent(ctx, q, m.CustomAgentID, true)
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
	return r.prepared.reach(agent), nil
}
