package prometheus_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/prometheus"
)

func TestNewRefusesABadConfiguration(t *testing.T) {
	t.Parallel()
	pw := datasource.NewSecret("pw-XQZ")
	for name, tc := range map[string]struct {
		opts prometheus.Options
		want string
	}{
		"bad url":         {prometheus.Options{URL: "http://prom:port"}, "prometheus: invalid url"},
		"scheme":          {prometheus.Options{URL: "ftp://prom"}, "prometheus: url scheme must be http or https"},
		"no host":         {prometheus.Options{URL: "http://"}, "prometheus: url requires a host"},
		"user info":       {prometheus.Options{URL: (&url.URL{Scheme: "http", Host: "prom", User: url.UserPassword("u", "XQZ")}).String()}, "prometheus: url must not contain user info"},
		"query":           {prometheus.Options{URL: "http://prom/?a=1"}, "prometheus: url must not contain a query or fragment"},
		"empty query":     {prometheus.Options{URL: "http://prom/?"}, "prometheus: url must not contain a query or fragment"},
		"fragment":        {prometheus.Options{URL: "http://prom/#"}, "prometheus: url must not contain a query or fragment"},
		"scrape":          {prometheus.Options{URL: "http://prom", ScrapeInterval: -time.Second}, "prometheus: scrape interval must not be negative"},
		"negative bytes":  {prometheus.Options{URL: "http://prom", MaxResponseBytes: -1}, "prometheus: max response bytes must not be negative"},
		"huge bytes":      {prometheus.Options{URL: "http://prom", MaxResponseBytes: 2 << 30}, "prometheus: max response bytes must not exceed 1073741824"},
		"limits":          {prometheus.Options{URL: "http://prom", Limits: datasource.Limits{MaxSeries: -1}}, "prometheus: "},
		"password alone":  {prometheus.Options{URL: "http://prom", BasicAuthPassword: pw}, "prometheus: basic auth password requires a user"},
		"two credentials": {prometheus.Options{URL: "http://prom", BasicAuthUser: "u", BasicAuthPassword: pw, BearerToken: pw}, "prometheus: basic auth and bearer token are mutually exclusive"},
		"header name":     {prometheus.Options{URL: "http://prom", Headers: map[string]string{"X Bad": "XQZ"}}, "prometheus: invalid header"},
		"header value":    {prometheus.Options{URL: "http://prom", Headers: map[string]string{"X-Ok": "XQZ\n"}}, "prometheus: invalid header"},
		"authorization":   {prometheus.Options{URL: "http://prom", Headers: map[string]string{"authorization": "XQZ"}}, "prometheus: the Authorization header is set through basic auth or bearer token"},
		"reserved header": {prometheus.Options{URL: "http://prom", Headers: map[string]string{"accept": "text/plain"}}, "prometheus: the Accept header is managed by the datasource"},
	} {
		_, err := prometheus.New(tc.opts)
		var cfg *datasource.ConfigError
		if !errors.As(err, &cfg) && name != "limits" {
			t.Errorf("%s: err = %v, want a config error", name, err)
			continue
		}
		if !hasPrefix(err, tc.want) || strings.Contains(err.Error(), "XQZ") {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestNewFillsTheDefaults(t *testing.T) {
	t.Parallel()
	d, err := prometheus.New(prometheus.Options{URL: "https://prom.example:9090/base/"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Type() != "prometheus" || d.MinStep() != 15*time.Second {
		t.Errorf("type %q, min step %s", d.Type(), d.MinStep())
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = prometheus.New(prometheus.Options{URL: "http://prom", ScrapeInterval: time.Minute, HTTPClient: &http.Client{}})
	if err != nil {
		t.Fatal(err)
	}
	if d.MinStep() != time.Minute {
		t.Errorf("min step = %s", d.MinStep())
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTheHealthCheckAsksForAConstantUnderTheBasePath(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.on("/prom/api/v1/query", func(url.Values) reply { return ok(`{"resultType":"scalar","result":[1,"1"]}`) })
	d, err := prometheus.New(prometheus.Options{URL: f.URL + "/prom/"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.CheckHealth(t.Context()); err != nil {
		t.Fatal(err)
	}
	c := f.last(t, "/prom/api/v1/query")
	if c.Method != http.MethodPost || c.Form.Get("query") != "1" || c.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || c.Header.Get("Accept") != "application/json" {
		t.Errorf("health call = %+v", c)
	}
}

func TestEachCredentialTravelsOnlyInTheAuthorizationHeader(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mutate func(*prometheus.Options)
		want   string
	}{
		"basic": {func(o *prometheus.Options) {
			o.BasicAuthUser, o.BasicAuthPassword = "reader", datasource.NewSecret("pw-XQZ")
		}, "Basic cmVhZGVyOnB3LVhRWg=="},
		"bearer": {func(o *prometheus.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") }, "Bearer tok-XQZ"},
		"none":   {func(*prometheus.Options) {}, ""},
	} {
		f := newFake(t)
		d := open(t, f, tc.mutate, func(o *prometheus.Options) { o.Headers = map[string]string{"X-Scope-OrgID": "tenant"} })
		if err := d.CheckHealth(t.Context()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c := f.last(t, "/api/v1/query")
		if got := c.Header.Get("Authorization"); got != tc.want {
			t.Errorf("%s: Authorization = %q, want %q", name, got, tc.want)
		}
		if c.Header.Get("X-Scope-OrgID") != "tenant" {
			t.Errorf("%s: headers = %v", name, c.Header)
		}
		if strings.Contains(c.Query, "XQZ") || strings.Contains(c.Form.Encode(), "XQZ") {
			t.Errorf("%s: the credential is in the request: %s %s", name, c.Query, c.Form.Encode())
		}
	}
}

func TestAnUpstreamRefusalNeverEchoesTheCredential(t *testing.T) {
	t.Parallel()
	for _, status := range []int{401, 403, 500} {
		f := newFake(t)
		f.answer("/api/v1/query", status, `Authorization: Bearer tok-XQZ is not valid`)
		d := open(t, f, func(o *prometheus.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") })
		err := d.CheckHealth(t.Context())
		if err == nil || strings.Contains(err.Error(), "XQZ") {
			t.Errorf("%d: err = %v", status, err)
		}
		if status != 500 && !errors.Is(err, datasource.ErrAuthFailed) {
			t.Errorf("%d: err = %v, want auth failed", status, err)
		}
	}
}

func TestUpstreamFailuresMapToErrorKinds(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		body   string
		kind   error
		text   string
	}{
		"unauthorized":   {401, `{}`, datasource.ErrAuthFailed, "datasource unavailable: authentication failed (HTTP 401)"},
		"forbidden":      {403, `{}`, datasource.ErrAuthFailed, "datasource unavailable: authentication failed (HTTP 403)"},
		"rate limited":   {429, `{"status":"error","error":"slow"}`, datasource.ErrUnavailable, "datasource unavailable: rate limited by upstream"},
		"html":           {502, `<html>bad gateway</html>`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 502"},
		"other status":   {200, `{"status":"maybe"}`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 200"},
		"bad data":       {400, `{"status":"error","errorType":"bad_data","error":"parse error at char 3"}`, datasource.ErrInvalidQuery, "invalid query: parse error at char 3"},
		"bad data blank": {400, `{"status":"error","errorType":"bad_data","error":""}`, datasource.ErrInvalidQuery, "invalid query: query rejected by the datasource"},
		"timeout":        {503, `{"status":"error","errorType":"timeout","error":"query timed out in expression evaluation"}`, datasource.ErrTimeout, "query timed out in expression evaluation"},
		"too many":       {422, `{"status":"error","errorType":"execution","error":"query processing would load too many samples into memory"}`, datasource.ErrLimitExceeded, "query limit exceeded: query processing would load too many samples into memory"},
		"limit":          {422, `{"status":"error","errorType":"execution","error":"Series LIMIT reached"}`, datasource.ErrLimitExceeded, "query limit exceeded: Series LIMIT reached"},
		"execution":      {422, `{"status":"error","errorType":"execution","error":"division failed"}`, datasource.ErrUnavailable, "datasource unavailable: division failed"},
		"address":        {422, `{"status":"error","errorType":"execution","error":"too many samples from 10.0.0.7:9090"}`, datasource.ErrLimitExceeded, "query limit exceeded"},
		"address only":   {503, `{"status":"error","errorType":"internal","error":"dial tcp prom-0.internal:9090: refused"}`, datasource.ErrUnavailable, "datasource unavailable: upstream error"},
		"success 5xx":    {503, `{"status":"success","data":{}}`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 503"},
	} {
		f := newFake(t)
		f.answer("/api/v1/query", tc.status, tc.body)
		d := open(t, f)
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "up"}, r1)
		if !errors.Is(err, tc.kind) || err.Error() != tc.text {
			t.Errorf("%s: err = %v, want %q", name, err, tc.text)
		}
	}
}

func TestAResponseOverTheByteLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/query", 200, `{"status":"success","data":{"resultType":"vector","result":[`+strings.Repeat(" ", 200)+`]}}`)
	d := open(t, f, func(o *prometheus.Options) { o.MaxResponseBytes = 100 })
	_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "up"}, r1)
	if !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != "query limit exceeded: response larger than 100 bytes" {
		t.Errorf("err = %v", err)
	}
}

func TestAnUnreachableOrSlowStoreReadsAsUnavailableOrTimedOut(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	d, err := prometheus.New(prometheus.Options{URL: closed.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrUnavailable) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("closed = %v", err)
	}

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); slow.Close() })
	d, err = prometheus.New(prometheus.Options{URL: slow.URL, Limits: datasource.Limits{Timeout: 50 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrTimeout) {
		t.Errorf("slow = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.QueryInstant(ctx, datasource.Query{Text: "up"}, r1); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled = %v", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	target := newFake(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/v1/query", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	d, err := prometheus.New(prometheus.Options{URL: srv.URL, HTTPClient: &http.Client{}, BearerToken: datasource.NewSecret("tok-XQZ")})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("health = %v", err)
	}
	if n := len(target.recorded()); n != 0 {
		t.Errorf("the redirect was followed with %d calls", n)
	}
}
