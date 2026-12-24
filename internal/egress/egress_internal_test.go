package egress

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/workspace"
)

type mutableList struct {
	mu   sync.Mutex
	list domains.List
}

func (m *mutableList) Allowed(context.Context) (domains.List, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.list, nil
}

func (m *mutableList) set(t *testing.T, patterns ...string) {
	t.Helper()
	var list domains.List
	for _, p := range patterns {
		pattern, err := domains.ParsePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, pattern)
	}
	m.mu.Lock()
	m.list = list
	m.mu.Unlock()
}

func reachable(t *testing.T, allow Allowlist, handler http.Handler) *Client {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true, DNSNames: []string{"example.com", "*.example.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	open := dialingTo(srv.Listener.Addr().String(), NewDialer(nil, PrivateTargets{}, nil))
	return newClient(allow, Options{UserAgent: "T/1", CacheTTL: time.Hour}, dials{public: open, workspace: open, private: open, calls: open}, pool)
}

func TestBlockedCoversEveryPrivateAndReservedRange(t *testing.T) {
	t.Parallel()
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "10.0.0.1": true, "172.31.255.255": true, "192.168.0.1": true, "169.254.1.1": true,
		"0.1.2.3": true, "100.64.0.1": true, "100.127.255.255": true, "192.0.0.1": true, "192.0.2.1": true,
		"198.18.0.1": true, "198.19.255.255": true, "198.51.100.1": true, "203.0.113.1": true, "224.0.0.1": true,
		"240.0.0.1": true, "255.255.255.255": true, "::1": true, "fc00::1": true, "fe80::1": true, "ff01::1": true,
		"ff05::1": true, "64:ff9b::a00:1": true, "64:ff9b:1::1": true, "2001:db8::1": true, "2002::1": true,
		"fec0::1": true, "::ffff:10.0.0.1": true, "fd00:ec2::254": true, "2001::1": true, "2001:0:a00:1::1": true,
		"::a00:1": true, "::7f00:1": true,
		"8.8.8.8": false, "100.63.255.255": false, "100.128.0.0": false, "172.32.0.1": false, "198.20.0.1": false,
		"2606:4700::1111": false, "::ffff:8.8.8.8": false, "2001:4860:4860::8888": false,
	} {
		if got := refusePrivate(netip.MustParseAddr(addr)) != nil; got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
	control := refusing(refusePrivate)
	if !errors.Is(control("tcp", "not an address", nil), ErrBlockedAddress) || control("tcp", "8.8.8.8:443", nil) != nil {
		t.Fatal("the dial control misread an address")
	}
}

func TestAnUnreadableRangeFileStopsTheServer(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Fatal("the server would run without its refused ranges")
		}
	}()
	parseRanges([]byte(`{"neverDialed": ["169.254.0.0"]}`))
}

func TestAFetchIsCachedPerURLAcceptAndSize(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	var seen http.Header
	c := reachable(t, allowAll(t), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		seen = r.Header.Clone()
		w.Header().Set("Content-Type", "Image/PNG; charset=latin1")
		_, _ = io.WriteString(w, "png")
	}))
	req := Request{URL: "https://img.example.com/a.png#x", Accept: []string{"image/png", "image/gif"}}
	first, err := c.Fetch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	want := Response{Body: []byte("png"), ContentType: "image/png", Charset: "latin1", FinalURL: "https://img.example.com/a.png", FetchedAt: first.FetchedAt}
	if !reflect.DeepEqual(first, want) || first.FetchedAt.IsZero() {
		t.Fatalf("got %+v", first)
	}
	if seen.Get("User-Agent") != "T/1" || seen.Get("Accept") != "image/png, image/gif" {
		t.Fatalf("headers %v", seen)
	}
	first.Body[0] = 'X'
	again, err := c.Fetch(t.Context(), Request{URL: "https://img.example.com/a.png", Accept: req.Accept})
	if err != nil || string(again.Body) != "png" || !again.FetchedAt.Equal(first.FetchedAt) || hits.Load() != 1 {
		t.Fatalf("cache: %+v %v hits=%d", again, err, hits.Load())
	}
	if _, err := c.Fetch(t.Context(), Request{URL: req.URL, Accept: req.Accept, MaxBytes: 10}); err != nil || hits.Load() != 2 {
		t.Fatalf("a different size limit shared the entry: %v hits=%d", err, hits.Load())
	}
}

func allowAll(t *testing.T) *mutableList {
	t.Helper()
	m := &mutableList{}
	m.set(t, "*.example.com")
	return m
}

