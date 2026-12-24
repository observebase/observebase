package activity

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const pruneBatch = 10000

type Settings interface {
	For(ctx context.Context) (config.WorkspaceSettings, error)
}

func PruneJob(database *db.DB, settings Settings) func(context.Context) error {
	return func(ctx context.Context) error {
		workspace, err := settings.For(ctx)
		if err != nil {
			return err
		}
		_, err = prune(ctx, database.Queries(), time.Now().Add(-workspace.ActivityRetention), pruneBatch)
		return err
	}
}

func prune(ctx context.Context, q *dbsqlc.Queries, cutoff time.Time, batch int32) (int64, error) {
	var total int64
	for ctx.Err() == nil {
		deleted, err := q.PruneActivity(ctx, dbsqlc.PruneActivityParams{
			Cutoff: pgtype.Timestamptz{Time: cutoff, Valid: true},
			Batch:  batch,
		})
		if err != nil {
			return total, fmt.Errorf("prune activity: %w", err)
		}
		total += deleted
		if deleted < int64(batch) {
			return total, nil
		}
	}
	return total, ctx.Err()
}
