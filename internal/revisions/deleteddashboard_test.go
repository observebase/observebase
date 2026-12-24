package revisions

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestTheSweepEndsTheRunsOfADeletedDashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	gone, kept := w.dashboard("Gone", pgtype.UUID{}), w.dashboard("Kept", pgtype.UUID{})
	start := func(dashboard string) string {
		return w.start(ada, map[string]any{"prompt": "Why is CPU high?", "kind": "ask", "dashboard_id": dashboard})["id"].(string)
	}
	orphan, other := start(gone.String()), start(kept.String())
	w.sweep()
	if state := w.row(orphan).State; state != string(StateQueued) {
		t.Fatalf("the run of a live dashboard is %s after a sweep", state)
	}

	w.d.Exec(t, `DELETE FROM dashboards WHERE id = $1`, gone)
	w.sweep()

	row := w.row(orphan)
	if row.State != string(StateFailed) || row.FailureCode.String != string(FailureDashboardDeleted) || row.DashboardID != gone {
		t.Errorf("the run of the deleted dashboard = %s %s on %s", row.State, row.FailureCode.String, row.DashboardID)
	}
	if state := w.row(other).State; state != string(StateQueued) {
		t.Errorf("the run of the other dashboard = %s", state)
	}
	w.want(w.user("Bob", auth.RoleEditor), http.MethodGet, "/runs/"+orphan, nil, http.StatusNotFound)
}