func TestRedirectsStayOnTheAllowlistAndAreRecheckedOnACacheHit(t *testing.T) {
	t.Parallel()
	allow := allowAll(t)
	var referers []string
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		referers = append(referers, r.Referer())
		mu.Unlock()
		switch r.Host {
		case "start.example.com":
			http.Redirect(w, r, "https://cdn.example.com/final", http.StatusFound)
		case "loop.example.com":
			http.Redirect(w, r, "https://loop.example.com/again", http.StatusFound)
		case "off.example.com":
			http.Redirect(w, r, "https://evil.example.org/", http.StatusFound)
		case "plain.example.com":
			http.Redirect(w, r, "http://plain.example.com/", http.StatusFound)
		default:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "done")
		}
	})
	c := reachable(t, allow, mux)
	fetch := func(host string) (Response, error) {
		return c.Fetch(t.Context(), Request{URL: "https://" + host + "/", Accept: []string{"text/plain"}})
	}
	got, err := fetch("start.example.com")
	if err != nil || got.FinalURL != "https://cdn.example.com/final" || string(got.Body) != "done" {
		t.Fatalf("got %+v %v", got, err)
	}
	mu.Lock()
	if strings.Join(referers, ",") != "," {
		t.Fatalf("a redirect sent a Referer: %q", referers)
	}
	mu.Unlock()
	for host, want := range map[string]error{
		"loop.example.com":  &HostError{Host: "loop.example.com", Err: ErrUnavailable},
		"off.example.com":   &HostError{Host: "evil.example.org", Err: ErrNotAllowed},
		"plain.example.com": &HostError{Host: "plain.example.com", Err: ErrInvalidURL},
	} {
		if _, err := fetch(host); !reflect.DeepEqual(err, want) {
			t.Errorf("%s: got %v, want %v", host, err, want)
		}
	}
	allow.set(t, "start.example.com")
	if _, err := fetch("start.example.com"); !reflect.DeepEqual(err, &HostError{Host: "cdn.example.com", Err: ErrNotAllowed}) {
		t.Fatalf("a cached response through a removed host was served: %v", err)
	}
}

func TestAResponseIsRefusedForItsStatusTypeOrSizeAndTheFailureIsCached(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		switch r.URL.Path {
		case "/error":
			w.WriteHeader(http.StatusInternalServerError)
		case "/untyped":
			w.Header().Del("Content-Type")
			w.Header().Set("Content-Type", "")
		case "/html":
			w.Header().Set("Content-Type", "text/html")
		case "/declared":
			w.Header().Set("Content-Length", "11")
			_, _ = io.WriteString(w, strings.Repeat("a", 11))
		case "/streamed":
			_, _ = io.WriteString(w, strings.Repeat("a", 6))
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, strings.Repeat("a", 5))
		case "/truncated":
			w.Header().Set("Content-Length", "10")
			_, _ = io.WriteString(w, "abc")
		}
	})
	c := reachable(t, allowAll(t), mux)
	host := "files.example.com"
	for path, want := range map[string]error{
		"/error":     ErrUnavailable,
		"/untyped":   ErrContentType,
		"/html":      ErrContentType,
		"/declared":  ErrTooLarge,
		"/streamed":  ErrTooLarge,
		"/truncated": ErrUnavailable,
	} {
		req := Request{URL: "https://" + host + path, Accept: []string{"text/plain"}, MaxBytes: 10}
		before := hits.Load()
		for range 2 {
			if _, err := c.Fetch(t.Context(), req); !reflect.DeepEqual(err, &HostError{Host: host, Err: want}) {
				t.Errorf("%s: got %v", path, err)
			}
		}
		if hits.Load() != before+1 {
			t.Errorf("%s: the failure was not cached", path)
		}
	}
}

func TestClampBytesBoundsTheSizeLimit(t *testing.T) {
	t.Parallel()
	for in, want := range map[int64]int64{-1: 1 << 20, 0: 1 << 20, 1: 1, 8 << 20: 8 << 20, 8<<20 + 1: 8 << 20} {
		if got := clampBytes(in); got != want {
			t.Errorf("%d: got %d", in, got)
		}
	}
}

