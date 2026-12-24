package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestTheContentSecurityPolicyIsExactly(t *testing.T) {
	t.Parallel()
	want := []string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:",
		"font-src 'self'",
		"connect-src 'self'",
		"media-src 'none'",
		"object-src 'none'",
		"frame-src 'none'",
		"worker-src 'self'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
	}
	got := strings.Split(serve(newServer(t, Options{}), http.MethodGet, "/healthz").Header().Get("Content-Security-Policy"), "; ")
	if len(got) != len(want) {
		t.Fatalf("directives = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("directive %d = %q, want %q", i, got[i], want[i])
		}
	}
}
