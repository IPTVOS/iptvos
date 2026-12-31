package secure

import (
	"strings"
	"testing"
)

func TestPlayToken(t *testing.T) {
	b, err := NewPlayBox("0123456789abcdef-secret")
	if err != nil {
		t.Fatal(err)
	}
	in := PlayToken{Kind: PlayMovie, LineID: 12345, ID: 2_000_001_234, PassFP: PasswordFingerprint("$2a$10$hash")}
	tok := b.Seal(in)
	if strings.ContainsAny(tok, "+/=") || len(tok) > 70 {
		t.Fatalf("not short and URL-safe: %q (%d)", tok, len(tok))
	}
	if b.Seal(in) != tok {
		t.Fatal("the same content must give the same token: players tell channels apart by the address")
	}
	next := in
	next.ID++
	if other := b.Seal(next); other[:16] == tok[:16] { // the nonce
		t.Fatal("another content must have another nonce")
	}
	out, err := b.Open(tok)
	if err != nil || out != in {
		t.Fatalf("round trip: %+v %v", out, err)
	}
	// Tampering, a foreign key and garbage are refused.
	flip := []byte(tok)
	flip[len(flip)/2] ^= 1
	if _, err := b.Open(string(flip)); err == nil {
		t.Fatal("tampered token accepted")
	}
	other, _ := NewPlayBox("another-secret-key-1234")
	if _, err := other.Open(tok); err == nil {
		t.Fatal("token of another panel accepted")
	}
	for _, g := range []string{"", "abc", "!!!!", strings.Repeat("A", 60)} {
		if _, err := b.Open(g); err == nil {
			t.Fatalf("garbage %q accepted", g)
		}
	}
	if PasswordFingerprint("a") == PasswordFingerprint("b") {
		t.Fatal("fingerprint does not change with the password")
	}
}

// A server with only the derived key opens the links the panel sealed.
func TestPlayKeyOnly(t *testing.T) {
	const secret = "0123456789abcdef-secret"
	full, err := NewPlayBox(secret)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := PlayKey(secret)
	edge, err := NewPlayBoxKey(key)
	if err != nil {
		t.Fatal(err)
	}
	in := PlayToken{Kind: PlayLive, LineID: 7, ID: 42, PassFP: 99}
	got, err := edge.Open(full.Seal(in))
	if err != nil || got != in {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := NewPlayBoxKey(key[:16]); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestPlayTokenCatchup(t *testing.T) {
	b, err := NewPlayBox("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	in := PlayToken{Kind: PlayCatchup, LineID: 9, ID: 77, PassFP: 5, Start: 1_800_000_000, Minutes: 90}
	out, err := b.Open(b.Seal(in))
	if err != nil || out != in {
		t.Fatalf("round trip: %+v %v", out, err)
	}
	// a range of no minutes (or more than a day) does not open
	for _, m := range []int{0, 24*60 + 1} {
		if _, err := b.Open(b.Seal(PlayToken{Kind: PlayCatchup, LineID: 9, ID: 77, Start: 1_800_000_000, Minutes: m})); err == nil {
			t.Fatalf("%d minutes opened", m)
		}
	}
	// the other kinds carry no range
	live, _ := b.Open(b.Seal(PlayToken{Kind: PlayLive, LineID: 9, ID: 77, Start: 5, Minutes: 5}))
	if live.Start != 0 || live.Minutes != 0 {
		t.Fatalf("live token with a range: %+v", live)
	}
}

// A link handed out with the protection on names when and to whom.
func TestPlayTokenBound(t *testing.T) {
	b, err := NewPlayBox("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"192.0.2.7", "2001:db8:1:2:aaaa::1", ""} {
		in := PlayToken{Kind: PlaySeries, LineID: 9, ID: 1_000_000_077, PassFP: 5, Issued: 1_800_000_000, Addr: AddrKey(ip)}
		out, err := b.Open(b.Seal(in))
		if err != nil || out != in {
			t.Fatalf("%q: %+v %v", ip, out, err)
		}
	}
	if AddrKey("2001:db8:1:2::1") != AddrKey("2001:db8:1:2:ffff::9") || AddrKey("2001:db8:1:2::1") == AddrKey("2001:db8:1:3::1") {
		t.Fatal("an IPv6 address counts as its /64")
	}
	if AddrKey("::ffff:192.0.2.7") != "192.0.2.7" || AddrKey("x") != "" {
		t.Fatal("address forms")
	}
}
