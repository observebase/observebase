package proxyhttp

import (
	"context"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/logvolume"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/telemetry"
)

type routeCase struct {
	name      string
	as, uid   string
	body      any
	status    int
	code, msg string
}

func checkRoutes(t *testing.T, e *env, route string, cases []routeCase) {
	t.Helper()
	for _, c := range cases {
		as := c.as
		if as == "" {
			as = "viewer"
		}
		uid := c.uid
		if uid == "" {
			uid = "logs"
		}
		rec := e.post(as, "/api/v1/datasources/"+uid+"/"+route, c.body)
		got := decode[errorBody](t, rec)
		if rec.Code != c.status || got.Code != c.code || got.Error != c.msg {
			t.Errorf("%s %s: %d %q %q, want %d %q %q", route, c.name, rec.Code, got.Code, got.Error, c.status, c.code, c.msg)
		}
	}
}

func with(base map[string]any, overrides ...any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for i := 0; i+1 < len(overrides); i += 2 {
		key := overrides[i].(string)
		if overrides[i+1] == nil {
			delete(out, key)
			continue
		}
		out[key] = overrides[i+1]
	}
	return out
}

var (
	absolute = map[string]any{"from": "2024-03-01T00:00:00Z", "to": "2024-03-01T01:00:00Z"}
	tooLong  = strings.Repeat("x", 64<<10+1)
)

func TestExploreRunsOneQueryUnderDraftLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := with(absolute, "query", "rate(x)", "kind", "range", "max_data_points", 60)
	rec := e.post("key", "/api/v1/datasources/prom/query", body)
	got := decode[dataJSON](t, rec)
	if rec.Code != 200 || got.Meta.Kind != "range" || got.Meta.StepMS != 60000 || got.Frames[0].Labels["q"] != "rate(x)" || got.Meta.Cached {
		t.Fatalf("explore = %d %s", rec.Code, rec.Body)
	}
	run := e.prom.ran()
	if len(run) != 1 || run[0].Limits != queryproxy.DraftLimits || !run[0].Bounded || run[0].User.ID != "k1" {
		t.Errorf("explore ran as %+v", run)
	}
	instant := decode[dataJSON](t, e.post("viewer", "/api/v1/datasources/prom/query", with(absolute, "query", "up", "kind", "instant", "limit", 5)))
	if instant.Meta.Kind != "instant" || instant.Meta.Rows != 2 {
		t.Errorf("instant = %+v", instant.Meta)
	}
	if run := e.prom.ran(); run[1].Limits.MaxRows != 5 || !run[1].Instant {
		t.Errorf("limit = %+v", run[1])
	}
	e.logs.frames = func(datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
		f := series(nil, t0, 1.0)
		f.Meta = &datasource.FrameMeta{Truncated: true}
		return []datasource.Frame{f}, nil
	}
	paged := decode[dataJSON](t, e.post("viewer", "/api/v1/datasources/logs/query", with(absolute, "query", "{a}", "kind", "instant")))
	if paged.Meta.Note != queryproxy.MoreRowsNote || !paged.Meta.Truncated {
		t.Errorf("a page source suggests paging: %+v", paged.Meta)
	}
	unpaged := decode[dataJSON](t, e.post("viewer", "/api/v1/datasources/logs/query", with(absolute, "query", "{a}", "kind", "range")))
	if unpaged.Meta.Note != queryproxy.NarrowNote {
		t.Errorf("a range query cannot page: %+v", unpaged.Meta)
	}
}

func TestExploreRefusesBadRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	base := with(absolute, "query", "up", "kind", "instant")
	checkRoutes(t, e, "query", []routeCase{
		{name: "no query", uid: "prom", body: with(base, "query", nil), status: 400, code: "invalid_request", msg: "query must be from 1 byte to 64 KiB"},
		{name: "long query", uid: "prom", body: with(base, "query", tooLong), status: 400, code: "query_too_long", msg: "query must be at most 64 KiB"},
		{name: "kind", uid: "prom", body: with(base, "kind", "both"), status: 400, code: "invalid_request", msg: "kind must be range or instant"},
		{name: "no to", uid: "prom", body: with(base, "to", nil), status: 400, code: "invalid_request", msg: "from and to are required"},
		{name: "limit", uid: "prom", body: with(base, "limit", 1001), status: 400, code: "invalid_request", msg: "limit must be from 1 to 1000"},
		{name: "points on instant", uid: "prom", body: with(base, "max_data_points", 10), status: 400, code: "invalid_request", msg: "max_data_points applies to range queries only"},
		{name: "page without size", uid: "prom", body: with(base, "page", 2), status: 400, code: "invalid_request", msg: queryproxy.PageNeedsSize},
		{name: "cursor without size", uid: "prom", body: with(base, "cursor", "c"), status: 400, code: "invalid_request", msg: queryproxy.PageNeedsSize},
		{name: "sort without size", uid: "prom", body: with(base, "sort", "-x"), status: 400, code: "invalid_request", msg: queryproxy.SortNeedsSize},
		{name: "as written without size", uid: "prom", body: with(base, "as_written", true), status: 400, code: "invalid_request", msg: queryproxy.AsWrittenNeedsSize},
		{name: "paged range", uid: "prom", body: with(base, "kind", "range", "page_size", 50), status: 400, code: "invalid_request", msg: queryproxy.PagingIsInstant},
		{name: "limit with page", uid: "prom", body: with(base, "limit", 5, "page_size", 50), status: 400, code: "invalid_request", msg: queryproxy.LimitWithPage},
		{name: "small page", uid: "prom", body: with(base, "page_size", 49), status: 400, code: "invalid_request", msg: queryproxy.PageSizeOutside},
		{name: "page zero", uid: "prom", body: with(base, "page_size", 50, "page", 0), status: 400, code: "invalid_request", msg: queryproxy.PageBelowOne},
		{name: "long cursor", uid: "prom", body: with(base, "page_size", 50, "cursor", strings.Repeat("c", 2049)), status: 400, code: "invalid_request", msg: queryproxy.CursorTooLong},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "bad zone", uid: "prom", body: with(base, "timezone", "Mars/Base"), status: 400, code: "invalid_request", msg: "invalid request: tz is not a known time zone"},
		{name: "bad range", uid: "prom", body: with(base, "from", "soon"), status: 400, code: "invalid_request", msg: "invalid request: from is not a valid time"},
		{name: "bad points", uid: "prom", body: with(base, "kind", "range", "max_data_points", 5), status: 400, code: "invalid_request", msg: "invalid request: max_data_points must be an integer from 10 to 11000"},
		{name: "failing query", uid: "prom", body: with(base, "query", "bad"), status: 422, code: "query_invalid", msg: "invalid query: secret parse error near bad"},
		{name: "down", uid: "prom", body: with(base, "query", "down"), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: secret host 10.0.0.1 refused"},
		{name: "not a page source", uid: "prom", body: with(base, "page_size", 50), status: 400, code: "invalid_request", msg: queryproxy.NotPageSource},
		{name: "unknown field", uid: "prom", body: with(base, "expr", "x"), status: 400, code: "invalid_request", msg: `unknown field "expr"; remove it or check the field names in the API reference`},
	})
}

