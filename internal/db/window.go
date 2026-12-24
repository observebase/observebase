package db

import (
	"math"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/paging"
)

func LimitOffset(w paging.Window) (pgtype.Int4, int32) {
	return pgtype.Int4{Int32: int32Of(w.Limit), Valid: true}, int32Of(w.Start)
}

func int32Of(n int) int32 {
	if n < math.MinInt32 || n > math.MaxInt32 {
		panic("db: integer outside the int32 range")
	}
	return int32(n)
}
