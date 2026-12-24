package signals

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
)

func init() { gin.SetMode(gin.TestMode) }

var (
	viewer = auth.Principal{Kind: auth.KindUser, ID: "u1", Role: auth.RoleViewer}
	admin  = auth.Principal{Kind: auth.KindUser, ID: "a1", Role: auth.RoleAdmin}
)

func get(t *testing.T, s *Service, p auth.Principal, target string) (int, string, http.Header) {
	t.Helper()
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	NewHandler(s, nil).Register(auth.NewRoutes(g))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/signals/"+target, nil))
	return w.Code, w.Body.String(), w.Header()
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out
}

func TestChangedAnswersMovesWithRoundedValuesAndTheReadWindows(t *testing.T) {
	t.Parallel()
	code, body, _ := get(t, newScenario().service, viewer, "changed?limit=2&datasource=prom&datasource=tempo")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	got := decode[changedJSON](t, body)
	since := "2026-03-01T11:50:00Z"
	wantMoves := []moveJSON{
		{Service: "checkout", Measure: MeasureErrors, Label: "errors per minute", Datasource: "prom", Current: 2, Direction: DirectionUp, Change: "new", Since: &since, Points: []pointJSON{
			{At: "2026-03-01T11:30:00Z", Value: 0}, {At: "2026-03-01T11:40:00Z", Value: 0.5}, {At: "2026-03-01T11:50:00Z", Value: 3},
		}, Query: `sum(rate(traces_span_metrics_calls_total{service_name="checkout",span_kind="SPAN_KIND_SERVER",status_code="STATUS_CODE_ERROR"}[5m])) * 60`},
		{Service: "checkout", Measure: MeasureLatency, Label: "p95 latency", Datasource: "prom", Previous: 100, Current: 300, Factor: func() *float64 { f := 3.0; return &f }(), Direction: DirectionUp, Change: "up 3x", Query: `histogram_quantile(0.95, sum by (le) (rate(traces_span_metrics_duration_seconds_bucket{service_name="checkout",span_kind="SPAN_KIND_SERVER"}[5m]))) * 1000`},
	}
	if got.WindowSeconds != 3600 || got.RefreshSeconds != 300 || !reflect.DeepEqual(got.Moves, wantMoves) {
		t.Errorf("changed = %+v\nmoves %+v", got, got.Moves)
	}
	wantRead := []readJSON{
		{Datasource: "prom", Type: "prometheus", Source: "traces_span_metrics_calls_total", From: "2026-03-01T11:00:00Z", To: "2026-03-01T12:00:00Z", ReadAt: "2026-03-01T12:00:30Z", Services: 2},
		{Datasource: "tempo", Type: "tempo", Source: tempoServerSpans, From: "2026-03-01T11:00:00Z", To: "2026-03-01T12:00:00Z", ReadAt: "2026-03-01T12:00:30Z", Services: 1},
	}
	if !reflect.DeepEqual(got.Read, wantRead) || len(got.Unavailable) != 0 {
		t.Errorf("read = %+v, unavailable %+v", got.Read, got.Unavailable)
	}
	if !strings.Contains(body, `"factor":null`) || !strings.Contains(body, `"unavailable":[]`) {
		t.Errorf("a new move has a factor or unavailable is not a list: %s", body)
	}
}

func TestServicesAndSuggestionsAnswerTheirListsAsJSON(t *testing.T) {
	t.Parallel()
	s, _ := servicesScenario()
	code, body, _ := get(t, s, viewer, "services?signal=traces&window=30m")
	want := `{"window_seconds":1800,"services":[{"name":"cart","signals":["traces"],"sources":[{"datasource":"ch","signal":"traces"},{"datasource":"tempo","signal":"traces"}]},` +
		`{"name":"checkout","signals":["traces"],"sources":[{"datasource":"ch","signal":"traces"}]}],"truncated":false,` +
		`"read":[{"datasource":"ch","type":"clickhouse","signal":"traces","field":"ServiceName","truncated":false},{"datasource":"tempo","type":"tempo","signal":"traces","field":"resource.service.name","truncated":false}],"unavailable":[]}`
	if code != http.StatusOK || body != want {
		t.Errorf("services %d:\n%s\nwant\n%s", code, body, want)
	}
	code, body, _ = get(t, s, viewer, "services?signal=logs")
	if code != http.StatusOK || !strings.Contains(body, `"unavailable":[{"datasource":"loki","signal":"logs","code":"refused","message":"The datasource refused the read"}]`) {
		t.Errorf("services %d: %s", code, body)
	}

	code, body, _ = get(t, suggestionsScenario(&fakeDashboards{}), viewer, "suggestions?tz=Asia/Kolkata&limit=4")
	want = `{"window_seconds":3600,"suggestions":[` +
		`{"kind":"investigate","text":"Why did checkout errors rise at 17:20?","basis":"changed","service":"checkout","at":"2026-03-01T11:50:00Z"},` +
		`{"kind":"ask","text":"What changed in checkout after version v2 rolled out at 17:08?","basis":"changed","service":"checkout","at":"2026-03-01T11:38:00Z"},` +
		`{"kind":"ask","text":"Which checkout routes are slowest right now?","basis":"changed","service":"checkout"},` +
		`{"kind":"revise","text":"Add an errors per minute panel to Checkout overview","basis":"changed","service":"checkout","dashboard":{"id":"d1","title":"Checkout overview"}}]}`
	if code != http.StatusOK || body != want {
		t.Errorf("suggestions %d:\n%s\nwant\n%s", code, body, want)
	}
}

