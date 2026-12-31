package access

import (
	"net/netip"
	"testing"
	"time"
)

// A revocation is sent again on every new control stream: it ends what came
// from tokens before it, however late, and nothing newer.
func TestRevokedBy(t *testing.T) {
	now := time.Now()
	s := NewSessions()
	clock := now
	s.now = func() time.Time { return clock }
	ip := netip.MustParseAddr("192.0.2.1")
	claims := func(issued time.Time) Claims {
		return Claims{Line: 1, Channel: fileChannel | 7, IP: ip, Expires: issued.Add(TokenTTL)}
	}
	old := s.Open(claims(now.Add(-time.Second)))
	back := s.Open(claims(now.Add(1500 * time.Millisecond)))
	if !old.RevokedBy(now) || back.RevokedBy(now) {
		t.Fatal("the viewer who came back is cut off, or the old one stays")
	}
	// the old film was paused and goes on long after the revocation
	clock = now.Add(time.Hour)
	s.Count()
	if ss, ok := s.Touch(old.ID, fileChannel|7, ip); !ok || !ss.RevokedBy(now) {
		t.Fatal("a paused film outlives the revocation")
	}
	// handed over by an agent that did not note the token's time
	if !(&Session{Started: now.Add(20 * time.Second)}).RevokedBy(now) || (&Session{Started: now.Add(time.Minute)}).RevokedBy(now) {
		t.Fatal("a session without its token's time")
	}
}
