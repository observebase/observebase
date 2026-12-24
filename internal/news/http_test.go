package news

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/egress"
)

const feedURL = "https://status.example.com/private/feed.xml?sig=s3cret"

type fakeFetcher struct {
	resp egress.Response
	err  error
	got  egress.Request
}

func (f *fakeFetcher) Fetch(_ context.Context, r egress.Request) (egress.Response, error) {
	f.got = r
	return f.resp, f.err
}

func serve(t *testing.T, f Fetcher, kind auth.PrincipalKind, target string, gone bool) (*httptest.ResponseRecorder, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var logs bytes.Buffer
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		p := auth.Principal{Kind: kind, ID: "u1", Role: auth.RoleViewer}
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	})
	NewHandler(f, slog.New(slog.NewTextHandler(&logs, nil))).Register(auth.NewRoutes(g))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if gone {
		cancel()
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil))
	return w, logs.String()
}

func newsPath(raw string) string { return "/api/v1/news?url=" + url.QueryEscape(raw) }

func TestTheNewsRouteAnswersTheParsedFeed(t *testing.T) {
	t.Parallel()
	f := &fakeFetcher{resp: egress.Response{
		Body:      []byte(`<rss><channel><title>S</title><item><title>A</title><link>/a</link><pubDate>Tue, 10 Mar 2026 14:30:00 GMT</pubDate></item><item><title>B</title></item></channel></rss>`),
		FinalURL:  "https://status.example.com/feed",
		FetchedAt: time.Date(2026, 3, 10, 15, 0, 0, 0, time.FixedZone("x", 3600)),
	}}
	w, _ := serve(t, f, auth.KindUser, newsPath(feedURL), false)
	want := `{"title":"S","items":[{"title":"A","link":"https://status.example.com/a","published":"2026-03-10T14:30:00Z","summary":""},{"title":"B","link":null,"published":null,"summary":""}],"fetched_at":"2026-03-10T14:00:00Z"}`
	if w.Code != http.StatusOK || w.Body.String() != want {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if wantReq := (egress.Request{URL: feedURL, Accept: acceptedTypes, MaxBytes: 1 << 20}); !reflect.DeepEqual(f.got, wantReq) {
		t.Errorf("request = %+v", f.got)
	}
}

func TestAnInvalidFeedIsRefusedNamingOnlyTheHost(t *testing.T) {
	t.Parallel()
	for _, final := range []string{feedURL, "::bad"} {
		w, logs := serve(t, &fakeFetcher{resp: egress.Response{Body: []byte("<html/>"), FinalURL: final}}, auth.KindUser, newsPath(feedURL), false)
		if w.Code != http.StatusBadGateway || w.Body.String() != `{"code":"feed_invalid","error":"The address did not return a valid RSS or Atom feed."}` {
			t.Errorf("%d %s", w.Code, w.Body)
		}
		if !strings.Contains(logs, "news feed fetch failed") || strings.Contains(logs, "s3cret") || strings.Contains(logs, "private") {
			t.Errorf("logs = %s", logs)
		}
	}
}

func TestAFailedFeedFetchAnswersAFixedMessage(t *testing.T) {
	t.Parallel()
	host := func(err error) error {
		return fmt.Errorf("x: %w", &egress.HostError{Host: "status.example.com", Err: err})
	}
	cases := []struct {
		err    error
		status int
		body   string
	}{
		{egress.ErrInvalidURL, 400, `{"code":"invalid_feed_url","error":"Feed URLs must be https addresses with a domain name."}`},
		{host(egress.ErrNotAllowed), 403, `{"code":"outbound_domain_not_allowed","error":"status.example.com is not on the outbound allowlist."}`},
		{host(egress.ErrBlockedAddress), 502, `{"code":"feed_unavailable","error":"status.example.com points to a private or reserved address."}`},
		{egress.ErrTooLarge, 502, `{"code":"feed_unavailable","error":"The feed is larger than 1 MiB."}`},
		{egress.ErrContentType, 502, `{"code":"feed_unavailable","error":"The address did not return an RSS or Atom feed."}`},
		{egress.ErrUnavailable, 502, `{"code":"feed_unavailable","error":"The feed could not be fetched."}`},
		{errors.New("boom"), 500, `{"code":"internal","error":"internal error"}`},
	}
	for _, c := range cases {
		w, _ := serve(t, &fakeFetcher{err: c.err}, auth.KindUser, newsPath(feedURL), false)
		if w.Code != c.status || w.Body.String() != c.body {
			t.Errorf("%v: %d %s", c.err, w.Code, w.Body)
		}
	}
	if w, _ := serve(t, &fakeFetcher{err: context.Canceled}, auth.KindUser, newsPath(feedURL), true); w.Code != 499 {
		t.Errorf("client gone: %d", w.Code)
	}
}

func TestTheNewsURLIsRequiredAndKeysAreRefused(t *testing.T) {
	t.Parallel()
	longest := "https://a.example/" + strings.Repeat("x", 2000-len("https://a.example/"))
	cases := []struct {
		kind    auth.PrincipalKind
		target  string
		status  int
		fetched string
	}{
		{auth.KindUser, "/api/v1/news", 400, ""},
		{auth.KindUser, newsPath(longest + "x"), 400, ""},
		{auth.KindUser, newsPath(longest), 502, longest},
		{auth.KindServiceAccount, newsPath(feedURL), 403, ""},
	}
	for _, c := range cases {
		f := &fakeFetcher{}
		if w, _ := serve(t, f, c.kind, c.target, false); w.Code != c.status || f.got.URL != c.fetched {
			t.Errorf("%s %d bytes: %d, fetched %d bytes", c.kind, len(c.target), w.Code, len(f.got.URL))
		}
	}
}
