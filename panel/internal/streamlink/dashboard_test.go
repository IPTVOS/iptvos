package streamlink

import (
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func dashFixture(now time.Time) dashInput {
	srv := func(id uint32, name string) Server {
		return Server{ID: id, Name: name, Role: RoleLB, Status: StatusActive, CertFP: "fp"}
	}
	rep := func(viewers int, in, out int64, states ...uplink.ChannelState) uplink.Report {
		return uplink.Report{AgentVersion: "2.0.0", Protocol: uplink.ProtocolVersion, Viewers: viewers, ChannelStates: states, InBps: in, OutBps: out}
	}
	on := func(ch uint64, n int) (list []uplink.ReportSession) { // n viewers of channel ch
		for i := range n {
			list = append(list, uplink.ReportSession{Session: string(rune('a' + i)), Line: 1, Channel: ch})
		}
		return append(list, uplink.ReportSession{Session: "left", Line: 1, Channel: ch, Idle: true}, uplink.ReportSession{Session: "staff", Line: PreviewLine, Channel: ch})
	}
	na := now.Add(25 * 24 * time.Hour)
	in := dashInput{now: now, panelVersion: "2.0.0",
		cert: CertStatus{Domains: []string{"play.example.com"}, State: "ok", NotAfter: &na},
		servers: []dashLive{
			{s: srv(1, "lb1"), connected: true, repAt: now.Add(-2 * time.Second), rep: rep(5, 8_000_000, 40_000_000,
				uplink.ChannelState{ID: "c1", State: uplink.ChannelRunning, Viewers: 4},
				uplink.ChannelState{ID: "c2", State: uplink.ChannelDown, Reason: uplink.ReasonSourceFailed},
				uplink.ChannelState{ID: "c3", State: uplink.ChannelDown, Reason: uplink.ReasonBreakerOpen})},
			{s: srv(2, "lb2"), connected: true, repAt: now.Add(-time.Second), rep: rep(2, 4_000_000, 10_000_000,
				uplink.ChannelState{ID: "c1", State: uplink.ChannelRunning, Viewers: 2},
				uplink.ChannelState{ID: "c2", State: uplink.ChannelStarting},
				uplink.ChannelState{ID: "c3", State: uplink.ChannelDown, Reason: uplink.ReasonBreakerOpen},
				uplink.ChannelState{ID: "c4", State: uplink.ChannelDown, Reason: uplink.ReasonBreakerOpen})},
			// an old agent: counted as up, no rates, behind
			{s: srv(3, "old"), connected: true, repAt: now.Add(-time.Second), rep: uplink.Report{AgentVersion: "1.9.0", Protocol: 5, Viewers: 1,
				Record: &uplink.RecordReport{Disk: "prune", UsedPct: 93}}},
			// away: its report is stale
			{s: srv(4, "far"), connected: true, repAt: now.Add(-time.Minute), rep: rep(9, 1, 1)},
			{s: Server{ID: 5, Name: "new", Role: RoleLB, Status: StatusPending}},
		},
		channels: []dashChannel{
			{key: "c1", id: 1, name: "One", servable: true},
			{key: "c2", id: 2, name: "Two", servable: true},
			{key: "c3", id: 3, name: "Three", servable: true},
			{key: "c4", id: 4, name: "Four", servable: true},
			{key: "c5", id: 5, name: "Five", servable: true},
			{key: "c6", id: 6, name: "Six", servable: false},
			{key: "c7", id: 7, name: "Seven", servable: true, always: true},
		},
	}
	in.servers[0].rep.Sessions, in.servers[1].rep.Sessions = on(1, 3), on(1, 2) // server 2 pulls c1 from server 1 (its fourth)
	return in
}

func TestChannelStates(t *testing.T) {
	now := time.Now()
	got := map[int64]ChannelView{}
	for _, c := range channelStates(dashFixture(now)) {
		got[c.ID] = c
	}
	want := map[int64][2]string{
		1: {uplink.ChannelRunning, ""},
		2: {uplink.ChannelStarting, ""},                   // starting on one server beats down on another
		3: {uplink.ChannelDown, uplink.ReasonBreakerOpen}, // down everywhere, breakers open
		4: {uplink.ChannelDown, uplink.ReasonBreakerOpen},
		5: {ChannelIdle, ""},                      // nobody watches
		6: {uplink.ChannelDown, ReasonNoServer},   // no server can take it
		7: {uplink.ChannelDown, ReasonNotRunning}, // it has catch-up and runs nowhere
	}
	for id, w := range want {
		if c := got[id]; c.State != w[0] || c.Reason != w[1] {
			t.Errorf("channel %d: %s/%s, want %s/%s", id, c.State, c.Reason, w[0], w[1])
		}
	}
	if got[1].Viewers != 5 {
		t.Errorf("viewers of channel 1: %d", got[1].Viewers)
	}

	// a mixed down: one server's source failed, another's breaker is open
	in := dashFixture(now)
	in.servers[1].rep.ChannelStates[2].Reason = uplink.ReasonSourceFailed
	for _, c := range channelStates(in) {
		if c.ID == 3 && c.Reason != uplink.ReasonSourceFailed {
			t.Errorf("mixed down: %s", c.Reason)
		}
	}

	// a channel an old agent carries: unknown, not idle, though others report
	in = dashFixture(now)
	in.channels[4].old = true
	for _, c := range channelStates(in) {
		if c.ID == 5 && c.State != ChannelUnknown {
			t.Errorf("carried by an old agent: %q", c.State)
		}
	}

	// the panel just started: a server without a report yet is no outage, for
	// a channel with catch-up neither
	in = dashFixture(now)
	in.starting, in.channels[6].servable = true, false
	for _, c := range channelStates(in) {
		want := map[int64]string{1: uplink.ChannelRunning, 5: ChannelIdle, 6: ChannelUnknown, 7: ChannelUnknown}[c.ID]
		if want != "" && c.State != want {
			t.Errorf("just started, channel %d: %q, want %q", c.ID, c.State, want)
		}
	}

	// no server, and an agent too old for its source is why
	in = dashFixture(now)
	in.channels[5].update = true
	if c := channelStates(in)[5]; c.State != uplink.ChannelDown || c.Reason != ReasonUpdateAgent {
		t.Errorf("an agent too old for the source: %q %q", c.State, c.Reason)
	}
	if d := buildDashboard(in); !slices.ContainsFunc(d.Problems, func(p Problem) bool { return p.Key == "admin.dash_p_down_update_agent" && p.Args["names"] == "Six" }) {
		t.Errorf("no problem for it: %+v", d.Problems)
	}

	// only old agents: unknown, not idle
	in = dashFixture(now)
	in.servers = in.servers[2:3]
	for _, c := range channelStates(in) {
		if (c.ID == 5 || c.ID == 7) && c.State != ChannelUnknown {
			t.Errorf("only old agents: %q", c.State)
		}
	}
}

func TestBuildDashboard(t *testing.T) {
	now := time.Now()
	d := buildDashboard(dashFixture(now))
	if d.ServersUp != 3 || d.ServersTotal != 4 || d.ServersWaiting != 1 {
		t.Fatalf("servers %d/%d, waiting %d", d.ServersUp, d.ServersTotal, d.ServersWaiting)
	}
	if d.Viewers != 8 || d.InBps != 12_000_000 || d.OutBps != 50_000_000 || !d.RatesKnown {
		t.Fatalf("viewers %d in %d out %d", d.Viewers, d.InBps, d.OutBps)
	}
	if c := d.Channels; c.Running != 1 || c.Starting != 1 || c.Down != 4 || c.Idle != 1 {
		t.Fatalf("channels %+v", c)
	}
	if d.CertDaysLeft == nil || *d.CertDaysLeft != 24 && *d.CertDaysLeft != 25 {
		t.Fatalf("certificate days %v", d.CertDaysLeft)
	}
	if d.AgentsBehind != 1 {
		t.Fatalf("behind %d", d.AgentsBehind)
	}
	keys := map[string]Problem{}
	for _, p := range d.Problems {
		keys[p.Key] = p
	}
	for k, link := range map[string]string{
		"admin.dash_p_server_away":       "/servers/4",
		"admin.dash_p_down_breaker_open": "/channels?state=down",
		"admin.dash_p_down_no_server":    "/channels?state=down",
		"admin.dash_p_down_not_running":  "/channels?state=down",
		"admin.dash_p_disk_warn":         "/servers/3",
		"admin.dash_p_cert_days":         "/settings#streaming",
		"admin.dash_p_agents_behind":     "/servers",
	} {
		if keys[k].Link != link {
			t.Errorf("problem %s: %+v", k, keys[k])
		}
	}
	if _, ok := keys["admin.dash_p_down_source_failed"]; ok {
		t.Error("channel 2 is starting elsewhere, not down")
	}
	if p := keys["admin.dash_p_down_breaker_open"]; p.Args["n"] != "2" || p.Args["names"] != "Four, Three" {
		t.Errorf("breaker problem %+v", p)
	}
	if keys["admin.dash_p_cert_days"].Level != "warning" || keys["admin.dash_p_server_away"].Level != "critical" {
		t.Error("levels")
	}
	if d.Problems[0].Key != "admin.dash_p_server_away" {
		t.Errorf("servers away come first: %+v", d.Problems[0])
	}
	var old DashServer
	for _, s := range d.Servers {
		if s.ID == 3 {
			old = s
		}
	}
	if old.InBps != nil || old.Disk != diskWarn || old.DiskPct == nil || *old.DiskPct != 93 || !old.Behind {
		t.Fatalf("old server %+v", old)
	}
	// a development build of the panel: no load balancer is behind it (#195)
	dev := dashFixture(now)
	dev.panelVersion = dev.panelVersion + "-dev"
	for i := range dev.servers {
		dev.servers[i].rep.Protocol = uplink.ProtocolVersion // only the version differs (an old protocol is behind whatever the panel)
	}
	if d := buildDashboard(dev); d.AgentsBehind != 0 {
		t.Fatalf("behind a dev build: %d", d.AgentsBehind)
	}

	// the certificate 10 days from expiry: critical
	in := dashFixture(now)
	na := now.Add(10 * 24 * time.Hour)
	in.cert.NotAfter = &na
	for _, p := range buildDashboard(in).Problems {
		if p.Key == "admin.dash_p_cert_days" && p.Level != "critical" {
			t.Errorf("cert 10 days: %s", p.Level)
		}
	}
}

// Servers waiting for their enrollment (#78): counted apart; Main waiting
// for its agent is a problem (the host command enrolls it), a load balancer
// waiting is not.
func TestDashboardWaiting(t *testing.T) {
	now := time.Now()
	in := dashFixture(now)
	in.servers = append(in.servers,
		dashLive{s: Server{ID: 6, Name: "Main", Role: RoleMain, Status: StatusPending}},
		dashLive{s: Server{ID: 7, Name: "gone", Role: RoleLB, Status: StatusCancelled}})
	d := buildDashboard(in)
	if d.ServersUp != 3 || d.ServersTotal != 4 || d.ServersWaiting != 2 {
		t.Fatalf("servers %d/%d, waiting %d", d.ServersUp, d.ServersTotal, d.ServersWaiting)
	}
	var main []Problem
	for _, p := range d.Problems {
		if p.Key == "admin.dash_p_main_waiting" {
			main = append(main, p)
		}
	}
	if len(main) != 1 || main[0].Link != "/servers/6" || main[0].Args["server"] != "Main" || main[0].Level != "warning" {
		t.Fatalf("main waiting %+v", main)
	}

	// Main active without a certificate: waiting too
	in = dashFixture(now)
	in.servers = append(in.servers, dashLive{s: Server{ID: 6, Name: "Main", Role: RoleMain, Status: StatusActive}})
	if d := buildDashboard(in); d.ServersWaiting != 2 || d.ServersTotal != 4 || d.Problems[1].Key != "admin.dash_p_main_waiting" {
		t.Fatalf("Main without a certificate: waiting %d, total %d, %+v", d.ServersWaiting, d.ServersTotal, d.Problems)
	}

	// Main enrolled: no such problem
	in = dashFixture(now)
	in.servers = append(in.servers, dashLive{s: Server{ID: 6, Name: "Main", Role: RoleMain, Status: StatusActive, CertFP: "fp"},
		connected: true, repAt: now, rep: uplink.Report{AgentVersion: "2.0.0", Protocol: uplink.ProtocolVersion}})
	d = buildDashboard(in)
	for _, p := range d.Problems {
		if p.Key == "admin.dash_p_main_waiting" {
			t.Fatalf("enrolled Main: %+v", p)
		}
	}
	if d.ServersUp != 4 || d.ServersWaiting != 1 {
		t.Fatalf("enrolled Main: %d up, %d waiting", d.ServersUp, d.ServersWaiting)
	}
}

func TestProcessView(t *testing.T) {
	now := time.Now()
	in := dashFixture(now)
	in.servers[0].rep.Processes = []uplink.ProcessState{{PID: 10, Kind: "agent", RSSBytes: 30 << 20, Channels: 2}}
	in.servers[0].rep.VOD = &uplink.VODStatus{Queue: []uplink.VODJob{{ID: "j", Name: "a.mkv", Stage: "probe", Running: true}}}
	names := map[string]dashChannel{}
	for _, c := range in.channels {
		names[c.key] = c
	}
	v := processView(in.servers[0], names, now, in.panelVersion)
	if !v.Detail || len(v.Channels) != 3 || v.Channels[0].Name != "One" || v.Channels[0].StreamID != 1 || len(v.Processes) != 1 || len(v.Jobs) != 1 {
		t.Fatalf("process view %+v", v)
	}
	if v := processView(in.servers[3], names, now, in.panelVersion); v.Server.State != dashAway || len(v.Channels) != 0 {
		t.Fatalf("away server %+v", v)
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{{"1.9.0", "2.0.0", true}, {"v2.0.0", "2.0.0", false}, {"2.0.1", "2.0.0", false}, {"2.0.0-beta.1", "2.0.1", true}, {"dev", "2.0.0", false}, {"2.0.0", "", false},
		// pre-releases count (#195): beta.1 < beta.2 < dev.1 < the release
		{"2.0.0-beta.1", "2.0.0-beta.2", true}, {"2.0.0-beta.2", "2.0.0-beta.1", false}, {"2.0.0-beta.2", "2.0.0-dev.1", true},
		{"2.0.1-dev.2", "2.0.1-dev.3", true}, {"2.0.1-dev.3", "2.0.1", true}, {"2.0.1", "2.0.1-dev.3", false}, {"v2.0.0-beta.1", "2.0.0-beta.1", false},
		// a development build of the panel (X.Y.Z-dev) marks nothing behind; an agent built so is not behind
		{"2.0.0", "2.0.1-dev", false}, {"2.0.0-beta.2", "v2.0.1-dev", false}, {"2.0.1-dev", "2.0.2", false}} {
		if versionLess(c.a, c.b) != c.less {
			t.Errorf("%s < %s: want %v", c.a, c.b, c.less)
		}
	}
}

// TestReleaseTarget: the load balancers follow a released panel of any
// channel (dev too), never a development build (#195).
func TestReleaseTarget(t *testing.T) {
	for v, want := range map[string]string{"2.0.0": "2.0.0", "v2.0.0-beta.1": "2.0.0-beta.1", "2.0.1-dev.3": "2.0.1-dev.3",
		"dev": "", "2.0.0-beta.2-dev": "", "": "", "nightly": ""} {
		if got := (&Engine{o: Options{Version: v}}).releaseTarget(); got != want {
			t.Errorf("releaseTarget(%q) = %q, want %q", v, got, want)
		}
	}
}
