package workspace

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const DefaultID = "00000000-0000-0000-0000-000000000001"

type Workspace struct {
	ID uuid.UUID
}

type contextKey struct{}

func With(ctx context.Context, w Workspace) context.Context {
	return context.WithValue(ctx, contextKey{}, w)
}

func From(ctx context.Context) (Workspace, bool) {
	w, ok := ctx.Value(contextKey{}).(Workspace)
	return w, ok && w.ID != uuid.Nil
}

func Default() Workspace {
	return Workspace{ID: uuid.MustParse(DefaultID)}
}

func LoadDefault(ctx context.Context, q *dbsqlc.Queries) (Workspace, error) {
	id, err := q.GetActiveWorkspace(ctx, pgtype.UUID{Bytes: Default().ID, Valid: true})
	if err != nil {
		return Workspace{}, fmt.Errorf("load the default workspace: %w", err)
	}
	return Workspace{ID: id.Bytes}, nil
}
