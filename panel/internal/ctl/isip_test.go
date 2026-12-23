package ctl

import "testing"

// TestIsIP: iptvos admin unlock takes an address only when it parses as
// one; a username of hex digits and dots stays a username.
func TestIsIP(t *testing.T) {
	for s, want := range map[string]bool{"203.0.113.5": true, "2001:db8::1": true, "cafe.beef.dead.0": false, "ab:cd": false, "admin": false, "": false} {
		if got := isIP(s); got != want {
			t.Errorf("isIP(%q) = %v, want %v", s, got, want)
		}
	}
}
