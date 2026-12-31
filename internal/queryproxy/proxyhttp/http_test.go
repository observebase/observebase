package proxyhttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

func TestTheProxyRefusesQueryTextOnEverySavedSpecRoute(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	targets := []string{
		path("ts") + "?query=up",
		path("ts") + "?expr=1",
		path("ts") + "?sql=select",
		path("ts") + "?q=x",
		path("ts") + "?%71uery=up",
		path("ts") + "?query=%zz",
		path("ts") + "?from=now-1h&q",
		"/api/v1/dashboards/" + dashID + "/versions/1/variables/job/values?expr=x",
		"/api/v1/runs/" + dashID + "/build/panels/ts/data?query=x",
		"/api/v1/runs/" + dashID + "/build/variables/job/values?sql=x",
	}
	for _, target := range targets {
		rec := e.get("viewer", target)
		wantError(t, rec, http.StatusForbidden, "query_not_in_spec", "the query proxy only runs saved panel queries")
	}
	if got := e.prom.seen(); len(got) != 0 {
		t.Errorf("a refused request reached the datasource: %+v", got)
	}
}

func TestDashboardRouteRunsTheSavedPanelWithServerLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.get("viewer", path("ts")+"?var-job=db&from=2024-03-01T00:00:00Z&to=2024-03-01T01:00:00Z&max_data_points=60")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got := decode[dataJSON](t, rec)
	if got.Meta.Kind != "range" || got.Meta.From != "2024-03-01T00:00:00Z" || got.Meta.To != "2024-03-01T01:00:00Z" || got.Meta.StepMS != 60000 || got.Meta.Cached {
		t.Errorf("meta = %+v", got.Meta)
	}
	if len(got.Frames) != 1 || got.Frames[0].Ref != "A" || got.Frames[0].Labels["q"] != `up{job="db"}` {
		t.Errorf("frames = %+v", got.Frames)
	}
	if len(got.Meta.Queries) != 1 || got.Meta.Queries[0].Executed == "" || got.Meta.Queries[0].StepMS != 60000 {
		t.Errorf("queries = %+v", got.Meta.Queries)
	}
	seen := e.prom.seen()
	run := seen[len(seen)-1]
	if !run.Bounded || run.Text != `up{job="$job"}` || !reflect.DeepEqual(run.Variables, []datasource.Variable{{Name: "job", Values: []string{"db"}}, {Name: "ds", Values: []string{"prom"}}, {Name: "env", Values: []string{"prod"}}}) {
		t.Errorf("a saved panel query runs as saved, with a deadline: %+v", run)
	}
	if run.User.ID != "u1" || run.User.Login != "u1@example.com" {
		t.Errorf("user = %+v", run.User)
	}
	again := decode[dataJSON](t, e.get("viewer2", path("ts")+"?var-job=db&from=2024-03-01T00:00:00Z&to=2024-03-01T01:00:00Z&max_data_points=60"))
	if !again.Meta.Cached || len(e.prom.seen()) != len(seen) {
		t.Errorf("a version that reads no user is cached for everyone: cached=%v, %d calls", again.Meta.Cached, len(e.prom.seen()))
	}
	if e.specs.loaded() != 1 {
		t.Errorf("the version was loaded %d times", e.specs.loaded())
	}
}

const fixedHour = "?from=2024-03-01T00:00:00Z&to=2024-03-01T01:00:00Z"

func TestAVersionReadingTheUserIsCachedPerPrincipal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := board()
	d.Panels = append(d.Panels, panel("me", spec.Table, "prom", q("A", `up{user="${__user.id}"}`)))
	e.specs.versions[1] = d
	first := decode[dataJSON](t, e.get("viewer", path("me")+fixedHour))
	second := decode[dataJSON](t, e.get("viewer2", path("me")+fixedHour))
	again := decode[dataJSON](t, e.get("viewer", path("me")+fixedHour))
	if first.Meta.Cached || second.Meta.Cached || !again.Meta.Cached {
		t.Errorf("cached = %v, %v, %v", first.Meta.Cached, second.Meta.Cached, again.Meta.Cached)
	}
	if first.Frames[0].Labels["q"] != `up{user="u1"}` || second.Frames[0].Labels["q"] != `up{user="u2"}` {
		t.Errorf("frames = %+v / %+v", first.Frames, second.Frames)
	}
}

