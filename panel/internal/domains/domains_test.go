package domains

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestPanelAllowed(t *testing.T) {
	none := []store.Domain{{Host: "shop.example.com", Roles: []string{"shop"}, Enabled: true}}
	if !PanelAllowed(none, "anything.example.net", "") {
		t.Fatal("without panel domains the panels answer everywhere")
	}
	list := append(none,
		store.Domain{Host: "cms.example.com", Roles: []string{"panel"}, Enabled: true},
		store.Domain{Host: "old.example.com", Roles: []string{"panel"}, Enabled: false})
	for host, want := range map[string]bool{
		"cms.example.com":     true,
		"CMS.example.com:443": true,
		"old.example.com":     false, // disabled
		"other.example.com":   false,
		"panel.example.org":   true, // PUBLIC_URL host
		"203.0.113.7":         true, // bare IP: never locked out
		"localhost:8080":      true,
		"shop.example.com":    false,
	} {
		if got := PanelAllowed(list, host, "panel.example.org"); got != want {
			t.Errorf("%s: %v, want %v", host, got, want)
		}
	}
	if !ValidHost("tv1.example.net") || ValidHost("https://x.com") || ValidHost("x") || ValidHost("Tv.example.com") {
		t.Fatal("ValidHost")
	}
}
