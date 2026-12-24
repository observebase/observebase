package runevents

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	MonthsAhead       = 3
	attachLockTimeout = "2s"
	partitionPrefix   = "run_events_"
	partitionLayout   = "200601"
)

type Partitions struct {
	db        *db.DB
	retention time.Duration
	now       func() time.Time
}

func New(database *db.DB, retention time.Duration) *Partitions {
	return &Partitions{db: database, retention: retention, now: time.Now}
}

func (p *Partitions) Job() func(context.Context) error {
	return func(ctx context.Context) error {
		first := monthStart(p.now())
		for i := range MonthsAhead + 1 {
			month := first.AddDate(0, i, 0)
			err := p.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
				if err := q.SetRunEventsLockTimeout(ctx, attachLockTimeout); err != nil {
					return err
				}
				_, err := q.AddRunEventsPartition(ctx, pgtype.Date{Time: month, Valid: true})
				return err
			})
			if err != nil {
				return fmt.Errorf("add run event partition %s: %w", month.Format("2006-01"), err)
			}
		}
		if p.retention <= 0 {
			return nil
		}
		return p.removePartitionsBefore(ctx, p.now().Add(-p.retention))
	}
}

func (p *Partitions) removePartitionsBefore(ctx context.Context, cutoff time.Time) error {
	q := p.db.Queries()
	attached, err := q.ListRunEventsPartitions(ctx)
	if err != nil {
		return fmt.Errorf("list run event partitions: %w", err)
	}
	for _, part := range attached {
		starts, ends, ok := partitionSpan(part.Name)
		if !ok || ends.After(cutoff) {
			continue
		}
		held, err := p.holdsUnfinishedRuns(ctx, starts, ends)
		if err != nil {
			return fmt.Errorf("check run event partition %s: %w", part.Name, err)
		}
		if held {
			continue
		}
		detach := "ALTER TABLE run_events DETACH PARTITION " + pgx.Identifier{part.Name}.Sanitize()
		if part.DetachPending {
			detach += " FINALIZE"
		} else {
			detach += " CONCURRENTLY"
		}
		if err := p.db.ExecOutsideTransaction(ctx, detach); err != nil {
			return fmt.Errorf("detach run event partition %s: %w", part.Name, err)
		}
		if err := p.dropPartition(ctx, part.Name); err != nil {
			return err
		}
	}
	detached, err := q.ListDetachedRunEventsPartitions(ctx)
	if err != nil {
		return fmt.Errorf("list detached run event partitions: %w", err)
	}
	for _, name := range detached {
		if _, ends, ok := partitionSpan(name); ok && !ends.After(cutoff) {
			if err := p.dropPartition(ctx, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Partitions) holdsUnfinishedRuns(ctx context.Context, starts, ends time.Time) (bool, error) {
	var held bool
	err := p.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		held, err = q.RunEventsPartitionHoldsUnfinishedRuns(ctx, dbsqlc.RunEventsPartitionHoldsUnfinishedRunsParams{
			Starts: pgtype.Timestamptz{Time: starts, Valid: true},
			Ends:   pgtype.Timestamptz{Time: ends, Valid: true},
		})
		return err
	})
	return held, err
}

func (p *Partitions) dropPartition(ctx context.Context, name string) error {
	if err := p.db.ExecOutsideTransaction(ctx, "DROP TABLE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return fmt.Errorf("drop run event partition %s: %w", name, err)
	}
	return nil
}

func partitionSpan(name string) (starts, ends time.Time, ok bool) {
	suffix, ok := strings.CutPrefix(name, partitionPrefix)
	if !ok || len(suffix) != len(partitionLayout) {
		return time.Time{}, time.Time{}, false
	}
	month, err := time.Parse(partitionLayout, suffix)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	return month, month.AddDate(0, 1, 0), true
}

func monthStart(t time.Time) time.Time {
	y, m, _ := t.UTC().Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
}
