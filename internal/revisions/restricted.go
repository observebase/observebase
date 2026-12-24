package revisions

import (
	"context"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/placement"
)

func InheritRestricted(ctx context.Context, q *dbsqlc.Queries, run Run) (Run, error) {
	restricted, err := placement.InheritRestricted(ctx, q, placement.RunSource{
		ID: run.ID, DashboardID: run.DashboardID, ObservationID: run.ObservationID,
		SubjectObservationID: run.Input.SubjectObservationID, ReadRestricted: run.ReadRestricted,
	})
	run.ReadRestricted = restricted
	return run, err
}

func recordEnqueued(ctx context.Context, q *dbsqlc.Queries, row Run) (Run, error) {
	row, err := InheritRestricted(ctx, q, row)
	if err != nil {
		return row, err
	}
	return row, recordRun(ctx, q, row, ActionEnqueue)
}
