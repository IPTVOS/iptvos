package access

import (
	"crypto/ed25519"
	"encoding/json"
	"net/netip"
	"testing"
	"time"
)

func TestHandoverState(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	ip := netip.MustParseAddr("192.0.2.7")
	v1 := NewVerifier(pub, 3)
	tok := Sign(key, Claims{Line: 9, Channel: 1, LB: 3, IP: ip, Expires: time.Now().Add(TokenTTL).Truncate(time.Millisecond), Nonce: 77})
	if _, err := v1.Verify(tok, ip); err != nil {
		t.Fatal(err)
	}
	v1.Revoke(map[uint64]time.Time{5: time.Now()})
	b, _ := json.Marshal(v1.Export())
	var vs VerifierState
	if err := json.Unmarshal(b, &vs); err != nil {
		t.Fatal(err)
	}
	v2 := NewVerifier(pub, 3)
	v2.Import(vs)
	if _, err := v2.Verify(tok, ip); err != ErrReplayed {
		t.Fatalf("used token in the new process: %v", err)
	}
	tok5 := Sign(key, Claims{Line: 5, Channel: 1, LB: 3, IP: ip, Expires: time.Now().Add(TokenTTL - time.Second).Truncate(time.Millisecond), Nonce: 78})
	if _, err := v2.Verify(tok5, ip); err != ErrRevoked {
		t.Fatalf("revoked line in the new process: %v", err)
	}

	ss := NewSessions()
	s1 := ss.Open(Claims{Line: 9, Channel: 1, IP: ip})
	ss2 := NewSessions()
	ss2.Restore(ss.Snapshot())
	if _, ok := ss2.Touch(s1.ID, 1, ip); !ok {
		t.Fatal("session lost")
	}

}
