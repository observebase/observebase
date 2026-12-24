package db_test

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestARunsDraftShowsInItsWritesAndLocksItsFolders(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	folder := pgUUID(t, rawScalar[string](t, raw, `SELECT id::text FROM folders WHERE workspace_id = $1 AND general`, w.aID))
	board := dashboardIn(w.a, t, q, folder, w.user, "Board")
	run, err := runOnDashboardIn(w.a, q, board.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.ShareRunTargets(w.a, run.ID); err != nil {
		t.Fatalf("locking the folders of a run with no draft: %v", err)
	}
	if got, err := q.GetRunWrites(w.a, run.ID); err != nil || got.Building {
		t.Fatalf("a run with no draft writes %+v, %v, want it not building", got, err)
	}

	raw.Exec(t, `UPDATE runs SET state = 'running', attempt = 1, lease_until = now() + interval '1 hour' WHERE id = $1`, run.ID)
	if _, err := q.InsertAgentRequestBuild(w.a, dbsqlc.InsertAgentRequestBuildParams{
		AgentRequestID: run.ID, FolderID: folder, Spec: []byte(`{}`), PlannedPanels: 1, Summary: "s", Panels: 1, ClaimEpoch: run.ClaimEpoch,
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.ShareRunTargets(w.a, run.ID); err != nil {
		t.Errorf("locking the folders of a run with a draft: %v", err)
	}
	got, err := q.GetRunWrites(w.a, run.ID)
	if err != nil || !got.Building || got.BuildFolderID != folder {
		t.Errorf("a run with a draft writes %+v, %v, want it building in the draft's folder", got, err)
	}
}
