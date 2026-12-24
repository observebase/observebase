package egress

import (
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
)

const chartNetworkPolicy = "../../deploy/helm/observebase/templates/networkpolicy.yaml"

var linkLocalRanges = []netip.Prefix{
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("fe80::/10"),
}

func chartDeniedPrefixes(t *testing.T) []netip.Prefix {
	t.Helper()
	raw, err := os.ReadFile(chartNetworkPolicy)
	if err != nil {
		t.Fatal(err)
	}
	var denied []netip.Prefix
	exceptIndent := -1
	for text := range strings.Lines(string(raw)) {
		text = strings.TrimRight(text, "\n")
		line := strings.TrimSpace(text)
		indent := len(text) - len(strings.TrimLeft(text, " "))
		if line == "except:" {
			exceptIndent = indent
			continue
		}
		entry, isItem := strings.CutPrefix(line, "- ")
		if exceptIndent < 0 || !isItem || indent <= exceptIndent {
			exceptIndent = -1
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			t.Fatalf("except entry %q in %s: %v", entry, chartNetworkPolicy, err)
		}
		denied = append(denied, prefix)
	}
	return denied
}

func sortedPrefixes(prefixes []netip.Prefix) []string {
	out := make([]string, len(prefixes))
	for i, p := range prefixes {
		out[i] = p.String()
	}
	slices.Sort(out)
	return out
}

func TestTheChartNetworkPolicyDeniesExactlyTheAddressesTheServerRefuses(t *testing.T) {
	for _, r := range linkLocalRanges {
		if !MetadataOrLinkLocal(r.Addr()) || !r.Addr().IsLinkLocalUnicast() {
			t.Fatalf("%s is not the link-local unicast range the server refuses", r)
		}
	}
	want := slices.Clone(linkLocalRanges)
	for _, prefix := range ranges.Metadata {
		want = append(want, prefix)
	}
	got := chartDeniedPrefixes(t)
	if !slices.Equal(sortedPrefixes(got), sortedPrefixes(want)) {
		t.Fatalf("%s denies %v, but internal/egress refuses %v; change both together", chartNetworkPolicy, sortedPrefixes(got), sortedPrefixes(want))
	}
}
