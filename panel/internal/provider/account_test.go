package provider

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestXCLogin(t *testing.T) {
	base, u, p, ok := xcLogin("http://line.example.com:8080/get.php?username=abc&password=xyz&type=m3u_plus&output=ts")
	if !ok || base != "http://line.example.com:8080" || u != "abc" || p != "xyz" {
		t.Fatalf("got %q %q %q %v", base, u, p, ok)
	}
	if base, _, _, ok := xcLogin("https://x.test/panel/get.php?username=a&password=b"); !ok || base != "https://x.test/panel" {
		t.Fatalf("sub path: %q %v", base, ok)
	}
	for _, raw := range []string{"http://x.test/playlist/u1/p1/m3u_plus", "http://x.test/live/u1/p1/123.ts", "http://x.test/u1/p1/123"} {
		if base, u, p, ok := xcLogin(raw); !ok || base != "http://x.test" || u != "u1" || p != "p1" {
			t.Fatalf("%s: %q %q %q %v", raw, base, u, p, ok)
		}
	}
	// The XUI link as providers hand it out, explicit :443 included.
	if base, u, p, ok := xcLogin("https://restream.example.net:443/playlist/u/p/m3u_plus"); !ok || base != "https://restream.example.net:443" || u != "u" || p != "p" {
		t.Fatalf("xui :443: %q %q %q %v", base, u, p, ok)
	}
	if base, u, p, ok := xcLogin("https://x.test/playlist/a%2Fb/p%20w%3F/m3u_plus?output=ts"); !ok || base != "https://x.test" || u != "a/b" || p != "p w?" {
		t.Fatalf("escaped login: %q %q %q %v", base, u, p, ok)
	}
	if _, _, _, ok := xcLogin("http://cdn.test/list.m3u"); ok {
		t.Fatal("plain M3U taken as Xtream Codes")
	}
}

func TestFlexInt(t *testing.T) {
	var v struct {
		A flexInt `json:"a"`
		B flexInt `json:"b"`
		C flexInt `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"a":"3","b":5,"c":null}`), &v); err != nil || v.A != 3 || v.B != 5 || v.C != 0 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestAccountWarnings(t *testing.T) {
	now := time.Now()
	soon := now.Add(48 * time.Hour)
	a := &Account{Supported: true, Auth: true, Status: "Active", ExpDate: &soon, Active: 2, Max: 2}
	w := accountWarnings(a, &store.Provider{MaxConnections: 1}, now)
	want := map[string]bool{"expires_soon": true, "full": true}
	if len(w) != len(want) {
		t.Fatalf("warnings = %v", w)
	}
	for _, x := range w {
		if !want[x] {
			t.Fatalf("unexpected %q in %v", x, w)
		}
	}
	if w := accountWarnings(&Account{Supported: true}, &store.Provider{}, now); len(w) != 1 || w[0] != "auth_failed" {
		t.Fatalf("auth: %v", w)
	}
}

func TestAccountWarningsTomorrow(t *testing.T) {
	now := time.Now()
	tomorrow := now.Add(5 * time.Hour)
	a := &Account{Supported: true, Auth: true, Status: "Active", ExpDate: &tomorrow, Active: 0, Max: 2}
	if w := accountWarnings(a, &store.Provider{}, now); len(w) != 1 || w[0] != "expires_tomorrow" {
		t.Fatalf("warnings = %v", w)
	}
	past := now.Add(-time.Hour)
	a.ExpDate = &past
	if w := accountWarnings(a, &store.Provider{}, now); len(w) != 1 || w[0] != "expired" {
		t.Fatalf("warnings = %v", w)
	}
}
