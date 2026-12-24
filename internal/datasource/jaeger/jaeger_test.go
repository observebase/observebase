package jaeger_test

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
	"github.com/observebase/observebase/internal/datasource/jaeger"
)

func TestNewRefusesABadConfiguration(t *testing.T) {
	t.Parallel()
	pw := datasource.NewSecret("pw-XQZ")
	for name, tc := range map[string]struct {
		opts jaeger.Options
		want string
	}{
		"bad url":         {jaeger.Options{URL: "http://jaeger:port"}, "jaeger: invalid url"},
		"scheme":          {jaeger.Options{URL: "grpc://jaeger"}, "jaeger: url scheme must be http or https"},
		"no host":         {jaeger.Options{URL: "http://"}, "jaeger: url requires a host"},
		"user info":       {jaeger.Options{URL: (&url.URL{Scheme: "http", Host: "jaeger", User: url.UserPassword("u", "XQZ")}).String()}, "jaeger: url must not contain user info"},
		"fragment":        {jaeger.Options{URL: "http://jaeger/#"}, "jaeger: url must not contain a query or fragment"},
		"negative bytes":  {jaeger.Options{URL: "http://jaeger", MaxResponseBytes: -1}, "jaeger: max response bytes must not be negative"},
		"huge bytes":      {jaeger.Options{URL: "http://jaeger", MaxResponseBytes: 2 << 30}, "jaeger: max response bytes must not exceed 1073741824"},
		"limits":          {jaeger.Options{URL: "http://jaeger", Limits: datasource.Limits{MaxRows: -1}}, "jaeger: "},
		"password alone":  {jaeger.Options{URL: "http://jaeger", BasicAuthPassword: pw}, "jaeger: basic auth password requires a user"},
		"two credentials": {jaeger.Options{URL: "http://jaeger", BasicAuthUser: "u", BasicAuthPassword: pw, BearerToken: pw}, "jaeger: basic auth and bearer token are mutually exclusive"},
		"header":          {jaeger.Options{URL: "http://jaeger", Headers: map[string]string{"X-Ok": "XQZ\r\n"}}, "jaeger: invalid header"},
		"authorization":   {jaeger.Options{URL: "http://jaeger", Headers: map[string]string{"Authorization": "XQZ"}}, "jaeger: the Authorization header is set through basic auth or bearer token"},
		"reserved":        {jaeger.Options{URL: "http://jaeger", Headers: map[string]string{"host": "XQZ"}}, "jaeger: the Host header is managed by the datasource"},
	} {
		_, err := jaeger.New(tc.opts)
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

func TestTheHealthCheckListsServicesWithTheCredential(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mutate func(*jaeger.Options)
		want   string
	}{
		"basic": {func(o *jaeger.Options) {
			o.BasicAuthUser, o.BasicAuthPassword = "reader", datasource.NewSecret("pw-XQZ")
		}, "Basic cmVhZGVyOnB3LVhRWg=="},
		"bearer": {func(o *jaeger.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") }, "Bearer tok-XQZ"},
		"none":   {func(*jaeger.Options) {}, ""},
	} {
		f := newFake(t)
		d := open(t, f, tc.mutate, func(o *jaeger.Options) { o.Headers = map[string]string{"X-Tenant": "shop"} })
		if d.Type() != "jaeger" {
			t.Errorf("type = %q", d.Type())
		}
		if err := d.CheckHealth(t.Context()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c := f.last(t, "/api/v3/services")
		if c.Header.Get("Authorization") != tc.want || c.Header.Get("X-Tenant") != "shop" || c.Header.Get("Accept") != "application/json" {
			t.Errorf("%s: headers = %v", name, c.Header)
		}
		if len(c.Params) != 0 {
			t.Errorf("%s: params = %v", name, c.Params)
		}
	}
}

func TestAnUpstreamRefusalNeverEchoesTheCredential(t *testing.T) {
	t.Parallel()
	for _, status := range []int{401, 403, 500} {
		f := newFake(t)
		f.answer("/api/v3/services", status, `{"error":{"message":"bad token tok-XQZ"}}`)
		d := open(t, f, func(o *jaeger.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") })
		err := d.CheckHealth(t.Context())
		if status != 500 && (!errors.Is(err, datasource.ErrAuthFailed) || strings.Contains(err.Error(), "XQZ")) {
			t.Errorf("%d: err = %v", status, err)
		}
		if err == nil {
			t.Errorf("%d: no error", status)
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
		"unauthorized":  {401, ``, datasource.ErrAuthFailed, "datasource unavailable: authentication failed (HTTP 401)"},
		"forbidden":     {403, ``, datasource.ErrAuthFailed, "datasource unavailable: authentication failed (HTTP 403)"},
		"rate limited":  {429, ``, datasource.ErrUnavailable, "datasource unavailable: rate limited by upstream"},
		"not served":    {404, `404 page not found`, datasource.ErrUnavailable, "datasource unavailable: this server does not serve /api/v3/services; Observebase reads Jaeger 2.21 or later through its /api/v3 query API"},
		"json 404":      {404, `{"error":{"message":"no such thing"}}`, datasource.ErrUnavailable, "datasource unavailable: no such thing"},
		"limit":         {400, `{"error":{"message":"search depth is too large"}}`, datasource.ErrLimitExceeded, "query limit exceeded: search depth is too large"},
		"bad request":   {400, `{"message":"malformed attributes"}`, datasource.ErrInvalidQuery, "invalid query: malformed attributes"},
		"empty 400":     {400, `{}`, datasource.ErrInvalidQuery, "invalid query: query rejected by the datasource"},
		"gateway":       {504, ``, datasource.ErrTimeout, "query timed out"},
		"deadline":      {500, `rpc error: context deadline exceeded`, datasource.ErrTimeout, "query timed out: rpc error: context deadline exceeded"},
		"address":       {500, `dial tcp 10.0.0.9:9200: connection refused`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 500"},
		"plain":         {502, `bad gateway`, datasource.ErrUnavailable, "datasource unavailable: bad gateway"},
		"unreadable ok": {200, `[`, errUnreadable, ""},
	} {
		f := newFake(t)
		f.answer("/api/v3/services", tc.status, tc.body)
		d := open(t, f)
		_, err := d.Services(t.Context(), datasource.ServiceRequest{})
		if !isKind(err, tc.kind) || (tc.text != "" && err.Error() != tc.text) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.text)
		}
	}
}

func TestAnOldJaegerNamesTheVersionItNeedsInTheHealthDetail(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v3/services", 404, "404 page not found")
	message, detail, kind := datasource.Reason(open(t, f).CheckHealth(t.Context()))
	want := "this server does not serve /api/v3/services; Observebase reads Jaeger 2.21 or later through its /api/v3 query API"
	if message != "The datasource is not answering" || detail != want || kind != datasource.FailureTransient {
		t.Errorf("got %q %q %q", message, detail, kind)
	}
}

func TestAResponseOverTheByteLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f, func(o *jaeger.Options) { o.MaxResponseBytes = 10 })
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrLimitExceeded) {
		t.Errorf("err = %v", err)
	}
}

func TestAnUnreachableOrSlowStoreReadsAsUnavailableOrTimedOut(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	d, err := jaeger.New(jaeger.Options{URL: closed.URL})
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
	d, err = jaeger.New(jaeger.Options{URL: slow.URL, Limits: datasource.Limits{Timeout: 50 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrTimeout) {
		t.Errorf("slow = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Trace(ctx, traceID, r1, 10); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled = %v", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	target := newFake(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/v3/services", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	d, err := jaeger.New(jaeger.Options{URL: srv.URL, HTTPClient: &http.Client{}, BearerToken: datasource.NewSecret("tok-XQZ")})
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
