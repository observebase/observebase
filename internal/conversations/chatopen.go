package conversations

import (
	"context"
	"fmt"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (r *Runs) OpenChat(ctx context.Context, q *dbsqlc.Queries, chat revisions.ChatOpening) error {
	if chat.OwnerKind == string(auth.KindServiceAccount) {
		if _, err := revisions.AgentOf(ctx, q, revisions.Assignee{Kind: revisions.AssignServiceAccount, ID: chat.OwnerID}); err != nil {
			return fmt.Errorf("give the chat's owner an agent row: %w", err)
		}
	}
	if err := q.InsertChatConversation(ctx, dbsqlc.InsertChatConversationParams{
		ID: chat.ID, OwnerKind: chat.OwnerKind, OwnerID: chat.OwnerID,
		DashboardID: chat.DashboardID, ObservationID: chat.ObservationID, ProposalID: chat.ProposalID, AgentID: chat.AgentID, Scope: chat.Scope,
	}); err != nil {
		return fmt.Errorf("create the chat's conversation: %w", err)
	}
	return nil
}
