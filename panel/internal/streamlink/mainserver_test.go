package streamlink

import (
	"net/netip"
	"reflect"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// TestMainDefaults: Main's play address is the panel's only once its agent
// reports the proxy listener and while no CDN is in front; its relay address
// is the link host on MainRelayPort; set addresses and load balancers stay.
func TestMainDefaults(t *testing.T) {
	e := &Engine{o: Options{PublicURL: "https://panel.example.test/admin", LinkHost: "panel.example.test:8444"}, live: map[uint32]*lbLive{}}
	main := Server{ID: 1, Role: RoleMain, Status: StatusActive}
	if s := e.withDefaults(main); s.PlayURL != "" || s.RelayAddr != "panel.example.test:8445" {
		t.Fatalf("before the agent reports: %+v", s)
	}
	e.live[1] = &lbLive{rep: uplink.Report{Proxied: true}}
	if s := e.withDefaults(main); s.PlayURL != "https://panel.example.test" {
		t.Fatalf("proxied: %+v", s)
	}
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")})
	t.Cleanup(func() { clientip.SetEdgeNetworks(nil) })
	if s := e.withDefaults(main); s.PlayURL != "" {
		t.Fatalf("behind a CDN: %+v", s)
	}
	clientip.SetEdgeNetworks(nil)
	set := main
	set.PlayURL, set.RelayAddr = "https://play.example.test", "203.0.113.5:9000"
	if s := e.withDefaults(set); !reflect.DeepEqual(s, set) {
		t.Fatalf("set addresses changed: %+v", s)
	}
	e.o.PublicURL = ""
	if s := e.withDefaults(main); s.PlayURL != "http://panel.example.test" {
		t.Fatalf("without PUBLIC_URL: %+v", s)
	}
	lb := Server{ID: 2, Role: RoleLB, Status: StatusActive}
	e.live[2] = &lbLive{rep: uplink.Report{Proxied: true}}
	if s := e.withDefaults(lb); !reflect.DeepEqual(s, lb) {
		t.Fatalf("a load balancer changed: %+v", s)
	}
	if !playHostIn("https://Play.Example.Test:8443", []string{"play.example.test"}) || playHostIn("https://panel.example.test", []string{"play.example.test"}) {
		t.Fatal("playHostIn")
	}
}
