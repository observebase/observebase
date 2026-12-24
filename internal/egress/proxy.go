package egress

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/egress/domains"
)

const (
	bypassPrivate       = "private"
	maxProxyAnswerBytes = 64 << 10
)

var (
	ErrProxyURL    = errors.New("must be http://host:port, with an optional user:password@ before the host")
	ErrProxyBypass = errors.New("must be private, an IP address, a CIDR range, or a domain such as example.com or *.example.com")
)

type Proxy struct {
	address string
	reveal  func() *url.URL

	private  bool
	prefixes []netip.Prefix
	hosts    domains.List
}

func ParseProxy(address, bypass string) (*Proxy, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrProxyURL
	}
	if port, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || port == 0 {
		return nil, ErrProxyURL
	}
	u.Path = ""
	p := &Proxy{address: u.Host, reveal: func() *url.URL { return u }}
	for entry := range strings.SplitSeq(bypass, ",") {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		if err := p.addBypass(entry); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *Proxy) addBypass(entry string) error {
	if strings.EqualFold(entry, bypassPrivate) {
		p.private = true
		return nil
	}
	if addr, err := netip.ParseAddr(entry); err == nil && addr.Zone() == "" {
		addr = addr.Unmap()
		p.prefixes = append(p.prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		return nil
	}
	if prefix, err := netip.ParsePrefix(entry); err == nil && !prefix.Addr().Is4In6() {
		p.prefixes = append(p.prefixes, prefix.Masked())
		return nil
	}
	pattern, err := domains.ParsePattern(entry)
	if err != nil {
		return fmt.Errorf("%q: %w", entry, ErrProxyBypass)
	}
	p.hosts = append(p.hosts, pattern)
	return nil
}

func (p *Proxy) RevealURL() string { return p.reveal().String() }

func (p *Proxy) Bypass() string {
	var entries []string
	if p.private {
		entries = append(entries, bypassPrivate)
	}
	for _, prefix := range p.prefixes {
		entries = append(entries, prefix.String())
	}
	for _, host := range p.hosts {
		entries = append(entries, host.String())
	}
	return strings.Join(entries, ",")
}

func (p *Proxy) bypassesHost(host string) bool {
	name, err := domains.NormalizeHost(host)
	return err == nil && p.hosts.Allows(name)
}

func (p *Proxy) bypassesAddress(addr netip.Addr) bool {
	return addr.IsLoopback() || (p.private && within(addr, ranges.NotPublic)) || within(addr, p.prefixes)
}

func (p *Proxy) authorization() string {
	user := p.reveal().User
	if user == nil {
		return ""
	}
	password, _ := user.Password()
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user.Username()+":"+password))
}

type ProxyError struct {
	reason          string
	onlyThisAddress bool
}

func (e *ProxyError) Error() string { return e.reason }

func (e *ProxyError) Unwrap() error { return ErrUnavailable }

func refusedByProxy(status int) *ProxyError {
	if status == http.StatusProxyAuthRequired {
		return &ProxyError{reason: "the outbound proxy refused the server's user name and password (status 407)"}
	}
	return &ProxyError{reason: fmt.Sprintf("the outbound proxy did not open the connection (status %d)", status), onlyThisAddress: true}
}

func (p *Proxy) connect(ctx context.Context, target string) (net.Conn, error) {
	silent := func() error {
		if errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
		return &ProxyError{reason: "the outbound proxy did not answer"}
	}
	conn, err := (&net.Dialer{Control: refusing(PrivateTargets{}.refuse)}).DialContext(ctx, "tcp", p.address)
	if err != nil {
		return nil, silent()
	}
	unblock := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	status, err := p.requestTunnel(conn, target)
	switch {
	case !unblock() || err != nil:
		err = silent()
	case status/100 != 2:
		err = refusedByProxy(status)
	default:
		return conn, nil
	}
	_ = conn.Close()
	return nil, err
}

func (p *Proxy) requestTunnel(conn net.Conn, target string) (status int, err error) {
	request := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if authorization := p.authorization(); authorization != "" {
		request += "Proxy-Authorization: " + authorization + "\r\n"
	}
	if _, err := io.WriteString(conn, request+"\r\n"); err != nil {
		return 0, err
	}
	answer, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, maxProxyAnswerBytes)), &http.Request{Method: http.MethodConnect})
	if err != nil {
		return 0, err
	}
	_ = answer.Body.Close()
	return answer.StatusCode, nil
}