func TestSignalReadsRefuseBadQueriesAndLetOnlyAnAdminReplay(t *testing.T) {
	t.Parallel()
	many := strings.Repeat("service=a&", maxScopeNames+1)
	cases := []struct {
		by     auth.Principal
		target string
		status int
		want   string
	}{
		{viewer, "changed?foo=1", 400, `{"code":"invalid_request","error":"unknown query parameter \"foo\""}`},
		{viewer, "services?tz=UTC", 400, `{"code":"invalid_request","error":"unknown query parameter \"tz\""}`},
		{viewer, "changed?window=1h&window=2h", 400, `{"code":"invalid_request","error":"window must be given once"}`},
		{viewer, "suggestions?a=%zz", 400, `{"code":"invalid_request","error":"the query string is malformed"}`},
		{viewer, "changed?limit=many", 400, `{"code":"invalid_request","error":"limit must be between 1 and 20"}`},
		{viewer, "changed?limit=0", 400, `{"code":"invalid_request","error":"limit must be between 1 and 20"}`},
		{viewer, "suggestions?limit=x", 400, `{"code":"invalid_request","error":"limit must be between 1 and 8"}`},
		{viewer, "changed?" + many, 400, `{"code":"invalid_request","error":"service and datasource may each be given at most 50 times"}`},
		{viewer, "changed?window=1m", 400, `{"code":"invalid_request","error":"window must be between 5m0s and 24h0m0s"}`},
		{viewer, "changed?window=25h", 400, `{"code":"invalid_request","error":"window must be between 5m0s and 24h0m0s"}`},
		{viewer, "changed?window=an+hour", 400, `{"code":"invalid_request","error":"window must be a duration such as 15m or 1h"}`},
		{viewer, "changed?limit=21", 400, `{"code":"invalid_request","error":"limit must be between 1 and 20"}`},
		{viewer, "suggestions?window=4m", 400, `{"code":"invalid_request","error":"window must be between 5m0s and 24h0m0s"}`},
		{viewer, "suggestions?limit=9", 400, `{"code":"invalid_request","error":"limit must be between 1 and 8"}`},
		{viewer, "suggestions?tz=Asia%2FKolkata%21", 400, `{"code":"invalid_request","error":"tz must be an IANA time zone such as Asia/Kolkata"}`},
		{viewer, "suggestions?tz=" + strings.Repeat("A", maxZoneBytes+1), 400, `{"code":"invalid_request","error":"tz must be an IANA time zone such as Asia/Kolkata"}`},
		{viewer, "services?signal=events", 400, `{"code":"invalid_request","error":"signal must be logs, traces or metrics"}`},
		{viewer, "suggestions?tz=Nowhere", 400, `{"code":"invalid_request","error":"tz must be an IANA time zone such as Asia/Kolkata"}`},
		{viewer, "changed?as_of=2026-03-01T09:00:00Z", 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"admin"}`},
		{viewer, "services?as_of=2026-03-01T09:00:00Z", 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"admin"}`},
		{viewer, "suggestions?as_of=2026-03-01T09:00:00Z", 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"admin"}`},
		{admin, "changed?as_of=now-1h", 400, `{"code":"invalid_request","error":"as_of must be epoch milliseconds or an RFC 3339 time"}`},
		{admin, "changed?as_of=yesterday", 400, `{"code":"invalid_request","error":"as_of must be epoch milliseconds or an RFC 3339 time"}`},
		{admin, "changed?as_of=2026-03-01T12:01:00Z", 400, `{"code":"invalid_request","error":"as_of must not be in the future"}`},
		{auth.Principal{ID: "none"}, "changed", 403, ""},
	}
	s := newScenario().service
	for _, c := range cases {
		code, body, _ := get(t, s, c.by, c.target)
		if code != c.status || c.want != "" && body != c.want {
			t.Errorf("GET %s as %s = %d %s, want %d %s", c.target, c.by.Role, code, body, c.status, c.want)
		}
	}

	code, body, _ := get(t, s, admin, "changed?datasource=prom&as_of=2026-03-01T09:00:45Z")
	if got := decode[changedJSON](t, body); code != http.StatusOK || len(got.Read) != 1 || got.Read[0].To != "2026-03-01T09:00:00Z" {
		t.Errorf("replay %d: %s", code, body)
	}
	code, body, _ = get(t, s, admin, "changed?datasource=prom&as_of=1772352000000")
	if got := decode[changedJSON](t, body); code != http.StatusOK || got.Read[0].To != "2026-03-01T08:00:00Z" {
		t.Errorf("replay by epoch %d: %s", code, body)
	}
}

func TestACallerHoldsAtMostTwoSignalReadsAtOnce(t *testing.T) {
	t.Parallel()
	s, _ := servicesScenario()
	first, _ := s.admit("user:u1")
	_, ok := s.admit("user:u1")
	if !ok {
		t.Fatal("a second read was refused")
	}
	for _, target := range []string{"services", "changed", "suggestions"} {
		code, body, header := get(t, s, viewer, target)
		if code != http.StatusTooManyRequests || header.Get("Retry-After") != "1" ||
			body != `{"code":"too_many_requests","error":"too many signal reads in flight for this caller; try again shortly"}` {
			t.Errorf("%s: a third read = %d %s", target, code, body)
		}
	}
	if code, _, _ := get(t, s, admin, "services"); code != http.StatusOK {
		t.Errorf("another caller was refused: %d", code)
	}
	first()
	if code, _, _ := get(t, s, viewer, "services"); code != http.StatusOK {
		t.Errorf("a read after one finished = %d", code)
	}
}
