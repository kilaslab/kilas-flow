package ratelimit

import "net/netip"

// CallerNetwork is the address a per-caller limit counts by. An IPv4 address
// counts alone. An IPv6 address counts by its /64: one subscriber is usually
// handed a whole /64, so counting each address apart would give one caller
// 2^64 allowances, and as many tracked buckets as it cares to fill. An IPv4
// address written as IPv6 (::ffff:a.b.c.d) counts as the IPv4 address it is.
// Anything that does not parse is counted as written.
func CallerNetwork(peer string) string {
	address, err := netip.ParseAddr(peer)
	if err != nil {
		return peer
	}
	address = address.WithZone("").Unmap()
	if address.Is4() {
		return address.String()
	}
	return netip.PrefixFrom(address, 64).Masked().String()
}
