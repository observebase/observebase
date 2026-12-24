package jaeger_test

import (
	"testing"

	"github.com/observebase/observebase/internal/datasource/jaeger"
)

func TestSearchServiceReadsTheServiceAndOperation(t *testing.T) {
	cases := []struct {
		name, text, service, operation string
		ok                             bool
	}{
		{"service only", "service=checkout", "checkout", "", true},
		{"service and operation", `service=checkout operation="POST /cart"`, "checkout", "POST /cart", true},
		{"tags and durations are ignored", "service=checkout http.status_code=500 minDuration=2s", "checkout", "", true},
		{"no service", "http.status_code=500", "", "", false},
		{"operation without service", "operation=x", "", "", false},
		{"not a search", "0123456789abcdef", "", "", false},
		{"unterminated quote", `service="checkout`, "", "", false},
		{"duplicate key", "service=a service=b", "", "", false},
		{"empty", "", "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service, operation, ok := jaeger.SearchService(c.text)
			if service != c.service || operation != c.operation || ok != c.ok {
				t.Fatalf("SearchService(%q) = %q, %q, %v; want %q, %q, %v", c.text, service, operation, ok, c.service, c.operation, c.ok)
			}
		})
	}
}
