package subject

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func OpenShared(ctx context.Context, q *dbsqlc.Queries, kind Kind, id pgtype.UUID) (pgtype.UUID, error) {
	find := dbsqlc.GetSharedConversationParams{SubjectKind: string(kind), SubjectID: id}
	conversation, err := q.GetSharedConversation(ctx, find)
	if !errors.Is(err, pgx.ErrNoRows) {
		return conversation, sharedFailure(err)
	}
	conversation, err = q.InsertSharedConversation(ctx, dbsqlc.InsertSharedConversationParams(find))
	if errors.Is(err, pgx.ErrNoRows) {
		conversation, err = q.GetSharedConversation(ctx, find)
	}
	return conversation, sharedFailure(err)
}

func sharedFailure(err error) error {
	if err != nil {
		return fmt.Errorf("find the shared conversation: %w", err)
	}
	return nil
}
