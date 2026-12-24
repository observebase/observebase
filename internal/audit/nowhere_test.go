package audit

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/workspace"
)

func TestAnEventOfNoServedWorkspaceGoesToTheInstallTrailInMultiMode(t *testing.T) {
	t.Parallel()
	nowhere := workspace.With(t.Context(), workspace.Nowhere())
	served := workspace.Workspace{ID: uuid.New()}
	first := pgtype.UUID{Bytes: workspace.Default().ID, Valid: true}
	for _, c := range []struct {
		name   string
		multi  bool
		in     workspace.Workspace
		action Action
		want   pgtype.UUID
	}{
		{"multi, nowhere", true, workspace.Nowhere(), "request.refuse", pgtype.UUID{}},
		{"multi, a served workspace", true, served, "request.refuse", pgtype.UUID{Bytes: served.ID, Valid: true}},
		{"multi, an install action", true, served, "auth.workspace_refused", pgtype.UUID{}},
		{"single, nowhere", false, workspace.Nowhere(), "auth.workspace_refused", first},
	} {
		r := &Recorder{multi: c.multi}
		ctx := workspace.With(nowhere, c.in)
		if got := r.workspaceOf(ctx, c.action); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
