package egress_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

func addressed(addr string) func(context.Context, string) ([]netip.Addr, error) {
	return func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(addr)}, nil
	}
}

func TestAWorkspaceReachesNoPrivateAddressInAnyForm(t *testing.T) {
	t.Parallel()
	limited := egress.PrivateTargets{Limited: true, Networks: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}}
	for addr, want := range map[string]error{
		"127.0.0.1": egress.ErrPrivateAddress, "::1": egress.ErrPrivateAddress, "10.0.0.5": egress.ErrPrivateAddress,
		"172.16.0.1": egress.ErrPrivateAddress, "192.168.1.1": egress.ErrPrivateAddress, "100.64.0.1": egress.ErrPrivateAddress,
		"fd00::1": egress.ErrPrivateAddress, "::ffff:127.0.0.1": egress.ErrPrivateAddress, "::ffff:10.0.0.5": egress.ErrPrivateAddress,
		"64:ff9b::7f00:1": egress.ErrPrivateAddress, "64:ff9b::a00:5": egress.ErrPrivateAddress, "0.1.2.3": egress.ErrPrivateAddress,
		"10.20.0.5": nil, "::ffff:10.20.0.5": nil, "8.8.8.8": nil,
	} {
		_, literal := limited.Grant(t.Context(), addr, egress.Saving{})
		_, named := limited.GrantLookingUp(t.Context(), "prom.example.com", egress.Saving{}, addressed(addr))
		if !errors.Is(literal, want) || !errors.Is(named, want) {
			t.Errorf("saving %s: got %v, by name %v, want %v", addr, literal, named, want)
		}
	}
	for _, addr := range []string{"127.0.0.1", "::1", "10.0.0.5", "100.64.0.1", "fd00::1", "::ffff:127.0.0.1", "64:ff9b::a00:5"} {
		conn, err := egress.NewDialer(nil, limited, slog.New(slog.DiscardHandler))(t.Context(), "tcp", net.JoinHostPort(addr, "9"))
		if err == nil {
			_ = conn.Close()
		}
		if !errors.Is(err, egress.ErrPrivateAddress) {
			t.Errorf("dialing %s: got %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0", "169.254.169.254", "::"} {
		everything := egress.PrivateTargets{Limited: true, Networks: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}}
		if _, err := egress.NewDialer(nil, everything, nil)(t.Context(), "tcp", net.JoinHostPort(addr, "9")); !errors.Is(err, egress.ErrBlockedAddress) || errors.Is(err, egress.ErrPrivateAddress) {
			t.Errorf("dialing %s with every network listed: got %v", addr, err)
		}
	}
	if _, err := limited.Grant(t.Context(), "localhost", egress.Saving{}); !errors.Is(err, egress.ErrPrivateAddress) {
		t.Errorf("saving localhost: got %v", err)
	}
}

func TestOnlyASuperuserGrantsAPrivateAddress(t *testing.T) {
	t.Parallel()
	limited, private, public := egress.PrivateTargets{Limited: true}, addressed("10.0.0.5"), addressed("8.8.8.8")
	unknown := func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
	for name, tc := range map[string]struct {
		rule    egress.PrivateTargets
		saving  egress.Saving
		lookup  func(context.Context, string) ([]netip.Addr, error)
		granted bool
		refused bool
	}{
		"an Admin's new address":                       {limited, egress.Saving{}, private, false, true},
		"an Admin's new public address":                {limited, egress.Saving{}, public, false, false},
		"an Admin's name with no address yet":          {limited, egress.Saving{}, unknown, false, false},
		"an Admin's new address with one workspace":    {egress.PrivateTargets{}, egress.Saving{}, private, false, false},
		"an Admin moving a granted address":            {limited, egress.Saving{Granted: true}, private, false, true},
		"an Admin's other edit of a granted address":   {limited, egress.Saving{SameAddress: true, Granted: true}, private, true, false},
		"an Admin's other edit of a refused address":   {limited, egress.Saving{SameAddress: true}, private, false, false},
		"a Superuser's new address":                    {limited, egress.Saving{BySuperuser: true}, unknown, true, false},
		"a Superuser saving a refused address":         {limited, egress.Saving{BySuperuser: true, SameAddress: true}, private, true, false},
		"a Superuser's other edit of a public address": {limited, egress.Saving{BySuperuser: true, SameAddress: true}, public, false, false},
	} {
		granted, err := tc.rule.GrantLookingUp(t.Context(), "prom.example.com", tc.saving, tc.lookup)
		if granted != tc.granted || errors.Is(err, egress.ErrPrivateAddress) != tc.refused {
			t.Errorf("%s: got %v %v", name, granted, err)
		}
	}
}

