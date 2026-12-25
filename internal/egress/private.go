package egress

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"time"
)

const (
	CodePrivateAddress = "private_address_refused"
	saveLookupTimeout  = 2 * time.Second
)

var ErrPrivateAddress = fmt.Errorf("%w: only a Superuser can save a private address on this server, unless its operator lists the network in OBSERVEBASE_PRIVATE_NETWORKS", ErrBlockedAddress)

type Reach int

const (
	ReachPublic Reach = iota
	ReachWorkspace
	ReachPrivate
)

func ReachOf(granted bool) Reach {
	if granted {
		return ReachPrivate
	}
	return ReachWorkspace
}

func ReachFor(allowPrivate, granted bool) Reach {
	if !allowPrivate {
		return ReachPublic
	}
	return ReachOf(granted)
}

func (r Reach) hostOf(u *url.URL) (string, error) {
	if r == ReachPublic {
		return hostOf(u)
	}
	return anyPortHostOf(u)
}

type PrivateTargets struct {
	Limited  bool
	Networks []netip.Prefix
}

func (p PrivateTargets) refuse(addr netip.Addr) error {
	switch {
	case MetadataOrLinkLocal(addr):
		return ErrBlockedAddress
	case p.Limited && within(addr, ranges.NotPublic) && !within(addr, p.Networks):
		return ErrPrivateAddress
	}
	return nil
}

func (p PrivateTargets) check(ctx context.Context, host string, lookup lookupFunc) error {
	if !p.Limited {
		return nil
	}
	addrs := []netip.Addr{}
	if addr, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, addr)
	} else {
		ctx, cancel := context.WithTimeout(ctx, saveLookupTimeout)
		defer cancel()
		if addrs, err = lookup(ctx, host); err != nil {
			return nil //nolint:nilerr // a name that has no address yet is checked again on every connection
		}
	}
	for _, addr := range addrs {
		if err := p.refuse(addr); errors.Is(err, ErrPrivateAddress) {
			return err
		}
	}
	return nil
}

type Saving struct {
	BySuperuser bool
	SameAddress bool
	Granted     bool
}

func (p PrivateTargets) Grant(ctx context.Context, host string, saving Saving) (bool, error) {
	return p.grant(ctx, host, saving, lookupHost)
}

func (p PrivateTargets) grant(ctx context.Context, host string, saving Saving, lookup lookupFunc) (bool, error) {
	switch {
	case saving.SameAddress && saving.Granted:
		return true, nil
	case saving.BySuperuser && !saving.SameAddress:
		return true, nil
	case saving.BySuperuser:
		return p.check(ctx, host, lookup) != nil, nil
	case saving.SameAddress:
		return false, nil
	}
	return false, p.check(ctx, host, lookup)
}

func (p PrivateTargets) LimitedTo(granted bool) []string {
	if !p.Limited || granted {
		return nil
	}
	networks := make([]string, len(p.Networks))
	for i, network := range p.Networks {
		networks[i] = network.String()
	}
	return networks
}
