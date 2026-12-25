package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	rollbackTimeout = 5 * time.Second
	commitTimeout   = 5 * time.Second
)

type Savepoint func(fn func(*dbsqlc.Queries) error) error

func (d *DB) InTx(ctx context.Context, fn func(*dbsqlc.Queries) error) error {
	return d.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, _ Savepoint) error { return fn(q) })
}

func (d *DB) InTxWithSavepoints(ctx context.Context, fn func(*dbsqlc.Queries, Savepoint) error) error {
	return d.inTx(ctx, func(tx Tx, savepoint Savepoint) error { return fn(tx.Queries, savepoint) })
}

type Tx struct {
	dbsqlc.DBTX
	Queries *dbsqlc.Queries
}

func (d *DB) InSQL(ctx context.Context, fn func(Tx) error) error {
	return d.inTx(ctx, func(tx Tx, _ Savepoint) error { return fn(tx) })
}

func (d *DB) inTx(ctx context.Context, fn func(Tx, Savepoint) error) error {
	workspaceID, err := d.workspaceOf(ctx)
	if err != nil {
		return err
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	scoped := &scopedTx{tx: tx, scope: d.scope().statement, workspaceID: workspaceID}
	rollbackOf := func(t pgx.Tx) {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if rerr := t.Rollback(rctx); rerr != nil {
			d.logger.WarnContext(ctx, "roll back transaction", logattrs.Failure("rollback_failed", rerr)...)
		}
	}
	rollback := func() { rollbackOf(tx) }
	savepoint := func(sfn func(*dbsqlc.Queries) error) error {
		if err := scoped.ensure(ctx); err != nil {
			return fmt.Errorf("set workspace: %w", err)
		}
		sp, err := tx.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin savepoint: %w", err)
		}
		defer func() {
			if p := recover(); p != nil {
				rollbackOf(sp)
				panic(p)
			}
		}()
		if err := sfn(dbsqlc.New(sp)); err != nil {
			rollbackOf(sp)
			return err
		}
		if err := sp.Commit(ctx); err != nil {
			return fmt.Errorf("release savepoint: %w", err)
		}
		return nil
	}
	defer func() {
		if p := recover(); p != nil {
			rollback()
			panic(p)
		}
	}()
	if err := fn(Tx{DBTX: scoped, Queries: dbsqlc.New(scoped)}, savepoint); err != nil {
		rollback()
		return err
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	if err := tx.Commit(cctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

type Rows interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (d *DB) ReadWithin(ctx context.Context, timeout time.Duration, fn func(Rows) error) error {
	workspaceID, err := d.workspaceOf(ctx)
	if err != nil {
		return err
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin read: %w", err)
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rctx)
	}()
	if _, err := tx.Exec(ctx, d.scope().read, workspaceID, strconv.FormatInt(timeout.Milliseconds(), 10)); err != nil {
		return fmt.Errorf("set statement timeout and workspace: %w", err)
	}
	return fn(tx)
}

func (d *DB) ReadAcrossWithin(ctx context.Context, timeout time.Duration, fn func(Rows) error) error {
	tx, err := d.direct.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin read: %w", err)
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rctx)
	}()
	if _, err := tx.Exec(ctx, "SELECT set_config('statement_timeout', $1, true)", strconv.FormatInt(timeout.Milliseconds(), 10)); err != nil {
		return fmt.Errorf("set statement timeout: %w", err)
	}
	return fn(tx)
}

func (d *DB) InOwnerTx(ctx context.Context, fn func(*dbsqlc.Queries) error) error {
	return pgx.BeginFunc(ctx, d.direct, func(tx pgx.Tx) error { return fn(dbsqlc.New(tx)) })
}

func (d *DB) InOwnerSQL(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.direct, fn)
}

func (d *DB) KeyWorkspace(ctx context.Context, tokenHash []byte) (workspace.Workspace, bool, error) {
	id, err := dbsqlc.New(d.direct).GetKeyWorkspace(ctx, tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return workspace.Workspace{}, false, nil
	}
	if err != nil {
		return workspace.Workspace{}, false, err
	}
	return workspace.Workspace{ID: id.Bytes}, true, nil
}
