package discoveryhttp

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

const maxAnalysisBodyBytes = 132 << 10

type Analyst interface {
	MeasureWindow(ctx context.Context, uid string, in tools.WindowMeasure) (any, error)
	MeasureAggregate(ctx context.Context, uid string, in tools.AggregateMeasure) (any, error)
	TraceSlowPath(ctx context.Context, uid string, in tools.SlowPathSearch) (any, error)
	TraceErrorOrigins(ctx context.Context, uid string, in tools.ErrorOriginSearch) (any, error)
}

type CallerQueries interface {
	AcquireQuery(principalID string) (release func(), ok bool)
}

func (h *Handler) registerAnalyses(api auth.Routes) {
	api.POST("/datasources/:uid/measure-window", auth.RoleViewer, auth.Read, analysis(h, "measure window", h.reader.MeasureWindow))
	api.POST("/datasources/:uid/measure-aggregate", auth.RoleViewer, auth.Read, analysis(h, "measure aggregate", h.reader.MeasureAggregate))
	api.POST("/datasources/:uid/trace-slow-path", auth.RoleViewer, auth.Read, analysis(h, "trace slow path", h.reader.TraceSlowPath))
	api.POST("/datasources/:uid/trace-error-origins", auth.RoleViewer, auth.Read, analysis(h, "trace error origins", h.reader.TraceErrorOrigins))
}

func analysis[In any](h *Handler, what string, read func(context.Context, string, In) (any, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		release, ok := h.queries.AcquireQuery(httpapi.Caller(c).ID)
		if !ok {
			c.Header("Retry-After", "1")
			httpapi.AbortError(c, http.StatusTooManyRequests, "too_many_requests", "too many in-flight query requests")
			return
		}
		defer release()
		var in In
		if !httpapi.DecodeBody(c, &in, maxAnalysisBodyBytes) {
			return
		}
		out, err := read(c.Request.Context(), c.Param("uid"), in)
		h.answer(c, what, out, err)
	}
}