func TestExplorePagesAPageSource(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	next := &datasource.PageCursor{Page: 2}
	e.logs.page = func(req datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error) {
		if req.Query.Text == "mistyped" {
			return []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{"x"}}}}}, datasource.PageInfo{}, nil
		}
		if req.Query.Text == "unknown" {
			return nil, datasource.PageInfo{Page: 1, PageSize: 50, TotalRelation: datasource.TotalUnknown}, nil
		}
		f := series(nil, t0, 1.0)
		f.Meta = &datasource.FrameMeta{Truncated: true, RowsTotal: 9}
		return []datasource.Frame{f}, datasource.PageInfo{Page: 1, PageSize: 50, Total: 120, TotalRelation: datasource.TotalAtLeast, HasNext: true, Next: next}, nil
	}
	rec := e.post("viewer", "/api/v1/datasources/logs/query", with(absolute, "query", "{a}", "kind", "instant", "page_size", 50, "as_written", true))
	got := decode[dataJSON](t, rec)
	if rec.Code != 200 || got.Meta.Page == nil || got.Meta.Page.Total == nil || *got.Meta.Page.Total != 120 || got.Meta.Page.TotalRelation != "gte" || !got.Meta.Page.HasNext || got.Meta.Page.Next == "" || got.Meta.Truncated || got.Meta.Note != queryproxy.FullPageNote {
		t.Errorf("page = %d %s", rec.Code, rec.Body)
	}
	req := e.logs.requests()[0].(datasource.PageRequest)
	if req.Query.Limits != queryproxy.DraftLimits || !req.AsWritten || req.PageSize != 50 || req.Page != 1 {
		t.Errorf("page request = %+v", req)
	}
	unknown := decode[dataJSON](t, e.post("viewer", "/api/v1/datasources/logs/query", with(absolute, "query", "unknown", "kind", "instant", "page_size", 50, "page", 2)))
	if unknown.Meta.Page == nil || unknown.Meta.Page.Total != nil {
		t.Errorf("an unknown total is left out: %+v", unknown.Meta.Page)
	}
	wantError(t, e.post("viewer", "/api/v1/datasources/logs/query", with(absolute, "query", "mistyped", "kind", "instant", "page_size", 50)), 500, "internal", "internal error")
	wantError(t, e.post("viewer", "/api/v1/datasources/logs/query", with(absolute, "query", "x", "kind", "instant", "page_size", 50, "cursor", "zz", "sort", "-a")), 400, "invalid_request", queryproxy.SortUnsupported)
}

func TestFacetsReadOneQueryWithinBounds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.facets = func(req datasource.FacetRequest) (datasource.Facets, error) {
		if req.Query.Text == "down" {
			return datasource.Facets{}, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		if req.Query.Text == "none" {
			return datasource.Facets{}, nil
		}
		return datasource.Facets{Sampled: true, LinesSampled: 3, Fields: []datasource.FacetField{
			{Name: "b", Values: []datasource.FacetValue{{Value: "x", Count: 1}}},
			{Name: "a", Exact: true, Values: []datasource.FacetValue{{Value: "1", Count: 2}, {Value: "2", Count: 1}}},
		}}, nil
	}
	rec := e.post("viewer", "/api/v1/datasources/logs/log-facets", with(absolute, "query", "{a}", "fields", []string{"a", "b"}, "limit", 1, "sample", 100))
	if rec.Code != 200 || rec.Body.String() != `{"sampled":true,"lines_sampled":3,"fields":[{"name":"a","kind":"","exact":true,"values":[{"value":"1","count":2}],"truncated":true},{"name":"b","kind":"","exact":false,"values":[{"value":"x","count":1}],"truncated":false}],"truncated":false}` {
		t.Errorf("facets = %d %s", rec.Code, rec.Body)
	}
	req := e.logs.requests()[0].(datasource.FacetRequest)
	if req.Limit != 1 || req.Sample != 100 || req.Query.Limits != queryproxy.DraftLimits || !reflect.DeepEqual(req.Fields, []string{"a", "b"}) || req.Range != (datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}) {
		t.Errorf("facet request = %+v", req)
	}
	if rec := e.post("viewer", "/api/v1/datasources/logs/log-facets", with(absolute, "query", "none")); rec.Body.String() != `{"sampled":false,"lines_sampled":0,"fields":[],"truncated":false}` {
		t.Errorf("no facets = %s", rec.Body)
	}
	if req := e.logs.requests()[1].(datasource.FacetRequest); req.Limit != defaultFacetLimit || req.Sample != defaultFacetSample {
		t.Errorf("defaults = %+v", req)
	}
	base := with(absolute, "query", "{a}")
	checkRoutes(t, e, "log-facets", []routeCase{
		{name: "no query", body: with(base, "query", ""), status: 400, code: "invalid_request", msg: "query must be from 1 byte to 64 KiB"},
		{name: "long query", body: with(base, "query", tooLong), status: 400, code: "query_too_long", msg: "query must be at most 64 KiB"},
		{name: "no from", body: with(base, "from", nil), status: 400, code: "invalid_request", msg: "from and to are required"},
		{name: "limit", body: with(base, "limit", 51), status: 400, code: "invalid_request", msg: "limit must be from 1 to 50"},
		{name: "sample", body: with(base, "sample", 99), status: 400, code: "invalid_request", msg: "sample must be from 100 to 5000"},
		{name: "no fields", body: with(base, "fields", []string{}), status: 400, code: "invalid_request", msg: "fields must name from 1 to 50 fields"},
		{name: "empty field", body: with(base, "fields", []string{""}), status: 400, code: "invalid_request", msg: "each field must be from 1 to 200 bytes"},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "not a facet source", uid: "prom", body: base, status: 400, code: "invalid_request", msg: facetsReadsTypes},
		{name: "bad zone", body: with(base, "timezone", "Mars/Base"), status: 400, code: "invalid_request", msg: "invalid request: tz is not a known time zone"},
		{name: "bad time", body: with(base, "to", "x"), status: 400, code: "invalid_request", msg: "invalid request: to is not a valid time"},
		{name: "down", body: with(base, "query", "down"), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
	})
}

