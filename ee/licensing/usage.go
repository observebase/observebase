package licensing

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	idleAfter          = 90 * 24 * time.Hour
	reportedWorkspaces = 100
)

type Usage struct {
	InUse            int
	Idle             int
	WithoutWorkspace int
	Workspaces       []WorkspaceUsage
}

type WorkspaceUsage struct {
	Slug     string
	Name     string
	Accounts int
}

func (s *Service) Usage(ctx context.Context) (Usage, error) {
	accounts, err := s.countAccounts(ctx)
	if err != nil {
		return Usage{}, err
	}
	report := Usage{InUse: *accounts}
	err = s.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		rows, err := q.Query(ctx, `SELECT count(*) FILTER (WHERE last_login_at < now() - $1::interval),
				count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM workspace_members m WHERE m.user_id = u.id AND m.state = 'active'))
			FROM users u WHERE deactivated_at IS NULL`, idleAfter)
		if err != nil {
			return err
		}
		counts, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[struct{ Idle, WithoutWorkspace int }])
		if err != nil {
			return err
		}
		report.Idle, report.WithoutWorkspace = counts.Idle, counts.WithoutWorkspace
		rows, err = q.Query(ctx, `SELECT w.slug, w.name, count(u.id)
			FROM workspaces w
			LEFT JOIN workspace_members m ON m.workspace_id = w.id AND m.state = 'active'
			LEFT JOIN users u ON u.id = m.user_id AND u.deactivated_at IS NULL
			WHERE w.state <> 'deleting'
			GROUP BY w.id ORDER BY count(u.id) DESC, w.slug LIMIT $1`, reportedWorkspaces)
		if err != nil {
			return err
		}
		report.Workspaces, err = pgx.CollectRows(rows, pgx.RowToStructByPos[WorkspaceUsage])
		return err
	})
	return report, err
}
