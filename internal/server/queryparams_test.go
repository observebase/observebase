package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
)

func TestListRoutesRefuseUnknownOrInvalidQueryParameters(t *testing.T) {
	t.Parallel()
	h := newServer(t, Options{Auth: as(auth.RoleViewer), API: []Registrar{routesFunc(func(r auth.Routes) {
		r.GET("/dashboards", auth.RoleViewer, auth.Read, ok)
		r.GET("/models", auth.RoleViewer, auth.Read, ok)
	})}})
	takes := "cursor, datasource, "
	cases := []struct {
		method, query string
		status        int
		body          string
	}{
		{"GET", "limit=5&offset=0&var-env=prod", 200, "ok"},
		{"GET", "limit=0", 400, `{"code":"invalid_request","error":"query parameter \"limit\" must be an integer from 1 to 250"}`},
		{"GET", "offset=-1", 400, `{"code":"invalid_request","error":"query parameter \"offset\" must be an integer from 0 to 100000"}`},
		{"GET", "datasource=", 400, `{"code":"invalid_request","error":"query parameter \"datasource\" must be a valid value of 1 to 64 characters"}`},
		{"GET", "limit=5;x", 400, `{"code":"invalid_request","error":"the query string is malformed; escape ; and other reserved characters in a value"}`},
	}
	for _, tc := range cases {
		rec := serve(h, tc.method, "/api/v1/dashboards?"+tc.query)
		if rec.Code != tc.status || (tc.body != "" && rec.Body.String() != tc.body) {
			t.Errorf("%s ?%s = %d %s", tc.method, tc.query, rec.Code, rec.Body)
		}
	}
	rec := serve(h, http.MethodGet, "/api/v1/dashboards?zzz=1&b%20ad=2")
	body := decode(t, rec)
	if msg, _ := body["error"].(string); rec.Code != 400 || !strings.HasPrefix(msg, "unknown query parameter zzz, ...; this route takes "+takes) {
		t.Errorf("unknown = %d %v", rec.Code, body)
	}

	none := serve(h, http.MethodGet, "/api/v1/models?q=1")
	if none.Code != 400 || none.Body.String() != `{"code":"invalid_request","error":"unknown query parameter q; this route takes no query parameters"}` {
		t.Errorf("models = %d %s", none.Code, none.Body)
	}
}

func TestAHeadRequestIsCheckedAsItsGet(t *testing.T) {
	t.Parallel()
	params, err := documentedQueryParams()
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	engine.Group(apiPrefix, warnUnknownQuery(params)).HEAD("/dashboards", ok)
	if rec := serve(engine, http.MethodHead, "/api/v1/dashboards?limit=5"); rec.Code != 200 {
		t.Errorf("documented = %d", rec.Code)
	}
	if rec := serve(engine, http.MethodHead, "/api/v1/dashboards?zzz=1"); rec.Code != 400 {
		t.Errorf("unknown = %d", rec.Code)
	}
}

func TestOtherRoutesOnlyReportUnknownQueryParameters(t *testing.T) {
	t.Parallel()
	h := newServer(t, Options{Auth: as(auth.RoleViewer), API: []Registrar{routesFunc(func(r auth.Routes) {
		r.GET("/not-in-the-document", auth.RoleViewer, auth.Read, ok)
	})}})
	cases := []struct {
		method, target, header string
	}{
		{"POST", "/api/v1/datasources/prom/recheck?b=1&a=2&var-x=3", "a, b"},
		{"POST", "/api/v1/datasources/prom/recheck", ""},
		{"GET", "/api/v1/not-in-the-document?a=1", ""},
	}
	for _, tc := range cases {
		if got := serve(h, tc.method, tc.target).Header().Get(unknownQueryHeader); got != tc.header {
			t.Errorf("%s %s header = %q, want %q", tc.method, tc.target, got, tc.header)
		}
	}
}

