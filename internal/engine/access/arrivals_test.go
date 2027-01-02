package access

import (
	"crypto/ed25519"
	"net/netip"
	"testing"
	"time"
)

// Every token shown to the LB it is for is an arrival, also one it refuses;
// one for another LB is none. It stays in the reports for some seconds.
func TestArrivals(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	v := NewVerifier(pub, 3)
	v.now = func() time.Time { return now }
	ip, other := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	sign := func(lb uint32, nonce uint64) string {
		return Sign(key, Claims{Line: 1, Channel: 2, LB: lb, IP: ip, Expires: now.Add(TokenTTL - 300*time.Millisecond), Nonce: nonce})
	}
	if _, err := v.Verify(sign(3, 1), ip); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(sign(3, 2), other); err != ErrWrongIP {
		t.Fatalf("another address: %v", err)
	}
	if _, err := v.Verify(sign(4, 3), ip); err != ErrWrongLB {
		t.Fatalf("another LB: %v", err)
	}
	if _, err := v.Verify("nonsense", ip); err == nil {
		t.Fatal("nonsense accepted")
	}
	got := map[uint64]time.Duration{}
	for _, a := range v.Arrivals() {
		got[a.Nonce] = a.After
	}
	if len(got) != 2 || got[1].Milliseconds() != 300 || got[2].Milliseconds() != 300 {
		t.Fatalf("arrivals: %v", got)
	}
	// a new agent takes over: what may be in no report yet is reported again
	next := NewVerifier(pub, 3)
	next.now = v.now
	next.Import(v.Export())
	if list := next.Arrivals(); len(list) != 1 || list[0] != (Arrival{Nonce: 1}) {
		t.Fatalf("after a handover: %v", list)
	}
	now = now.Add(arrivalKeep + time.Second)
	if list := v.Arrivals(); len(list) != 0 || len(v.arrived) != 0 {
		t.Fatalf("kept: %v", list)
	}
}

// What a channel start costs here beside the check of its token: one entry
// in a map (100 starts a second for the time it is kept).
func BenchmarkNoteArrival(b *testing.B) {
	v := NewVerifier(nil, 3)
	now := time.Now()
	b.ReportAllocs()
	for i := range b.N {
		if i%2000 == 0 {
			clear(v.arrived)
		}
		v.noteArrival(Claims{Nonce: uint64(i), Expires: now.Add(TokenTTL)}, now)
	}
}