func TestLogContextReadsBothSidesOfTheAnchor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.lines = func(req datasource.LinesRequest) ([]datasource.Frame, error) {
		switch req.Query.Text {
		case "down":
			return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
		case "mistyped":
			return []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{"x"}}}}}, nil
		}
		f := series(nil, req.Range.From, 1.0)
		if req.Direction == datasource.Forward {
			f.Meta = &datasource.FrameMeta{Truncated: true}
		}
		return []datasource.Frame{f}, nil
	}
	anchor := t0.UnixNano()
	rec := e.post("viewer", "/api/v1/datasources/logs/log-context", map[string]any{"query": "{a}", "anchor": "1709251200000000000", "before": 3, "window_ms": 60000})
	got := decode[struct {
		Anchor string `json:"anchor"`
		Before struct {
			Frames    []frameJSON `json:"frames"`
			Truncated bool        `json:"truncated"`
		} `json:"before"`
		After struct {
			Frames    []frameJSON `json:"frames"`
			Truncated bool        `json:"truncated"`
		} `json:"after"`
	}](t, rec)
	if rec.Code != 200 || got.Anchor != "1709251200000000000" || len(got.Before.Frames) != 1 || got.Before.Truncated || !got.After.Truncated {
		t.Errorf("context = %d %s", rec.Code, rec.Body)
	}
	at := time.Unix(0, anchor)
	want := map[datasource.LineDirection]datasource.LinesRequest{
		datasource.Backward: {Direction: datasource.Backward, Limit: 3, Range: datasource.TimeRange{From: at.Add(-time.Minute), To: at}},
		datasource.Forward:  {Direction: datasource.Forward, Limit: defaultContextLines, Range: datasource.TimeRange{From: at.Add(time.Nanosecond), To: at.Add(time.Minute)}},
	}
	for _, r := range e.logs.requests() {
		req := r.(datasource.LinesRequest)
		w := want[req.Direction]
		if req.Limit != w.Limit || req.Range != w.Range || req.Query.Limits != queryproxy.DraftLimits {
			t.Errorf("%s side = %+v", req.Direction, req)
		}
	}
	zero := e.post("viewer", "/api/v1/datasources/logs/log-context", map[string]any{"query": "{a}", "anchor": "1709251200000000000", "before": 0, "after": 0})
	if zero.Body.String() != `{"anchor":"1709251200000000000","before":{"frames":[],"truncated":false},"after":{"frames":[],"truncated":false}}` {
		t.Errorf("no lines = %s", zero.Body)
	}
	base := map[string]any{"query": "{a}", "anchor": "1709251200000000000"}
	checkRoutes(t, e, "log-context", []routeCase{
		{name: "no query", body: with(base, "query", nil), status: 400, code: "invalid_request", msg: "query must be from 1 byte to 64 KiB"},
		{name: "long query", body: with(base, "query", tooLong), status: 400, code: "query_too_long", msg: "query must be at most 64 KiB"},
		{name: "no anchor", body: with(base, "anchor", ""), status: 400, code: "invalid_request", msg: "anchor is required"},
		{name: "many lines", body: with(base, "after", 501), status: 400, code: "invalid_request", msg: "before and after must be from 0 to 500"},
		{name: "negative lines", body: with(base, "before", -1), status: 400, code: "invalid_request", msg: "before and after must be from 0 to 500"},
		{name: "window", body: with(base, "window_ms", 999), status: 400, code: "invalid_request", msg: "window_ms must be from 1000 to 86400000"},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "not a line source", uid: "prom", body: base, status: 400, code: "invalid_request", msg: notLineSource},
		{name: "anchor text", body: with(base, "anchor", "noon"), status: 400, code: "invalid_request", msg: "anchor must be a nanosecond epoch time"},
		{name: "down", body: with(base, "query", "down"), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
		{name: "mistyped", body: with(base, "query", "mistyped"), status: 500, code: "internal", msg: "internal error"},
	})
}

