package workspaces

import (
	"context"
	"log/slog"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

type Admit func(ctx context.Context, w workspace.Workspace, slug string) error

func (s *Service) AdmitWith(admit Admit) {
	s.admit = admit
}

func (s *Service) Refresh(ctx context.Context) {
	var rows []dbsqlc.ListWorkspacesRow
	if err := s.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		rows, err = q.ListWorkspaces(ctx)
		return err
	}); err != nil {
		if ctx.Err() == nil {
			s.logger.WarnContext(ctx, "workspaces not refreshed", logattrs.Failure("workspace_refresh_failed", err)...)
		}
		return
	}
	for _, row := range s.sets.Track(rows) {
		ws := workspace.Workspace{ID: row.ID.Bytes}
		if s.sets.Served.Serves(ws) {
			s.sets.Served.Serve(ws, row.Slug)
			continue
		}
		if err := s.admit(ctx, ws, row.Slug); err != nil {
			if ctx.Err() == nil {
				s.logger.ErrorContext(ctx, "workspace not admitted", logattrs.Failure("workspace_admit_failed", err, slog.String("workspace_id", ws.ID.String()), slog.String("workspace_slug", row.Slug))...)
			}
			continue
		}
		s.sets.Served.Serve(ws, row.Slug)
		s.logger.InfoContext(ctx, "workspace served", slog.String("workspace_id", ws.ID.String()), slog.String("workspace_slug", row.Slug))
	}
}