func TestReportedNamesAreCappedAndHideUnreportableNames(t *testing.T) {
	t.Parallel()
	twelve := strings.Split("a b c d e f g h i j k l", " ")
	cases := []struct {
		names []string
		want  string
	}{
		{[]string{"limit", "x.y", "a[0]", "snake_case-1"}, "limit, x.y, a[0], snake_case-1"},
		{twelve, "a, b, c, d, e, f, g, h, i, j, ..."},
		{[]string{"ok", "<script>", strings.Repeat("n", 65)}, "ok, ..."},
		{[]string{"bad name"}, "..."},
	}
	for _, tc := range cases {
		if got := reportedNames(tc.names); got != tc.want {
			t.Errorf("reportedNames(%q) = %q, want %q", tc.names, got, tc.want)
		}
	}
}

func TestExpectationDescribesTheSchema(t *testing.T) {
	t.Parallel()
	one, ten, max64 := 1.0, 10.5, uint64(64)
	schema := func(s *openapi3.Schema) *openapi3.SchemaRef { return &openapi3.SchemaRef{Value: s} }
	typed := func(kind string) *openapi3.Schema { return &openapi3.Schema{Type: &openapi3.Types{kind}} }
	with := func(s *openapi3.Schema, f func(*openapi3.Schema)) *openapi3.Schema { f(s); return s }
	cases := []struct {
		ref  *openapi3.SchemaRef
		want string
	}{
		{nil, "a valid value"},
		{&openapi3.SchemaRef{}, "a valid value"},
		{schema(&openapi3.Schema{Enum: []any{"asc", "desc"}}), "one of asc, desc"},
		{schema(typed("integer")), "an integer"},
		{schema(with(typed("integer"), func(s *openapi3.Schema) { s.Min, s.Max = &one, &ten })), "an integer from 1 to 10.5"},
		{schema(with(typed("number"), func(s *openapi3.Schema) { s.Min = &one })), "a number of at least 1"},
		{schema(with(typed("number"), func(s *openapi3.Schema) { s.Max = &ten })), "a number of at most 10.5"},
		{schema(typed("boolean")), "true or false"},
		{schema(with(typed("array"), func(s *openapi3.Schema) { s.Items = schema(&openapi3.Schema{Format: "uuid"}) })), "a list in which each value is a UUID"},
		{schema(&openapi3.Schema{Format: "date-time"}), "an RFC 3339 time"},
		{schema(with(typed("string"), func(s *openapi3.Schema) { s.MinLength, s.MaxLength = 2, &max64 })), "a valid value of 2 to 64 characters"},
		{schema(with(typed("string"), func(s *openapi3.Schema) { s.MaxLength = &max64 })), "a valid value of at most 64 characters"},
		{schema(with(typed("string"), func(s *openapi3.Schema) { s.MinLength = 2 })), "a valid value"},
	}
	for _, tc := range cases {
		if got := expectation(tc.ref); got != tc.want {
			t.Errorf("expectation = %q, want %q", got, tc.want)
		}
	}
}

func TestEveryListOperationIsAGetWhoseQueryParametersAreKnown(t *testing.T) {
	t.Parallel()
	params, err := documentedQueryParams()
	if err != nil {
		t.Fatal(err)
	}
	list := params["GET /api/v1/dashboards"]
	if !list.list || list.takes() == "no query parameters" {
		t.Errorf("listDashboards = %+v", list)
	}
	if params["POST /api/v1/datasources/{uid}/recheck"].list {
		t.Error("recheck is a list route")
	}
	if got := params.unknown("get", "/api/v1/dashboards", map[string][]string{"limit": nil, "var-x": nil, "zz": nil, "aa": nil}); strings.Join(got, ",") != "aa,zz" {
		t.Errorf("unknown = %v", got)
	}
	if got := params.unknown(http.MethodGet, "/nowhere", map[string][]string{"x": nil}); got != nil {
		t.Errorf("unknown on an undocumented route = %v", got)
	}
}
