package egress_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

type allowlist struct {
	list domains.List
	err  error
}

func (a allowlist) Allowed(context.Context) (domains.List, error) { return a.list, a.err }

func allowing(t *testing.T, patterns ...string) allowlist {
	t.Helper()
	var list domains.List
	for _, p := range patterns {
		pattern, err := domains.ParsePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, pattern)
	}
	return allowlist{list: list}
}

func roundTrip(rt http.RoundTripper, req *http.Request) error {
	resp, err := rt.RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	return err
}

func hostErr(host string, err error) error { return &egress.HostError{Host: host, Err: err} }

func TestMetadataAndLinkLocalAddressesAreTheOneSharedList(t *testing.T) {
	t.Parallel()
	for addr, want := range map[string]bool{
		"169.254.169.254":        true,
		"::ffff:169.254.169.254": true,
		"fe80::1":                true,
		"fe80::1%eth0":           true,
		"239.1.2.3":              true,
		"ff05::1":                true,
		"ff02::1":                true,
		"224.0.0.251":            true,
		"0.0.0.0":                true,
		"::":                     true,
		"100.100.100.200":        true,
		"192.0.0.192":            true,
		"168.63.129.16":          true,
		"fd00:ec2::254":          true,
		"fd00:ec2::23":           true,
		"fd20:ce::254":           true,
		"10.0.0.1":               false,
		"127.0.0.1":              false,
		"100.100.100.201":        false,
		"8.8.8.8":                false,
	} {
		if got := egress.MetadataOrLinkLocal(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
}

func TestEveryPublicFetchRefusesAPrivateOrReservedAddressBeforeConnecting(t *testing.T) {
	t.Parallel()
	allow := allowing(t, "api.example.com")
	for _, addr := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "0.0.0.1", "100.64.0.1",
		"192.0.0.8", "192.0.2.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1",
		"255.255.255.255", "100.100.100.200", "168.63.129.16",
	} {
		c := egress.NewDialingTo(allow, egress.Options{}, addr+":443", nil)
		want := hostErr("api.example.com", egress.ErrBlockedAddress)
		if _, err := c.Fetch(t.Context(), egress.Request{URL: "https://api.example.com/x", Accept: []string{"text/plain"}}); !reflect.DeepEqual(err, want) {
			t.Errorf("fetch via %s: got %v", addr, err)
		}
		if _, err := c.Send(t.Context(), egress.SendRequest{Method: http.MethodPost, URL: "https://api.example.com/hook"}); !reflect.DeepEqual(err, want) {
			t.Errorf("send via %s: got %v", addr, err)
		}
		if _, err := c.FetchAuthorized(t.Context(), egress.AuthorizedRequest{Request: egress.Request{URL: "https://api.example.com/x"}}); !reflect.DeepEqual(err, want) {
			t.Errorf("authorized fetch via %s: got %v", addr, err)
		}
	}
}

func TestPrivateAndCallTrippersStillRefuseMetadataAddresses(t *testing.T) {
	t.Parallel()
	allow := allowing(t, "api.example.com")
	for _, addr := range []string{"169.254.169.254", "100.100.100.200", "192.0.0.192", "168.63.129.16", "0.0.0.0"} {
		c := egress.NewDialingTo(allow, egress.Options{}, addr+":80", nil)
		for name, rt := range map[string]http.RoundTripper{"call": c.CallTripper(egress.ReachPublic), "private": c.CallTripper(egress.ReachPrivate)} {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://api.example.com:8080/", nil)
			if err := roundTrip(rt, req); !errors.Is(err, egress.ErrBlockedAddress) {
				t.Errorf("%s via %s: got %v", name, addr, err)
			}
		}
		_, err := c.FetchAuthorized(t.Context(), egress.AuthorizedRequest{Request: egress.Request{URL: "http://api.example.com:8080/"}, Reach: egress.ReachPrivate})
		if !reflect.DeepEqual(err, hostErr("api.example.com", egress.ErrBlockedAddress)) {
			t.Errorf("private fetch via %s: got %v", addr, err)
		}
	}
}

func TestOnlyHTTPSOnTheDefaultPortToAnAllowedDomainIsFetched(t *testing.T) {
	t.Parallel()
	c := egress.New(allowing(t, "*.example.com"), egress.Options{})
	cases := []struct {
		url  string
		want error
	}{
		{"://", egress.ErrInvalidURL},
		{"http://api.example.com/", hostErr("api.example.com", egress.ErrInvalidURL)},
		{"https://api.example.com:8443/", hostErr("api.example.com", egress.ErrInvalidURL)},
		{"https://user@api.example.com/", hostErr("api.example.com", egress.ErrInvalidURL)},
		{"ftp://api.example.com/", hostErr("api.example.com", egress.ErrInvalidURL)},
		{"https://10.0.0.1/", hostErr("10.0.0.1", egress.ErrInvalidURL)},
		{"https:///path", egress.ErrInvalidURL},
		{"https://example.com/", hostErr("example.com", egress.ErrNotAllowed)},
		{"https://api.example.org:443/", hostErr("api.example.org", egress.ErrNotAllowed)},
	}
	for _, tc := range cases {
		_, err := c.Fetch(t.Context(), egress.Request{URL: tc.url})
		if !reflect.DeepEqual(err, tc.want) {
			t.Errorf("fetch %s: got %v, want %v", tc.url, err, tc.want)
		}
		_, err = c.Send(t.Context(), egress.SendRequest{Method: http.MethodPost, URL: tc.url})
		if !reflect.DeepEqual(err, tc.want) {
			t.Errorf("send %s: got %v, want %v", tc.url, err, tc.want)
		}
		_, err = c.FetchAuthorized(t.Context(), egress.AuthorizedRequest{Request: egress.Request{URL: tc.url}})
		if !reflect.DeepEqual(err, tc.want) {
			t.Errorf("authorized fetch %s: got %v, want %v", tc.url, err, tc.want)
		}
	}
	if err := hostErr("a.example.com", egress.ErrNotAllowed); err.Error() != "a.example.com: domain not allowed" {
		t.Fatalf("got %q", err)
	}
}

func TestAnUnreadableAllowlistRefusesEveryRequest(t *testing.T) {
	t.Parallel()
	broken := errors.New("db down")
	c := egress.New(allowlist{err: broken}, egress.Options{})
	const u = "https://api.example.com/"
	_, fetchErr := c.Fetch(t.Context(), egress.Request{URL: u})
	_, sendErr := c.Send(t.Context(), egress.SendRequest{Method: http.MethodPost, URL: u})
	_, authErr := c.FetchAuthorized(t.Context(), egress.AuthorizedRequest{Request: egress.Request{URL: u}})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	tripErr := roundTrip(c.CallTripper(egress.ReachPublic), req)
	for _, err := range []error{fetchErr, sendErr, authErr} {
		if !errors.Is(err, broken) || err.Error() != "read outbound allowlist: db down" {
			t.Errorf("got %v", err)
		}
	}
	if !errors.Is(tripErr, broken) || tripErr.Error() != "db down" {
		t.Errorf("got %v", tripErr)
	}
}

func TestTheCallTripperReachesAnAllowedHostOnAnyPort(t *testing.T) {
	t.Parallel()
	var agents []string
	c := egresstest.NewClient(t, allowing(t, "mcp.example.com"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents = append(agents, r.UserAgent())
		_, _ = io.WriteString(w, "ok")
	}), "mcp.example.com")
	client := &http.Client{Transport: c.CallTripper(egress.ReachPublic)}
	for _, agent := range []string{"", "Custom/2"} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://mcp.example.com:9443/mcp", nil)
		if agent != "" {
			req.Header.Set("User-Agent", agent)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(body) != "ok" {
			t.Fatalf("got %q", body)
		}
	}
	if strings.Join(agents, ",") != "TestAgent/1,Custom/2" {
		t.Fatalf("got %v", agents)
	}
	for url, want := range map[string]error{
		"https://other.example.com/": hostErr("other.example.com", egress.ErrNotAllowed),
		"ftp://mcp.example.com/":     hostErr("mcp.example.com", egress.ErrInvalidURL),
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		if err := roundTrip(c.CallTripper(egress.ReachPrivate), req); !reflect.DeepEqual(err, want) {
			t.Errorf("%s: got %v", url, err)
		}
	}
}

