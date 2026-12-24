package export

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type Cursor struct {
	db *db.DB
}

func NewCursor(database *db.DB) *Cursor {
	return &Cursor{db: database}
}

type Stored struct {
	At         filter.Position
	OccurredAt time.Time
	Exists     bool
}

func (c *Cursor) Load(ctx context.Context) (Stored, error) {
	var row dbsqlc.GetAuditExportCursorRow
	err := c.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		row, err = q.GetAuditExportCursor(ctx, JobName)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, nil
	}
	if err != nil {
		return Stored{}, err
	}
	return Stored{At: filter.Position{Xid: row.Xid.Uint64, Seq: row.Seq}, OccurredAt: row.OccurredAt.Time, Exists: true}, nil
}

func (c *Cursor) Oldest(ctx context.Context) (time.Time, error) {
	var oldest pgtype.Timestamptz
	err := c.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		oldest, err = q.GetOldestAuditEventAt(ctx)
		return err
	})
	if err != nil || !oldest.Valid {
		return time.Time{}, err
	}
	return oldest.Time, nil
}

func (c *Cursor) Advance(ctx context.Context, at filter.Position, occurredAt time.Time) error {
	return c.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
		return q.AdvanceAuditExportCursor(ctx, dbsqlc.AdvanceAuditExportCursorParams{
			Name:         JobName,
			EverySeconds: int32(JobEvery / time.Second),
			Xid:          pgtype.Uint64{Uint64: at.Xid, Valid: true},
			Seq:          at.Seq,
			OccurredAt:   pgtype.Timestamptz{Time: occurredAt, Valid: true},
		})
	})
}

func (c *Cursor) Lag(ctx context.Context) (time.Duration, error) {
	var seconds float64
	err := c.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		seconds, err = q.GetAuditExportLag(ctx, JobName)
		return err
	})
	if err != nil {
		return 0, err
	}
	return time.Duration(seconds * float64(time.Second)).Round(time.Millisecond), nil
}