func TestPanelDataIsReadAgainOnceADatasourceChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := decode[dataJSON](t, e.get("viewer", path("ts")+fixedHour))
	again := decode[dataJSON](t, e.get("viewer", path("ts")+fixedHour))
	if first.Meta.Cached || !again.Meta.Cached {
		t.Fatalf("cached = %v, %v", first.Meta.Cached, again.Meta.Cached)
	}
	if err := e.reg.Put(context.Background(), datasource.Instance{UID: "added", Datasource: &fakeDS{typ: "prometheus"}}); err != nil {
		t.Fatal(err)
	}
	calls := len(e.prom.seen())
	after := decode[dataJSON](t, e.get("viewer", path("ts")+fixedHour))
	if after.Meta.Cached || len(e.prom.seen()) <= calls {
		t.Errorf("a datasource change is not served from the cache: cached=%v, %d calls after %d", after.Meta.Cached, len(e.prom.seen()), calls)
	}
}

func TestDashboardRouteReportsFailuresByCode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cases := []struct {
		panel   string
		status  int
		code    string
		message string
		ref     string
	}{
		{"bad", http.StatusUnprocessableEntity, "query_invalid", "invalid query: secret parse error near bad", "A"},
		{"slow", http.StatusGatewayTimeout, "query_timeout", "query timed out: secret upstream timeout", "A"},
		{"down", http.StatusBadGateway, "datasource_unavailable", "datasource unavailable: secret host 10.0.0.1 refused", "A"},
		{"panic", http.StatusInternalServerError, "internal", "internal error", "A"},
		{"mistyped", http.StatusInternalServerError, "internal", "internal error", "A"},
		{"nope", http.StatusNotFound, "panel_not_found", `panel not found: "nope"`, ""},
	}
	for _, c := range cases {
		rec := e.get("viewer", path(c.panel))
		got := decode[errorBody](t, rec)
		if rec.Code != c.status || got.Code != c.code || got.Error != c.message || got.Ref != c.ref {
			t.Errorf("%s = %d %+v, want %d %s %q ref %q", c.panel, rec.Code, got, c.status, c.code, c.message, c.ref)
		}
	}
}

func TestDashboardRouteRefusesABadAddressOrParameter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	base := "/api/v1/dashboards/"
	long := strings.Repeat("1", 129)
	cases := []struct {
		target  string
		status  int
		code    string
		message string
	}{
		{base + "nope/versions/1/panels/ts/data", 400, "invalid_request", "invalid request: id must be a UUID"},
		{base + dashID + "/versions/01/panels/ts/data", 400, "invalid_request", "invalid request: version must be a positive 32-bit integer"},
		{base + dashID + "/versions/0/panels/ts/data", 400, "invalid_request", "invalid request: version must be a positive 32-bit integer"},
		{base + dashID + "/versions/2147483648/panels/ts/data", 400, "invalid_request", "invalid request: version must be a positive 32-bit integer"},
		{base + dashID + "/versions/2/panels/ts/data", 404, "not_found", "dashboard not found"},
		{path("ts") + "?from=now-1h&from=now-2h", 400, "invalid_request", "invalid request: from must be given once"},
		{path("ts") + "?to=", 400, "invalid_request", "invalid request: to must be a time expression of 1 to 128 bytes"},
		{path("ts") + "?from=" + long, 400, "invalid_request", "invalid request: from must be a time expression of 1 to 128 bytes"},
		{path("ts") + "?tz=Mars/Base", 400, "invalid_request", "invalid request: tz is not a known time zone"},
		{path("ts") + "?tz=UTC&tz=UTC", 400, "invalid_request", "invalid request: tz must be given once"},
		{path("ts") + "?max_data_points=9", 400, "invalid_request", "invalid request: max_data_points must be an integer from 10 to 11000"},
		{path("ts") + "?max_data_points=010", 400, "invalid_request", "invalid request: max_data_points must be an integer from 10 to 11000"},
		{path("ts") + "?max_data_points=10&max_data_points=20", 400, "invalid_request", "invalid request: max_data_points must be given once"},
		{path("ts") + "?var-=x", 400, "invalid_request", `invalid request: a variable parameter needs a name after "var-"`},
		{path("ts") + "?limit=5", 400, "invalid_request", "invalid request: unknown query parameter"},
		{path("ts") + "?from=soon", 400, "invalid_request", "invalid request: from is not a valid time"},
		{path("ts") + "?to=later", 400, "invalid_request", "invalid request: to is not a valid time"},
		{path("ts") + "?from=now&to=now-1h", 400, "invalid_request", "invalid request: from must be before to"},
		{path("ts") + "?from=now-500d", 400, "invalid_request", "invalid request: the time range must be at most 400 days"},
		{path("ts") + "?a=%zz", 400, "invalid_request", "invalid request: the query string is malformed"},
	}
	for _, c := range cases {
		wantError(t, e.get("viewer", c.target), c.status, c.code, c.message)
	}
}

