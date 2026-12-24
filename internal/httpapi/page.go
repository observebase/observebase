package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/paging"
)

const (
	MaxPageLimit  = paging.MaxLimit
	MaxPageOffset = paging.MaxOffset
)

type (
	PageRequest = paging.Request
	Page        = paging.Page
	OffsetPage  = paging.Window
)

func PageParams(c *gin.Context, fallback int) (PageRequest, bool) {
	return PageParamsUpTo(c, fallback, MaxPageLimit)
}

func PageParamsUpTo(c *gin.Context, fallback, ceiling int) (PageRequest, bool) {
	req, err := paging.Parse(c.Request.URL.Query(), fallback, ceiling)
	if err != nil {
		AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return PageRequest{}, false
	}
	return req, true
}

func OffsetPageParams(c *gin.Context, fallback int) (OffsetPage, bool) {
	req, ok := PageParams(c, fallback)
	if !ok {
		return OffsetPage{}, false
	}
	window, err := paging.WindowOf(req)
	if err != nil {
		AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return OffsetPage{}, false
	}
	return window, true
}

func NewPage(nextCursor string, totalCount int) Page {
	return paging.NewPage(nextCursor, totalCount)
}
