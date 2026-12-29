package outbound

import (
	"errors"
	"fmt"
	"net/netip"
)

// ErrBlockedAddress is returned when a request would reach an address the client
// refuses: link-local, cloud metadata, unspecified, multicast or reserved at all times,
// and private unless the caller allowed it.
var ErrBlockedAddress = errors.New("address is blocked")

// ErrInsecureScheme is returned when a request would send clear text (http) to a host
// that is not on loopback and is not an explicitly allowed private address.
var ErrInsecureScheme = errors.New("clear-text http is allowed only to loopback or an allowed private address; use https")

// addrKind is how an address is treated by the policy.
type addrKind int

const (
	kindBlocked  addrKind = iota // never dialled, whatever the caller allowed
	kindLoopback                 // always dialled, with or without TLS
	kindPrivate                  // dialled only when the caller allowed it
	kindPublic                   // dialled with TLS only
)

// metadataAddrs are the cloud instance-metadata services that sit outside the
// link-local range 169.254.0.0/16 (the common 169.254.169.254, used by AWS, GCP, Azure,
// OpenStack and others, is link-local and caught by that rule, but is listed too).
// A server that fetches a URL on a user's behalf is the classic way to reach them.
//   - 169.254.169.254: AWS, GCP, Azure, DigitalOcean, OpenStack (IPv4).
//   - fd00:ec2::254: AWS instance metadata over IPv6. It is a unique-local address, so a
//     caller who allowed fc00::/7 would otherwise reach it.
//   - 100.100.100.200: Alibaba Cloud. It sits in the shared address space 100.64.0.0/10.
//   - 168.63.129.16: Azure's WireServer, a public address Azure answers on inside a VM.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("100.100.100.200"),
	netip.MustParseAddr("168.63.129.16"),
}

// privateBlocks are the private ranges a caller may allow, and the only ranges
// treated as private: RFC 1918, the shared address space of RFC 6598 (carrier-grade NAT,
// used by some VPNs) and the unique-local range of RFC 4193.
var privateBlocks = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fc00::/7"),
}

// reservedBlocks are IPv4 ranges that are not routable hosts: "this network" (which
// Linux treats as the local machine) and the reserved class E, with the broadcast address.
var reservedBlocks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

// nat64 is the well-known NAT64 prefix of RFC 6052. An address in it carries an IPv4
// address in its last four bytes, which the policy reads (see nat64Embedded) so that it
// can only add refusals.
//
// nat64Local is the local-use prefix of RFC 8215. Where the IPv4 address sits inside it
// depends on how the network's operator cut the prefix (RFC 8215 defers to RFC 6052), and
// the client cannot know that, so the whole /48 is refused as reserved and nothing is
// decoded from it.
var (
	nat64      = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48")
)

// nat64Embedded returns the IPv4 address a well-known NAT64 address (64:ff9b::/96) carries,
// its last four bytes, and false when ip is not in that prefix.
func nat64Embedded(ip netip.Addr) (netip.Addr, bool) {
	if !nat64.Contains(ip) {
		return netip.Addr{}, false
	}
	b := ip.As16()
	return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
}

// classify sorts an address into a kind, with the reason when it is blocked, and
// returns the address it judged (an IPv4-mapped form is reduced to the IPv4 address
// inside). The order matters: metadata and link-local come before the private test, so an
// allowed private range can never reach them.
//
// Every address in the local-use NAT64 prefix 64:ff9b:1::/48 is refused as reserved: the
// client cannot tell where its IPv4 address sits, so it does not guess.
//
// A well-known NAT64 address (64:ff9b::/96) is dialled as itself, to the NAT64 gateway, and
// never to the IPv4 address inside it. So reading the inside address may only add refusals:
// when it is blocked, the NAT64 address is blocked; when it is loopback or private, there is
// no allowance and the NAT64 address is blocked too; only when it is public does the NAT64
// address stay public.
func classify(ip netip.Addr) (kind addrKind, why string, eff netip.Addr) {
	ip = ip.WithZone("").Unmap()
	if nat64Local.Contains(ip) {
		return kindBlocked, "reserved local-use NAT64 prefix 64:ff9b:1::/48", ip
	}
	if in, ok := nat64Embedded(ip); ok {
		switch k, w, e := classifyDirect(in); k {
		case kindBlocked:
			return kindBlocked, w + ", inside a NAT64 address", e
		case kindLoopback, kindPrivate:
			return kindBlocked, "loopback or private address inside a NAT64 address", e
		}
	}
	return classifyDirect(ip)
}

