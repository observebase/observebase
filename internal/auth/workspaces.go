package auth

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspacepath"
)

const maxAsked = 3

type installSuperuserContact struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type memberWorkspace struct {
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	Role  Role   `json:"role"`
	State string `json:"state"`
	URL   string `json:"url"`
}

func (s *Service) myWorkspaces(c *gin.Context) {
	ctx := c.Request.Context()
	p, _ := FromContext(ctx)
	rows, err := s.workspacesOf(ctx, p)
	if err != nil {
		if clientgone.Handle(c, s.logger, "list the caller's workspaces", err) {
			return
		}
		s.logger.ErrorContext(ctx, "list the caller's workspaces", logattrs.Failure("workspace_list_failed", err)...)
		abortError(c, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	out := make([]memberWorkspace, 0, len(rows))
	for _, row := range rows {
		out = append(out, memberWorkspace{
			Slug:  row.Slug,
			Name:  row.Name,
			Role:  s.storedRole(ctx, "workspace_slug", row.Slug, row.Role, parsePrincipalRole),
			State: row.State,
			URL:   s.cfg.PublicURL.JoinPath(workspacepath.Base(row.Slug)).String(), //nolint:gosec // the segment is a stored workspace slug
		})
	}
	ask, err := s.whomToAsk(ctx, p, rows)
	if err != nil {
		if clientgone.Handle(c, s.logger, "list the Superusers to ask", err) {
			return
		}
		s.logger.ErrorContext(ctx, "list the Superusers to ask", logattrs.Failure("install_superuser_list_failed", err)...)
		abortError(c, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"workspaces": out, "ask": ask})
}

func (s *Service) whomToAsk(ctx context.Context, p Principal, rows []dbsqlc.ListUserWorkspacesRow) ([]installSuperuserContact, error) {
	ask := []installSuperuserContact{}
	if !s.cfg.Multi || p.Kind != KindUser {
		return ask, nil
	}
	if _, member := s.homeOf(rows, ""); member {
		return ask, nil
	}
	var admins []dbsqlc.ListInstallSuperuserContactsRow
	err := s.database.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		admins, err = q.ListInstallSuperuserContacts(ctx, maxAsked)
		return err
	})
	for _, a := range admins {
		ask = append(ask, installSuperuserContact{Name: a.Name, Email: a.Email})
	}
	return ask, err
}

func (s *Service) workspacesOf(ctx context.Context, p Principal) ([]dbsqlc.ListUserWorkspacesRow, error) {
	if p.Kind == KindUser {
		var id pgtype.UUID
		if err := id.Scan(p.ID); err != nil {
			return nil, err
		}
		return s.userWorkspaces(ctx, id)
	}
	own, err := s.queries.GetOwnWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	return []dbsqlc.ListUserWorkspacesRow{{Slug: own.Slug, Name: own.Name, State: activeWorkspace, Role: string(p.Role)}}, nil
}
