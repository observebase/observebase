package assets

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

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/egress"
)

const assetURL = "https://maps.example.com/private/path?sig=s3cret"

type fakeFetcher struct {
	resp egress.Response
	err  error
	got  egress.Request
}

func (f *fakeFetcher) Fetch(_ context.Context, r egress.Request) (egress.Response, error) {
	f.got = r
	return f.resp, f.err
}

func serve(t *testing.T, f Fetcher, kind auth.PrincipalKind, target string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var logs bytes.Buffer
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		p := auth.Principal{Kind: kind, ID: "u1", Role: auth.RoleViewer}
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	})
	NewHandler(f, slog.New(slog.NewTextHandler(&logs, nil))).Register(auth.NewRoutes(g))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w, logs.String()
}

func query(path, raw string) string {
	return "/api/v1/assets/" + path + "?url=" + url.QueryEscape(raw)
}

var pngBytes = append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0, 0)

func TestAnImageIsServedSandboxedOnlyWhenItsBytesMatchItsType(t *testing.T) {
	t.Parallel()
	f := &fakeFetcher{resp: egress.Response{Body: pngBytes, ContentType: "image/png", FinalURL: assetURL}}
	w, _ := serve(t, f, auth.KindUser, query("image", assetURL))
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), pngBytes) {
		t.Fatalf("status %d body %q", w.Code, w.Body.Bytes())
	}
	wantHeaders := map[string]string{
		"Content-Type":                 "image/png",
		"Cache-Control":                "private, max-age=3600",
		"Content-Security-Policy":      "default-src 'none'; style-src 'unsafe-inline'; sandbox; frame-ancestors 'none'",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for k, v := range wantHeaders {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	want := egress.Request{URL: assetURL, Accept: imageTypes, MaxBytes: 5 << 20}
	if !reflect.DeepEqual(f.got, want) {
		t.Errorf("request = %+v, want %+v", f.got, want)
	}

	f.resp.ContentType = "image/gif"
	w, logs := serve(t, f, auth.KindUser, query("image", assetURL))
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), `"code":"asset_unavailable"`) {
		t.Errorf("mismatch: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(logs, "asset fetch failed") || !strings.Contains(logs, "host=maps.example.com") || strings.Contains(logs, "private") || strings.Contains(logs, "s3cret") {
		t.Errorf("log line holds more than the host: %s", logs)
	}
}

func TestAGeoJSONFileIsServedReencodedOnlyWhenItIsGeoJSON(t *testing.T) {
	t.Parallel()
	f := &fakeFetcher{resp: egress.Response{Body: []byte(`{"type":"Point","coordinates":[1.50,2]}`), ContentType: "application/json"}}
	w, _ := serve(t, f, auth.KindUser, query("geojson", assetURL))
	if w.Code != http.StatusOK || w.Body.String() != `{"coordinates":[1.50,2],"type":"Point"}` || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d type %q body %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if !reflect.DeepEqual(f.got.Accept, geojsonAccepted) {
		t.Errorf("accept = %v", f.got.Accept)
	}
	f.resp = egress.Response{Body: []byte(`{"type":"Circle"}`), FinalURL: "::bad"}
	w, logs := serve(t, f, auth.KindUser, query("geojson", assetURL))
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "did not return a valid GeoJSON file") || !strings.Contains(logs, `host=""`) {
		t.Errorf("invalid: %d %s %s", w.Code, w.Body, logs)
	}
}

func TestAFailedFetchAnswersAFixedMessageWithoutTheURL(t *testing.T) {
	t.Parallel()
	host := func(err error) error {
		return fmt.Errorf("fetch: %w", &egress.HostError{Host: "maps.example.com", Err: err})
	}
	cases := []struct {
		err    error
		status int
		body   string
	}{
		{egress.ErrInvalidURL, 400, `{"code":"invalid_asset_url","error":"Asset URLs must be https addresses with a domain name."}`},
		{host(egress.ErrNotAllowed), 403, `{"code":"outbound_domain_not_allowed","error":"maps.example.com is not on the outbound allowlist."}`},
		{host(egress.ErrBlockedAddress), 502, `{"code":"asset_unavailable","error":"maps.example.com points to a private or reserved address."}`},
		{egress.ErrTooLarge, 502, `{"code":"asset_unavailable","error":"The file is larger than 5 MiB."}`},
		{egress.ErrContentType, 502, `{"code":"asset_unavailable","error":"The address did not return an image."}`},
		{egress.ErrUnavailable, 502, `{"code":"asset_unavailable","error":"The file could not be fetched."}`},
		{errors.New("boom at " + assetURL), 500, `{"code":"internal","error":"internal error"}`},
	}
	for _, c := range cases {
		w, logs := serve(t, &fakeFetcher{err: c.err}, auth.KindUser, query("image", assetURL))
		if w.Code != c.status || w.Body.String() != c.body {
			t.Errorf("%v: %d %s, want %d %s", c.err, w.Code, w.Body, c.status, c.body)
		}
		if strings.Contains(logs, "asset fetch failed") && strings.Contains(logs, "s3cret") {
			t.Errorf("%v: the refusal log holds the URL: %s", c.err, logs)
		}
	}
}

func TestTheURLIsRequiredAndBoundedAndKeysAreRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		kind   auth.PrincipalKind
		target string
		status int
	}{
		{auth.KindUser, "/api/v1/assets/image", 400},
		{auth.KindUser, "/api/v1/assets/geojson", 400},
		{auth.KindUser, query("image", "https://a.example/"+strings.Repeat("x", 2000)), 400},
		{auth.KindServiceAccount, query("image", assetURL), 403},
	}
	for _, c := range cases {
		f := &fakeFetcher{}
		w, _ := serve(t, f, c.kind, c.target)
		if w.Code != c.status || f.got.URL != "" {
			t.Errorf("%s %s: status %d, fetched %q", c.kind, c.target[:30], w.Code, f.got.URL)
		}
	}
}

func TestAClientThatWentAwayIsNotAnError(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	ctx, cancel := context.WithCancel(auth.WithPrincipal(context.Background(), auth.Principal{Kind: auth.KindUser, Role: auth.RoleViewer}))
	cancel()
	NewHandler(&fakeFetcher{err: context.Canceled}, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(r.Group("/api/v1")))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, query("image", assetURL), nil))
	if w.Code != 499 {
		t.Errorf("status %d, want 499", w.Code)
	}
}
