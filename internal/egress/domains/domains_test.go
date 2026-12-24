package domains_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/egress/domains"
)

func TestNormalizeHostLowersTrimsAndEncodesInternationalNames(t *testing.T) {
	t.Parallel()
	longest := strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("a", 61)
	for in, want := range map[string]string{
		"Example.COM.":                       "example.com",
		"a-b.example.com":                    "a-b.example.com",
		"bücher.example":                     "xn--bcher-kva.example",
		strings.Repeat("a", 63) + ".example": strings.Repeat("a", 63) + ".example",
		"zone-09.example":                    "zone-09.example",
		longest:                              longest,
	} {
		got, err := domains.NormalizeHost(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q %v, want %q", in, got, err, want)
		}
	}
	if got, err := domains.NormalizeHost(" api.example.com "); err != nil || got != "api.example.com" {
		t.Errorf("surrounding space: got %q %v", got, err)
	}
}

func TestEveryRefusedDomainSaysWhy(t *testing.T) {
	t.Parallel()
	long := strings.Repeat(strings.Repeat("a", 60)+".", 5) + "example"
	for in, want := range map[string]string{
		"":                                   "enter a domain, like example.com",
		"exa mple.com":                       "a domain cannot contain spaces",
		"a.*.com":                            "* is allowed only as the first part of a pattern, like *.example.com",
		"https://example.com":                "enter only the domain name, without a scheme, path, query or fragment",
		"example.com?x":                      "enter only the domain name, without a scheme, path, query or fragment",
		"user@example.com":                   "enter only the domain name, without a user name",
		"[::1]":                              "an IP address is not allowed; use a domain name",
		"10.0.0.1":                           "an IP address is not allowed; use a domain name",
		"::1":                                "an IP address is not allowed; use a domain name",
		"example.com:443":                    "enter the domain without a port; the allowlist matches the host on any port",
		"localhost":                          "a domain needs at least two parts separated by a dot, like example.com; localhost and bare names are not allowed",
		"a..b":                               "a domain cannot have an empty part, like a..b",
		strings.Repeat("a", 64) + ".example": "each part between dots can be at most 63 characters",
		"-a.example":                         "a part between dots cannot start or end with a hyphen",
		"a-.example":                         "a part between dots cannot start or end with a hyphen",
		"a_b.example":                        "a domain can hold only letters, digits, hyphens and dots",
		"bü\u200dcher.example":               "the name is not a valid internationalized domain",
		long:                                 "a domain can be at most 253 characters",
		"bücher":                             "a domain needs at least two parts separated by a dot, like example.com; localhost and bare names are not allowed",
	} {
		_, err := domains.NormalizeHost(in)
		var invalid *domains.InvalidError
		if !errors.Is(err, domains.ErrInvalid) || !errors.As(err, &invalid) || err.Error() != want {
			t.Errorf("%q: got %v, want %q", in, err, want)
		}
	}
}

func TestAPatternMatchesItsHostOrOnlyItsSubdomains(t *testing.T) {
	t.Parallel()
	exact, err := domains.ParsePattern(" API.example.com ")
	if err != nil {
		t.Fatal(err)
	}
	wild, err := domains.ParsePattern("*.Example.com")
	if err != nil {
		t.Fatal(err)
	}
	if exact.String() != "api.example.com" || wild.String() != "*.example.com" {
		t.Fatalf("got %s %s", exact, wild)
	}
	list := domains.List{exact, wild}
	for host, want := range map[string]bool{
		"api.example.com":   true,
		"a.b.example.com":   true,
		"example.com":       false,
		"badexample.com":    false,
		"api.example.com.x": false,
		"api.other.com":     false,
	} {
		if got := list.Allows(host); got != want {
			t.Errorf("%s: got %v", host, got)
		}
	}
	if (domains.List{}).Allows("example.com") {
		t.Error("an empty list allowed a host")
	}
}

func TestAWildcardNeedsAFullDomain(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"*.com":   "a wildcard must sit before a full domain, like *.example.com, not before a top-level name like *.com",
		"*.a..b":  "a domain cannot have an empty part, like a..b",
		"com":     "a domain needs at least two parts separated by a dot, like example.com; localhost and bare names are not allowed",
		"**.a.b":  "* is allowed only as the first part of a pattern, like *.example.com",
		"*.*.a.b": "* is allowed only as the first part of a pattern, like *.example.com",
	} {
		if _, err := domains.ParsePattern(in); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %q", in, err, want)
		}
	}
}
