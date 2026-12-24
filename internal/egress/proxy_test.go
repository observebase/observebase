package egress_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

const metadataBehindNAT64 = "64:ff9b::a9fe:a9fe"

func addrs(texts ...string) []netip.Addr {
	out := make([]netip.Addr, len(texts))
	for i, text := range texts {
		out[i] = netip.MustParseAddr(text)
	}
	return out
}

func answering(byHost map[string][]netip.Addr) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		if found, ok := byHost[host]; ok {
			return found, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
}

func tlsServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	return server, pool
}

func TestNoClientReachesARefusedAddressBehindAProxy(t *testing.T) {
	t.Parallel()
	allow := allowing(t, "api.example.com")
	proxy := egresstest.ServeProxy(t, "", nil)
	for _, addr := range []string{"169.254.169.254", "::ffff:169.254.169.254", metadataBehindNAT64, "fd00:ec2::254", "0.0.0.0"} {
		lookup := answering(map[string][]netip.Addr{"api.example.com": addrs(addr)})
		c := egress.NewLookingUp(allow, egress.Options{Proxy: proxy.Parse(t, "", "")}, lookup, nil)
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.example.com/", nil)
		_, fetched := c.Fetch(t.Context(), egress.Request{URL: "https://api.example.com/", Accept: []string{"text/plain"}})
		_, sent := c.Send(t.Context(), egress.SendRequest{Method: http.MethodPost, URL: "https://api.example.com/"})
		_, private := c.FetchAuthorized(t.Context(), egress.AuthorizedRequest{Request: egress.Request{URL: "http://api.example.com/"}, Reach: egress.ReachPrivate})
		_, dialed := egress.NewDialerLookingUp(proxy.Parse(t, "", ""), nil, lookup)(t.Context(), "tcp", "api.example.com:443")
		for name, err := range map[string]error{
			"fetch": fetched, "webhook": sent, "private fetch": private, "dialer": dialed,
			"call": roundTrip(c.CallTripper(egress.ReachPublic), req), "private call": roundTrip(c.CallTripper(egress.ReachPrivate), req),
		} {
			if !errors.Is(err, egress.ErrBlockedAddress) {
				t.Errorf("%s to %s: got %v", name, addr, err)
			}
		}
	}
	if got := proxy.Targets(); len(got) != 0 {
		t.Fatalf("the proxy was asked for %v", got)
	}
}

func TestAPublicClientRefusesAPrivateAddressBehindAProxy(t *testing.T) {
	t.Parallel()
	proxy := egresstest.ServeProxy(t, "", nil)
	lookup := answering(map[string][]netip.Addr{"api.example.com": addrs("10.0.0.5", "127.0.0.1", "64:ff9b::a00:5")})
	c := egress.NewLookingUp(allowing(t, "api.example.com"), egress.Options{Proxy: proxy.Parse(t, "", "")}, lookup, nil)
	_, err := c.Send(t.Context(), egress.SendRequest{Method: http.MethodPost, URL: "https://api.example.com/"})
	if !reflect.DeepEqual(err, hostErr("api.example.com", egress.ErrBlockedAddress)) || len(proxy.Targets()) != 0 {
		t.Fatalf("got %v, proxy asked for %v", err, proxy.Targets())
	}
}

func TestTheProxyIsAskedForTheCheckedAddressWhileTLSVerifiesTheName(t *testing.T) {
	t.Parallel()
	server, roots := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "example.com" {
			_, _ = io.WriteString(w, "asked for example.com")
		}
	})
	proxy := egresstest.ServeProxy(t, server.Listener.Addr().String(), nil)
	lookups := 0
	rebinding := func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		if lookups%2 == 1 {
			return addrs("169.254.169.254", "203.0.113.10"), nil
		}
		return addrs("169.254.169.254"), nil
	}
	transport := &http.Transport{
		DialContext:       egress.NewDialerLookingUp(proxy.Parse(t, "us%40er:p%3Ass", ""), nil, rebinding),
		TLSClientConfig:   &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	get := func(url string) (string, error) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		resp, err := transport.RoundTrip(req)
		if err != nil {
			return "", err
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}
	if body, err := get("https://example.com/"); err != nil || body != "asked for example.com" || lookups != 1 {
		t.Fatalf("got %q %v after %d lookups", body, err, lookups)
	}
	if _, err := get("https://example.com/"); !errors.Is(err, egress.ErrBlockedAddress) {
		t.Fatalf("a name that moved to a metadata address: got %v", err)
	}
	var wrongName x509.HostnameError
	if _, err := get("https://other.test/"); !errors.As(err, &wrongName) {
		t.Fatalf("a certificate for another name was accepted: %v", err)
	}
	if got := proxy.Targets(); !slices.Equal(got, []string{"CONNECT 203.0.113.10:443", "CONNECT 203.0.113.10:443"}) {
		t.Fatalf("the proxy was asked for %v", got)
	}
	if got := proxy.Logins()[0]; got != "Basic dXNAZXI6cDpzcw==" {
		t.Fatalf("login %q", got)
	}
}

