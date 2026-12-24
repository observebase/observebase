package tempo_test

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
	"github.com/observebase/observebase/internal/datasource/tempo"
)

func TestNewRefusesABadConfiguration(t *testing.T) {
	t.Parallel()
	pw := datasource.NewSecret("pw-XQZ")
	for name, tc := range map[string]struct {
		opts tempo.Options
		want string
	}{
		"scheme":          {tempo.Options{URL: "file:///tmp"}, "tempo: url scheme must be http or https"},
		"user info":       {tempo.Options{URL: (&url.URL{Scheme: "http", Host: "tempo", User: url.UserPassword("u", "XQZ")}).String()}, "tempo: url must not contain user info"},
		"query":           {tempo.Options{URL: "http://tempo/?orgId=1"}, "tempo: url must not contain a query or fragment"},
		"negative bytes":  {tempo.Options{URL: "http://tempo", MaxResponseBytes: -1}, "tempo: max response bytes must not be negative"},
		"limits":          {tempo.Options{URL: "http://tempo", Limits: datasource.Limits{Timeout: -time.Second}}, "tempo: "},
		"two credentials": {tempo.Options{URL: "http://tempo", BasicAuthUser: "u", BasicAuthPassword: pw, BearerToken: pw}, "tempo: basic auth and bearer token are mutually exclusive"},
		"authorization":   {tempo.Options{URL: "http://tempo", Headers: map[string]string{"authorization": "XQZ"}}, "tempo: the Authorization header is set through basic auth or bearer token"},
	} {
		_, err := tempo.New(tc.opts)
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

func TestTheHealthCheckReadsReadyWithTheCredential(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mutate func(*tempo.Options)
		want   string
	}{
		"basic": {func(o *tempo.Options) {
			o.BasicAuthUser, o.BasicAuthPassword = "reader", datasource.NewSecret("pw-XQZ")
		}, "Basic cmVhZGVyOnB3LVhRWg=="},
		"bearer": {func(o *tempo.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") }, "Bearer tok-XQZ"},
	} {
		f := newFake(t)
		d := open(t, f, tc.mutate, func(o *tempo.Options) { o.Headers = map[string]string{"X-Scope-OrgID": "shop"} })
		if d.Type() != "tempo" {
			t.Errorf("type = %q", d.Type())
		}
		if err := d.CheckHealth(t.Context()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c := f.last(t, "/ready")
		if c.Header.Get("Authorization") != tc.want || c.Header.Get("X-Scope-OrgID") != "shop" || len(c.Params) != 0 {
			t.Errorf("%s: call = %+v", name, c)
		}
	}
}

func TestAnUpstreamRefusalNeverEchoesTheCredential(t *testing.T) {
	t.Parallel()
	for _, status := range []int{401, 403} {
		f := newFake(t)
		f.answer("/ready", status, `token tok-XQZ rejected`)
		d := open(t, f, func(o *tempo.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") })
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
		"week":         {400, `range specified by start and end exceeds 168h0m0s. received start=1 end=2`, datasource.ErrRangeTooLong, "query limit exceeded: Tempo searches at most 7 days at a time; pick a shorter time range"},
		"one day":      {400, `range specified by start and end exceeds 24h0m0s`, datasource.ErrRangeTooLong, "query limit exceeded: Tempo searches at most 1 day at a time"},
		"hours":        {400, `range specified by start and end exceeds 2h0m0s`, datasource.ErrRangeTooLong, "query limit exceeded: Tempo searches at most 2 hours at a time"},
		"minutes":      {400, `range specified by start and end exceeds 1h30m0s`, datasource.ErrRangeTooLong, "query limit exceeded: Tempo searches at most 90 minutes at a time"},
		"one minute":   {400, `range specified by start and end exceeds 1m0s`, datasource.ErrRangeTooLong, "query limit exceeded: Tempo searches at most 1 minute at a time"},
		"seconds":      {400, `range specified by start and end exceeds 30s`, datasource.ErrLimitExceeded, "query limit exceeded: range specified by start and end exceeds 30s"},
		"limit":        {400, `too many spans requested`, datasource.ErrLimitExceeded, "query limit exceeded: too many spans requested"},
		"bad request":  {400, `{"message":"invalid start"}`, datasource.ErrInvalidQuery, "invalid query: invalid start"},
		"empty 400":    {400, ``, datasource.ErrInvalidQuery, "invalid query: query rejected by the datasource"},
		"gateway":      {504, ``, datasource.ErrTimeout, "query timed out"},
		"timeout":      {500, `context deadline exceeded`, datasource.ErrTimeout, "query timed out: context deadline exceeded"},
		"address":      {502, `dial tcp 10.0.0.3:3200: connection refused`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 502"},
		"unreadable":   {200, `[`, errUnreadable, ""},
	} {
		f := newFake(t)
		f.answer("/api/search", tc.status, tc.body)
		d := open(t, f)
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}"}, r1)
		if !isKind(err, tc.kind) || (tc.text != "" && !hasPrefix(err, tc.text)) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.text)
		}
	}
}

func TestAResponseOverTheByteLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f, func(o *tempo.Options) { o.MaxResponseBytes = 64 })
	if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "{}"}, r1); !errors.Is(err, datasource.ErrLimitExceeded) {
		t.Errorf("err = %v", err)
	}
}

func TestAnUnreachableOrSlowStoreReadsAsUnavailableOrTimedOut(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	d, err := tempo.New(tempo.Options{URL: closed.URL})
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
	d, err = tempo.New(tempo.Options{URL: slow.URL, Limits: datasource.Limits{Timeout: 50 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrTimeout) {
		t.Errorf("slow = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Trace(ctx, traceA, r1, 10); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled = %v", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	target := newFake(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/ready", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	d, err := tempo.New(tempo.Options{URL: srv.URL, HTTPClient: &http.Client{}})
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
