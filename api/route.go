package api

import (
	"net/http"

	"github.com/getkin/kin-openapi/routers"
)

func FindRoute(router routers.Router, r *http.Request) (*routers.Route, map[string]string, error) {
	if r.URL.RawPath != "" {
		r = r.Clone(r.Context())
		r.URL.Path, r.URL.RawPath = r.URL.RawPath, ""
	}
	return router.FindRoute(r)
}
