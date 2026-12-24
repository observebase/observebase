package revisions

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type ThreadReader func(ctx context.Context, by auth.Principal, messageIDs []pgtype.UUID) (map[pgtype.UUID]bool, error)

func (s *Service) ReadThreadsWith(read ThreadReader) {
	s.threadReads = read
}

func (s *Service) readableThreads(ctx context.Context, by auth.Principal, messageIDs ...pgtype.UUID) map[pgtype.UUID]bool {
	if s.threadReads == nil || len(messageIDs) == 0 {
		return nil
	}
	readable, err := s.threadReads(ctx, by, messageIDs)
	if err != nil {
		return nil
	}
	return readable
}

type SharedChatReader func(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (customAgent pgtype.UUID, err error)

func (s *Service) ReadSharedChatsWith(read SharedChatReader) {
	s.sharedChats = read
}

type sharedChatJSON struct {
	ID            string  `json:"id"`
	ThreadID      string  `json:"thread_id"`
	CustomAgentID *string `json:"custom_agent_id"`
}

func threadRootOf(row Run) pgtype.UUID {
	if row.ThreadID.Valid {
		return row.ThreadID
	}
	return row.MessageID
}

func (s *Service) sharedChatShownTo(ctx context.Context, row Run, caller auth.Principal) (*sharedChatJSON, error) {
	root := threadRootOf(row)
	if s.sharedChats == nil || row.ChatID.Valid || !row.ConversationID.Valid || !root.Valid {
		return nil, nil
	}
	agent, err := s.sharedChats(ctx, caller, row.ConversationID)
	switch {
	case errors.Is(err, ErrChatNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read the shared chat a run is in: %w", err)
	}
	return &sharedChatJSON{ID: row.ConversationID.String(), ThreadID: root.String(), CustomAgentID: optionalUUID(agent)}, nil
}

type deletedAgentJSON struct {
	Name string `json:"name"`
}

func (s *Service) deletedAgent(ctx context.Context, row Run) (*deletedAgentJSON, error) {
	if !row.AgentID.Valid {
		return nil, nil
	}
	_, err := s.db.Queries().GetResponderAgent(ctx, row.AgentID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return &deletedAgentJSON{Name: row.AgentName}, nil
	case err != nil:
		return nil, fmt.Errorf("read the agent a run was assigned to: %w", err)
	}
	return nil, nil
}

var actionsThatNeedTheAgent = []string{string(ActionRerun), string(ActionRetry), string(ActionContinue), string(ActionResume), string(ActionAnswer)}

func withoutActionsThatNeedTheAgent(actions []string) []string {
	return slices.DeleteFunc(slices.Clone(actions), func(action string) bool { return slices.Contains(actionsThatNeedTheAgent, action) })
}
