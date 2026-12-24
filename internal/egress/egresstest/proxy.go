package egresstest

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/egress"
)

type Proxy struct {
	Address string

	listener net.Listener
	status   func(target string) int
	tunnelTo string

	mu      sync.Mutex
	targets []string
	logins  []string
}

func ServeProxy(t testing.TB, tunnelTo string, status func(target string) int) *Proxy {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	p := &Proxy{Address: listener.Addr().String(), listener: listener, tunnelTo: tunnelTo, status: status}
	go p.accept()
	return p
}

func (p *Proxy) Parse(t testing.TB, login, bypass string) *egress.Proxy {
	t.Helper()
	if login != "" {
		login += "@"
	}
	proxy, err := egress.ParseProxy("http://"+login+p.Address, bypass)
	if err != nil {
		t.Fatal(err)
	}
	return proxy
}

func (p *Proxy) Targets() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.targets)
}

func (p *Proxy) Logins() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.logins)
}

func (p *Proxy) accept() {
	for {
		conn, err := p.listener.Accept()
		if err != nil {
			return
		}
		go p.serve(conn)
	}
}

func (p *Proxy) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	sent := bufio.NewReader(conn)
	req, err := http.ReadRequest(sent)
	if err != nil {
		return
	}
	p.mu.Lock()
	p.targets = append(p.targets, req.Method+" "+req.RequestURI)
	p.logins = append(p.logins, req.Header.Get("Proxy-Authorization"))
	p.mu.Unlock()
	if p.status != nil {
		if code := p.status(req.RequestURI); code != http.StatusOK {
			_ = (&http.Response{StatusCode: code, ProtoMajor: 1, ProtoMinor: 1}).Write(conn)
			return
		}
	}
	upstream, err := net.Dial("tcp4", p.tunnelTo)
	if err != nil {
		return
	}
	defer func() { _ = upstream.Close() }()
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	go func() { _, _ = io.Copy(upstream, sent); _ = upstream.Close() }()
	_, _ = io.Copy(conn, upstream)
}
