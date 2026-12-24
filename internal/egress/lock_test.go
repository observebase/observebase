package egress_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/workspace"
)

type lockRecorder struct {
	dbsqlc.DBTX
	keys []any
	err  error
}

func (r *lockRecorder) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	r.keys = append(r.keys, args...)
	return pgconn.CommandTag{}, r.err
}

func TestEachWorkspaceLocksItsOwnAllowlist(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	db := &lockRecorder{}
	for _, w := range []workspace.Workspace{workspace.Default(), workspace.Default(), other} {
		if err := egress.LockAllowlist(workspace.With(t.Context(), w), dbsqlc.New(db)); err != nil {
			t.Fatal(err)
		}
	}
	if len(db.keys) != 3 || db.keys[0] != db.keys[1] || db.keys[0] == db.keys[2] {
		t.Errorf("got lock keys %v", db.keys)
	}
	db.err = errors.New("no lock")
	if err := egress.LockAllowlist(workspace.With(t.Context(), other), dbsqlc.New(db)); !errors.Is(err, db.err) {
		t.Errorf("a failed lock got %v", err)
	}
}
