package users

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
)

func (h *Handler) deactivate(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller := httpapi.Caller(c)
	done, err := h.accounts.Deactivate(ctx, caller, id)
	switch {
	case errors.Is(err, auth.ErrNoUser):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "user not found")
		return
	case errors.Is(err, auth.ErrDeactivateSelf):
		h.refuse(c, id, "cannot_deactivate_self", "you cannot deactivate yourself; ask another Admin to do it")
		return
	case errors.Is(err, auth.ErrLastAdmin):
		h.refuse(c, id, "last_admin", "this is the last active Admin; make someone else an Admin first")
		return
	case err != nil:
		h.fail(c, "deactivate a user", err, slog.String("user_id", id.String()))
		return
	}
	user, here, ok := h.userHere(c, id)
	if !ok {
		return
	}
	h.logger.InfoContext(ctx, "deactivated a user", slog.String("actor_id", caller.ID), slog.String("user_id", id.String()), slog.Int64("sessions", done.Sessions), slog.Int64("grants", done.Grants))
	respondWithUser(c, user, here)
}

func (h *Handler) reactivate(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller := httpapi.Caller(c)
	err := h.accounts.Reactivate(ctx, caller, id)
	switch {
	case errors.Is(err, auth.ErrNoUser):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "user not found")
		return
	case errors.Is(err, ErrSuperuser):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsRole(string(auth.RoleSuperuser)))
		return
	case err != nil:
		h.fail(c, "reactivate a user", err, slog.String("user_id", id.String()))
		return
	}
	user, here, ok := h.userHere(c, id)
	if !ok {
		return
	}
	h.logger.InfoContext(ctx, "reactivated a user", slog.String("actor_id", caller.ID), slog.String("user_id", id.String()))
	respondWithUser(c, user, here)
}

func (h *Handler) remove(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller := httpapi.Caller(c)
	active := false
	err := h.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
		user, err := q.GetUserForDeactivation(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrNoUser
		}
		if err != nil {
			return err
		}
		if !user.DeactivatedAt.Valid {
			active = true
			return nil
		}
		if err := folders.CloseListingOnly(ctx, q, id); err != nil {
			return err
		}
		name, err := q.RemoveDeactivatedUser(ctx, id)
		if err != nil {
			return err
		}
		if err := q.DeleteDatasourceAccessRequestsBy(ctx, id); err != nil {
			return err
		}
		return h.userLog.recordRemoved(ctx, q, caller, id, name)
	})
	switch {
	case errors.Is(err, auth.ErrNoUser):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "user not found")
		return
	case err != nil:
		h.fail(c, "remove a user", err, slog.String("user_id", id.String()))
		return
	case active:
		h.refuse(c, id, "not_deactivated", "deactivate this user first; only a deactivated user can be removed")
		return
	}
	h.logger.InfoContext(ctx, "removed a user", slog.String("actor_id", caller.ID), slog.String("user_id", id.String()))
	c.Status(http.StatusNoContent)
}

func respondWithUser(c *gin.Context, user userJSON, here bool) {
	if !here {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(http.StatusOK, user)
}