func TestAFetchThroughTheTestSeamIsStillRefusedTheLoopbackServer(t *testing.T) {
	t.Parallel()
	hits := 0
	c := egresstest.NewClient(t, allowing(t, "api.example.com"), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }), "api.example.com")
	for range 2 {
		_, err := c.Fetch(t.Context(), egress.Request{URL: "https://api.example.com/x", Accept: []string{"text/plain"}})
		if !reflect.DeepEqual(err, hostErr("api.example.com", egress.ErrBlockedAddress)) {
			t.Fatalf("got %v", err)
		}
	}
	if hits != 0 {
		t.Fatalf("the server was reached %d times", hits)
	}
}

func TestAnAuthorizedPrivateFetchSendsTheCredentialAndRefusesRedirects(t *testing.T) {
	t.Parallel()
	var seen http.Header
	mux := http.NewServeMux()
	mux.HandleFunc("/spec", func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, `{"a":1}`)
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/spec", http.StatusFound) })
	mux.HandleFunc("/missing", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "nope")
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "text/html") })
	c := egresstest.NewClient(t, allowing(t, "grafana.example.com"), mux, "grafana.example.com")
	fetch := func(path string) ([]byte, error) {
		return c.FetchAuthorized(t.Context(), egress.AuthorizedRequest{
			Request:       egress.Request{URL: "https://grafana.example.com:3000" + path + "#frag", Accept: []string{"application/json", "text/plain"}},
			Authorization: "Bearer glsa_x",
			Reach:         egress.ReachPrivate,
		})
	}
	body, err := fetch("/spec")
	if err != nil || string(body) != `{"a":1}` {
		t.Fatalf("got %s %v", body, err)
	}
	if seen.Get("Authorization") != "Bearer glsa_x" || seen.Get("Accept") != "application/json, text/plain" || seen.Get("User-Agent") != "TestAgent/1" {
		t.Fatalf("headers %v", seen)
	}
	for path, want := range map[string]error{
		"/moved":   hostErr("grafana.example.com", egress.ErrRedirected),
		"/missing": hostErr("grafana.example.com", &egress.StatusError{Status: http.StatusNotFound}),
		"/html":    hostErr("grafana.example.com", egress.ErrContentType),
	} {
		if _, err := fetch(path); !reflect.DeepEqual(err, want) {
			t.Errorf("%s: got %v, want %v", path, err, want)
		}
	}
	if _, err := fetch("/missing"); err.Error() != "grafana.example.com: unexpected status 404" {
		t.Fatalf("got %q", err)
	}
	_, err = c.FetchAuthorized(t.Context(), egress.AuthorizedRequest{Request: egress.Request{URL: "https://grafana.example.com/spec"}})
	if !reflect.DeepEqual(err, hostErr("grafana.example.com", egress.ErrBlockedAddress)) {
		t.Fatalf("a public authorized fetch reached loopback: %v", err)
	}
}
