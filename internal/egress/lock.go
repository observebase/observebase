package egress

import (
	"context"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func LockAllowlist(ctx context.Context, q *dbsqlc.Queries) error {
	return q.LockOutboundDomains(ctx, workspace.LockKey(ctx, "outbound_domains"))
}
