package draftbudget

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestThePruneRemovesEveryWorkspacesEarlierWindowsInBatchesAndKeepsTheCurrentOne(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	other := uuid.New()
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'other', 'Other')`, other)
	now := time.Now().UTC()
	current := now.Truncate(Window)
	for _, w := range []string{workspace.DefaultID, other.String()} {
		d.Exec(t, `INSERT INTO draft_query_spend (workspace_id, principal_key, window_start, calls)
			SELECT $1, 'user:' || i, $2::timestamptz - interval '1 hour', 1 FROM generate_series(1, $3) AS i`, w, current, pruneBatch/2+1)
		d.Exec(t, `INSERT INTO draft_query_spend (workspace_id, principal_key, window_start, calls) VALUES ($1, 'user:now', $2, 1)`, w, current)
	}

	removed, err := PruneStaleWindows(t.Context(), d.DB, now)
	if err != nil {
		t.Fatal(err)
	}
	var left, kept int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*), count(*) FILTER (WHERE window_start = $1) FROM draft_query_spend`, current).Scan(&left, &kept); err != nil {
		t.Fatal(err)
	}
	if want := int64(2 * (pruneBatch/2 + 1)); removed != want || left != 2 || kept != 2 {
		t.Errorf("removed = %d (want %d), left = %d, current = %d", removed, want, left, kept)
	}
}

func TestAFailedPruneReportsTheCanceledContext(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := PruneStaleWindows(ctx, d.DB, time.Now()); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want a canceled context", err)
	}
}
