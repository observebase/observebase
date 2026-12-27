package observations

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/httpapi"
)

func listAgents(c *gin.Context, filter *ListFilter) bool {
	switch c.DefaultQuery("include_agents", "false") {
	case "false":
		return true
	case "true":
		filter.IncludeAgents = true
		return true
	}
	httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "include_agents must be true or false")
	return false
}
