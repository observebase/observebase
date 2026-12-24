package db_test

import (
	"testing"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/paging"
)

func TestLimitOffsetCarriesTheLimitAndTheStart(t *testing.T) {
	t.Parallel()
	limit, offset := db.LimitOffset(paging.Window{Start: 100, Limit: 50})
	if !limit.Valid || limit.Int32 != 50 || offset != 100 {
		t.Fatalf("got %+v %d", limit, offset)
	}
}
