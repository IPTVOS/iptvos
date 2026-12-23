package streamlink

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// proxyEngine is a stream server (1) with two proxy servers (2, 3), all of
// the proxies' protocol and connected, without a database.
func proxyEngine(direct bool) *Engine {
	now := time.Now()
	e := &Engine{o: Options{Version: "dev"}, addrRR: map[string]uint64{}}
	e.servers = map[uint32]Server{
		1: {ID: 1, Name: "stream", Role: RoleLB, Status: StatusActive, CertFP: "fp", PlayURL: "https://stream.example.test", ProxyDirect: direct},
		2: {ID: 2, Name: "proxy-a", Role: RoleProxy, Status: StatusActive, PlayURL: "https://a.example.test"},
		3: {ID: 3, Name: "proxy-b", Role: RoleProxy, Status: StatusActive, PlayURL: "https://b.example.test"},
	}
	live := func() *lbLive {
		return &lbLive{connected: true, repAt: now, rep: uplink.Report{Protocol: ProxyProtocol, AgentVersion: "dev"}}
	}
	e.live = map[uint32]*lbLive{1: live(), 2: live(), 3: live()}
	e.proxies = map[uint32][]ServerProxy{1: {{Proxy: 2, Countries: []string{}}, {Proxy: 3, Countries: []string{}}}}
	e.addrs = map[uint32][]PlayAddress{
		2: {{ID: 21, ServerID: 2, URL: "https://a.example.test", Enabled: true, Countries: []string{}, State: AddrOK}},
		3: {{ID: 31, ServerID: 3, URL: "https://b.example.test", Enabled: true, Countries: []string{}, State: AddrOK}},
	}
	return e
}

func base(t *testing.T, e *Engine) (string, bool) {
	t.Helper()
	return e.playBase(context.Background(), 1, viewerInfo{ip: netip.MustParseAddr("198.51.100.1")}, time.Now())
}

// H1: a proxy that failed to reach the stream server is skipped only while
// its report says so: once it reports it reached again, it is used again.
func TestProxyUnusableIsTemporary(t *testing.T) {
	e := proxyEngine(false)
	if b, ok := base(t, e); !ok || b != "https://a.example.test/x/1" {
		t.Fatalf("first proxy: %q %v", b, ok)
	}
	e.live[2].rep.Proxy = &uplink.ProxyReport{Upstreams: []uplink.ProxyUpState{{LB: 1, Failures: proxyUpFailures}}}
	if b, ok := base(t, e); !ok || b != "https://b.example.test/x/1" {
		t.Fatalf("a failing proxy: %q %v", b, ok)
	}
	e.live[2].rep.Proxy = &uplink.ProxyReport{Upstreams: []uplink.ProxyUpState{{LB: 1, Failures: 0}}}
	if b, ok := base(t, e); !ok || b != "https://a.example.test/x/1" {
		t.Fatalf("the proxy reaches it again: %q %v", b, ok)
	}
}

// M3: a proxy without a healthy address of its own is skipped (the next
// one); with none left the viewer goes directly only when allowed; a
// stream server before protocol 23 with proxies gets no viewers they are
// for unless direct viewers are allowed, and says "update needed".
func TestProxyAddressHealthAndDirect(t *testing.T) {
	e := proxyEngine(false)
	e.addrs[2][0].State, e.addrs[2][0].FailedStep = AddrFailed, StepDNS
	if b, ok := base(t, e); !ok || b != "https://b.example.test/x/1" {
		t.Fatalf("the proxy without a healthy address: %q %v", b, ok)
	}
	if e.proxyUsable(2, 1, time.Now()) {
		t.Fatal("a proxy without a healthy address is usable")
	}
	e.addrs[3][0].Enabled = false
	if b, ok := base(t, e); ok {
		t.Fatalf("no proxy left, direct not allowed: %q", b)
	}
	if e.reachable(1, "", time.Now()) {
		t.Fatal("reachable without a proxy and without direct viewers")
	}
	s := e.servers[1]
	s.ProxyDirect = true
	e.servers[1] = s
	if b, ok := base(t, e); !ok || b != "https://stream.example.test" {
		t.Fatalf("direct allowed: %q %v", b, ok)
	}

	// an old stream server
	e = proxyEngine(false)
	e.live[1].rep.Protocol = ProxyProtocol - 1
	if b, ok := base(t, e); ok {
		t.Fatalf("an old stream server got a viewer directly: %q", b)
	}
	got := e.issuesOf(e.servers[1], e.live[1], playSnap{}, time.Now())
	if len(got) != 1 || got[0].Kind != IssueUpdateNeeded || got[0].Reason != ReasonProxyTooOld || got[0].Level != "critical" {
		t.Fatalf("issues: %+v", got)
	}
	s = e.servers[1]
	s.ProxyDirect = true
	e.servers[1] = s
	if b, ok := base(t, e); !ok || b != "https://stream.example.test" {
		t.Fatalf("an old stream server, direct allowed: %q %v", b, ok)
	}
	// a server without proxies is not concerned
	delete(e.proxies, 1)
	if got := e.issuesOf(e.servers[1], e.live[1], playSnap{}, time.Now()); len(got) != 0 {
		t.Fatalf("no proxies: %+v", got)
	}
}

