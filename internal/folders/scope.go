package folders

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
)

type scopeKey struct{}

func WithScope(ctx context.Context, ids []pgtype.UUID) context.Context {
	return context.WithValue(ctx, scopeKey{}, slices.Clone(ids))
}

func inScope(ctx context.Context, id pgtype.UUID) bool {
	ids, ok := ctx.Value(scopeKey{}).([]pgtype.UUID)
	return !ok || slices.Contains(ids, id)
}
