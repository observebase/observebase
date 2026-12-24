package auth

import (
	"context"
	"fmt"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const sessionPruneBatch = 10000

func PruneExpiredSessions(ctx context.Context, database *db.DB) (int64, error) {
	removed, err := database.InOwnerBatches(ctx, sessionPruneBatch, func(q *dbsqlc.Queries) (int64, error) {
		return q.PruneExpiredSessions(ctx)
	})
	if err != nil {
		return removed, fmt.Errorf("prune expired sessions: %w", err)
	}
	return removed, nil
}