func TestARedirectBehindAProxyIsCheckedAgain(t *testing.T) {
	t.Parallel()
	server, roots := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://inside.example.com/", http.StatusFound)
	})
	proxy := egresstest.ServeProxy(t, server.Listener.Addr().String(), nil)
	lookup := answering(map[string][]netip.Addr{"example.com": addrs("8.8.8.8"), "inside.example.com": addrs("169.254.169.254")})
	c := egress.NewLookingUp(allowing(t, "example.com", "*.example.com"), egress.Options{Proxy: proxy.Parse(t, "", "")}, lookup, roots)
	_, err := c.Fetch(t.Context(), egress.Request{URL: "https://example.com/", Accept: []string{"text/plain"}})
	if !reflect.DeepEqual(err, hostErr("inside.example.com", egress.ErrBlockedAddress)) {
		t.Fatalf("got %v", err)
	}
	if got := proxy.Targets(); !slices.Equal(got, []string{"CONNECT 8.8.8.8:443"}) {
		t.Fatalf("the proxy was asked for %v", got)
	}
}

func TestOnlyBypassedTargetsSkipTheProxy(t *testing.T) {
	t.Parallel()
	direct := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(direct.Close)
	_, port, _ := net.SplitHostPort(direct.Listener.Addr().String())
	lookup := answering(map[string][]netip.Addr{
		"loopback.test": addrs("127.0.0.1"), "private.test": addrs("10.0.0.5"), "ranged.test": addrs("203.0.113.9"),
		"listed.example.com": addrs("8.8.8.8"), "public.test": addrs("8.8.4.4"), "six.test": addrs("2001:4860:4860::8888"),
	})
	for _, tc := range []struct {
		bypass, host string
		proxied      string
	}{
		{"", "loopback.test", ""},
		{"", "private.test", "10.0.0.5"},
		{"private", "private.test", ""},
		{"private", "public.test", "8.8.4.4"},
		{"10.0.0.0/8", "private.test", ""},
		{"203.0.113.9", "ranged.test", ""},
		{"203.0.113.8", "ranged.test", "203.0.113.9"},
		{"*.example.com", "listed.example.com", ""},
		{"listed.example.com", "public.test", "8.8.4.4"},
		{"private", "six.test", "[2001:4860:4860::8888]"},
	} {
		t.Run(tc.host+" with "+tc.bypass, func(t *testing.T) {
			t.Parallel()
			proxy := egresstest.ServeProxy(t, direct.Listener.Addr().String(), nil)
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			conn, err := egress.NewDialerLookingUp(proxy.Parse(t, "", tc.bypass), nil, lookup)(ctx, "tcp", net.JoinHostPort(tc.host, port))
			if err == nil {
				_ = conn.Close()
			}
			var want []string
			if tc.proxied != "" {
				want = []string{"CONNECT " + tc.proxied + ":" + port}
			}
			if got := proxy.Targets(); !slices.Equal(got, want) || (want != nil && err != nil) {
				t.Fatalf("the proxy was asked for %v, want %v (%v)", got, want, err)
			}
		})
	}
}