func TestLogPatternsRouteClustersSampledLines(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.lines = func(req datasource.LinesRequest) ([]datasource.Frame, error) {
		if req.Query.Text == "down" {
			return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		return []datasource.Frame{{Fields: []datasource.Field{
			{Name: "Time", Type: datasource.FieldTime, Values: []any{t0, t0}},
			{Name: "Body", Type: datasource.FieldString, Values: []any{"user 1 failed", "user 2 failed"}},
		}}}, nil
	}
	rec := e.post("viewer", "/api/v1/datasources/logs/log-patterns", with(absolute, "query", "{a}", "limit", 5, "sample", 100))
	got := decode[queryproxy.LogPatterns](t, rec)
	if rec.Code != 200 || got.Source != "server" || len(got.Patterns) != 1 || got.Patterns[0].Pattern != "user <*> failed" {
		t.Errorf("patterns = %d %s", rec.Code, rec.Body)
	}
	if req := e.logs.requests()[0].(datasource.LinesRequest); req.Limit != 100 || req.Query.Limits.MaxRows != 100 || req.Query.Limits.Timeout != queryproxy.DraftLimits.Timeout {
		t.Errorf("lines request = %+v", req)
	}
	e.post("viewer", "/api/v1/datasources/logs/log-patterns", with(absolute, "query", "{a}"))
	if req := e.logs.requests()[1].(datasource.LinesRequest); req.Limit != defaultPatternSample {
		t.Errorf("default sample = %d", req.Limit)
	}
	base := with(absolute, "query", "{a}")
	checkRoutes(t, e, "log-patterns", []routeCase{
		{name: "no query", body: with(base, "query", ""), status: 400, code: "invalid_request", msg: "query must be from 1 byte to 64 KiB"},
		{name: "long query", body: with(base, "query", tooLong), status: 400, code: "query_too_long", msg: "query must be at most 64 KiB"},
		{name: "no to", body: with(base, "to", nil), status: 400, code: "invalid_request", msg: "from and to are required"},
		{name: "limit", body: with(base, "limit", 101), status: 400, code: "invalid_request", msg: "limit must be from 1 to 100"},
		{name: "sample", body: with(base, "sample", 5001), status: 400, code: "invalid_request", msg: "sample must be from 100 to 5000"},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "not a line source", uid: "prom", body: base, status: 400, code: "invalid_request", msg: patternsReadTypes},
		{name: "bad zone", body: with(base, "timezone", "Mars/Base"), status: 400, code: "invalid_request", msg: "invalid request: tz is not a known time zone"},
		{name: "bad time", body: with(base, "from", "x"), status: 400, code: "invalid_request", msg: "invalid request: from is not a valid time"},
		{name: "down", body: with(base, "query", "down"), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
	})
}

func TestNamesRoutesListMetricsLabelsAndValues(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cases := []struct {
		target string
		status int
		body   string
	}{
		{"/api/v1/datasources/prom/metrics?search=u&limit=5", 200, `{"datasource":"prom","metrics":[{"name":"up"}],"truncated":false}`},
		{"/api/v1/datasources/prom/labels?metric=up&from=now-1h&to=now&timezone=UTC", 200, `{"datasource":"prom","labels":["job"],"truncated":false}`},
		{"/api/v1/datasources/prom/labels/job/values", 200, `{"datasource":"prom","label":"job","values":["api"],"truncated":false}`},
		{"/api/v1/datasources/prom/metrics?from=now-1h", 400, `{"code":"invalid_request","error":"invalid request: unknown query parameter"}`},
		{"/api/v1/datasources/prom/metrics?search=a&search=b", 400, `{"code":"invalid_request","error":"invalid request: search must be given once"}`},
		{"/api/v1/datasources/prom/metrics?limit=0", 400, `{"code":"invalid_request","error":"invalid request: limit must be between 1 and 500"}`},
		{"/api/v1/datasources/prom/metrics?limit=05", 400, `{"code":"invalid_request","error":"invalid request: limit must be between 1 and 500"}`},
		{"/api/v1/datasources/prom/metrics?a=%zz", 400, `{"code":"invalid_request","error":"invalid request: the query string is malformed"}`},
		{"/api/v1/datasources/prom/labels?from=now-1h", 400, `{"code":"invalid_request","error":"invalid request: from and to must be given together"}`},
		{"/api/v1/datasources/prom/labels?from=x&to=now", 400, `{"code":"invalid_request","error":"invalid request: from is not a valid time"}`},
		{"/api/v1/datasources/prom/labels?from=now-1h&to=now&timezone=Mars/Base", 400, `{"code":"invalid_request","error":"invalid request: tz is not a known time zone"}`},
		{"/api/v1/datasources/prom/metrics?search=" + strings.Repeat("s", 201), 400, `{"code":"invalid_request","error":"search must be at most 200 bytes"}`},
		{"/api/v1/datasources/prom/metrics?search=fail", 502, `{"code":"datasource_unavailable","error":"datasource unavailable: secret upstream text"}`},
		{"/api/v1/datasources/ch/labels", 400, `{"code":"invalid_request","error":"table or metric is required for ClickHouse labels"}`},
		{"/api/v1/datasources/nope/metrics", 404, `{"code":"not_found","error":"datasource not found"}`},
		{"/api/v1/datasources/secret/metrics", 404, `{"code":"not_found","error":"datasource not found"}`},
	}
	for _, c := range cases {
		rec := e.get("key", c.target)
		if rec.Code != c.status || rec.Body.String() != c.body {
			t.Errorf("%s = %d %s", c.target, rec.Code, rec.Body)
		}
	}
	if rec := e.get("admin", "/api/v1/datasources/secret/metrics"); rec.Code != 200 {
		t.Errorf("an admin reads a restricted datasource: %d", rec.Code)
	}
}

func TestServicesRouteListsServicesInAWindow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.services = func(req datasource.ServiceRequest) (datasource.ServiceList, error) {
		if req.Signal == telemetry.Metrics {
			return datasource.ServiceList{}, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		return datasource.ServiceList{Signal: "logs", Field: "service_name", Values: []string{"api", "db"}}, nil
	}
	cases := []struct {
		target string
		status int
		body   string
	}{
		{"/api/v1/datasources/logs/services?signal=logs&window=15m", 200, `{"datasource":"logs","signal":"logs","field":"service_name","window_seconds":900,"services":["api","db"],"truncated":false}`},
		{"/api/v1/datasources/logs/services", 200, `{"datasource":"logs","signal":"logs","field":"service_name","window_seconds":3600,"services":["api","db"],"truncated":false}`},
		{"/api/v1/datasources/logs/services?signal=spans", 400, `{"code":"invalid_request","error":"invalid request: signal must be logs, traces or metrics"}`},
		{"/api/v1/datasources/logs/services?window=soon", 400, `{"code":"invalid_request","error":"invalid request: window must be a duration such as 15m or 1h"}`},
		{"/api/v1/datasources/logs/services?window=1s", 400, `{"code":"invalid_request","error":"window must be between 1m0s and 6h0m0s"}`},
		{"/api/v1/datasources/logs/services?limit=1", 400, `{"code":"invalid_request","error":"invalid request: unknown query parameter"}`},
		{"/api/v1/datasources/logs/services?signal=logs&signal=traces", 400, `{"code":"invalid_request","error":"invalid request: signal must be given once"}`},
		{"/api/v1/datasources/logs/services?a=%zz", 400, `{"code":"invalid_request","error":"invalid request: the query string is malformed"}`},
		{"/api/v1/datasources/logs/services?signal=metrics", 502, `{"code":"datasource_unavailable","error":"datasource unavailable: down"}`},
		{"/api/v1/datasources/nope/services", 404, `{"code":"not_found","error":"datasource not found"}`},
	}
	for _, c := range cases {
		rec := e.get("viewer", c.target)
		if rec.Code != c.status || rec.Body.String() != c.body {
			t.Errorf("%s = %d %s", c.target, rec.Code, rec.Body)
		}
	}
}

const traceID = "0123456789abcdef0123456789abcdef"

func TestTraceRouteReadsOneTraceUnderTheSpanBudget(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var budget int
	var asked datasource.TimeRange
	e.logs.trace = func(id string, r datasource.TimeRange, maxSpans int) (datasource.Frame, error) {
		budget, asked = maxSpans, r
		switch id {
		case "00000000000000000000000000000001":
			return datasource.Frame{}, datasource.ErrNotFound
		case "00000000000000000000000000000002":
			return datasource.Frame{}, datasource.Errorf(datasource.ErrTimeout, "slow")
		case "00000000000000000000000000000003":
			return datasource.Frame{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{"x"}}}}, nil
		}
		return datasource.Frame{Fields: []datasource.Field{{Name: "spanID", Type: datasource.FieldString, Values: []any{"a", "b"}}}}, nil
	}
	rec := e.get("key", "/api/v1/datasources/logs/traces/"+strings.ToUpper(traceID)+"?from=2024-03-01T00:00:00Z&to=2024-03-01T01:00:00Z&timezone=UTC")
	got := decode[dataJSON](t, rec)
	if rec.Code != 200 || got.Meta.Kind != "instant" || got.Meta.Rows != 2 || len(got.Frames) != 1 || budget != datasource.TraceSpanBudget || asked != (datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}) {
		t.Errorf("trace = %d %s, budget %d", rec.Code, rec.Body, budget)
	}
	if e.logs.requests()[0] != traceID {
		t.Errorf("the id is lowered: %v", e.logs.requests()[0])
	}
	before := time.Now()
	e.get("viewer", "/api/v1/datasources/logs/traces/"+traceID)
	if span := asked.To.Sub(asked.From); span != 24*time.Hour || asked.To.Before(before.Add(-time.Second)) {
		t.Errorf("the default range is the last day: %+v", asked)
	}
	cases := []struct {
		target    string
		status    int
		code, msg string
	}{
		{"logs/traces/xyz", 400, "invalid_request", traceIDMessage},
		{"nope/traces/" + traceID, 404, "not_found", "datasource not found"},
		{"prom/traces/" + traceID, 400, "invalid_request", traceSourcesMessage},
		{"logs/traces/" + traceID + "?limit=1", 400, "invalid_request", "invalid request: unknown query parameter"},
		{"logs/traces/" + traceID + "?from=x", 400, "invalid_request", "invalid request: from is not a valid time"},
		{"logs/traces/00000000000000000000000000000001", 404, "not_found", traceNotFoundMessage},
		{"logs/traces/00000000000000000000000000000002", 504, "query_timeout", "query timed out: slow"},
		{"logs/traces/00000000000000000000000000000003", 500, "internal", "internal error"},
	}
	for _, c := range cases {
		wantError(t, e.get("viewer", "/api/v1/datasources/"+c.target), c.status, c.code, c.msg)
	}
}

