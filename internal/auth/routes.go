package auth

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/forbidden"
)

func RequireRole(floor Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, ok := FromContext(c.Request.Context())
		allowed := ok && reaches(p, floor)
		if p.Role == RoleAuditor {
			allowed = auditorMay(c, floor)
		}
		if !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsRole(string(neededRole(p, floor))))
			return
		}
		c.Next()
	}
}

func reaches(p Principal, floor Role) bool {
	switch floor {
	case RoleSignedIn:
		return true
	case RoleInstallManager:
		return p.ManagesInstall
	case RoleInstallSuperuser:
		return p.InstallSuperuser
	}
	return p.Role.AtLeast(floor)
}

func neededRole(p Principal, floor Role) Role {
	switch floor {
	case RoleSignedIn:
		return RoleViewer
	case RoleInstallSuperuser:
		return RoleSuperuser
	case RoleInstallManager:
		if p.Role.AtLeast(RoleAdmin) {
			return RoleSuperuser
		}
		return RoleAdmin
	}
	return floor
}

type Routes struct {
	group *gin.RouterGroup
}

func NewRoutes(g *gin.RouterGroup) Routes {
	return Routes{group: g}
}

func (r Routes) Use(handlers ...gin.HandlerFunc) {
	r.group.Use(handlers...)
}

func (r Routes) GET(path string, floor Role, class Class, handlers ...gin.HandlerFunc) {
	r.handle(http.MethodGet, path, floor, class, handlers)
}

func (r Routes) POST(path string, floor Role, class Class, handlers ...gin.HandlerFunc) {
	r.handle(http.MethodPost, path, floor, class, handlers)
}

func (r Routes) PUT(path string, floor Role, class Class, handlers ...gin.HandlerFunc) {
	r.handle(http.MethodPut, path, floor, class, handlers)
}

func (r Routes) PATCH(path string, floor Role, class Class, handlers ...gin.HandlerFunc) {
	r.handle(http.MethodPatch, path, floor, class, handlers)
}

func (r Routes) DELETE(path string, floor Role, class Class, handlers ...gin.HandlerFunc) {
	r.handle(http.MethodDelete, path, floor, class, handlers)
}

func (r Routes) Group(path string, handlers ...gin.HandlerFunc) Routes {
	return Routes{group: r.group.Group(path, handlers...)}
}

func (r Routes) handle(method, path string, floor Role, class Class, handlers []gin.HandlerFunc) {
	if !class.known() {
		panic(fmt.Sprintf("%s %s has no class: say whether a CLI sign-in reads, writes or never reaches it", method, path))
	}
	r.group.Handle(method, path, append([]gin.HandlerFunc{requireClass(class), RequireRole(floor)}, handlers...)...)
}
