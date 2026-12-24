package subject

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	Home  Kind = "home"
	Agent Kind = "agent"
)

type Deletion struct {
	annotation pgtype.UUID
}

func Deleting(ctx context.Context, q *dbsqlc.Queries, kind Kind, id pgtype.UUID) error {
	if _, err := q.DeleteSharedConversationsOfSubject(ctx, dbsqlc.DeleteSharedConversationsOfSubjectParams{SubjectKind: string(kind), SubjectID: id}); err != nil {
		return fmt.Errorf("delete the conversations of the deleted subject: %w", err)
	}
	return nil
}

func DeletingAnnotation(ctx context.Context, q *dbsqlc.Queries, dashboard pgtype.UUID) (Deletion, error) {
	kind := Home
	if dashboard.Valid {
		kind = Dashboard
	}
	conversation, err := q.GetSharedConversation(ctx, dbsqlc.GetSharedConversationParams{SubjectKind: string(kind), SubjectID: dashboard})
	if errors.Is(err, pgx.ErrNoRows) {
		return Deletion{}, nil
	}
	if err != nil {
		return Deletion{}, fmt.Errorf("find the conversation of the deleted annotation: %w", err)
	}
	return Deletion{annotation: conversation}, nil
}

func (d Deletion) Done(ctx context.Context, q *dbsqlc.Queries) error {
	if !d.annotation.Valid {
		return nil
	}
	if err := q.DeleteMessagesOfDeletedThreads(ctx, d.annotation); err != nil {
		return fmt.Errorf("delete the messages of the deleted threads: %w", err)
	}
	return nil
}