// classifyDirect is classify without the NAT64 step: the kind of ip as it stands.
func classifyDirect(ip netip.Addr) (kind addrKind, why string, eff netip.Addr) {
	switch {
	case !ip.IsValid():
		return kindBlocked, "not an address", ip
	case isMetadata(ip):
		return kindBlocked, "cloud metadata", ip
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast():
		return kindBlocked, "link-local", ip
	case ip.IsUnspecified() || ip.IsMulticast() || inAny(reservedBlocks, ip):
		return kindBlocked, "unspecified, multicast or reserved", ip
	case ip.IsLoopback():
		return kindLoopback, "", ip
	case inAny(privateBlocks, ip):
		return kindPrivate, "", ip
	}
	return kindPublic, "", ip
}

// isMetadata reports whether ip is one of metadataAddrs.
func isMetadata(ip netip.Addr) bool {
	for _, m := range metadataAddrs {
		if ip == m {
			return true
		}
	}
	return false
}

// inAny reports whether ip is inside any of the prefixes.
func inAny(prefixes []netip.Prefix, ip netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// validateAllow checks the caller's allow list. Every prefix must lie inside one of
// privateBlocks, so the list cannot be used to open a public range, the unspecified
// address or the whole address space. A prefix that overlaps link-local or metadata is
// legal but has no effect there: classify blocks those first.
func validateAllow(allow []netip.Prefix) error {
	for _, p := range allow {
		ok := false
		if p.IsValid() {
			for _, blk := range privateBlocks {
				if blk.Bits() <= p.Bits() && blk.Contains(p.Addr()) {
					ok = true
					break
				}
			}
		}
		if !ok {
			return fmt.Errorf("outbound: allowed prefix %s is not inside a private range (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, fc00::/7)", p)
		}
	}
	return nil
}

// policy is the address rule one dialer applies: the allowed private prefixes, and
// whether the connection is clear text (a clear-text connection may go only to loopback
// or an allowed private address).
type policy struct {
	allow     []netip.Prefix
	plaintext bool
}

// AllowsClearText reports whether the client would dial ip over clear text (http) when its allowed private
// prefixes are allow: only loopback, or a private address inside allow. It is the client's own rule, so a
// check made before any call (such as the one on a saved base URL) cannot drift from the one made at the
// dial.
func AllowsClearText(ip netip.Addr, allow []netip.Prefix) bool {
	return policy{allow: allow, plaintext: true}.check(ip) == nil
}

// check returns nil when ip may be dialled under the policy, an error wrapping
// ErrBlockedAddress when the address is refused, and one wrapping ErrInsecureScheme
// when a public address was asked for over clear text.
func (p policy) check(ip netip.Addr) error {
	kind, why, eff := classify(ip)
	switch kind {
	case kindBlocked:
		return fmt.Errorf("%w: %s (%s)", ErrBlockedAddress, eff, why)
	case kindLoopback:
		return nil
	case kindPrivate:
		if inAny(p.allow, eff) {
			return nil
		}
		return fmt.Errorf("%w: %s (private address that was not allowed)", ErrBlockedAddress, eff)
	}
	if p.plaintext {
		return fmt.Errorf("%w: %s", ErrInsecureScheme, eff)
	}
	return nil
}
