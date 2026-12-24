package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/db"
)

type Redirects struct {
	GrafanaDashboard func(r *http.Request, grafanaUID string) (string, bool)
}

func (r Redirects) serve(c *gin.Context) bool {
	target, ok := r.target(c.Request)
	if !ok {
		return false
	}
	c.Header("Cache-Control", "no-store")
	if query := c.Request.URL.RawQuery; query != "" {
		target += "?" + query
	}
	c.Redirect(http.StatusFound, target)
	return true
}

func (r Redirects) target(req *http.Request) (string, bool) {
	segments := strings.Split(strings.TrimPrefix(req.URL.EscapedPath(), "/"), "/")
	if r.GrafanaDashboard == nil || len(segments) < 2 || segments[0] != "d" || segments[1] == "" || isID(segments[1]) {
		return "", false
	}
	uid, err := url.PathUnescape(segments[1])
	if err != nil {
		return "", false
	}
	target, ok := r.GrafanaDashboard(req, uid)
	if !ok {
		return "", false
	}
	if slug := strings.Join(segments[2:], "/"); slug != "" {
		target += "/" + slug
	}
	return target, true
}

func isID(segment string) bool {
	_, err := db.ParseUUID(segment)
	return err == nil
}
