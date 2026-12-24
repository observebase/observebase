package workspaces

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

type OwnMembership struct{ service *Service }

func (s *Service) OwnMembership() OwnMembership {
	return OwnMembership{service: s}
}

func (m OwnMembership) Register(api auth.Routes) {
	api.DELETE("/users/:id/membership", auth.RoleAdmin, auth.BrowserOnly, auth.RequireUser, m.service.removeMembership)
}

type SuperuserGrants struct{ service *Service }

func (s *Service) SuperuserGrants() SuperuserGrants {
	return SuperuserGrants{service: s}
}

func (g SuperuserGrants) Register(api auth.Routes) {
	api.PUT("/install-superusers/:id", auth.RoleInstallSuperuser, auth.Write, g.service.grantInstallSuperuser)
	api.DELETE("/install-superusers/:id", auth.RoleInstallSuperuser, auth.Write, g.service.revokeInstallSuperuser)
}

func (s *Service) Answered(c *gin.Context, action string, err error) bool {
	var refused *lifecycle.Refusal
	var locked *auth.RoleLockedError
	var notAllowed *auth.RoleRefusedError
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, auth.ErrNoUser):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "user not found")
	case errors.Is(err, errDeleting):
		httpapi.AbortError(c, http.StatusConflict, "workspace_deleting", err.Error())
	case errors.Is(err, errLastWorkspaceAdmin):
		httpapi.AbortError(c, http.StatusConflict, "last_admin", err.Error())
	case errors.As(err, &notAllowed):
		c.AbortWithStatusJSON(http.StatusForbidden, notAllowed.Answer(httpapi.Caller(c)))
	case errors.As(err, &locked):
		httpapi.AbortError(c, http.StatusConflict, "role_locked", lockedMessage(locked.Source))
	case errors.Is(err, auth.ErrLastAdmin):
		httpapi.AbortError(c, http.StatusConflict, "last_admin", "at least one Superuser must remain")
	case errors.As(err, &refused):
		lifecycle.AbortRefusal(c, refused)
	case clientgone.Handle(c, s.logger, action, err):
	default:
		s.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
	return true
}

func lockedMessage(source auth.RoleSource) string {
	switch source {
	case auth.SourceAdminEmails:
		return "this comes from OBSERVEBASE_ADMIN_EMAILS and cannot be changed here"
	case auth.SourceFirstUser:
		return "this comes from being the first user to sign in and cannot be changed here"
	}
	return "this role comes from an identity provider group and cannot be changed here"
}

func (s *Service) removeMembership(c *gin.Context) {
	userID, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	w, _ := workspace.From(ctx)
	if !s.Answered(c, "remove a workspace member", s.RemoveMember(ctx, httpapi.Caller(c), w.ID, uuid.UUID(userID.Bytes))) {
		c.Status(http.StatusNoContent)
	}
}

func (s *Service) grantInstallSuperuser(c *gin.Context) {
	s.installSuperuser(c, "install_superuser.grant", s.auth.GrantInstallSuperuser)
}

func (s *Service) revokeInstallSuperuser(c *gin.Context) {
	s.installSuperuser(c, "install_superuser.revoke", s.auth.RevokeInstallSuperuser)
}

func (s *Service) installSuperuser(c *gin.Context, action audit.Action, change func(context.Context, *dbsqlc.Queries, pgtype.UUID) (string, bool, error)) {
	userID, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	err := s.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
		name, changed, err := change(ctx, q, userID)
		if err != nil || !changed {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: action, Target: audit.Target{Kind: "user", ID: userID.String(), Name: name}, Data: map[string]any{"user_id": userID.String(), "user_name": name}})
	})
	if !s.Answered(c, string(action), err) {
		c.Status(http.StatusNoContent)
	}
}
