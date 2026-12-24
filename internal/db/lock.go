package db

import (
	"context"
	"time"

	"github.com/observebase/observebase/internal/workspace"
)

const sessionLockCloseTimeout = 5 * time.Second

func (d *DB) WithSessionLock(ctx context.Context, name string, fn func(context.Context) error) error {
	workspaceID, err := d.workspaceOf(ctx)
	if err != nil {
		return err
	}
	pooled, err := d.direct.Acquire(ctx)
	if err != nil {
		return failOrCancel(ctx, "acquire session lock connection", err)
	}
	conn := pooled.Hijack()
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sessionLockCloseTimeout)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", "session:"+workspace.Qualify(workspaceID, name)); err != nil {
		return failOrCancel(ctx, "take session lock "+name, err)
	}
	return fn(ctx)
}
