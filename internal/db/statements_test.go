package db_test

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestTheCounterCountsTheCallersStatementsAndNotTheWorkspaceSetting(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	ctx := t.Context()

	for _, tc := range []struct {
		name string
		run  func() error
		want int64
	}{
		{"one scoped query", func() error {
			_, err := d.Queries().CountRunTakingServiceAccounts(ctx)
			return err
		}, 1},
		{"a transaction of two queries", func() error {
			return d.InTx(ctx, func(q *dbsqlc.Queries) error {
				if _, err := q.CountRunTakingServiceAccounts(ctx); err != nil {
					return err
				}
				_, err := q.ActivityHeld(ctx)
				return err
			})
		}, 4},
	} {
		before := d.Statements()
		if err := tc.run(); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := d.Statements() - before; got != tc.want {
			t.Errorf("%s counted %d statements, want %d", tc.name, got, tc.want)
		}
	}
}
