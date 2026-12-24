package egress

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

const (
	fetchDialTimeout = 5 * time.Second
	openDialTimeout  = 30 * time.Second
)

type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

type lookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

func lookupHost(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

type dialer struct {
	refuse  func(netip.Addr) error
	timeout time.Duration
	proxy   *Proxy
	lookup  lookupFunc
	logger  *slog.Logger
}

func NewDialer(proxy *Proxy, private PrivateTargets, logger *slog.Logger) DialFunc {
	return dialer{refuse: private.refuse, timeout: openDialTimeout, proxy: proxy, lookup: lookupHost, logger: logger}.dial
}

func OrDirect(dial DialFunc) DialFunc {
	if dial == nil {
		return NewDialer(nil, PrivateTargets{}, nil)
	}
	return dial
}

func refusePrivate(addr netip.Addr) error {
	if MetadataOrLinkLocal(addr) || within(addr, ranges.NotPublic) {
		return ErrBlockedAddress
	}
	return nil
}

func refusing(refuse func(netip.Addr) error) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return ErrBlockedAddress
		}
		return refuse(ap.Addr())
	}
}

func (d dialer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := d.open(ctx, network, address)
	var proxyErr *ProxyError
	if errors.As(err, &proxyErr) {
		cmp.Or(d.logger, slog.Default()).WarnContext(ctx, "outbound proxy failed",
			slog.String("error_code", "outbound_proxy_failed"), slog.String("reason", proxyErr.Error()))
	}
	return conn, err
}

func (d dialer) open(ctx context.Context, network, address string) (net.Conn, error) {
	direct := &net.Dialer{Timeout: d.timeout, Control: refusing(d.refuse)}
	if d.proxy == nil {
		return direct.DialContext(ctx, network, address)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if d.proxy.bypassesHost(host) {
		return direct.DialContext(ctx, network, address)
	}
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	addrs, err := d.lookup(ctx, host)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		return nil, dialError(network, &ProxyError{reason: "the server could not look up the host, and it asks the proxy only for addresses it has checked"})
	}
	failure := error(ErrBlockedAddress)
	for _, addr := range addrs {
		addr = addr.Unmap()
		if err := d.refuse(addr); err != nil {
			failure = err
			continue
		}
		target := net.JoinHostPort(addr.String(), port)
		if d.proxy.bypassesAddress(addr) {
			conn, err := direct.DialContext(ctx, network, target)
			if err == nil {
				return conn, nil
			}
			failure = err
			continue
		}
		conn, err := d.proxy.connect(ctx, target)
		if err == nil {
			return conn, nil
		}
		failure = err
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || !proxyErr.onlyThisAddress {
			break
		}
	}
	return nil, dialError(network, failure)
}

func dialError(network string, err error) error {
	var already *net.OpError
	if errors.As(err, &already) {
		return err
	}
	return &net.OpError{Op: "dial", Net: network, Err: err}
}

func newTransport(dial DialFunc, roots *x509.CertPool) *http.Transport {
	return &http.Transport{
		Proxy:                  nil,
		DialContext:            dial,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		ForceAttemptHTTP2:      true,
		IdleConnTimeout:        30 * time.Second,
	}
}