func TestDashboardRouteAnswersReusedAndHiddenPanels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	reused := decode[dataJSON](t, e.get("viewer", path("reuse")))
	if reused.Meta.SourcePanel != "ts" || len(reused.Frames) != 1 {
		t.Errorf("reuse = %+v", reused.Meta)
	}
	rec := e.get("viewer", path("hidden")+"?from=2024-03-01T00:00:00Z&to=2024-03-01T01:00:00Z")
	hidden := decode[dataJSON](t, rec)
	if hidden.Meta.SourcePanel != "ts" || len(hidden.Frames) != 0 || len(hidden.Meta.Queries) != 0 || hidden.Meta.StepMS != 4000 || hidden.Meta.Kind != "range" {
		t.Errorf("hidden = %s", rec.Body)
	}
	calls := len(e.prom.ran())
	if hidden := e.get("viewer", path("hidden")); hidden.Code != http.StatusOK || len(e.prom.ran()) != calls {
		t.Errorf("a hidden reuse runs no query")
	}
}

func TestDashboardRouteCapsSeriesAcrossQueries(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	got := decode[dataJSON](t, e.get("viewer", path("wide")))
	if got.Meta.SeriesShown != 50 || got.Meta.SeriesTotal != 120 || !got.Meta.Partial || len(got.Frames) != 50 {
		t.Errorf("meta = %+v, %d frames", got.Meta, len(got.Frames))
	}
	if got.Meta.Note != queryproxy.SeriesCapNote(50, 120) {
		t.Errorf("note = %q", got.Meta.Note)
	}
	refs := map[string]int{}
	for _, f := range got.Frames {
		refs[f.Ref]++
	}
	if refs["A"] != 25 || refs["B"] != 25 {
		t.Errorf("the cap is shared between queries: %v", refs)
	}
}

func TestDashboardRouteReportsExemplarsAndInstantRows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	got := decode[dataJSON](t, e.get("viewer", path("ex")))
	if len(got.Meta.Queries) != 1 || got.Meta.Queries[0].Exemplars != queryproxy.ExemplarsUnsupported || got.Exemplars == nil {
		t.Errorf("exemplars = %+v / %+v", got.Meta.Queries, got.Exemplars)
	}
	table := decode[dataJSON](t, e.get("viewer", path("tbl")+"?from=2024-03-01T00:00:00Z&to=2024-03-01T01:00:00Z"))
	if table.Meta.Kind != "instant" || table.Meta.Rows != 2 || table.Meta.Oldest != "2024-03-01T00:00:00Z" || table.Meta.Newest != "2024-03-01T00:01:00Z" || table.Meta.StepMS != 0 {
		t.Errorf("table meta = %+v", table.Meta)
	}
}