func TestAFullClientWaitsOnlyAsLongAsTheCaller(t *testing.T) {
	t.Parallel()
	c := New(allowAll(t), Options{})
	for range cap(c.slots) {
		c.slots <- struct{}{}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Fetch(ctx, Request{URL: "https://a.example.com/"}); !errors.Is(err, context.Canceled) {
		t.Errorf("fetch: got %v", err)
	}
	if _, err := c.FetchAuthorized(ctx, AuthorizedRequest{Request: Request{URL: "https://a.example.com/"}}); !errors.Is(err, context.Canceled) {
		t.Errorf("authorized fetch: got %v", err)
	}
	if _, err := c.Send(ctx, SendRequest{Method: http.MethodPost, URL: "https://a.example.com/"}); !errors.Is(err, context.Canceled) {
		t.Errorf("send: got %v", err)
	}
}

func TestSendWithholdsCredentialsAndReportsTheStatus(t *testing.T) {
	t.Parallel()
	var seen *http.Request
	var body string
	c := reachable(t, allowAll(t), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Clone(context.Background())
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Retry-After", "30")
		w.Header().Set("Location", "https://hooks.example.com/elsewhere")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	header := http.Header{
		"Content-Type": {"application/json"}, "X-Signature": {"a", "b"}, "User-Agent": {"Spoof"},
		"Authorization": {"Bearer x"}, "Proxy-Authorization": {"x"}, "Cookie": {"c=1"}, "Referer": {"https://x"},
	}
	got, err := c.Send(t.Context(), SendRequest{Method: http.MethodPut, URL: "https://hooks.example.com/in", Header: header, Body: []byte(`{"a":1}`)})
	if err != nil || got != (SendResult{Status: http.StatusTemporaryRedirect, RetryAfter: 30 * time.Second}) {
		t.Fatalf("got %+v %v", got, err)
	}
	if seen.Method != http.MethodPut || body != `{"a":1}` || seen.UserAgent() != "T/1" || !reflect.DeepEqual(seen.Header.Values("X-Signature"), []string{"a", "b"}) {
		t.Fatalf("request %s %q %v", seen.Method, body, seen.Header)
	}
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Referer"} {
		if seen.Header.Get(name) != "" {
			t.Errorf("%s was sent", name)
		}
	}
	if _, err := c.Send(t.Context(), SendRequest{Method: http.MethodPost, URL: "https://hooks.example.com/in", Header: header, Authorization: "Bearer own"}); err != nil || !reflect.DeepEqual(seen.Header.Values("Authorization"), []string{"Bearer own"}) {
		t.Errorf("the caller's own login was sent as %q, %v", seen.Header.Values("Authorization"), err)
	}
	if _, err := c.Send(t.Context(), SendRequest{Method: http.MethodPost, URL: "https://hooks.example.com/in", Body: make([]byte, 64<<10+1)}); !reflect.DeepEqual(err, &HostError{Host: "hooks.example.com", Err: ErrTooLarge}) {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Send(t.Context(), SendRequest{Method: "BAD METHOD", URL: "https://hooks.example.com/in"}); !reflect.DeepEqual(err, &HostError{Host: "hooks.example.com", Err: ErrUnavailable}) {
		t.Fatalf("got %v", err)
	}
	if got, err := c.Send(t.Context(), SendRequest{Method: http.MethodGet, URL: "https://hooks.example.com/in"}); err != nil || got.Status != http.StatusTemporaryRedirect {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestRetryAfterReadsSecondsOrADate(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"":                              0,
		"0":                             0,
		"120":                           2 * time.Minute,
		"4294967296":                    math.MaxInt32 * time.Second,
		"99999999999999999999":          math.MaxInt32 * time.Second,
		"-1":                            0,
		"soon":                          0,
		"Thu, 01 Jan 2026 00:01:30 GMT": 90 * time.Second,
		"Wed, 31 Dec 2025 23:00:00 GMT": 0,
	} {
		h := http.Header{}
		if value != "" {
			h.Set("Retry-After", value)
		}
		if got := retryAfter(h, now); got != want {
			t.Errorf("%q: got %v, want %v", value, got, want)
		}
	}
}

func TestACallerThatCancelsMidRequestGetsCanceledNotAHostError(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	c := reachable(t, allowAll(t), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	_, err := c.Send(ctx, SendRequest{Method: http.MethodPost, URL: "https://hooks.example.com/in"})
	var hostErr *HostError
	if !errors.Is(err, context.Canceled) || errors.As(err, &hostErr) {
		t.Errorf("got %v", err)
	}
}

type perWorkspaceList map[uuid.UUID]domains.List

func (p perWorkspaceList) Allowed(ctx context.Context) (domains.List, error) {
	w, _ := workspace.From(ctx)
	return p[w.ID], nil
}

func listOf(t *testing.T, patterns ...string) domains.List {
	t.Helper()
	m := &mutableList{}
	m.set(t, patterns...)
	return m.list
}

func TestTwoWorkspacesNeverShareAnInFlightFetch(t *testing.T) {
	t.Parallel()
	a, b := workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}
	allow := perWorkspaceList{a.ID: listOf(t, "a.example.com", "b.example.com"), b.ID: listOf(t, "a.example.com")}
	entered, release := make(chan struct{}), make(chan struct{})
	var gated atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "a.example.com" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "done")
			return
		}
		if gated.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		http.Redirect(w, r, "https://b.example.com/y", http.StatusFound)
	})
	c := reachable(t, allow, mux)
	fetchIn := func(w workspace.Workspace) (Response, error) {
		return c.Fetch(workspace.With(t.Context(), w), Request{URL: "https://a.example.com/x", Accept: []string{"text/plain"}})
	}
	type outcome struct {
		resp Response
		err  error
	}
	inA, inB := make(chan outcome, 1), make(chan outcome, 1)
	go func() {
		resp, err := fetchIn(a)
		inA <- outcome{resp, err}
	}()
	<-entered
	go func() {
		resp, err := fetchIn(b)
		inB <- outcome{resp, err}
	}()
	var refused outcome
	select {
	case refused = <-inB:
	case <-time.After(3 * time.Second):
	}
	close(release)
	if refused.err == nil {
		refused = <-inB
	}
	if !reflect.DeepEqual(refused.err, &HostError{Host: "b.example.com", Err: ErrNotAllowed}) {
		t.Errorf("workspace B joining workspace A's fetch got %+v %v, want its own refusal of the redirect host", refused.resp, refused.err)
	}
	if got := <-inA; got.err != nil || string(got.resp.Body) != "done" {
		t.Errorf("workspace A got %+v %v", got.resp, got.err)
	}
}

