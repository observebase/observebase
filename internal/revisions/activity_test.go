package revisions

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
)

func TestANewBuiltInRunNamesTheAgentObserver(t *testing.T) {
	t.Parallel()
	row := Run{ID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, AssignedKind: string(AssignBuiltin), RequestedByKind: "user", RequestedByName: "Ada"}
	if got := AssignedAgent(row, ""); got != (audit.Agent{Name: "Observer"}) {
		t.Errorf("AssignedAgent(builtin) = %+v, want Observer", got)
	}
	if got := RunActor(row).Label(); got != "Observer" {
		t.Errorf("RunActor(builtin).Label() = %q, want Observer", got)
	}
}
