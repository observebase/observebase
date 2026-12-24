package db

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/workspace"
)

var ErrNoWorkspace = errors.New("database call from a context without a workspace")

func (d *DB) workspaceOf(ctx context.Context) (string, error) {
	if w, ok := workspace.From(ctx); ok {
		return w.ID.String(), nil
	}
	if d.testWorkspace.ID != uuid.Nil {
		return d.testWorkspace.ID.String(), nil
	}
	return "", ErrNoWorkspace
}

type batchSender interface {
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

func sendScoped(ctx context.Context, conn batchSender, scope, workspaceID, sql string, args []any) (pgx.BatchResults, error) {
	b := &pgx.Batch{}
	b.Queue(scope, workspaceID)
	b.Queue(sql, args...)
	results := conn.SendBatch(ctx, b)
	if _, err := results.Exec(); err != nil {
		_ = results.Close()
		return nil, err
	}
	return results, nil
}

func execScoped(ctx context.Context, conn batchSender, scope, workspaceID, sql string, args []any) (pgconn.CommandTag, error) {
	results, err := sendScoped(ctx, conn, scope, workspaceID, sql, args)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return execResult(results)
}

func execResult(results pgx.BatchResults) (pgconn.CommandTag, error) {
	tag, err := results.Exec()
	closeErr := results.Close()
	if err != nil {
		return tag, err
	}
	return tag, closeErr
}

func queryScoped(ctx context.Context, conn batchSender, scope, workspaceID, sql string, args []any) (pgx.Rows, error) {
	results, err := sendScoped(ctx, conn, scope, workspaceID, sql, args)
	if err != nil {
		return nil, err
	}
	return rowsResult(results)
}

func rowsResult(results pgx.BatchResults) (pgx.Rows, error) {
	rows, err := results.Query()
	if err != nil {
		if rows != nil {
			rows.Close()
		}
		_ = results.Close()
		return nil, err
	}
	return &batchRows{Rows: rows, results: results}, nil
}

func queryRowScoped(ctx context.Context, conn batchSender, scope, workspaceID, sql string, args []any) pgx.Row {
	results, err := sendScoped(ctx, conn, scope, workspaceID, sql, args)
	if err != nil {
		return failedRow{err: err}
	}
	return batchRow{results: results}
}

type batchRows struct {
	pgx.Rows
	results  pgx.BatchResults
	closed   bool
	closeErr error
}

func (r *batchRows) Next() bool {
	if r.Rows.Next() {
		return true
	}
	r.finish()
	return false
}

func (r *batchRows) Close() {
	r.Rows.Close()
	r.finish()
}

func (r *batchRows) Err() error {
	if err := r.Rows.Err(); err != nil {
		return err
	}
	return r.closeErr
}

func (r *batchRows) finish() {
	if !r.closed {
		r.closed = true
		r.closeErr = r.results.Close()
	}
}

type batchRow struct {
	results pgx.BatchResults
}

func (r batchRow) Scan(dest ...any) error {
	err := r.results.QueryRow().Scan(dest...)
	closeErr := r.results.Close()
	if err != nil {
		return err
	}
	return closeErr
}

type failedRow struct {
	err error
}

func (r failedRow) Scan(...any) error {
	return r.err
}

type scopedPool struct {
	d *DB
}

func (p scopedPool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	id, err := p.d.workspaceOf(ctx)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return execScoped(ctx, p.d.pool, p.d.scope().statement, id, sql, args)
}

func (p scopedPool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	id, err := p.d.workspaceOf(ctx)
	if err != nil {
		return nil, err
	}
	return queryScoped(ctx, p.d.pool, p.d.scope().statement, id, sql, args)
}

func (p scopedPool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	id, err := p.d.workspaceOf(ctx)
	if err != nil {
		return failedRow{err: err}
	}
	return queryRowScoped(ctx, p.d.pool, p.d.scope().statement, id, sql, args)
}

type scopedTx struct {
	tx          pgx.Tx
	scope       string
	workspaceID string
	set         bool
}

func (t *scopedTx) ensure(ctx context.Context) error {
	if t.set {
		return nil
	}
	if _, err := t.tx.Exec(ctx, t.scope, t.workspaceID); err != nil {
		return err
	}
	t.set = true
	return nil
}

func (t *scopedTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if t.set {
		return t.tx.Exec(ctx, sql, args...)
	}
	results, err := t.sendFirst(ctx, sql, args)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return execResult(results)
}

func (t *scopedTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if t.set {
		return t.tx.Query(ctx, sql, args...)
	}
	results, err := t.sendFirst(ctx, sql, args)
	if err != nil {
		return nil, err
	}
	return rowsResult(results)
}

func (t *scopedTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if t.set {
		return t.tx.QueryRow(ctx, sql, args...)
	}
	results, err := t.sendFirst(ctx, sql, args)
	if err != nil {
		return failedRow{err: err}
	}
	return batchRow{results: results}
}

func (t *scopedTx) sendFirst(ctx context.Context, sql string, args []any) (pgx.BatchResults, error) {
	results, err := sendScoped(ctx, t.tx, t.scope, t.workspaceID, sql, args)
	if err != nil {
		return nil, err
	}
	t.set = true
	return results, nil
}
