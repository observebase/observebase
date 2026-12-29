package revisions

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type chatWriter struct{}

func (chatWriter) OpenChat(ctx context.Context, q *dbsqlc.Queries, chat ChatOpening) error {
	return q.InsertChatConversation(ctx, dbsqlc.InsertChatConversationParams{
		ID: chat.ID, OwnerKind: chat.OwnerKind, OwnerID: chat.OwnerID,
		DashboardID: chat.DashboardID, ObservationID: chat.ObservationID, ProposalID: chat.ProposalID, AgentID: chat.AgentID, Scope: chat.Scope,
	})
}

func (chatWriter) RunEnded(context.Context, *dbsqlc.Queries, Run) error { return nil }

func (chatWriter) QuestionAnswered(context.Context, *dbsqlc.Queries, pgtype.UUID, string) error {
	return nil
}

func (chatWriter) AgentAsked(context.Context, *dbsqlc.Queries, Run, string) (pgtype.UUID, error) {
	return pgtype.UUID{}, nil
}

func (chatWriter) RetryReplies(context.Context, *dbsqlc.Queries) ([]Run, error) { return nil, nil }

func (chatWriter) AbandonReplies(context.Context, *dbsqlc.Queries) (int64, error) { return 0, nil }
