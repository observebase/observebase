package audit

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension"
)

const (
	Interval = time.Minute

	maxLinksPerCheckpoint = 1000
	day                   = 24 * time.Hour

	idleCheckpoint = 15 * time.Minute
	lateAfter      = 2 * idleCheckpoint

	dropLead = 10 * time.Minute
)

var (
	errLastCheckpointChanged = errors.New("the last checkpoint of the audit record is not signed by a known key or its last event is gone; run the verification to find the change")
	errCounterBehind         = errors.New("new events would sort before the last recorded one; the database was restored without the events that the audit record ends with")
)

type Record struct {
	db     *extension.DB
	trail  extension.AuditTrail
	keys   *Keys
	logger *slog.Logger
	now    func() time.Time
}

func NewRecord(database *extension.DB, trail extension.AuditTrail, keys *Keys, logger *slog.Logger) *Record {
	return &Record{db: database, trail: trail, keys: keys, logger: logger, now: time.Now}
}

func (r *Record) On() bool { return r.keys.Signs() }

func (r *Record) Extend(ctx context.Context) error {
	for {
		signed, more, err := r.extendOnce(ctx)
		if errors.Is(err, errLastCheckpointChanged) || errors.Is(err, errCounterBehind) {
			r.logger.ErrorContext(ctx, "audit record not extended", slog.String("reason", err.Error()))
		}
		if err != nil {
			return err
		}
		if signed != nil {
			r.logger.InfoContext(ctx, "audit checkpoint signed", slog.Int64("checkpoint", signed.Number), slog.Int64("events", signed.LastLink), slog.String("hash", signed.Hash.String()), slog.String("key_id", signed.KeyID))
		}
		if !more {
			return nil
		}
	}
}

type head struct {
	Checkpoint
	at extension.AuditPosition
}

func (r *Record) extendOnce(ctx context.Context) (signed *Checkpoint, more bool, err error) {
	err = r.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE eeaudit_checkpoints IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		last, err := r.head(ctx, tx)
		if err != nil {
			return err
		}
		events, err := r.trail.Since(ctx, last.at, maxLinksPerCheckpoint)
		if err != nil {
			return err
		}
		more = len(events) == maxLinksPerCheckpoint
		next := Checkpoint{Number: last.Number + 1, LastLink: last.LastLink + int64(len(events)), Hash: last.Hash, DroppedBefore: r.droppedBefore(last.DroppedBefore), SignedAt: r.now().UTC().Truncate(time.Microsecond)}
		idle := next.DroppedBefore.Equal(last.DroppedBefore) && next.SignedAt.Sub(last.SignedAt) < idleCheckpoint
		if len(events) == 0 && (last.Number == 0 || idle) {
			return nil
		}
		links := make([]link, len(events))
		for i, e := range events {
			links[i] = linkOf(last.LastLink+int64(i)+1, e)
			next.Hash = next.Hash.next(links[i])
		}
		next.LateSince = next.lateSince(last.Checkpoint, links)
		r.keys.sign(&next)
		signed = &next
		return write(ctx, tx, links, next)
	})
	if err != nil {
		return nil, false, err
	}
	return signed, more, nil
}

func (r *Record) head(ctx context.Context, tx pgx.Tx) (head, error) {
	last, found, err := latestCheckpoint(ctx, tx)
	if err != nil {
		return head{}, err
	}
	if !found {
		return head{Checkpoint: Checkpoint{Hash: emptyChain}}, nil
	}
	l, found, err := linkNumbered(ctx, tx, last.LastLink)
	if err != nil {
		return head{}, err
	}
	if !found || !r.keys.signed(last) {
		return head{}, errLastCheckpointChanged
	}
	var behind bool
	if err := tx.QueryRow(ctx, `SELECT log_position(pg_snapshot_xmax(pg_current_snapshot())) <= $1::text::xid8`, strconv.FormatUint(l.At.Xid, 10)).Scan(&behind); err != nil {
		return head{}, err
	}
	if behind {
		return head{}, errCounterBehind
	}
	return head{Checkpoint: last, at: l.At}, nil
}

func (r *Record) droppedBefore(signed time.Time) time.Time {
	retention := r.trail.Retention()
	if retention <= 0 {
		return signed
	}
	if cutoff := r.now().Add(dropLead - retention).UTC().Truncate(day); cutoff.After(signed) {
		return cutoff
	}
	return signed
}

func write(ctx context.Context, tx pgx.Tx, links []link, c Checkpoint) error {
	batch := &pgx.Batch{}
	for _, l := range links {
		batch.Queue(`INSERT INTO eeaudit_links (n, xid, seq, event_id, occurred_at, digest) VALUES ($1, $2::text::xid8, $3, $4, $5, $6)`,
			l.N, strconv.FormatUint(l.At.Xid, 10), l.At.Seq, l.EventID, l.OccurredAt, l.Digest[:])
	}
	batch.Queue(`INSERT INTO eeaudit_checkpoints (number, last_link, hash, dropped_before, late_since, signed_at, key_id, signature) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		c.Number, c.LastLink, c.Hash[:], unlessZero(c.DroppedBefore), unlessZero(c.LateSince), c.SignedAt, c.KeyID, c.Signature)
	return tx.SendBatch(ctx, batch).Close()
}

func unlessZero(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
