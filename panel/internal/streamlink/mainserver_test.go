package streamlink

import (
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
	clientip.SetEdgeMode(true)
	t.Cleanup(func() { clientip.SetEdgeMode(false) })
	if s := e.withDefaults(main); s.PlayURL != "" {
		t.Fatalf("behind a CDN: %+v", s)
	}
	// the panel's own lookup found the name not proxied: it stays Main's
	// address for viewers, mode on or off (switching the mode on takes no
	// working address away)
	clientip.SetEdgeHosts([]string{"other.example.test"}, []string{"panel.example.test"})
	t.Cleanup(func() { clientip.SetEdgeHosts(nil, nil) })
	for _, mode := range []bool{true, false} {
		clientip.SetEdgeMode(mode)
		if s := e.withDefaults(main); s.PlayURL != "https://panel.example.test" {
			t.Fatalf("the name found not proxied, mode %v: %+v", mode, s)
		}
	}
	// found proxied: no default, mode on or off, whatever the port
	clientip.SetEdgeHosts([]string{"panel.example.test"}, nil)
	for _, mode := range []bool{true, false} {
		clientip.SetEdgeMode(mode)
		if s := e.withDefaults(main); s.PlayURL != "" {
			t.Fatalf("the panel's name proxied, mode %v: %+v", mode, s)
		}
	}
	e.o.PublicURL = ""
	if s := e.withDefaults(main); s.PlayURL != "" {
		t.Fatalf("the link host proxied, mode off: %+v", s)
	}
	e.o.PublicURL = "https://panel.example.test/admin"
	clientip.SetEdgeHosts(nil, nil)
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