func TestTraceCompareRanksAttributeDifferences(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.attrs = func(req datasource.TraceAttributesRequest) ([]datasource.TraceAttributeSet, error) {
		if req.IDs[0] == "00000000000000000000000000000009" {
			return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		if req.IDs[0] == traceID {
			return []datasource.TraceAttributeSet{{ID: traceID, Attributes: []datasource.TraceAttribute{{Key: "region", Value: "eu"}}}}, nil
		}
		return []datasource.TraceAttributeSet{{ID: req.IDs[0], Attributes: []datasource.TraceAttribute{{Key: "region", Value: "us"}}}}, nil
	}
	other := "fedcba9876543210fedcba9876543210"
	rec := e.post("viewer", "/api/v1/datasources/logs/trace-compare", with(absolute, "selected", []string{strings.ToUpper(traceID), traceID}, "baseline", []string{other, "1111111111111111"}, "limit", 1))
	want := `{"selected":{"requested":1,"read":1},"baseline":{"requested":2,"read":1},"attributes":1,"partial":true,"differences":[{"attribute":"region","value":"eu","selected_share":1,"baseline_share":0,"selected_count":1,"baseline_count":0}],"truncated":true}`
	if rec.Code != 200 || rec.Body.String() != want {
		t.Errorf("compare = %d %s", rec.Code, rec.Body)
	}
	if req := e.logs.requests()[0].(datasource.TraceAttributesRequest); req.MaxSpans != datasource.CompareSpanBudget || !reflect.DeepEqual(req.IDs, []string{traceID}) {
		t.Errorf("selected request = %+v", req)
	}
	if rec := e.post("viewer", "/api/v1/datasources/logs/trace-compare", with(absolute, "selected", []string{traceID}, "baseline", []string{other})); rec.Code != 200 || !strings.HasSuffix(rec.Body.String(), `"truncated":false}`) {
		t.Errorf("default limit = %d %s", rec.Code, rec.Body)
	}
	base := with(absolute, "selected", []string{traceID}, "baseline", []string{other})
	checkRoutes(t, e, "trace-compare", []routeCase{
		{name: "no range", body: with(base, "from", nil), status: 400, code: "invalid_request", msg: "from and to are required"},
		{name: "limit", body: with(base, "limit", 0), status: 400, code: "invalid_request", msg: "limit must be from 1 to 100"},
		{name: "no selected", body: with(base, "selected", []string{}), status: 400, code: "invalid_request", msg: "selected must hold from 1 to 50 trace ids"},
		{name: "bad baseline", body: with(base, "baseline", []string{"x"}), status: 400, code: "invalid_request", msg: "baseline must hold trace ids of 16 or 32 hex characters"},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "not an attribute source", uid: "prom", body: base, status: 400, code: "invalid_request", msg: traceCompareSourcesMessage},
		{name: "bad zone", body: with(base, "timezone", "Mars/Base"), status: 400, code: "invalid_request", msg: "invalid request: tz is not a known time zone"},
		{name: "bad time", body: with(base, "from", "x"), status: 400, code: "invalid_request", msg: "invalid request: from is not a valid time"},
		{name: "selected down", body: with(base, "selected", []string{"00000000000000000000000000000009"}), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
		{name: "baseline down", body: with(base, "baseline", []string{"00000000000000000000000000000009"}), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
	})
}

func TestTraceLogsBuildsItsQueryFromCheckedIDs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.traceLogs = func(req datasource.TraceLogsRequest) ([]datasource.Frame, error) {
		switch req.Service {
		case "down":
			return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
		case "mistyped":
			return []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{"x"}}}}}, nil
		}
		return []datasource.Frame{series(nil, t0, 1.0)}, nil
	}
	rec := e.post("viewer", "/api/v1/datasources/logs/trace-logs", with(absolute, "trace_id", traceID, "span_id", "0123456789abcdef", "service", "api", "limit", 10, "timezone", "UTC"))
	got := decode[dataJSON](t, rec)
	if rec.Code != 200 || got.Meta.Kind != "instant" || len(got.Frames) != 1 || got.Meta.Rows != 1 {
		t.Errorf("trace logs = %d %s", rec.Code, rec.Body)
	}
	want := datasource.TraceLogsRequest{TraceID: traceID, SpanID: "0123456789abcdef", Service: "api", Range: datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}, Limit: 10, User: queryproxy.UserFor(principals["viewer"])}
	if req := e.logs.requests()[0].(datasource.TraceLogsRequest); req != want {
		t.Errorf("trace logs request = %+v", req)
	}
	e.post("viewer", "/api/v1/datasources/logs/trace-logs", with(absolute, "trace_id", traceID))
	if req := e.logs.requests()[1].(datasource.TraceLogsRequest); req.Limit != defaultTraceLogsLimit || req.SpanID != "" || req.Service != "" {
		t.Errorf("defaults = %+v", req)
	}
	base := with(absolute, "trace_id", traceID)
	checkRoutes(t, e, "trace-logs", []routeCase{
		{name: "no trace", body: with(base, "trace_id", nil), status: 400, code: "invalid_request", msg: "trace_id must be 16 or 32 hex characters"},
		{name: "query text", body: with(base, "query", "{a}"), status: 400, code: "invalid_request", msg: `unknown field "query"; remove it or check the field names in the API reference`},
		{name: "bad span", body: with(base, "span_id", "x"), status: 400, code: "invalid_request", msg: "span_id must be 16 hex characters"},
		{name: "empty service", body: with(base, "service", ""), status: 400, code: "invalid_request", msg: "service must be from 1 to 200 bytes"},
		{name: "no range", body: with(base, "to", nil), status: 400, code: "invalid_request", msg: "from and to are required"},
		{name: "limit", body: with(base, "limit", 1001), status: 400, code: "invalid_request", msg: "limit must be from 1 to 1000"},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "not a trace log source", uid: "prom", body: base, status: 400, code: "invalid_request", msg: "trace logs read Loki, ClickHouse, Elasticsearch and OpenSearch datasources"},
		{name: "bad zone", body: with(base, "timezone", "Mars/Base"), status: 400, code: "invalid_request", msg: "invalid request: tz is not a known time zone"},
		{name: "bad time", body: with(base, "from", "x"), status: 400, code: "invalid_request", msg: "invalid request: from is not a valid time"},
		{name: "down", body: with(base, "service", "down"), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
		{name: "mistyped", body: with(base, "service", "mistyped"), status: 500, code: "internal", msg: "internal error"},
		{name: "large body", body: with(base, "service", strings.Repeat("s", 5000)), status: 413, code: "too_large", msg: "request body is too large"},
	})
}