// M4: the fallback is the first enabled general address, not a disabled
// one or a reseller's.
func TestAddressFallbackGeneral(t *testing.T) {
	r := int64(7)
	list := []PlayAddress{
		{ID: 1, URL: "https://reseller.example.test", Enabled: true, ResellerID: &r, Countries: []string{}, State: AddrOK},
		{ID: 2, URL: "https://off.example.test", Enabled: false, Countries: []string{}, State: AddrOK},
		{ID: 3, URL: "https://de.example.test", Enabled: true, Countries: []string{"DE"}, State: AddrOK},
		{ID: 4, URL: "https://general.example.test", Enabled: true, Countries: []string{}, State: AddrFailed},
	}
	a, ok := firstGeneral(list)
	if !ok || a.ID != 4 {
		t.Fatalf("first general: %+v %v", a, ok)
	}
	e := &Engine{addrRR: map[string]uint64{}, servers: map[uint32]Server{1: {ID: 1, Role: RoleLB, PlayURL: a.URL}},
		addrs: map[uint32][]PlayAddress{1: list}}
	if u, ok := e.addressFor(1, viewerInfo{}); ok || u != "https://general.example.test" {
		t.Fatalf("fallback: %q %v", u, ok)
	}
}

// A reseller's domain is a CNAME to Main (owner, 20 Dec 2026): Main's
// enabled general names that are not failing, in order, then the panel's
// own name; Main's public addresses for an A record; never a load
// balancer's or a proxy server's.
func TestMainTargets(t *testing.T) {
	r := int64(7)
	e := &Engine{hub: &uplink.Hub{}, o: Options{PublicURL: "https://Panel.Example.Test", LinkHost: "203.0.113.5:8444"}}
	e.servers = map[uint32]Server{
		1: {ID: 1, Role: RoleMain, Status: StatusActive},
		2: {ID: 2, Role: RoleLB, Status: StatusActive},
	}
	e.live = map[uint32]*lbLive{}
	e.addrs = map[uint32][]PlayAddress{
		1: {
			{URL: "http://tv.example.test", Enabled: true, Countries: []string{}, State: AddrOK},
			{URL: "http://off.example.test", Enabled: false, Countries: []string{}, State: AddrOK},
			{URL: "http://failing.example.test", Enabled: true, Countries: []string{}, State: AddrFailed},
			{URL: "http://res.example.test", Enabled: true, ResellerID: &r, Countries: []string{}, State: AddrOK},
			{URL: "http://de.example.test", Enabled: true, Countries: []string{"DE"}, State: AddrOK},
			{URL: "http://198.51.100.4", Enabled: true, Countries: []string{}, State: AddrOK},
			{URL: "http://new.example.test", Enabled: true, Countries: []string{}, State: AddrPending},
			{URL: "http://panel.example.test", Enabled: true, Countries: []string{}, State: AddrOK},
		},
		2: {{URL: "https://lb.example.test", Enabled: true, Countries: []string{}, State: AddrOK}},
	}
	names, ips := e.MainTargets()
	if strings.Join(names, " ") != "tv.example.test new.example.test panel.example.test" || strings.Join(ips, " ") != "203.0.113.5" {
		t.Fatalf("targets %v, ips %v", names, ips)
	}
	// no Main row yet: the panel's own name and the link host's address
	delete(e.servers, 1)
	if names, ips := e.MainTargets(); strings.Join(names, " ") != "panel.example.test" || strings.Join(ips, " ") != "203.0.113.5" {
		t.Fatalf("without Main: %v %v", names, ips)
	}
}

// L12: a domain's DNS check counts only the public addresses of the
// server's interfaces (not private, loopback, link-local or container
// networks).
func TestServerAddrSetPublicOnly(t *testing.T) {
	e := &Engine{hub: &uplink.Hub{}, addrs: map[uint32][]PlayAddress{}}
	s := Server{ID: 1, Role: RoleLB}
	l := &lbLive{rep: uplink.Report{Host: &uplink.HostLoad{Addrs: []string{
		"10.0.0.5/24", "172.17.0.1/16", "192.168.1.2/24", "127.0.0.1/8", "fe80::1/64", "fd00::5/64", "100.64.1.1/10",
		"203.0.113.9/24", "2001:db8::9/64"}}}}
	got := e.serverAddrSet(s, l)
	for _, want := range []string{"203.0.113.9", "2001:db8::9"} {
		if !got[netip.MustParseAddr(want)] {
			t.Errorf("%s missing", want)
		}
	}
	if len(got) != 2 {
		t.Fatalf("set: %v", got)
	}
}