func TestDashboardRouteHidesRestrictedDatasourcesOutsideAdminsOnlyFolders(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		as         string
		adminsOnly bool
		status     int
	}{
		{"viewer", false, http.StatusNotFound},
		{"admin", false, http.StatusNotFound},
		{"admin", true, http.StatusOK},
	} {
		e := newEnv(t)
		d := board()
		d.Panels = append(d.Panels, panel("s", spec.Table, "secret", q("A", "up")))
		e.specs.versions[1] = d
		e.access.access.Folder = folders.Folder{AdminsOnly: c.adminsOnly}
		rec := e.get(c.as, path("ts"))
		if rec.Code != c.status {
			t.Errorf("%s adminsOnly=%v: %d %s", c.as, c.adminsOnly, rec.Code, rec.Body)
		}
		values := e.get(c.as, "/api/v1/dashboards/"+dashID+"/versions/1/variables/job/values")
		if values.Code != c.status {
			t.Errorf("values %s adminsOnly=%v: %d %s", c.as, c.adminsOnly, values.Code, values.Body)
		}
	}
}

func TestDashboardRouteNeedsViewAccessAndARole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.access.hidden = true
	wantError(t, e.get("viewer", path("ts")), http.StatusNotFound, "not_found", "dashboard not found")
	if rec := e.get("", path("ts")); rec.Code != http.StatusForbidden {
		t.Errorf("no principal = %d", rec.Code)
	}
}

func TestDashboardVersionLoadFailuresAreNotLeaked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.specs.err = errors.New("pg: password=hunter2")
	wantError(t, e.get("viewer", path("ts")), http.StatusInternalServerError, "internal", "internal error")
}

func TestEachPrincipalHoldsAtMostEightRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var releases []func()
	for range maxInFlightPerPrincipal {
		release, ok := e.h.AcquireQuery("u1")
		if !ok {
			t.Fatal("a slot below the cap was refused")
		}
		releases = append(releases, release)
	}
	rec := e.get("viewer", path("ts"))
	wantError(t, rec, http.StatusTooManyRequests, "too_many_requests", "too many in-flight query requests")
	if rec.Header().Get("Retry-After") != "1" {
		t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	if rec := e.get("viewer2", path("ts")); rec.Code != http.StatusOK {
		t.Errorf("another principal is not held back: %d", rec.Code)
	}
	for _, release := range releases {
		release()
		release()
	}
	if len(e.h.slots.held) != 0 {
		t.Errorf("released slots are forgotten: %v", e.h.slots.held)
	}
	if rec := e.get("viewer", path("ts")); rec.Code != http.StatusOK {
		t.Errorf("after release = %d", rec.Code)
	}
}

func TestVariableValuesRouteCachesOnlyQueryVariables(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	values := func(name, query string) valuesResponse {
		rec := e.get("viewer", "/api/v1/dashboards/"+dashID+"/versions/1/variables/"+name+"/values"+query)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		return decode[valuesResponse](t, rec)
	}
	if got := values("job", ""); !reflect.DeepEqual(got, valuesResponse{Values: []string{"api", "db"}}) {
		t.Errorf("job = %+v", got)
	}
	if got := values("job", ""); !got.Cached {
		t.Errorf("a query variable is cached: %+v", got)
	}
	if got := values("env", ""); !reflect.DeepEqual(got, valuesResponse{Values: []string{"prod", "dev"}}) {
		t.Errorf("env = %+v", got)
	}
	if got := values("env", ""); got.Cached {
		t.Errorf("a custom variable is not cached: %+v", got)
	}
	wantError(t, e.get("viewer", "/api/v1/dashboards/"+dashID+"/versions/1/variables/job/values?max_data_points=10"), 400, "invalid_request", "invalid request: unknown query parameter")
	wantError(t, e.get("viewer", "/api/v1/dashboards/"+dashID+"/versions/1/variables/nope/values"), 400, "invalid_request", `unknown variable: "nope"`)
	wantError(t, e.get("viewer", "/api/v1/dashboards/"+dashID+"/versions/1/variables/job/values?from=x"), 400, "invalid_request", "invalid request: from is not a valid time")
	wantError(t, e.get("viewer", "/api/v1/dashboards/nope/versions/1/variables/job/values"), 400, "invalid_request", "invalid request: id must be a UUID")
	wantError(t, e.get("viewer", "/api/v1/dashboards/"+dashID+"/versions/3/variables/job/values"), 404, "not_found", "dashboard not found")
}

