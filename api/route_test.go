package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/observebase/observebase/api"
)

func TestAnEncodedSlashStaysInsideItsPathParameter(t *testing.T) {
	t.Parallel()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	router, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"app", "service%2Fname"} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/datasources/loki/labels/"+label+"/values", nil)
		sent := r.URL.String()
		route, params, err := api.FindRoute(router, r)
		if err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		if route.Path != "/datasources/{uid}/labels/{name}/values" || params["uid"] != "loki" || params["name"] != label {
			t.Errorf("%s: got %s with %v", label, route.Path, params)
		}
		if r.URL.String() != sent {
			t.Errorf("%s: the request changed to %s", label, r.URL)
		}
	}
}

func TestAPathThatNoOperationOrNoEncodingFitsHasNoRoute(t *testing.T) {
	t.Parallel()
	params := map[string]string{"name": "50%2"}
	for name, router := range map[string]routerFunc{
		"no operation": func(*http.Request) (*routers.Route, map[string]string, error) {
			return nil, nil, routers.ErrPathNotFound
		},
		"no encoding": func(*http.Request) (*routers.Route, map[string]string, error) { return &routers.Route{}, params, nil },
	} {
		route, params, err := api.FindRoute(router, httptest.NewRequest(http.MethodGet, "/a%2Fb", nil))
		if err == nil || route != nil || params != nil {
			t.Errorf("%s: got %v, %v, %v", name, route, params, err)
		}
	}
}

type routerFunc func(*http.Request) (*routers.Route, map[string]string, error)

func (f routerFunc) FindRoute(r *http.Request) (*routers.Route, map[string]string, error) {
	return f(r)
}
