package streamlink

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/geoip"
	"github.com/IPTVOS/iptvos/panel/internal/geoip/geoiptest"
)

// pickRig is an engine with two servers that carry channel 1 (no database).
func pickRig(t *testing.T) *Engine {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e := &Engine{log: slog.New(slog.NewTextHandler(io.Discard, nil)), keys: &Keys{Token: key},
		live: map[uint32]*lbLive{}, servers: map[uint32]Server{}, orders: map[string][]uint32{"c1": {1, 2}},
		dists: map[string]seed.Distribution{"c1": seed.StrictRR}, cursors: map[uint64]*seed.Cursor{}, chanInfo: map[string]liveChannel{}}
	for _, id := range []uint32{1, 2} {
		e.servers[id] = Server{ID: id, Status: StatusActive, PlayURL: "http://lb.example"}
		e.live[id] = &lbLive{connected: true, repAt: now, carry: map[string]bool{"c1": true},
			rep: uplink.Report{Protocol: uplink.ProtocolVersion, Host: &uplink.HostLoad{}}}
	}
	return e
}

// picks issues n viewer tokens of channel 1 and counts them per server.
func picks(t *testing.T, e *Engine, n int) map[uint32]int {
	t.Helper()
	got := map[uint32]int{}
	for i := 0; i < n; i++ {
		lb, tok, _, over, err := e.issue(int64(100+i), 0, "192.0.2.10", 1, 0, time.Now())
		if errors.Is(err, ErrNoServer) {
			got[0]++
			continue
		}
		if err != nil || over || tok == "" {
			t.Fatalf("issue: %d %q %v %v", lb, tok, over, err)
		}
		got[lb]++
	}
	return got
}

// TestPickDrainAndLimits (#145): a drained server, a full one (viewers)
// and one at its bandwidth limit take no new viewers; the others do.
func TestPickDrainAndLimits(t *testing.T) {
	e := pickRig(t)
	if got := picks(t, e, 4); got[1] != 2 || got[2] != 2 {
		t.Fatalf("both servers: %v", got)
	}

	s := e.servers[1]
	s.Drain = true
	e.servers[1] = s
	if got := picks(t, e, 3); got[2] != 3 {
		t.Fatalf("server 1 drains: %v", got)
	}
	s.Drain = false
	e.servers[1] = s

	// server 2 sends 600 Mbit/s of its 500 limit: only server 1
	s2 := e.servers[2]
	s2.MaxMbps = 500
	e.servers[2] = s2
	e.live[2].rep.Host.NetOutBps = 600_000_000
	e.tokens = nil
	if got := picks(t, e, 3); got[1] != 3 {
		t.Fatalf("server 2 at its bandwidth limit: %v", got)
	}
	// under the limit again (the agent's own rate counts too)
	e.live[2].rep.Host.NetOutBps = 100_000_000
	e.live[2].rep.OutBps = 90_000_000
	e.tokens = nil
	if got := picks(t, e, 2); got[1] != 1 || got[2] != 1 {
		t.Fatalf("server 2 under its limit: %v", got)
	}

	// server 1 drains, server 2 is full (max viewers): nobody takes the viewer
	s.Drain = true
	e.servers[1] = s
	s2.Capacity = 3
	e.servers[2] = s2
	e.live[2].rep.Viewers = 3
	e.tokens = nil
	if got := picks(t, e, 1); got[0] != 1 {
		t.Fatalf("no server can take a viewer: %v", got)
	}
}

