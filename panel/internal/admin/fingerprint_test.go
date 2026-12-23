package admin

import (
	"net/netip"
	"testing"
)

func TestFingerprintPublicAddr(t *testing.T) {
	for a, want := range map[string]bool{"8.8.8.8": true, "2a00:1450:4001::1": true, "::ffff:1.1.1.1": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.1.1": false, "172.16.0.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.1.2.3": false, "198.18.0.1": false, "::1": false, "fd00::1": false, "fe80::1": false,
		"64:ff9b::a00:1": false, "224.0.0.1": false} {
		if got := publicAddr(netip.MustParseAddr(a).Unmap()); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}