func TestLintRouteChecksOneQueryWithinBounds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.prom.lint = func(text string) ([]datasource.Diagnostic, error) {
		switch text {
		case "panic":
			panic("boom")
		case "slow":
			return nil, datasource.Errorf(datasource.ErrTimeout, "slow")
		case "warn":
			return []datasource.Diagnostic{{Severity: "warning", Message: "w", Start: 0, End: 4}}, nil
		}
		return nil, nil
	}
	lint := func(as, uid string, body any) *lintCase {
		rec := e.post(as, "/api/v1/datasources/"+uid+"/lint", body)
		return &lintCase{rec.Code, rec.Body.String()}
	}
	cases := []struct {
		as, uid string
		body    any
		want    lintCase
	}{
		{"key", "prom", map[string]string{"query": "ok"}, lintCase{200, `{"diagnostics":[]}`}},
		{"viewer", "prom", map[string]string{"query": "warn"}, lintCase{200, `{"diagnostics":[{"severity":"warning","message":"w","start":0,"end":4}]}`}},
		{"viewer", "prom", map[string]string{"query": "panic"}, lintCase{500, `{"code":"internal","error":"internal error"}`}},
		{"viewer", "prom", map[string]string{"query": "slow"}, lintCase{504, `{"code":"query_timeout","error":"query timed out: slow"}`}},
		{"viewer", "prom", map[string]string{"query": ""}, lintCase{400, `{"code":"invalid_request","error":"query must be from 1 byte to 64 KiB"}`}},
		{"viewer", "prom", map[string]any{}, lintCase{400, `{"code":"invalid_request","error":"query must be from 1 byte to 64 KiB"}`}},
		{"viewer", "prom", map[string]string{"query": strings.Repeat("x", 64<<10+1)}, lintCase{400, `{"code":"query_too_long","error":"query must be at most 64 KiB"}`}},
		{"viewer", "nope", map[string]string{"query": "ok"}, lintCase{404, `{"code":"not_found","error":"datasource not found"}`}},
		{"viewer", "secret", map[string]string{"query": "ok"}, lintCase{404, `{"code":"not_found","error":"datasource not found"}`}},
		{"admin", "secret", map[string]string{"query": "ok"}, lintCase{200, `{"diagnostics":[]}`}},
		{"viewer", "prom", "[", lintCase{400, `{"code":"invalid_request","error":"request body is not valid JSON; send one JSON object"}`}},
	}
	for _, c := range cases {
		if got := lint(c.as, c.uid, c.body); *got != c.want {
			t.Errorf("lint %s %v = %+v, want %+v", c.uid, c.body, *got, c.want)
		}
	}
}

type lintCase struct {
	status int
	body   string
}

