package server

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
)

func webEngine(dist fs.FS) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	registerWebFiles(engine, Redirects{}, dist, nil)
	return engine
}

var dist = fstest.MapFS{
	"index.html":        {Data: []byte("<html>app</html>")},
	"favicon.ico":       {Data: []byte("icon")},
	"assets/app.js":     {Data: []byte("console.log(1)")},
	"assets/app.js.br":  {Data: []byte("BROTLI")},
	"assets/app.css":    {Data: []byte("body{}")},
	"assets/.secret.js": {Data: []byte("hidden")},
	".env":              {Data: []byte("KEY=1")},
}

func TestWebFiles(t *testing.T) {
	t.Parallel()
	const immutable = "public, max-age=31536000, immutable"
	notFoundJSON := `{"code":"not_found","error":"not found"}`
	cases := []struct {
		method, path, accept string
		status               int
		body, cache, vary    string
		encoding, ctype      string
	}{
		{"GET", "/api/nothing", "", 404, notFoundJSON, "", "", "", "application/json; charset=utf-8"},
		{"GET", "/api", "", 404, notFoundJSON, "", "", "", "application/json; charset=utf-8"},
		{"GET", "/oauth/authorize", "", 404, notFoundJSON, "", "", "", "application/json; charset=utf-8"},
		{"GET", "/.well-known/openid-configuration", "", 404, notFoundJSON, "", "", "", "application/json; charset=utf-8"},
		{"POST", "/dashboards", "", 404, notFoundJSON, "", "", "", "application/json; charset=utf-8"},
		{"GET", "/apix", "", 200, "<html>app</html>", "no-cache", "", "", "text/html; charset=utf-8"},
		{"GET", "/dashboards/abc", "", 200, "<html>app</html>", "no-cache", "", "", "text/html; charset=utf-8"},
		{"HEAD", "/", "", 200, "<html>app</html>", "no-cache", "", "", "text/html; charset=utf-8"},
		{"GET", "/index.html", "", 200, "<html>app</html>", "no-cache", "", "", "text/html; charset=utf-8"},
		{"GET", "/assets", "", 200, "<html>app</html>", "no-cache", "", "", "text/html; charset=utf-8"},
		{"GET", "/assets/app.js", "", 200, "console.log(1)", immutable, "Accept-Encoding", "", "text/javascript; charset=utf-8"},
		{"GET", "/assets/app.js", "gzip, br", 200, "BROTLI", immutable, "Accept-Encoding", "br", "text/javascript; charset=utf-8"},
		{"GET", "/assets/app.js", "br;q=0.5", 200, "BROTLI", immutable, "Accept-Encoding", "br", "text/javascript; charset=utf-8"},
		{"GET", "/assets/app.js", "gzip, br;q=0", 200, "console.log(1)", immutable, "Accept-Encoding", "", "text/javascript; charset=utf-8"},
		{"GET", "/assets/app.js", "gzip", 200, "console.log(1)", immutable, "Accept-Encoding", "", "text/javascript; charset=utf-8"},
		{"GET", "/assets/app.css", "br", 200, "body{}", immutable, "Accept-Encoding", "", "text/css; charset=utf-8"},
		{"GET", "/assets/app.js.br", "br", 404, "not found\n", "", "", "", "text/plain; charset=utf-8"},
		{"GET", "/assets/.secret.js", "", 404, "not found\n", "", "", "", "text/plain; charset=utf-8"},
		{"GET", "/assets/missing.js", "", 404, "not found\n", "", "", "", "text/plain; charset=utf-8"},
		{"GET", "/favicon.ico", "br", 200, "icon", "no-cache", "", "", "image/vnd.microsoft.icon"},
		{"GET", "/missing.png", "", 404, "not found\n", "", "", "", "text/plain; charset=utf-8"},
		{"GET", "/.env", "", 404, "not found\n", "", "", "", "text/plain; charset=utf-8"},
		{"GET", "/a/../favicon.ico", "", 200, "icon", "no-cache", "", "", "image/vnd.microsoft.icon"},
	}
	h := webEngine(dist)
	for _, tc := range cases {
		rec := serve(h, tc.method, tc.path, "Accept-Encoding", tc.accept)
		got := []string{rec.Body.String(), rec.Header().Get("Cache-Control"), rec.Header().Get("Vary"), rec.Header().Get("Content-Encoding"), rec.Header().Get("Content-Type")}
		want := []string{tc.body, tc.cache, tc.vary, tc.encoding, tc.ctype}
		if rec.Code != tc.status || !equalStrings(got, want) {
			t.Errorf("%s %s (%q) = %d %q, want %d %q", tc.method, tc.path, tc.accept, rec.Code, got, tc.status, want)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestWithoutAnIndexTheAppSaysItIsNotBuilt(t *testing.T) {
	t.Parallel()
	for _, h := range []http.Handler{webEngine(fstest.MapFS{}), newServer(t, Options{})} {
		if rec := serve(h, http.MethodGet, "/dashboards"); rec.Code != http.StatusServiceUnavailable || rec.Body.String() != webNotBuilt {
			t.Errorf("= %d %q", rec.Code, rec.Body)
		}
	}
}

type flatFS map[string]fs.File

func (f flatFS) Open(name string) (fs.File, error) {
	if file, ok := f[name]; ok {
		return file, nil
	}
	return nil, fs.ErrNotExist
}

type fileInfo struct{ fs.FileInfo }

func (fileInfo) IsDir() bool        { return false }
func (fileInfo) ModTime() time.Time { return time.Time{} }

type unseekable struct{ statErr error }

func (u unseekable) Stat() (fs.FileInfo, error) { return fileInfo{}, u.statErr }
func (unseekable) Read([]byte) (int, error)     { return 0, io.EOF }
func (unseekable) Close() error                 { return nil }

type statFailsOnSecondOpen struct{ opened *int }

func (s statFailsOnSecondOpen) Stat() (fs.FileInfo, error) {
	*s.opened++
	if *s.opened > 1 {
		return nil, errors.New("gone")
	}
	return fileInfo{}, nil
}
func (statFailsOnSecondOpen) Read([]byte) (int, error) { return 0, io.EOF }
func (statFailsOnSecondOpen) Close() error             { return nil }

func TestAFileThatCannotBeServedAnswers500(t *testing.T) {
	t.Parallel()
	opened := 0
	h := webEngine(flatFS{
		"plain.txt": unseekable{},
		"flaky.txt": statFailsOnSecondOpen{opened: &opened},
	})
	vanishing := webEngine(&openOnce{fs: flatFS{"vanish.txt": unseekable{}}, opened: map[string]bool{}})
	for _, p := range []string{"/plain.txt", "/flaky.txt"} {
		if rec := serve(h, http.MethodGet, p); rec.Code != 500 || rec.Body.String() != "internal server error\n" {
			t.Errorf("%s = %d %q", p, rec.Code, rec.Body)
		}
	}
	if rec := serve(vanishing, http.MethodGet, "/vanish.txt"); rec.Code != 500 {
		t.Errorf("vanished file = %d %q", rec.Code, rec.Body)
	}
}

type openOnce struct {
	fs     fs.FS
	opened map[string]bool
}

func (o *openOnce) Open(name string) (fs.File, error) {
	if o.opened[name] {
		return nil, fs.ErrNotExist
	}
	o.opened[name] = true
	return o.fs.Open(name)
}
