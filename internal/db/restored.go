package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/jackc/pgx/v5"
)

const restoredGap = 1 << 40

const newestLogPosition = `
WITH stored (xid) AS (
	SELECT (SELECT a.xid FROM activity a WHERE a.workspace_id = w.id ORDER BY a.xid DESC, a.seq DESC LIMIT 1) FROM workspaces w
	UNION ALL (SELECT xid FROM audit_events ORDER BY xid DESC, seq DESC LIMIT 1)
	UNION ALL SELECT cursor_xid FROM webhooks
	UNION ALL SELECT cursor_xid FROM agent_triggers
	UNION ALL SELECT seen_xid FROM agents
	UNION ALL SELECT seen_xid FROM conversations
	UNION ALL SELECT read_xid FROM user_inbox_cursors
	UNION ALL SELECT (state->>'xid')::xid8 FROM jobs
)
SELECT xid::text::bigint, xid >= log_position(pg_snapshot_xmax(pg_current_snapshot()))
FROM stored WHERE xid IS NOT NULL ORDER BY xid DESC LIMIT 1`

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func newestPosition(ctx context.Context, q queryRower) (newest int64, fromAnotherCluster bool, err error) {
	err = q.QueryRow(ctx, newestLogPosition).Scan(&newest, &fromAnotherCluster)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return newest, fromAnotherCluster, err
}

func (d *DB) continueRestoredLogs(ctx context.Context) error {
	if _, restored, err := newestPosition(ctx, d.direct); err != nil || !restored {
		return err
	}
	var offset int64
	err := pgx.BeginFunc(ctx, d.direct, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '10s'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "LOCK TABLE activity, audit_events IN SHARE MODE"); err != nil {
			return fmt.Errorf("wait for the writers of the logs: %w", err)
		}
		newest, _, err := newestPosition(ctx, tx)
		if err != nil {
			return err
		}
		offset = newest + restoredGap
		_, err = tx.Exec(ctx, `CREATE OR REPLACE FUNCTION log_position(id xid8) RETURNS xid8
			LANGUAGE sql STABLE PARALLEL SAFE
			AS $$ SELECT (id::text::bigint + `+strconv.FormatInt(offset, 10)+`::bigint)::text::xid8 $$`)
		return err
	})
	if err != nil {
		return err
	}
	d.logger.InfoContext(ctx, "restored database: new activity and audit events continue after the restored ones", slog.Int64("log_position_offset", offset))
	return nil
}