func TestTraceStatsBucketsARangeQuery(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p50 := 1.5
	e.logs.stats = func(req datasource.TraceStatsRequest) (datasource.TraceStats, error) {
		if req.Query == "down" {
			return datasource.TraceStats{}, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		return datasource.TraceStats{Step: req.Step, Spans: 3, Errors: 1, Buckets: []datasource.TraceBucket{{Start: req.Range.From, Spans: 3, Errors: 1, P50: &p50}}, Histogram: []datasource.DurationBucket{{LeMS: 10, Count: 3}}}, nil
	}
	rec := e.post("viewer", "/api/v1/datasources/logs/trace-stats", with(absolute, "query", "", "buckets", 6))
	want := `{"step_ms":360000,"partial":false,"spans":3,"errors":1,"buckets":[{"start":"2024-03-01T00:00:00Z","spans":3,"errors":1,"p50_ms":1.5,"p95_ms":null,"p99_ms":null}],"histogram":[{"le_ms":10,"count":3}]}`
	if rec.Code != 200 || rec.Body.String() != want {
		t.Errorf("stats = %d %s", rec.Code, rec.Body)
	}
	req := e.logs.requests()[0].(datasource.TraceStatsRequest)
	if req.Step != 6*time.Minute || req.Limits != queryproxy.DraftLimits || req.Range != (datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}) {
		t.Errorf("stats request = %+v", req)
	}
	e.post("viewer", "/api/v1/datasources/logs/trace-stats", with(absolute, "query", "x"))
	if req := e.logs.requests()[1].(datasource.TraceStatsRequest); req.Step != time.Minute {
		t.Errorf("default buckets step = %v", req.Step)
	}
	base := with(absolute, "query", "")
	checkRoutes(t, e, "trace-stats", []routeCase{
		{name: "no query", body: with(base, "query", nil), status: 400, code: "invalid_request", msg: "query is required"},
		{name: "long query", body: with(base, "query", tooLong), status: 400, code: "query_too_long", msg: "query must be at most 64 KiB"},
		{name: "no range", body: with(base, "from", nil), status: 400, code: "invalid_request", msg: "from and to are required"},
		{name: "buckets", body: with(base, "buckets", 201), status: 400, code: "invalid_request", msg: "buckets must be from 1 to 200"},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "not a stats source", uid: "prom", body: base, status: 400, code: "invalid_request", msg: traceStatsSourcesMessage},
		{name: "empty from", body: with(base, "from", ""), status: 400, code: "invalid_request", msg: "invalid request: from must be a time expression of 1 to 128 bytes"},
		{name: "bad time", body: with(base, "to", "x"), status: 400, code: "invalid_request", msg: "invalid request: to is not a valid time"},
		{name: "down", body: with(base, "query", "down"), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
	})
}