func TestPanelWindowMatchesTheDashboardRoute(t *testing.T) {
	t.Parallel()
	d := board()
	zoned := board()
	zoned.Timezone = "Asia/Kolkata"
	zoned.Time = spec.TimeRange{From: "now-2d", To: "now"}
	short := board()
	short.Time = spec.TimeRange{From: "now-30s", To: "now"}
	limited := panel("limited", spec.Timeseries, "prom", q("A", "up"))
	limited.MaxDataPoints = 40
	shiftedTable := panel("ago", spec.Table, "prom", q("A", "up"))
	shiftedTable.TimeFrom, shiftedTable.TimeShift = "now-15m", "2h"
	for _, b := range []*spec.Dashboard{d, zoned, short} {
		b.Panels = append(b.Panels, limited, shiftedTable)
	}
	cases := []struct {
		name          string
		dashboard     *spec.Dashboard
		panel         string
		from, to      string
		maxDataPoints int
	}{
		{"dashboard default", d, "ts", "", "", 0},
		{"absolute range", d, "ts", "2024-03-01T00:00:00Z", "2024-03-01T06:00:00Z", 0},
		{"absolute range with points", d, "ts", "2024-03-01T00:00:13Z", "2024-03-02T00:00:00Z", 300},
		{"relative range", d, "ts", "now-7d", "now", 500},
		{"rounded relative range", d, "ts", "now-1d/d", "now/d", 0},
		{"panel time and shift", d, "shifted", "", "", 0},
		{"panel max data points", d, "limited", "2024-03-01T00:00:00Z", "2024-03-01T06:00:00Z", 1000},
		{"instant panel", d, "tbl", "now-1h", "now", 0},
		{"shifted instant panel", d, "ago", "", "", 0},
		{"dashboard zone", zoned, "ts", "", "", 0},
		{"short range", short, "ts", "", "", 0},
		{"short absolute range", d, "limited", "2024-03-01T00:00:00Z", "2024-03-01T00:00:05Z", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.specs.versions[1] = c.dashboard
			query := url.Values{}
			for name, value := range map[string]string{"from": c.from, "to": c.to} {
				if value != "" {
					query.Set(name, value)
				}
			}
			if c.maxDataPoints != 0 {
				query.Set("max_data_points", strconv.Itoa(c.maxDataPoints))
			}
			before := time.Now()
			rec := e.get("viewer", path(c.panel)+"?"+query.Encode())
			after := time.Now()
			if rec.Code != http.StatusOK {
				t.Fatalf("route = %d %s", rec.Code, rec.Body)
			}
			route := decode[dataJSON](t, rec)
			found, _ := c.dashboard.FindDataPanel(c.panel)
			matched := false
			var windows []PanelWindow
			for _, now := range []time.Time{before, after} {
				points := c.maxDataPoints
				if points == 0 {
					points = defaultMaxDataPoints
				}
				w, err := ResolvePanelWindow(c.dashboard, found.Panel, c.from, c.to, points, now)
				if err != nil {
					t.Fatal(err)
				}
				windows = append(windows, w)
				selections, err := e.runner.Defaults(viewerCtx(), c.dashboard, w.Range, nil, queryproxy.UserFor(principals["viewer"]))
				if err != nil {
					t.Fatal(err)
				}
				res, err := PanelData(viewerCtx(), e.runner, nil, queryproxy.Request{Dashboard: c.dashboard, PanelID: c.panel, Range: w.Range, MaxDataPoints: w.MaxDataPoints, Selections: selections, Zone: zoneOf(t, c.dashboard)}, false)
				if err != nil {
					t.Fatal(err)
				}
				if formatTime(res.Result.Range.From) == route.Meta.From && formatTime(res.Result.Range.To) == route.Meta.To && res.Result.Step.Milliseconds() == route.Meta.StepMS &&
					formatTime(w.Range.From) == route.Meta.From && formatTime(w.Range.To) == route.Meta.To {
					matched = true
				}
			}
			if !matched {
				t.Errorf("route window %s..%s step %dms; ResolvePanelWindow gave %+v", route.Meta.From, route.Meta.To, route.Meta.StepMS, windows)
			}
		})
	}
}

func viewerCtx() context.Context {
	p := principals["viewer"]
	return datasource.WithAccess(auth.WithPrincipal(context.Background(), p), datasource.Access{By: p})
}

func zoneOf(t *testing.T, d *spec.Dashboard) *time.Location {
	t.Helper()
	opts, err := spec.TimeOptionsFor(d, "")
	if err != nil {
		t.Fatal(err)
	}
	return opts.Location
}

