package outbound

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// ErrAllowList is returned by ParseAllowPrivate for an entry that is not a prefix or address, or that
// does not lie inside the private ranges. It carries no typed text, so a caller may show it as it is.
var ErrAllowList = errors.New("outbound: an allowed range is not an address or prefix inside 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 or fc00::/7")

// ParseAllowPrivate turns the allowed private ranges an admin typed into the list for Options.AllowPrivate.
// An entry is a prefix such as 10.1.0.0/16 or one address (taken as a single-host prefix); white space around
// an entry is ignored. The prefixes are masked, so 10.1.2.3/16 is 10.1.0.0/16. Every entry must lie inside
// one of the private blocks, the rule New applies: any other entry makes the whole list an error wrapping
// ErrAllowList, and nothing is returned. A nil or empty list is valid and means no private range is allowed.
func ParseAllowPrivate(items []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, raw := range items {
		raw = strings.TrimSpace(raw)
		var p netip.Prefix
		if strings.Contains(raw, "/") {
			var err error
			if p, err = netip.ParsePrefix(raw); err != nil {
				return nil, ErrAllowList
			}
		} else {
			a, err := netip.ParseAddr(raw)
			if err != nil {
				return nil, ErrAllowList
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p.Masked())
	}
	if err := validateAllow(out); err != nil {
		return nil, fmt.Errorf("%w", ErrAllowList)
	}
	return out, nil
}