func TestAJoinerChecksTheFetchAgainstItsOwnNarrowerAllowlist(t *testing.T) {
	t.Parallel()
	allow := &readCounter{reads: make(chan struct{}, 4)}
	allow.set(t, "a.example.com", "b.example.com")
	entered, release := make(chan struct{}), make(chan struct{})
	var gated atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "a.example.com" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "done")
			return
		}
		if gated.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		http.Redirect(w, r, "https://b.example.com/y", http.StatusFound)
	})
	c := reachable(t, allow, mux)
	fetch := func() (Response, error) {
		return c.Fetch(t.Context(), Request{URL: "https://a.example.com/x", Accept: []string{"text/plain"}})
	}
	type outcome struct {
		resp Response
		err  error
	}
	first, joiner := make(chan outcome, 1), make(chan outcome, 1)
	go func() {
		resp, err := fetch()
		first <- outcome{resp, err}
	}()
	<-entered
	<-allow.reads
	allow.set(t, "a.example.com")
	go func() {
		resp, err := fetch()
		joiner <- outcome{resp, err}
	}()
	<-allow.reads
	time.Sleep(50 * time.Millisecond)
	close(release)
	if got := <-first; got.err != nil || string(got.resp.Body) != "done" {
		t.Errorf("the first caller got %+v %v", got.resp, got.err)
	}
	if got := <-joiner; !reflect.DeepEqual(got.err, &HostError{Host: "b.example.com", Err: ErrNotAllowed}) {
		t.Errorf("a joiner whose allowlist no longer has the redirect host got %+v %v", got.resp, got.err)
	}
}

type readCounter struct {
	mutableList
	reads chan struct{}
}

func (r *readCounter) Allowed(ctx context.Context) (domains.List, error) {
	list, err := r.mutableList.Allowed(ctx)
	r.reads <- struct{}{}
	return list, err
}

func TestEveryIPv4AddressNeverDialedIsAlsoRefusedThroughNAT64(t *testing.T) {
	t.Parallel()
	for _, prefix := range ranges.NeverDialed {
		if !prefix.Addr().Is4() {
			continue
		}
		last := prefix.Addr().As4()
		for i := prefix.Bits(); i < 32; i++ {
			last[i/8] |= 0x80 >> (i % 8)
		}
		for _, v4 := range [][4]byte{prefix.Addr().As4(), last} {
			mapped := netip.MustParseAddr("64:ff9b::").As16()
			copy(mapped[12:], v4[:])
			if addr := netip.AddrFrom16(mapped); !MetadataOrLinkLocal(addr) {
				t.Errorf("%s, the NAT64 form of %s, is dialed", addr, netip.AddrFrom4(v4))
			}
		}
	}
}