func TestSelectionsRoundTripTheAllMarker(t *testing.T) {
	t.Parallel()
	sel := selectionOf([]string{"$__all", "a"})
	if !reflect.DeepEqual(sel, queryproxy.Selection{All: true, Values: []string{"a"}}) {
		t.Errorf("selectionOf = %+v", sel)
	}
	raw := rawSelections(map[string]queryproxy.Selection{"x": sel, "y": {}})
	if !reflect.DeepEqual(raw, map[string][]string{"x": {"$__all", "a"}, "y": {}}) {
		t.Errorf("rawSelections = %v", raw)
	}
	if back := selectionsOf(raw); !reflect.DeepEqual(back, map[string]queryproxy.Selection{"x": sel, "y": {}}) {
		t.Errorf("selectionsOf = %+v", back)
	}
	entry := newValuesEntry([]spec.VariableOption{{Text: "Production", Value: "prod"}, {Text: "dev", Value: "dev"}}, true)
	if !reflect.DeepEqual(entry.response(false), valuesResponse{Values: []string{"prod", "dev"}, Texts: []string{"Production", "dev"}, Truncated: true}) {
		t.Errorf("texts = %+v", entry)
	}
	if entry.cost() != 64+4+16+3+16+10+16+3+16 {
		t.Errorf("cost = %d", entry.cost())
	}
}

func TestResolvePanelWindowRefusesABadRange(t *testing.T) {
	t.Parallel()
	d := board()
	found, _ := d.FindDataPanel("ts")
	if _, err := ResolvePanelWindow(d, found.Panel, "now", "now-1h", 100, t0); err == nil || err.Error() != "invalid request: from must be before to" {
		t.Errorf("ResolvePanelWindow = %v", err)
	}
	long := *found.Panel
	long.TimeFrom = "now-500d"
	if _, err := ResolvePanelWindow(d, &long, "", "", 100, t0); err == nil || err.Error() != "invalid request: the time range must be at most 400 days" {
		t.Errorf("long panel = %v", err)
	}
	zoned := board()
	zoned.Timezone = "Mars/Base"
	if _, err := ResolvePanelWindow(zoned, found.Panel, "", "", 100, t0); err == nil || err.Error() != "invalid request: the dashboard time zone is not known" {
		t.Errorf("bad zone = %v", err)
	}
}

func TestEveryReadOverTheResponseCapFailsAsTooLarge(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := board()
	d.Panels = append(d.Panels, panel("enormous", spec.Table, "prom", q("A", "enormous")))
	e.specs.versions[1] = d
	e.logs.page = func(datasource.PageRequest) ([]datasource.Frame, datasource.PageInfo, error) {
		return []datasource.Frame{enormousFrame()}, datasource.PageInfo{Page: 1, PageSize: 50}, nil
	}
	e.logs.lines = func(datasource.LinesRequest) ([]datasource.Frame, error) {
		return []datasource.Frame{enormousFrame()}, nil
	}
	e.logs.traceLogs = func(datasource.TraceLogsRequest) ([]datasource.Frame, error) {
		return []datasource.Frame{enormousFrame()}, nil
	}
	e.logs.trace = func(string, datasource.TimeRange, int) (datasource.Frame, error) {
		return enormousFrame(), nil
	}
	reads := []struct {
		name, method, target string
		body                 any
	}{
		{"saved panel", http.MethodGet, path("enormous"), nil},
		{"page", http.MethodPost, "/api/v1/datasources/logs/query", with(absolute, "query", "{a}", "kind", "instant", "page_size", 50)},
		{"log context", http.MethodPost, "/api/v1/datasources/logs/log-context", map[string]any{"query": "{a}", "anchor": "1709251200000000000"}},
		{"trace logs", http.MethodPost, "/api/v1/datasources/logs/trace-logs", with(absolute, "trace_id", traceID)},
		{"trace", http.MethodGet, "/api/v1/datasources/logs/traces/" + traceID, nil},
	}
	for _, r := range reads {
		t.Run(r.name, func(t *testing.T) {
			wantError(t, e.do("viewer", r.method, r.target, r.body), http.StatusUnprocessableEntity, "limit_exceeded", "response too large")
		})
	}
	req := queryproxy.Request{Dashboard: d, PanelID: "enormous", Range: datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}, Selections: map[string]queryproxy.Selection{"job": {Values: []string{"api"}}, "ds": {Values: []string{"prom"}}, "env": {Values: []string{"prod"}}}}
	if _, err := PanelData(viewerCtx(), e.runner, nil, req, true); !errors.Is(err, datasource.ErrLimitExceeded) {
		t.Errorf("PanelData = %v", err)
	}
	if _, err := e.h.Freeze(viewerCtx(), principals["viewer"], d, "enormous", t0, t0.Add(time.Hour)); !errors.Is(err, observations.ErrSnapshotTooLarge) {
		t.Errorf("Freeze = %v", err)
	}
}

