package api

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/getkin/kin-openapi/routers"
)

func FindRoute(router routers.Router, r *http.Request) (*routers.Route, map[string]string, error) {
	if r.URL.RawPath == "" {
		return router.FindRoute(r)
	}
	r = r.Clone(r.Context())
	r.URL.Path, r.URL.RawPath = r.URL.RawPath, ""
	route, params, err := router.FindRoute(r)
	if err != nil {
		return nil, nil, err
	}
	for name, value := range params {
		if params[name], err = url.PathUnescape(value); err != nil {
			return nil, nil, fmt.Errorf("path parameter %s: %w", name, err)
		}
	}
	return route, params, nil
}
