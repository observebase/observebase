package egress

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
)

type addressRanges struct {
	Metadata    map[string]netip.Prefix `json:"metadata"`
	NeverDialed []netip.Prefix          `json:"neverDialed"`
	NotPublic   []netip.Prefix          `json:"notPublic"`
}

//go:embed addresses.json
var addressesFile []byte

var ranges = parseRanges(addressesFile)

func parseRanges(file []byte) addressRanges {
	var parsed addressRanges
	if err := json.Unmarshal(file, &parsed); err != nil {
		panic(fmt.Sprintf("embedded address ranges: %v", err))
	}
	for _, prefix := range parsed.Metadata {
		parsed.NeverDialed = append(parsed.NeverDialed, prefix)
	}
	return parsed
}

func within(addr netip.Addr, prefixes []netip.Prefix) bool {
	addr = addr.Unmap().WithZone("")
	return slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(addr) })
}

func MetadataOrLinkLocal(addr netip.Addr) bool { return within(addr, ranges.NeverDialed) }
