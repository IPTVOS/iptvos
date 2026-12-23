package streamlink

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

// TestMoveTarget (#147): a claim names the server the owner entered at
// Prepare – the same host, or a name and an address of which one resolves
// to the other. Internal addresses count only when the owner entered
// exactly that one.
func TestMoveTarget(t *testing.T) {
	dns := map[string][]netip.Addr{
		"new.example.com":    {netip.MustParseAddr("203.0.113.5")},
		"other.example.com":  {netip.MustParseAddr("198.51.100.9")},
		"inside.example.com": {netip.MustParseAddr("10.0.0.5")},
		"local.example.com":  {netip.MustParseAddr("127.0.0.1")},
	}
	was := lookupHost
	lookupHost = func(_ context.Context, h string) ([]netip.Addr, error) {
		if a, ok := dns[h]; ok {
			return a, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { lookupHost = was })
	ctx := context.Background()
	for _, c := range []struct {
		prepared, url string
		ok            bool
	}{
		{"203.0.113.5", "https://203.0.113.5:8444", true},
		{"203.0.113.5", "https://new.example.com:8444", true}, // its name
		{"new.example.com", "https://203.0.113.5:8444", true}, // its address
		{"new.example.com", "https://NEW.example.com:9444", true},
		{"203.0.113.5", "https://198.51.100.9:8444", false},      // another server
		{"203.0.113.5", "https://other.example.com:8444", false}, // a name of another
		{"new.example.com", "https://other.example.com:8444", false},
		{"203.0.113.5", "https://127.0.0.1:8444", false},       // this machine
		{"203.0.113.5", "https://0.0.0.0:8444", false},         // "any"
		{"203.0.113.5", "https://169.254.169.254:8444", false}, // link-local (cloud metadata)
		{"203.0.113.5", "https://10.0.0.5:8444", false},        // private
		{"203.0.113.5", "https://[fe80::1]:8444", false},
		{"203.0.113.5", "https://local.example.com:8444", false},  // a name for loopback
		{"203.0.113.5", "https://inside.example.com:8444", false}, // a name for a private address
		{"203.0.113.5", "https://unknown.example.com:8444", false},
		{"new.example.com", "https://unknown.example.com:8444", false},
		// a private address on purpose (a move inside one network): exactly that one
		{"10.0.0.5", "https://10.0.0.5:8444", true},
		{"10.0.0.5", "https://10.0.0.6:8444", false},
		{"10.0.0.5", "https://inside.example.com:8444", false},
		{"10.0.0.5", "https://203.0.113.5:8444", false},
	} {
		err := moveTarget(ctx, c.prepared, c.url)
		if (err == nil) != c.ok {
			t.Errorf("entered %s, claim %s: %v", c.prepared, c.url, err)
		}
		if err != nil && !errors.Is(err, ErrMoveTarget) {
			t.Errorf("entered %s, claim %s: %v is not ErrMoveTarget", c.prepared, c.url, err)
		}
	}
}

// TestMovedHere: the old Main's 409 counts as this claim's answer only for
// this move and this Main's link address.
func TestMovedHere(t *testing.T) {
	e := &Engine{mainURL: "https://203.0.113.5:8444"}
	var res MoveResult
	if !e.movedHere("m1", []byte(`{"error":"moved","id":"m1","new_url":"https://203.0.113.5:8444","told":2,"servers":3}`), &res) || res.Told != 2 || res.Servers != 3 {
		t.Fatalf("our own move: %+v", res)
	}
	for _, raw := range []string{
		`{"id":"m2","new_url":"https://203.0.113.5:8444"}`,  // another move
		`{"id":"m1","new_url":"https://198.51.100.9:8444"}`, // moved elsewhere
		`{"id":"m1","new_url":""}`,
		`this panel has moved`,
	} {
		if e.movedHere("m1", []byte(raw), &MoveResult{}) {
			t.Errorf("taken as ours: %s", raw)
		}
	}
}
