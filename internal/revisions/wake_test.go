package revisions

import (
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func TestAWakeNamesItsWorkspaceAndABareRunIdNamesNone(t *testing.T) {
	t.Parallel()
	w := workspace.Workspace{ID: uuid.New()}
	if got := WakeWorkspace(WakePayload(workspace.With(t.Context(), w), "run")); got != w.ID.String() {
		t.Errorf("workspace of a wake = %q, want %s", got, w.ID)
	}
	if got := WakeWorkspace(uuid.NewString()); got != "" {
		t.Errorf("workspace of a bare run id = %q, want none", got)
	}
	if got := WakeWorkspace(WakePayload(t.Context(), "run")); got != "" {
		t.Errorf("workspace of a wake without one = %q, want none", got)
	}
}
