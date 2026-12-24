package folders

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

type dashboardKey struct{}

type folderKey struct{}

type folderAccess struct {
	Folder    Folder
	Abilities Abilities
}

func DashboardFrom(c *gin.Context) DashboardAccess {
	v, _ := c.Get(dashboardKey{})
	d, _ := v.(DashboardAccess)
	return d
}

func SetDashboard(c *gin.Context, d DashboardAccess) {
	c.Set(dashboardKey{}, d)
}

func folderFrom(c *gin.Context) folderAccess {
	v, _ := c.Get(folderKey{})
	f, _ := v.(folderAccess)
	return f
}

func (a *Access) RequireDashboard(n Need) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpapi.UUIDParam(c, "id")
		if !ok {
			return
		}
		caller := httpapi.Caller(c)
		access, err := a.Dashboard(c.Request.Context(), caller, id)
		switch {
		case errors.Is(err, ErrNotFound), errors.Is(err, ErrNoAccess):
			httpapi.AbortError(c, http.StatusNotFound, "not_found", "dashboard not found")
			return
		case errors.Is(err, ErrForbidden):
			httpapi.AbortError(c, http.StatusForbidden, forbidden.Code, forbidden.RoleMessage)
			return
		case err != nil:
			a.fail(c, "check dashboard access", err)
			return
		}
		if !access.Abilities.Has(n) {
			c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsAccess(n.Level(), access.Folder.Title))
			return
		}
		if access.Refuses(n) {
			httpapi.AbortError(c, http.StatusConflict, CodeProvisioned, ErrProvisioned.Error())
			return
		}
		SetDashboard(c, access)
		c.Next()
	}
}

func (a *Access) RequireFolder(n Need) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpapi.UUIDParam(c, "id")
		if !ok {
			return
		}
		folder, abilities, err := a.Folder(c.Request.Context(), httpapi.Caller(c), id)
		switch {
		case errors.Is(err, ErrNotFound):
			httpapi.AbortError(c, http.StatusNotFound, "not_found", "folder not found")
			return
		case errors.Is(err, ErrForbidden):
			httpapi.AbortError(c, http.StatusForbidden, forbidden.Code, forbidden.RoleMessage)
			return
		case err != nil:
			a.fail(c, "check folder access", err)
			return
		}
		if !abilities.Has(n) {
			c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsAccess(n.Level(), folder.Title))
			return
		}
		c.Set(folderKey{}, folderAccess{Folder: folder, Abilities: abilities})
		c.Next()
	}
}

func (a *Access) RequireCreate() gin.HandlerFunc {
	return func(c *gin.Context) {
		levels, err := a.Levels(c.Request.Context(), httpapi.Caller(c))
		switch {
		case errors.Is(err, ErrForbidden):
			httpapi.AbortError(c, http.StatusForbidden, forbidden.Code, forbidden.RoleMessage)
			return
		case err != nil:
			a.fail(c, "check create access", err)
			return
		}
		if !levels.CanCreate() {
			httpapi.AbortError(c, http.StatusForbidden, forbidden.Code, forbidden.RoleMessage)
			return
		}
		c.Next()
	}
}

func (a *Access) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, a.logger, action, err) {
		return
	}
	a.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}
