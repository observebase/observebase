package db

import (
	"context"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func (d *DB) InOwnerBatches(ctx context.Context, size int64, step func(*dbsqlc.Queries) (int64, error)) (int64, error) {
	var total int64
	for ctx.Err() == nil {
		var n int64
		err := d.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
			var err error
			n, err = step(q)
			return err
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < size {
			return total, nil
		}
	}
	return total, ctx.Err()
}
