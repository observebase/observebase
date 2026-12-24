package draftbudget

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const pruneBatch = 10000

func PruneStaleWindows(ctx context.Context, database *db.DB, now time.Time) (int64, error) {
	before := pgtype.Timestamptz{Time: now.UTC().Truncate(Window), Valid: true}
	removed, err := database.InOwnerBatches(ctx, pruneBatch, func(q *dbsqlc.Queries) (int64, error) {
		return q.PruneDraftQuerySpend(ctx, before)
	})
	if err != nil {
		return removed, fmt.Errorf("prune draft query spend: %w", err)
	}
	return removed, nil
}