func TestAFailingProxySaysWhatToFixWithoutItsPassword(t *testing.T) {
	t.Parallel()
	closed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	lookup := answering(map[string][]netip.Addr{"api.example.com": addrs("8.8.8.8", "8.8.4.4")})
	for name, tc := range map[string]struct {
		status  int
		host    string
		want    string
		targets int
	}{
		"login":     {http.StatusProxyAuthRequired, "api.example.com", "the outbound proxy refused the server's user name and password (status 407)", 1},
		"forbidden": {http.StatusForbidden, "api.example.com", "the outbound proxy did not open the connection (status 403)", 2},
		"dead":      {0, "api.example.com", "the outbound proxy did not answer", 0},
		"unknown":   {http.StatusOK, "nowhere.example.com", "the server could not look up the host, and it asks the proxy only for addresses it has checked", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			served := egresstest.ServeProxy(t, "", func(string) int { return tc.status })
			if tc.status == 0 {
				served.Address = closed.Addr().String()
			}
			var logs bytes.Buffer
			proxy := served.Parse(t, "user:hunter2", "")
			c := egress.NewLookingUp(allowing(t, "*.example.com"), egress.Options{Proxy: proxy, Logger: slog.New(slog.NewTextHandler(&logs, nil))}, lookup, nil)
			_, err := c.Send(t.Context(), egress.SendRequest{Method: http.MethodPost, URL: "https://" + tc.host + "/"})
			var proxyErr *egress.ProxyError
			if !errors.As(err, &proxyErr) || !errors.Is(err, egress.ErrUnavailable) || err.Error() != tc.host+": "+tc.want {
				t.Fatalf("got %v", err)
			}
			if !strings.Contains(logs.String(), tc.want) || !strings.Contains(logs.String(), "outbound_proxy_failed") {
				t.Errorf("logs %s", logs.String())
			}
			if len(served.Targets()) != tc.targets {
				t.Errorf("the proxy was asked for %v", served.Targets())
			}
			for _, text := range []string{err.Error(), logs.String(), fmt.Sprintf("%v %+v %#v", proxy, struct{ P *egress.Proxy }{proxy}, *proxy)} {
				if strings.Contains(text, "hunter2") {
					t.Errorf("the password is in %q", text)
				}
			}
		})
	}
}

func TestACanceledCallEndsWhileTheProxyIsSilent(t *testing.T) {
	t.Parallel()
	silent, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silent.Close() })
	proxy, err := egress.ParseProxy("http://"+silent.Addr().String(), "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	lookup := answering(map[string][]netip.Addr{"api.example.com": addrs("8.8.8.8")})
	if _, err := egress.NewDialerLookingUp(proxy, nil, lookup)(ctx, "tcp", "api.example.com:443"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestAProxySettingIsRefusedWithoutEchoingIt(t *testing.T) {
	t.Parallel()
	for _, address := range []string{
		"proxy.corp:3128", "https://user:hunter2@proxy.corp:3128", "http://user:hunter2@proxy.corp", "http://user:hunter2@proxy.corp:0",
		"http://user:hunter2@proxy.corp:3128/path", "http://user:hunter2@proxy.corp:3128?x=1", "http://user:hunter2@:3128", "http://user:hunter2%zz@proxy.corp:3128",
	} {
		if _, err := egress.ParseProxy(address, ""); !errors.Is(err, egress.ErrProxyURL) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: got %v", address, err)
		}
	}
	for _, bypass := range []string{"prometheus", "10.0.0.0/33", "http://x.example.com", "fe80::1%eth0", "::ffff:10.0.0.0/104"} {
		if _, err := egress.ParseProxy("http://proxy.corp:3128", bypass); !errors.Is(err, egress.ErrProxyBypass) {
			t.Errorf("%s: got %v", bypass, err)
		}
	}
	withLogin := (&url.URL{Scheme: "http", User: url.UserPassword("user", "p:ss"), Host: "proxy.corp:3128"}).String()
	proxy, err := egress.ParseProxy(withLogin+"/", " Private, 10.1.2.3/8,192.0.2.7,, *.Example.com ")
	if err != nil {
		t.Fatal(err)
	}
	if got := proxy.Bypass(); got != "private,10.0.0.0/8,192.0.2.7/32,*.example.com" {
		t.Errorf("bypass %q", got)
	}
	if got := proxy.RevealURL(); got != withLogin {
		t.Errorf("url %q", got)
	}
}

func TestACallCanceledDuringItsLookupIsNotAProxyFailure(t *testing.T) {
	t.Parallel()
	proxy := egresstest.ServeProxy(t, "", func(string) int { return http.StatusOK })
	ctx, cancel := context.WithCancel(t.Context())
	lookup := func(ctx context.Context, _ string) ([]netip.Addr, error) {
		cancel()
		return nil, ctx.Err()
	}
	_, err := egress.NewDialerLookingUp(proxy.Parse(t, "", ""), slog.New(slog.DiscardHandler), lookup)(ctx, "tcp", "tools.example.com:443")
	var proxyErr *egress.ProxyError
	if !errors.Is(err, context.Canceled) || errors.As(err, &proxyErr) {
		t.Errorf("got %v", err)
	}
	if got := proxy.Targets(); len(got) != 0 {
		t.Errorf("the proxy was asked for %v", got)
	}
}
