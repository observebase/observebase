package notifications

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	retention  = 7 * 24 * time.Hour
	pruneBatch = 10000
)

func PruneJob(database *db.DB) func(context.Context) error {
	return func(ctx context.Context) error {
		cutoff := pgtype.Timestamptz{Time: time.Now().Add(-retention), Valid: true}
		for ctx.Err() == nil {
			deleted, err := database.Queries().PruneNotifications(ctx, dbsqlc.PruneNotificationsParams{Cutoff: cutoff, Batch: pruneBatch})
			if err != nil {
				return fmt.Errorf("prune notifications: %w", err)
			}
			if deleted < pruneBatch {
				return nil
			}
		}
		return ctx.Err()
	}
}