func TestALintCutShortByItsCallerAnswersClientGone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.prom.lint = func(text string) ([]datasource.Diagnostic, error) {
		if text == "leave" {
			cancel()
			return nil, nil
		}
		return nil, context.Canceled
	}
	send := func(ctx context.Context, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/datasources/prom/lint", strings.NewReader(`{"query":"`+query+`"}`))
		req.Header.Set("X-As", "viewer")
		rec := httptest.NewRecorder()
		e.engine.ServeHTTP(rec, req)
		return rec
	}
	if rec := send(ctx, "leave"); rec.Code != clientgone.Status {
		t.Errorf("a caller that left = %d %s", rec.Code, rec.Body)
	}
	wantError(t, send(context.Background(), "canceled"), http.StatusInternalServerError, "internal", "internal error")
}

func TestSavedRoutesRefuseSelectionsAndDatasourcesTheyCannotRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	gonePanel, goneVariable := board(), board()
	gonePanel.Panels = append(gonePanel.Panels, panel("g", spec.Table, "gone", q("A", "up")))
	goneVariable.Variables = append(goneVariable.Variables, spec.Variable{Name: "gv", Type: spec.QueryVariable, Datasource: "gone", Query: "x"})
	e.specs.versions[2], e.specs.versions[4] = gonePanel, goneVariable
	version := func(n int) string { return "/api/v1/dashboards/" + dashID + "/versions/" + strconv.Itoa(n) }
	cases := []struct {
		target    string
		status    int
		code, msg string
	}{
		{path("ts") + "?var-env=nope", 400, "invalid_request", `invalid request: variable "env" has a value that is not one of its options`},
		{version(2) + "/panels/g/data", 422, "unknown_datasource", `unknown datasource: "gone": datasource not visible`},
		{version(4) + "/variables/gv/values", 422, "unknown_datasource", `unknown datasource: "gone": datasource not visible`},
	}
	for _, c := range cases {
		wantError(t, e.get("viewer", c.target), c.status, c.code, c.msg)
	}
	all := board()
	all.Variables[0].IncludeAll = true
	e.specs.versions[3] = all
	rec := e.get("viewer", version(3)+"/panels/ts/data?var-job=$__all")
	if rec.Code != http.StatusOK {
		t.Errorf("all = %d %s", rec.Code, rec.Body)
	}
}

func TestAlignKeepsAtLeastOneStepAndTenPoints(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		rng           datasource.TimeRange
		maxDataPoints int
		want          alignment
	}{
		{"inside one step", datasource.TimeRange{From: t0.Add(100 * time.Millisecond), To: t0.Add(500 * time.Millisecond)}, 1000, alignment{rng: datasource.TimeRange{From: t0, To: t0.Add(time.Second)}, step: time.Second, maxDataPoints: 1, zone: time.UTC}},
		{"under ten points", datasource.TimeRange{From: t0, To: t0.Add(19 * time.Second)}, 10, alignment{rng: datasource.TimeRange{From: t0.Add(-2 * time.Second), To: t0.Add(18 * time.Second)}, step: 2 * time.Second, maxDataPoints: 10, zone: time.UTC}},
	}
	for _, c := range cases {
		if got := align(c.rng, queryproxy.KindRange, c.maxDataPoints, time.UTC); got != c.want {
			t.Errorf("%s: align = %+v, want %+v", c.name, got, c.want)
		}
	}
}
