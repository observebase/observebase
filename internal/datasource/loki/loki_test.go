package loki_test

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
	"github.com/observebase/observebase/internal/datasource/loki"
)

func TestNewRefusesABadConfiguration(t *testing.T) {
	t.Parallel()
	pw := datasource.NewSecret("pw-XQZ")
	for name, tc := range map[string]struct {
		opts loki.Options
		want string
	}{
		"bad url":         {loki.Options{URL: "http://loki:port"}, "loki: invalid url"},
		"scheme":          {loki.Options{URL: "loki:3100"}, "loki: url scheme must be http or https"},
		"no host":         {loki.Options{URL: "https://"}, "loki: url requires a host"},
		"user info":       {loki.Options{URL: (&url.URL{Scheme: "http", Host: "loki", User: url.UserPassword("u", "XQZ")}).String()}, "loki: url must not contain user info"},
		"fragment":        {loki.Options{URL: "http://loki#x"}, "loki: url must not contain a query or fragment"},
		"negative bytes":  {loki.Options{URL: "http://loki", MaxResponseBytes: -1}, "loki: max response bytes must not be negative"},
		"huge bytes":      {loki.Options{URL: "http://loki", MaxResponseBytes: 2 << 30}, "loki: max response bytes must not exceed 1073741824"},
		"limits":          {loki.Options{URL: "http://loki", Limits: datasource.Limits{MaxPoints: -1}}, "loki: "},
		"password alone":  {loki.Options{URL: "http://loki", BasicAuthPassword: pw}, "loki: basic auth password requires a user"},
		"two credentials": {loki.Options{URL: "http://loki", BasicAuthUser: "u", BasicAuthPassword: pw, BearerToken: pw}, "loki: basic auth and bearer token are mutually exclusive"},
		"header":          {loki.Options{URL: "http://loki", Headers: map[string]string{"X Bad": "XQZ"}}, "loki: invalid header"},
		"authorization":   {loki.Options{URL: "http://loki", Headers: map[string]string{"Authorization": "XQZ"}}, "loki: the Authorization header is set through basic auth or bearer token"},
		"tenant header":   {loki.Options{URL: "http://loki", Headers: map[string]string{"x-scope-orgid": "XQZ"}}, "loki: the X-Scope-OrgID header is set through tenantId"},
		"reserved":        {loki.Options{URL: "http://loki", Headers: map[string]string{"content-length": "1"}}, "loki: the Content-Length header is managed by the datasource"},
		"tenant spaces":   {loki.Options{URL: "http://loki", TenantID: " shop"}, "loki: invalid tenant id"},
		"tenant newline":  {loki.Options{URL: "http://loki", TenantID: "shop\nXQZ"}, "loki: invalid tenant id"},
	} {
		_, err := loki.New(tc.opts)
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

func TestTheHealthCheckRunsAQueryWithTheCredentialAndTenant(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mutate func(*loki.Options)
		want   string
	}{
		"basic":  {func(o *loki.Options) { o.BasicAuthUser, o.BasicAuthPassword = "reader", datasource.NewSecret("pw-XQZ") }, "Basic cmVhZGVyOnB3LVhRWg=="},
		"bearer": {func(o *loki.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") }, "Bearer tok-XQZ"},
		"none":   {func(*loki.Options) {}, ""},
	} {
		f := newFake(t)
		d := open(t, f, tc.mutate, func(o *loki.Options) { o.TenantID, o.Headers = "shop", map[string]string{"X-Team": "obs"} })
		if d.Type() != "loki" {
			t.Errorf("type = %q", d.Type())
		}
		if err := d.CheckHealth(t.Context()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c := f.last(t, queryPath)
		if c.Params.Get("query") != "vector(1)+vector(1)" || c.Header.Get("Authorization") != tc.want || c.Header.Get("X-Scope-OrgID") != "shop" || c.Header.Get("X-Team") != "obs" {
			t.Errorf("%s: call = %+v", name, c)
		}
	}
	d, err := loki.New(loki.Options{URL: "http://loki", HTTPClient: &http.Client{}})
	if err != nil || d.Close() != nil {
		t.Errorf("a supplied client = %v", err)
	}
}

func TestAnUpstreamRefusalNeverEchoesTheCredential(t *testing.T) {
	t.Parallel()
	for _, status := range []int{401, 403} {
		f := newFake(t)
		f.answer(queryPath, status, `bad token tok-XQZ`)
		d := open(t, f, func(o *loki.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") })
		err := d.CheckHealth(t.Context())
		if !errors.Is(err, datasource.ErrAuthFailed) || strings.Contains(err.Error(), "XQZ") {
			t.Errorf("%d: err = %v", status, err)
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
		"unauthorized": {401, ``, datasource.ErrAuthFailed, "datasource unavailable: authentication failed (HTTP 401)"},
		"rate limited": {429, ``, datasource.ErrUnavailable, "datasource unavailable: rate limited by upstream"},
		"limit":        {400, `the query would read too many bytes`, datasource.ErrLimitExceeded, "query limit exceeded: the query would read too many bytes"},
		"maximum":      {400, `max entries limit per query exceeded`, datasource.ErrLimitExceeded, "query limit exceeded: max entries limit per query exceeded"},
		"parse":        {400, `parse error at line 1, col 2: syntax error`, datasource.ErrInvalidQuery, "invalid query: parse error at line 1, col 2: syntax error"},
		"empty 400":    {400, ``, datasource.ErrInvalidQuery, "invalid query: query rejected by the datasource"},
		"gateway":      {504, ``, datasource.ErrTimeout, "query timed out"},
		"timeout":      {500, `{"message":"context deadline exceeded"}`, datasource.ErrTimeout, "query timed out: context deadline exceeded"},
		"address":      {502, `dial tcp 10.0.0.4:3100: refused`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 502"},
		"plain":        {500, `boom`, datasource.ErrUnavailable, "datasource unavailable: boom"},
		"not success":  {200, `{"status":"error","data":{}}`, errUnreadable, ""},
		"not json":     {200, `ok`, errUnreadable, ""},
	} {
		f := newFake(t)
		f.answer(queryPath, tc.status, tc.body)
		d := open(t, f)
		err := d.CheckHealth(t.Context())
		if !isKind(err, tc.kind) || (tc.text != "" && err.Error() != tc.text) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.text)
		}
	}
}

func TestAResponseOverTheByteLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f, func(o *loki.Options) { o.MaxResponseBytes = 10 })
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != "query limit exceeded: response larger than 10 bytes" {
		t.Errorf("err = %v", err)
	}
}

func TestAnUnreachableOrSlowStoreReadsAsUnavailableOrTimedOut(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	d, err := loki.New(loki.Options{URL: closed.URL})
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
	d, err = loki.New(loki.Options{URL: slow.URL, Limits: datasource.Limits{Timeout: 50 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrTimeout) {
		t.Errorf("slow = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.QueryInstant(ctx, datasource.Query{Text: `{app="x"}`}, r1); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled = %v", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	target := newFake(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+queryPath, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	d, err := loki.New(loki.Options{URL: srv.URL, HTTPClient: &http.Client{}})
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