func TestTheHarnessIsToldWhichPrivateNetworksAProviderMayReach(t *testing.T) {
	t.Parallel()
	limited := egress.PrivateTargets{Limited: true, Networks: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}}
	if got := limited.LimitedTo(false); !slices.Equal(got, []string{"10.20.0.0/16"}) {
		t.Errorf("got %v", got)
	}
	if got := (egress.PrivateTargets{Limited: true}).LimitedTo(false); got == nil {
		t.Error("no listed network reads as no limit")
	}
	if limited.LimitedTo(true) != nil || (egress.PrivateTargets{}).LimitedTo(false) != nil {
		t.Error("an unlimited address is limited")
	}
}

func TestWebhooksAndMCPSourcesOfAWorkspaceNeverReachAPrivateAddress(t *testing.T) {
	t.Parallel()
	for _, limited := range []bool{false, true} {
		proxy := egresstest.ServeProxy(t, "", func(string) int { return http.StatusForbidden })
		opts := egress.Options{Proxy: proxy.Parse(t, "", ""), Private: egress.PrivateTargets{Limited: limited}, Logger: slog.New(slog.DiscardHandler)}
		c := egress.NewLookingUp(allowing(t, "tools.example.com"), opts, addressed("10.0.0.5"), nil)
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://tools.example.com/", nil)
		_, webhook := c.Send(t.Context(), egress.SendRequest{Method: http.MethodPost, URL: "https://tools.example.com/"})
		for name, err := range map[string]error{"webhook": webhook, "MCP source": roundTrip(c.CallTripper(egress.ReachPublic), req)} {
			if !errors.Is(err, egress.ErrBlockedAddress) {
				t.Errorf("limited %v: a %s got %v", limited, name, err)
			}
		}
		if got := proxy.Targets(); len(got) != 0 {
			t.Errorf("limited %v: the proxy was asked for %v", limited, got)
		}
		private := egress.SendRequest{Method: http.MethodPost, URL: "http://tools.example.com:8080/", Reach: egress.ReachFor(true, false)}
		if _, err := c.Send(t.Context(), private); errors.Is(err, egress.ErrPrivateAddress) != limited {
			t.Errorf("limited %v: a webhook an Admin allowed got %v", limited, err)
		}
		private.Reach = egress.ReachFor(true, true)
		if _, err := c.Send(t.Context(), private); errors.Is(err, egress.ErrBlockedAddress) {
			t.Errorf("limited %v: a webhook a Superuser allowed got %v", limited, err)
		}
		if err := roundTrip(c.CallTripper(egress.ReachOf(false)), req); errors.Is(err, egress.ErrPrivateAddress) != limited {
			t.Errorf("limited %v: a workspace's private agent got %v", limited, err)
		}
		if err := roundTrip(c.CallTripper(egress.ReachOf(true)), req); errors.Is(err, egress.ErrBlockedAddress) {
			t.Errorf("limited %v: a Superuser's private agent got %v", limited, err)
		}
	}
}

func TestAMissingDialerConnectsDirectlyAndStillRefusesMetadata(t *testing.T) {
	t.Parallel()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	direct := egress.OrDirect(nil)
	conn, err := direct(t.Context(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("dialing a private address: got %v", err)
	}
	_ = conn.Close()
	if _, err := direct(t.Context(), "tcp", "169.254.169.254:80"); !errors.Is(err, egress.ErrBlockedAddress) {
		t.Errorf("dialing the metadata address: got %v", err)
	}
	given := errors.New("the given dialer")
	dial := egress.OrDirect(func(context.Context, string, string) (net.Conn, error) { return nil, given })
	if _, err := dial(t.Context(), "tcp", listener.Addr().String()); !errors.Is(err, given) {
		t.Errorf("a given dialer was replaced: got %v", err)
	}
}
