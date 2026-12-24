package claims

import (
	"context"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func PruneJob(database *db.DB) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := database.Queries().PruneRunTokens(ctx)
		return err
	}
}

func PruneWorkersJob(database *db.DB) func(context.Context) error {
	return func(ctx context.Context) error {
		return database.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
			_, err := q.PruneAgentWorkers(ctx)
			return err
		})
	}
}
