package egress

import (
	"context"
	"crypto/x509"
	"log/slog"
	"net/netip"
)

func NewDialerLookingUp(proxy *Proxy, logger *slog.Logger, lookup func(context.Context, string) ([]netip.Addr, error)) DialFunc {
	return dialer{refuse: PrivateTargets{}.refuse, timeout: openDialTimeout, proxy: proxy, lookup: lookup, logger: logger}.dial
}

func NewLookingUp(allow Allowlist, opts Options, lookup func(context.Context, string) ([]netip.Addr, error), roots *x509.CertPool) *Client {
	guarded, workspace, open := opts.dialer(refusePrivate), opts.dialer(opts.Private.refuse), opts.dialer(PrivateTargets{}.refuse)
	guarded.lookup, workspace.lookup, open.lookup = lookup, lookup, lookup
	return newClient(allow, opts, dials{public: guarded.dial, workspace: workspace.dial, private: open.dial, calls: guarded.dial}, roots)
}

func (p PrivateTargets) GrantLookingUp(ctx context.Context, host string, saving Saving, lookup func(context.Context, string) ([]netip.Addr, error)) (bool, error) {
	return p.grant(ctx, host, saving, lookup)
}
