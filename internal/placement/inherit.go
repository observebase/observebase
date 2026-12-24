package placement

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type RunSource struct {
	ID                   pgtype.UUID
	DashboardID          pgtype.UUID
	ObservationID        pgtype.UUID
	SubjectObservationID pgtype.UUID
	ReadRestricted       bool
}

func InheritRestricted(ctx context.Context, q *dbsqlc.Queries, run RunSource) (bool, error) {
	if run.ReadRestricted {
		return true, nil
	}
	carries, err := carriesRestrictedAnswer(ctx, q, run)
	if err != nil || !carries {
		return false, err
	}
	if _, err := q.MarkRunReadRestricted(ctx, run.ID); err != nil {
		return false, fmt.Errorf("mark a run that starts from an answer that read Admin-only data: %w", err)
	}
	return true, nil
}

func carriesRestrictedAnswer(ctx context.Context, q *dbsqlc.Queries, run RunSource) (bool, error) {
	checks := []func() (bool, error){func() (bool, error) { return q.RunInheritsReadRestricted(ctx, run.ID) }}
	if run.DashboardID.Valid {
		checks = append(checks, func() (bool, error) { return q.DashboardHoldsRestrictedAnswer(ctx, run.DashboardID) })
	}
	for _, id := range []pgtype.UUID{run.ObservationID, run.SubjectObservationID} {
		if id.Valid {
			checks = append(checks, func() (bool, error) { return q.ObservationHoldsRestrictedAnswer(ctx, id) })
		}
	}
	for _, check := range checks {
		carries, err := check()
		if err != nil {
			return false, fmt.Errorf("read whether the run starts from an answer that read Admin-only data: %w", err)
		}
		if carries {
			return true, nil
		}
	}
	return false, nil
}