func TestLogVolumeReadsAVolumeSource(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.volume = func(req datasource.VolumeRequest) (*logvolume.Histogram, error) {
		switch req.Query.Text {
		case "pipeline":
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "pipeline error: 'JSONParserErr' at line 3")
		case "wrapped":
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "parse error at line 1, col 40: syntax error")
		case "plain":
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "unknown function")
		case "down":
			return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		h := logvolume.New(req.Range.From, req.Step, 2)
		h.Add(req.Range.From, logvolume.Error, 2)
		h.Add(req.Range.From.Add(req.Step), logvolume.Info, 1)
		h.CountedOnlyFrom(req.Range.From.Add(time.Minute))
		return h, nil
	}
	rec := e.post("viewer", "/api/v1/datasources/logs/log-volume", with(absolute, "query", "{a}", "buckets", 2))
	want := `{"step_ms":360000,"total":3,"buckets":[{"start":"2024-03-01T00:00:00Z","error":2,"warning":0,"info":0,"other":0},{"start":"2024-03-01T00:06:00Z","error":0,"warning":0,"info":1,"other":0}],"partial":true,"counted_from":"2024-03-01T00:01:00Z"}`
	if rec.Code != 200 || rec.Body.String() != want {
		t.Errorf("volume = %d %s", rec.Code, rec.Body)
	}
	req := e.logs.requests()[0].(datasource.VolumeRequest)
	if req.Step != 6*time.Minute || req.Counted != (datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}) || req.Query.Limits != queryproxy.DraftLimits {
		t.Errorf("volume request = %+v", req)
	}
	base := with(absolute, "query", "{a}")
	checkRoutes(t, e, "log-volume", []routeCase{
		{name: "no query", body: with(base, "query", ""), status: 400, code: "invalid_request", msg: "query must be from 1 byte to 64 KiB"},
		{name: "long query", body: with(base, "query", tooLong), status: 400, code: "query_too_long", msg: "query must be at most 64 KiB"},
		{name: "no range", body: with(base, "from", nil), status: 400, code: "invalid_request", msg: "from and to are required"},
		{name: "buckets", body: with(base, "buckets", 0), status: 400, code: "invalid_request", msg: "buckets must be from 1 to 200"},
		{name: "unknown datasource", uid: "nope", body: base, status: 404, code: "not_found", msg: "datasource not found"},
		{name: "not a volume source", uid: "prom", body: base, status: 400, code: "invalid_request", msg: "volume reads Loki, ClickHouse, Elasticsearch and OpenSearch datasources"},
		{name: "empty from", body: with(base, "from", ""), status: 400, code: "invalid_request", msg: "invalid request: from must be a time expression of 1 to 128 bytes"},
		{name: "bad time", body: with(base, "from", "x"), status: 400, code: "invalid_request", msg: "invalid request: from is not a valid time"},
		{name: "pipeline", body: with(base, "query", "pipeline"), status: 422, code: "query_invalid", msg: `invalid query: a parser stage failed on some lines (JSONParserErr), so the volume cannot count them; add | __error__="" after the parser to skip those lines`},
		{name: "wrapped", body: with(base, "query", "wrapped"), status: 422, code: "query_invalid", msg: "invalid query: the volume could not read the query as written; fix the query itself and the volume follows"},
		{name: "plain", body: with(base, "query", "plain"), status: 422, code: "query_invalid", msg: "invalid query: unknown function"},
		{name: "down", body: with(base, "query", "down"), status: 502, code: "datasource_unavailable", msg: "datasource unavailable: down"},
	})
}

