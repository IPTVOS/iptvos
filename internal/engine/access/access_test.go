package access

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

var viewer = netip.MustParseAddr("198.51.100.7")

func TestTokenRules(t *testing.T) {
	pub, priv := keys(t)
	now := time.Unix(1_800_000_000, 0)
	v := NewVerifier(pub, 3)
	v.now = func() time.Time { return now }
	mk := func(c Claims) string {
		if c.Expires.IsZero() {
			c.Expires = now.Add(TokenTTL)
		}
		if !c.IP.IsValid() {
			c.IP = viewer
		}
		if c.LB == 0 {
			c.LB = 3
		}
		return Sign(priv, c)
	}
	tok := mk(Claims{Line: 10, Channel: 20, Nonce: 1})
	c, err := v.Verify(tok, netip.MustParseAddr("::ffff:198.51.100.7"))
	if err != nil || c.Line != 10 || c.Channel != 20 {
		t.Fatalf("valid token: %+v %v", c, err)
	}
	if _, err := v.Verify(tok, viewer); !errors.Is(err, ErrReplayed) {
		t.Fatalf("second use: %v", err)
	}
	cases := map[string]struct {
		tok string
		ip  netip.Addr
		err error
	}{
		"other LB":      {mk(Claims{Line: 1, LB: 4, Nonce: 2}), viewer, ErrWrongLB},
		"other IP":      {mk(Claims{Line: 1, Nonce: 3}), netip.MustParseAddr("203.0.113.9"), ErrWrongIP},
		"expired":       {mk(Claims{Line: 1, Nonce: 4, Expires: now.Add(-ClockSkew - time.Millisecond)}), viewer, ErrExpired},
		"skew ok":       {mk(Claims{Line: 1, Nonce: 5, Expires: now.Add(-ClockSkew + time.Millisecond)}), viewer, nil},
		"too long life": {mk(Claims{Line: 1, Nonce: 6, Expires: now.Add(time.Hour)}), viewer, ErrExpired},
		"garbage":       {"abc", viewer, ErrMalformed},
	}
	for name, tc := range cases {
		if _, err := v.Verify(tc.tok, tc.ip); !errors.Is(err, tc.err) {
			t.Errorf("%s: %v, want %v", name, err, tc.err)
		}
	}
	// a token signed by another key (an LB trying to mint one)
	_, other := keys(t)
	if _, err := v.Verify(Sign(other, Claims{Line: 1, LB: 3, IP: viewer, Expires: now.Add(TokenTTL), Nonce: 7}), viewer); !errors.Is(err, ErrSignature) {
		t.Fatalf("foreign key: %v", err)
	}
	// revocation: tokens issued before it are refused, later ones pass
	v.Revoke(map[uint64]time.Time{10: now})
	if _, err := v.Verify(mk(Claims{Line: 10, Nonce: 8}), viewer); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked line: %v", err)
	}
	later := mk(Claims{Line: 10, Nonce: 9, Expires: now.Add(TokenTTL + time.Second)})
	if _, err := v.Verify(later, viewer); err != nil {
		t.Fatalf("token issued after the revocation: %v", err)
	}
}

func TestSessions(t *testing.T) {
	s := NewSessions()
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	a := s.Open(Claims{Line: 1, Channel: 5, IP: viewer})
	b := s.Open(Claims{Line: 1, Channel: 6, IP: viewer})
	s.Open(Claims{Line: 2, Channel: 5, IP: viewer})
	if _, ok := s.Touch(a.ID, 5, viewer); !ok {
		t.Fatal("live session not found")
	}
	if _, ok := s.Touch(a.ID, 6, viewer); ok {
		t.Fatal("session used for another channel")
	}
	if _, ok := s.Touch(a.ID, 5, netip.MustParseAddr("203.0.113.1")); ok {
		t.Fatal("session used from another address")
	}
	if c := s.Count(); c[1] != 2 || c[2] != 1 {
		t.Fatalf("count %v", c)
	}
	now = now.Add(SessionIdle - time.Second)
	s.Touch(a.ID, 5, viewer) // a stays alive, b does not
	now = now.Add(2 * time.Second)
	if _, ok := s.Touch(b.ID, 6, viewer); ok {
		t.Fatal("expired session extended")
	}
	if c := s.Count(); c[1] != 1 || c[2] != 0 {
		t.Fatalf("count after expiry %v", c)
	}
	if n := s.CloseLine(1); n != 1 {
		t.Fatalf("closed %d", n)
	}
}

func containsBytes(b, sub []byte) bool {
	for i := 0; i+len(sub) <= len(b); i++ {
		if string(b[i:i+len(sub)]) == string(sub) {
			return true
		}
	}
	return false
}

func TestReconcileClosesNewestSoftly(t *testing.T) {
	now := time.Unix(5000, 0)
	ss := []OpenSession{
		{Session: "old", LB: 1, Line: 1, Started: now.Add(-time.Hour)},
		{Session: "mid", LB: 2, Line: 1, Started: now.Add(-time.Minute)},
		{Session: "new", LB: 3, Line: 1, Started: now.Add(-time.Second)},
		{Session: "ok", LB: 1, Line: 2, Started: now},
	}
	out := Reconcile(ss, map[uint64]int{1: 1, 2: 1}, now)
	if len(out) != 2 {
		t.Fatalf("closings %v", out)
	}
	for _, c := range out {
		if c.Session == "old" || c.Session == "ok" {
			t.Fatalf("closed %s", c.Session)
		}
		if d := c.At.Sub(now); d < 30*time.Second || d >= 90*time.Second {
			t.Fatalf("close in %v, want 30–90 s", d)
		}
	}
}

func base64RawURL(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

func TestSnapshotDropsIdle(t *testing.T) {
	s := NewSessions()
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	s.Open(Claims{Line: 1})
	now = now.Add(SessionIdle + time.Second)
	if got := s.Snapshot(); len(got) != 0 {
		t.Fatalf("idle session in the snapshot: %v", got)
	}
}

func TestMappedAddressAndRevokeBoundary(t *testing.T) {
	pub, priv := keys(t)
	now := time.Unix(1_800_000_000, 0)
	v := NewVerifier(pub, 1)
	v.now = func() time.Time { return now }
	mapped := netip.MustParseAddr("::ffff:192.0.2.1")
	if _, err := v.Verify(Sign(priv, Claims{Line: 1, LB: 1, IP: mapped, Expires: now.Add(TokenTTL), Nonce: 1}), netip.MustParseAddr("192.0.2.1")); err != nil {
		t.Fatalf("mapped address: %v", err)
	}
	v.Revoke(map[uint64]time.Time{5: now})
	if _, err := v.Verify(Sign(priv, Claims{Line: 5, LB: 1, IP: viewer, Expires: now.Add(TokenTTL), Nonce: 2}), viewer); !errors.Is(err, ErrRevoked) {
		t.Fatalf("issued at the revocation time: %v", err)
	}
	if _, err := v.Verify(Sign(priv, Claims{Line: 5, LB: 1, IP: viewer, Expires: now.Add(TokenTTL + time.Millisecond), Nonce: 3}), viewer); err != nil {
		t.Fatalf("issued just after: %v", err)
	}
}

func TestReconcileDeletedLineClosesAll(t *testing.T) {
	now := time.Unix(5000, 0)
	out := Reconcile([]OpenSession{{Session: "a", Line: 9, Started: now}, {Session: "b", Line: 9, Started: now}}, map[uint64]int{}, now)
	if len(out) != 2 {
		t.Fatalf("closings %v", out)
	}
}
