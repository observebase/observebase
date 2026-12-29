package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type AgentFeed struct {
	ID           pgtype.UUID
	AgentID      pgtype.UUID
	AgentName    string
	ShowsResults bool
}

func (s *Service) AgentFeed(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (AgentFeed, error) {
	row, err := s.db.Queries().GetAgentFeed(ctx, chatID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return AgentFeed{}, nil
	case err != nil:
		return AgentFeed{}, fmt.Errorf("read the feed of an agent chat: %w", err)
	}
	feed := AgentFeed{ID: row.ID, AgentID: row.AgentID, AgentName: row.AgentName}
	if !row.ObservationID.Valid {
		return feed, nil
	}
	switch _, _, err := s.observationAccess(ctx, row.ObservationID, by); {
	case errors.Is(err, ErrObservationNotFound), errors.Is(err, ErrForbidden):
		return feed, nil
	case err != nil:
		return AgentFeed{}, err
	}
	feed.ShowsResults = true
	return feed, nil
}
