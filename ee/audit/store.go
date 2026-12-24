package audit

import (
	"context"
	"embed"
	"io/fs"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	readTimeout = 30 * time.Second

	selectLinks       = `SELECT n, xid::text, seq, event_id, occurred_at, digest FROM eeaudit_links`
	selectCheckpoints = `SELECT number, last_link, hash, dropped_before, late_since, signed_at, key_id, signature FROM eeaudit_checkpoints`
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func Migrations() extension.MigrationSet {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic("embedded audit record migrations: " + err.Error())
	}
	return extension.MigrationSet{Prefix: "eeaudit_", Files: files}
}

func scanLink(row pgx.CollectableRow) (link, error) {
	var l link
	var xid string
	var digest []byte
	if err := row.Scan(&l.N, &xid, &l.At.Seq, &l.EventID, &l.OccurredAt, &digest); err != nil {
		return link{}, err
	}
	copy(l.Digest[:], digest)
	var err error
	l.At.Xid, err = strconv.ParseUint(xid, 10, 64)
	return l, err
}

func scanCheckpoint(row pgx.CollectableRow) (Checkpoint, error) {
	var c Checkpoint
	var hash []byte
	var droppedBefore, lateSince *time.Time
	if err := row.Scan(&c.Number, &c.LastLink, &hash, &droppedBefore, &lateSince, &c.SignedAt, &c.KeyID, &c.Signature); err != nil {
		return Checkpoint{}, err
	}
	copy(c.Hash[:], hash)
	if droppedBefore != nil {
		c.DroppedBefore = *droppedBefore
	}
	if lateSince != nil {
		c.LateSince = *lateSince
	}
	return c, nil
}

func collect[T any](ctx context.Context, q workspaces.Rows, scan pgx.RowToFunc[T], sql string, args ...any) ([]T, error) {
	found, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(found, scan)
}

func read[T any](ctx context.Context, database *extension.DB, scan pgx.RowToFunc[T], sql string, args ...any) (found []T, err error) {
	err = database.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		found, err = collect(ctx, q, scan, sql, args...)
		return err
	})
	return found, err
}

func only[T any](found []T, err error) (T, bool, error) {
	if err != nil || len(found) == 0 {
		var none T
		return none, false, err
	}
	return found[0], true, nil
}

func latestCheckpoint(ctx context.Context, q workspaces.Rows) (Checkpoint, bool, error) {
	return only(collect(ctx, q, scanCheckpoint, selectCheckpoints+` ORDER BY number DESC LIMIT 1`))
}

func linkNumbered(ctx context.Context, q workspaces.Rows, n int64) (link, bool, error) {
	return only(collect(ctx, q, scanLink, selectLinks+` WHERE n = $1`, n))
}

func (r *Record) page(ctx context.Context, limit, start int) (page []Checkpoint, total int, err error) {
	err = r.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		if page, err = collect(ctx, q, scanCheckpoint, selectCheckpoints+` ORDER BY number DESC LIMIT $1 OFFSET $2`, limit, start); err != nil {
			return err
		}
		latest, _, err := latestCheckpoint(ctx, q)
		total = int(latest.Number)
		return err
	})
	return page, total, err
}