func TestLogVolumeCountsClickHouseRowsThroughADerivedQuery(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ch.frames = func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
		if strings.Contains(q.Text, "lacking") {
			return []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{t0}}}}}, nil
		}
		if strings.Contains(q.Text, "down") {
			return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
		}
		return []datasource.Frame{{Fields: []datasource.Field{
			{Name: "time", Type: datasource.FieldTime, Values: []any{t0, t0.Add(30 * time.Minute), "x"}},
			{Name: "level", Type: datasource.FieldString, Values: []any{"error", "info", "info"}},
			{Name: "count", Type: datasource.FieldNumber, Values: []any{2.0, 1.4, 5.0}},
		}}}, nil
	}
	rec := e.post("viewer", "/api/v1/datasources/ch/log-volume", with(absolute, "query", "SELECT * FROM logs", "buckets", 2))
	got := decode[volumeJSON](t, rec)
	if rec.Code != 200 || got.StepMS != 360000 || got.Total != 3 || len(got.Buckets) != 10 || got.Buckets[0].Error != 2 || got.Buckets[5] != (bucketJSON{Start: "2024-03-01T00:30:00Z", Info: 1}) || got.Partial {
		t.Errorf("clickhouse volume = %d %s", rec.Code, rec.Body)
	}
	run := e.ch.ran()
	if len(run) != 1 || !strings.Contains(run[0].Text, "INTERVAL 360 SECOND") || !strings.Contains(run[0].Text, "SELECT * FROM logs") || run[0].Limits != queryproxy.DraftLimits || run[0].Range != (datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}) {
		t.Errorf("derived run = %+v", run)
	}
	wantError(t, e.post("viewer", "/api/v1/datasources/ch/log-volume", with(absolute, "query", "SELECT * FROM lacking")), 500, "internal", "internal error")
	wantError(t, e.post("viewer", "/api/v1/datasources/ch/log-volume", with(absolute, "query", "SELECT * FROM down")), 502, "datasource_unavailable", "datasource unavailable: down")
	wantError(t, e.post("viewer", "/api/v1/datasources/ch/log-volume", with(absolute, "query", "SELECT 'x", "buckets", 2)), 422, "query_invalid", "invalid query: unterminated quoted literal at offset 7")
	wantError(t, e.post("viewer", "/api/v1/datasources/ch/log-volume", with(absolute, "query", "SELECT 1", "from", "x")), 400, "invalid_request", "invalid request: from is not a valid time")
}

func TestVolumeAlignmentCoversTheWholeCountedRange(t *testing.T) {
	t.Parallel()
	rng := datasource.TimeRange{From: t0.Add(7 * time.Minute), To: t0.Add(67 * time.Minute)}
	got := volumeAlignment(rng, 2)
	if got.rng != (datasource.TimeRange{From: t0.Add(6 * time.Minute), To: t0.Add(72 * time.Minute)}) || got.maxDataPoints != 11 || got.step != 6*time.Minute || got.counted != rng {
		t.Errorf("volumeAlignment = %+v", got)
	}
}

func TestReadRoutesHoldTheCallersSlot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for range maxInFlightPerPrincipal {
		e.h.slots.acquire("u1")
	}
	routes := []string{"query", "lint", "log-facets", "log-context", "log-patterns", "log-volume", "trace-compare", "trace-logs", "trace-stats", "preview"}
	for _, route := range routes {
		rec := e.post("viewer", "/api/v1/datasources/logs/"+route, map[string]any{})
		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("%s = %d", route, rec.Code)
		}
	}
	for _, target := range []string{"metrics", "labels/job/values", "services", "traces/" + traceID} {
		if rec := e.get("viewer", "/api/v1/datasources/logs/"+target); rec.Code != http.StatusTooManyRequests {
			t.Errorf("%s = %d", target, rec.Code)
		}
	}
}

func TestReadRoutesRefuseABodyThatIsNotJSON(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, route := range []string{"log-context", "log-facets", "log-patterns", "log-volume", "trace-compare", "trace-stats"} {
		checkRoutes(t, e, route, []routeCase{{name: "not JSON", body: "{", status: 400, code: "invalid_request", msg: "request body is not valid JSON; send one JSON object"}})
	}
}

const upstreamBusy = "the server is making too many datasource calls right now; try again shortly"

func TestReadRoutesAnswerBusyWhileTheDatasourceHasNoFreeSlot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.h.runner = queryproxy.NewRunner(e.reg, slog.New(slog.DiscardHandler), queryproxy.WithSlots(queryproxy.NewSlots(map[string]int{"logs": 1, "prom": 1}, nil)), queryproxy.WithUpstreamWait(time.Millisecond))
	for _, uid := range []string{"logs", "prom"} {
		release, err := e.h.runner.AcquireUpstream(context.Background(), uid)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	busy := func(body any) []routeCase {
		return []routeCase{{name: "busy", body: body, status: 429, code: "too_many_requests", msg: upstreamBusy}}
	}
	checkRoutes(t, e, "log-facets", busy(with(absolute, "query", "{a}")))
	checkRoutes(t, e, "log-volume", busy(with(absolute, "query", "{a}")))
	checkRoutes(t, e, "trace-compare", busy(with(absolute, "selected", []string{traceID}, "baseline", []string{"fedcba9876543210fedcba9876543210"})))
	checkRoutes(t, e, "trace-logs", busy(with(absolute, "trace_id", traceID)))
	checkRoutes(t, e, "trace-stats", busy(with(absolute, "query", "")))
	checkRoutes(t, e, "lint", []routeCase{{name: "busy", uid: "prom", body: map[string]string{"query": "up"}, status: 429, code: "too_many_requests", msg: upstreamBusy}})
	wantError(t, e.get("viewer", "/api/v1/datasources/logs/traces/"+traceID), 429, "too_many_requests", upstreamBusy)
}

func TestNamesAnswerNotFoundForADatasourceTheRunnerNoLongerHas(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	logger := slog.New(slog.DiscardHandler)
	reg, err := datasource.NewRegistry(logger, datasource.Instance{UID: "prom", Datasource: e.prom})
	if err != nil {
		t.Fatal(err)
	}
	e.h.runner = queryproxy.NewRunner(reg, logger)
	wantError(t, e.get("viewer", "/api/v1/datasources/logs/metrics"), 404, "not_found", "datasource not found")
}

func TestAPageWithAMissingTimeReportsTheTimesItHas(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.logs.page = func(datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error) {
		return []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{nil, t0}}}}}, datasource.PageInfo{Page: 1, PageSize: 50}, nil
	}
	got := decode[dataJSON](t, e.post("viewer", "/api/v1/datasources/logs/query", with(absolute, "query", "{a}", "kind", "instant", "page_size", 50)))
	if got.Meta.Rows != 2 || got.Meta.Oldest != "2024-03-01T00:00:00Z" || got.Meta.Newest != "2024-03-01T00:00:00Z" {
		t.Errorf("meta = %+v", got.Meta)
	}
}
