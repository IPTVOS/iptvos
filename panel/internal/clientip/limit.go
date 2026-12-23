package clientip

import "net/netip"

// RateKey groups IPv6 privacy addresses without changing the address used for
// logging, playback, allowlists or certificate and token binding.
func RateKey(raw string) string {
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return raw
	}
	ip = ip.Unmap()
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}
