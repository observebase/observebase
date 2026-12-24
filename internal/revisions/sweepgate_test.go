package revisions

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func TestAClaimSweepInOneWorkspaceNeverSpendsAnotherWorkspacesTurn(t *testing.T) {
	t.Parallel()
	s := NewService(nil, nil, WithClaimSweepEvery(time.Hour))
	a := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	b := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	now := time.Now()
	if _, ok := s.claimSweep.For(a).take(now); !ok {
		t.Fatal("the first claim of A did not sweep")
	}
	if _, ok := s.claimSweep.For(a).take(now); ok {
		t.Fatal("A swept twice within its interval")
	}
	if _, ok := s.claimSweep.For(b).take(now); !ok {
		t.Fatal("A's sweep held B's claim back")
	}
}