func TestOverBandwidth(t *testing.T) {
	for _, c := range []struct {
		max       int
		out, host int64
		host17    bool
		want      bool
	}{
		{0, 9e9, 9e9, true, false},         // no limit
		{100, 99_999_999, 0, false, false}, // an older agent: its viewers' data
		{100, 100_000_000, 0, false, true},
		{100, 10, 100_000_001, true, true}, // the network counts relays too
		{100, 10, 50_000_000, true, false},
	} {
		rep := uplink.Report{OutBps: c.out}
		if c.host17 {
			rep.Host = &uplink.HostLoad{NetOutBps: c.host}
		}
		if got := overBandwidth(Server{MaxMbps: c.max}, rep); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// TestNICSpeed (#189): the operator's speed wins over the detected one;
// a virtual card's or an ignored one is unknown; a card 95 % busy is
// measured on the card's own interface and only warns: it still takes
// new viewers (owner, 20 Dec 2026).
func TestNICSpeed(t *testing.T) {
	detected := uplink.Report{Host: &uplink.HostLoad{NICMbps: 10_000}}
	virtual := uplink.Report{Host: &uplink.HostLoad{NICMbps: 10_000, NICVirtual: true}}
	for _, c := range []struct {
		typed int
		rep   uplink.Report
		want  int
		src   string
	}{
		{0, uplink.Report{}, 0, ""},                         // an older agent, nothing typed
		{0, uplink.Report{Host: &uplink.HostLoad{}}, 0, ""}, // a card that names no speed
		{0, detected, 10_000, NICDetected},
		{1000, detected, 1000, NICManual},
		{1000, uplink.Report{}, 1000, NICManual},
		{0, virtual, 0, NICVirtual},          // M6: a VM's card says nothing about the uplink
		{2000, virtual, 2000, NICManual},     // … the operator's value counts
		{NICIgnore, detected, 0, NICIgnored}, // "unknown – don't limit"
		{NICIgnore, uplink.Report{}, 0, ""},
	} {
		if n, src := nicSpeed(Server{NICMbps: c.typed}, c.rep); n != c.want || src != c.src {
			t.Errorf("typed %d, %+v: %d %q, want %d %q", c.typed, c.rep.Host, n, src, c.want, c.src)
		}
	}
	for _, c := range []struct {
		name  string
		typed int
		host  uplink.HostLoad
		want  bool
	}{
		{"96 % of the detected 10 Gbit/s", 0, uplink.HostLoad{NICIf: "eth0", NICOutBps: 9_600_000_000, NICMbps: 10_000}, true},
		{"94 %", 0, uplink.HostLoad{NICIf: "eth0", NICOutBps: 9_400_000_000, NICMbps: 10_000}, false},
		{"reading counts too", 0, uplink.HostLoad{NICIf: "eth0", NICInBps: 9_500_000_000, NICMbps: 10_000}, true},
		{"the typed 1 Gbit/s wins", 1000, uplink.HostLoad{NICIf: "eth0", NICOutBps: 960_000_000, NICMbps: 10_000}, true},
		{"unknown speed: no limit", 0, uplink.HostLoad{NICIf: "eth0", NICOutBps: 9e12}, false},
		// H1: a bond of two 1 Gbit/s cards sending 1.2 Gbit/s; every
		// interface summed says 2.4 Gbit/s (the bond and its members)
		{"bond: its own bytes, not the sum", 0, uplink.HostLoad{NICIf: "bond0", NICOutBps: 1_200_000_000, NetOutBps: 2_400_000_000, NICMbps: 2000}, false},
		{"bridge: its port's bytes", 0, uplink.HostLoad{NICIf: "enp1s0", NICOutBps: 800_000_000, NetOutBps: 1_600_000_000, NICMbps: 1000}, false},
		{"VLAN: its card's bytes", 0, uplink.HostLoad{NICIf: "eth0", NICOutBps: 900_000_000, NetOutBps: 1_800_000_000, NICMbps: 1000}, false},
		{"VLAN card full", 0, uplink.HostLoad{NICIf: "eth0", NICOutBps: 960_000_000, NetOutBps: 1_920_000_000, NICMbps: 1000}, true},
		// no card interface named (an agent before it): no card gate
		{"no card interface", 1000, uplink.HostLoad{NetOutBps: 2_000_000_000}, false},
		// M6: a virtual card does not limit unless typed
		{"virtual card", 0, uplink.HostLoad{NICIf: "ens18", NICOutBps: 9_900_000_000, NICMbps: 10_000, NICVirtual: true}, false},
		{"virtual card, typed", 1000, uplink.HostLoad{NICIf: "ens18", NICOutBps: 990_000_000, NICMbps: 10_000, NICVirtual: true}, true},
		{"ignored", NICIgnore, uplink.HostLoad{NICIf: "eth0", NICOutBps: 9_900_000_000, NICMbps: 10_000}, false},
	} {
		h := c.host
		rep := uplink.Report{Host: &h}
		pct, ok := nicBusyPct(Server{NICMbps: c.typed}, rep)
		if got := ok && pct >= nicFullPct; got != c.want {
			t.Errorf("%s: %v (%.1f %%)", c.name, got, pct)
		}
		if overBandwidth(Server{NICMbps: c.typed}, rep) {
			t.Errorf("%s: a busy card refuses viewers", c.name)
		}
		if is := reportIssues(Server{NICMbps: c.typed}, rep, nil); (len(is) == 1 && is[0].Kind == IssueNICBusy && is[0].Level == "warning" && !is[0].Alarm) != c.want {
			t.Errorf("%s: issues %+v", c.name, is)
		}
	}
	// max_mbps counts the card's own bytes too
	h := uplink.HostLoad{NICIf: "bond0", NICOutBps: 600_000_000, NetOutBps: 1_200_000_000}
	if overBandwidth(Server{MaxMbps: 1000}, uplink.Report{Host: &h}) {
		t.Error("max_mbps: the sum counted")
	}
}

// TestServerIPs: the control stream's address first, the interfaces'
// next; public before private, each once, loopback and link-local left
// out; countries from a GeoIP database for the public ones.
func TestServerIPs(t *testing.T) {
	dir := t.TempDir()
	if err := geoiptest.WriteCountry(geoip.CountryFile(dir), map[string]string{"192.0.2.0/24": "DE", "198.51.100.0/24": "NL"}); err != nil {
		t.Fatal(err)
	}
	g := geoip.New(dir, nil)
	g.Load()
	got := serverIPs("198.51.100.20", []string{"10.0.0.5", "192.0.2.10", "198.51.100.20", "fe80::1", "127.0.0.1", "100.64.1.2", "2001:db8::1"},
		"192.0.2.10", g.Country)
	want := []ServerIP{{IP: "198.51.100.20", Country: "NL"}, {IP: "192.0.2.10", Country: "DE"}, {IP: "2001:db8::1"},
		{IP: "10.0.0.5", Private: true}, {IP: "100.64.1.2", Private: true}}
	if len(got) != len(want) {
		t.Fatalf("%+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	// no GeoIP database, nothing known: an older agent away
	if got := serverIPs("", nil, "lb1.example.com", nil); len(got) != 0 {
		t.Errorf("no addresses: %+v", got)
	}
	if got := serverIPs("", nil, "192.0.2.10", nil); len(got) != 1 || got[0].IP != "192.0.2.10" || got[0].Country != "" {
		t.Errorf("SSH host only: %+v", got)
	}
}

func TestHostKeyFP(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if got := hostKeyFP(string(ssh.MarshalAuthorizedKey(pk))); got != ssh.FingerprintSHA256(pk) {
		t.Errorf("fingerprint %q", got)
	}
	if hostKeyFP("") != "" || hostKeyFP("not a key") != "" {
		t.Error("a fingerprint of nothing")
	}
}

// TestLoadSample: the reports' load is averaged per server and minute; a
// minute is handed out once the next one begins; an older agent (no
// HostLoad) and a server away are left out.
func TestLoadSample(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 5, 0, time.UTC)
	e := &Engine{live: map[uint32]*lbLive{}}
	host := func(cpu float64, used uint64, out int64) *uplink.HostLoad {
		return &uplink.HostLoad{CPUPct: cpu, MemUsed: used, MemTotal: 1000, NetInBps: out / 10, NetOutBps: out,
			Disks: []uplink.HostDisk{{Mount: "/", Total: 100, Used: 20}, {Mount: "/srv", Total: 1000, Used: 500}}}
	}
	e.live[1] = &lbLive{connected: true, repAt: t0, rep: uplink.Report{Viewers: 4, Host: host(20, 250, 1000)}}
	e.live[2] = &lbLive{connected: true, repAt: t0, rep: uplink.Report{Viewers: 9}}                                           // protocol 16
	e.live[3] = &lbLive{connected: false, repAt: t0, rep: uplink.Report{Host: host(50, 500, 5)}}                              // away
	e.live[4] = &lbLive{connected: true, repAt: t0, rep: uplink.Report{Host: &uplink.HostLoad{MemTotal: 1000, MemUsed: 100}}} // its first report
	if rows := e.loadSample(t0); len(rows) != 0 {
		t.Fatalf("a minute too early: %+v", rows)
	}
	e.live[1].rep = uplink.Report{Viewers: 6, Host: host(40, 750, 3000)}
	e.live[1].repAt = t0.Add(30 * time.Second)
	e.live[4].repAt = t0.Add(30 * time.Second)
	if rows := e.loadSample(t0.Add(30 * time.Second)); len(rows) != 0 {
		t.Fatalf("still the same minute: %+v", rows)
	}
	e.live[1].repAt = t0.Add(60 * time.Second)
	e.live[4].repAt = t0.Add(60 * time.Second)
	rows := e.loadSample(t0.Add(60 * time.Second))
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	byID := map[uint32]LoadPoint{}
	for _, r := range rows {
		byID[r.id] = r.p
	}
	p := byID[1]
	if !p.T.Equal(t0.Truncate(time.Minute)) || *p.CPU != 30 || *p.Mem != 50 || *p.Disk != 50 || *p.NetOut != 2000 || *p.NetIn != 200 || p.Viewers != 6 {
		t.Errorf("server 1: %+v cpu %v mem %v disk %v out %v", p, *p.CPU, *p.Mem, *p.Disk, *p.NetOut)
	}
	if q := byID[4]; q.CPU != nil || q.NetOut != nil || q.Disk != nil || q.Mem == nil || *q.Mem != 10 {
		t.Errorf("server 4 (no rates yet, no disks): %+v", q)
	}
	// the next minute starts afresh
	e.live[1].repAt = t0.Add(120 * time.Second)
	rows = e.loadSample(t0.Add(120 * time.Second))
	if len(rows) != 2 || rows[0].p.T.Sub(t0.Truncate(time.Minute)) != time.Minute {
		t.Errorf("second minute: %+v", rows)
	}
}

// A busy processor becomes a hint after ten minutes above the limit, stays
// while it swings a little below it, and ends with the load; a short peak
// and a server that was away in between are none.
func TestBusyHints(t *testing.T) {
	t0 := time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC)
	var m loadMeter
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	minute := func(min int, cpu, mem float64) { m.note([]loadRow{{1, LoadPoint{T: at(min), CPU: &cpu, Mem: &mem}}}) }
	kinds := func(min int) string {
		var out []string
		for _, i := range m.issues(1, at(min)) {
			out = append(out, i.Kind+" "+i.Args["value"]+" "+i.Since.Format("15:04"))
			if i.Level != "warning" || i.Alarm {
				t.Errorf("%+v", i)
			}
		}
		return strings.Join(out, ",")
	}
	for i := range 9 {
		minute(i, 95, 50)
	}
	if got := kinds(9); got != "" {
		t.Errorf("after nine minutes: %q", got)
	}
	minute(9, 85, 93) // a little less is no end
	if got := kinds(10); got != "cpu_busy 85 20:00" {
		t.Errorf("after ten minutes: %q", got)
	}
	minute(10, 60, 93)
	if got := kinds(19); got != "mem_busy 93 20:09" {
		t.Errorf("the processor is free again: %q", got)
	}
	m.note(nil) // away for a minute
	if got := kinds(20); got != "" {
		t.Errorf("after it was away: %q", got)
	}
}
