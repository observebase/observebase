package trail

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/db"
)

const MaxCommitted = 5000

type CommittedEvent struct {
	At         filter.Position
	ID         uuid.UUID
	OccurredAt time.Time
	Canonical  []byte
}

type Committed struct {
	db        *db.DB
	retention time.Duration
}

func NewCommitted(database *db.DB, retention time.Duration) *Committed {
	return &Committed{db: database, retention: retention}
}

func (c *Committed) Retention() time.Duration { return c.retention }

const (
	canonicalColumns = `SELECT e.xid::text, e.seq, e.id, e.occurred_at, (
  SELECT jsonb_object_agg(field.key, field.value)::text
  FROM jsonb_each(to_jsonb(e) || jsonb_build_object('occurred_at', to_char(e.occurred_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))) field
  WHERE field.key <> 'search' AND field.value <> 'null'::jsonb
)
FROM audit_events e
WHERE e.scope IN ('workspace', 'install') AND (e.xid, e.seq) > ($1::text::xid8, $2::bigint) AND `
	inCommitOrder = ` ORDER BY e.xid, e.seq LIMIT $3`

	sinceSQL   = canonicalColumns + `e.xid < log_position(pg_snapshot_xmin(pg_current_snapshot()))` + inCommitOrder
	betweenSQL = canonicalColumns + `(e.xid, e.seq) <= ($4::text::xid8, $5::bigint)` + inCommitOrder
)

func (c *Committed) Since(ctx context.Context, after filter.Position, limit int) ([]CommittedEvent, error) {
	return c.read(ctx, sinceSQL, after, limit)
}

func (c *Committed) Between(ctx context.Context, after, last filter.Position, limit int) ([]CommittedEvent, error) {
	return c.read(ctx, betweenSQL, after, limit, strconv.FormatUint(last.Xid, 10), last.Seq)
}

func (c *Committed) read(ctx context.Context, sql string, after filter.Position, limit int, more ...any) ([]CommittedEvent, error) {
	if limit < 1 || limit > MaxCommitted {
		return nil, fmt.Errorf("a read in commit order takes 1 to %d events at a time", MaxCommitted)
	}
	var events []CommittedEvent
	err := c.db.ReadAcrossWithin(ctx, StatementTimeout, func(tx db.Rows) error {
		rows, err := tx.Query(ctx, sql, append([]any{strconv.FormatUint(after.Xid, 10), after.Seq, limit}, more...)...)
		if err != nil {
			return err
		}
		events, err = pgx.CollectRows(rows, scanCommitted)
		return err
	})
	return events, timedOutAs(ctx, err)
}

func scanCommitted(row pgx.CollectableRow) (CommittedEvent, error) {
	var e CommittedEvent
	var xid string
	if err := row.Scan(&xid, &e.At.Seq, &e.ID, &e.OccurredAt, &e.Canonical); err != nil {
		return CommittedEvent{}, err
	}
	var err error
	e.At.Xid, err = strconv.ParseUint(xid, 10, 64)
	return e, err
}
