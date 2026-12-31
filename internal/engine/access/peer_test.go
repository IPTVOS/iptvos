package access

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/netip"
	"testing"
	"time"
)

// A viewer who reaches Main over one address family and this server over the
// other plays; the session is known by the address Main gave the token to.
func TestOtherFamily(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	six, four := netip.MustParseAddr("2001:db8::7"), netip.MustParseAddr("192.0.2.7")
	v, s := NewVerifier(pub, 1), NewSessions()
	mk := func(ip netip.Addr, nonce uint64) string {
		return Sign(priv, Claims{Line: 1, Channel: 5, LB: 1, IP: ip, Expires: time.Now().Add(TokenTTL).Truncate(time.Millisecond), Nonce: nonce})
	}
	for i, x := range []struct{ token, from netip.Addr }{{six, four}, {four, six}} {
		tok := mk(x.token, uint64(i+1))
		c, err := v.Verify(tok, x.from)
		if err != nil {
			t.Fatalf("%v from %v: %v", x.token, x.from, err)
		}
		if _, err := v.Verify(tok, x.from); !errors.Is(err, ErrReplayed) {
			t.Fatalf("used twice: %v", err)
		}
		ss := s.Open(c)
		if ss.IP != x.token {
			t.Fatalf("reported as %v, Main knows %v", ss.IP, x.token)
		}
		if _, ok := s.Touch(ss.ID, 5, x.from); !ok {
			t.Fatal("the next segment is refused")
		}
		if _, ok := s.Touch(ss.ID, 5, netip.MustParseAddr("198.51.100.9")); ok {
			t.Fatal("another address goes on with the session")
		}
		other := NewSessions()
		other.Restore(s.Snapshot())
		if _, ok := other.Touch(ss.ID, 5, x.from); !ok {
			t.Fatal("not kept over an update")
		}
	}
	if _, err := v.Verify(mk(six, 9), netip.MustParseAddr("2001:db8:1::7")); !errors.Is(err, ErrWrongIP) {
		t.Fatalf("another IPv6 address: %v", err)
	}
	if _, err := v.Verify(mk(four, 10), netip.MustParseAddr("192.0.2.8")); !errors.Is(err, ErrWrongIP) {
		t.Fatalf("another IPv4 address: %v", err)
	}
}
