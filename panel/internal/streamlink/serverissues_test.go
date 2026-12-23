package streamlink

import (
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func TestReportIssues(t *testing.T) {
	s := Server{ID: 2, Name: "lb-2", Role: RoleLB}
	rep := uplink.Report{
		Host: &uplink.HostLoad{Disks: []uplink.HostDisk{{Mount: "/", Total: 100, Used: 40}, {Mount: "/srv", Total: 100, Used: 97}}},
		ChannelStates: []uplink.ChannelState{{ID: "c1", State: uplink.ChannelDown}, {ID: "c2", State: uplink.ChannelRunning},
			{ID: "c3", State: uplink.ChannelDown}},
		Relays: []uplink.RelayHop{{Channel: "c1", ParentLB: 1, Unreachable: 3, LastError: "dial tcp: i/o timeout"},
			{Channel: "c2", ParentLB: 1, Unreachable: 5}, {Channel: "c4", ParentLB: 9, Unreachable: 1}},
	}
	got := reportIssues(s, rep, map[uint32]string{1: "lb-1"})
	kinds := []string{}
	for _, is := range got {
		kinds = append(kinds, is.Kind)
	}
	if strings.Join(kinds, ",") != IssueDiskFull+","+IssueSourcesDown+","+IssueRelay {
		t.Fatalf("kinds %v", kinds)
	}
	if d := got[0]; d.Args["value"] != "97" || d.Args["mount"] != "/srv" || d.Level != "critical" || !d.Alarm {
		t.Fatalf("disk %+v", d)
	}
	if d := got[1]; d.Args["n"] != "2" || d.Alarm {
		t.Fatalf("sources %+v", d)
	}
	if d := got[2]; d.Args["parent"] != "lb-1" || d.Args["value"] != "2" || d.Detail != "dial tcp: i/o timeout" || !d.Alarm {
		t.Fatalf("relay %+v", d)
	}
	// a disk under the crit level, the recording disk stopped
	rep = uplink.Report{Host: &uplink.HostLoad{Disks: []uplink.HostDisk{{Mount: "/", Total: 100, Used: 90}}},
		Record: &uplink.RecordReport{Disk: "stop", UsedPct: 91}}
	if got := reportIssues(Server{Role: RoleMain}, rep, nil); len(got) != 1 || got[0].Args["mount"] != "recordings" || got[0].Alarm {
		t.Fatalf("recording disk on Main %+v", got)
	}
	if got := reportIssues(s, uplink.Report{}, nil); len(got) != 0 {
		t.Fatalf("an empty report %+v", got)
	}
	// a network card 96 % busy: a warning on the dashboard, linked to the
	// server, no incident (owner, 20 Dec 2026)
	rep = uplink.Report{Host: &uplink.HostLoad{NICIf: "eth0", NICOutBps: 960_000_000, NICMbps: 1000}}
	got = reportIssues(s, rep, nil)
	if len(got) != 1 || got[0].Kind != IssueNICBusy || got[0].Level != "warning" || got[0].Alarm ||
		got[0].Args["value"] != "96" || got[0].Args["speed"] != "1000" {
		t.Fatalf("busy card %+v", got)
	}
	dash := withIssues(nil, []ServerIssueOf{{ServerID: s.ID, Server: s.Name, Role: s.Role, ServerIssue: got[0]}})
	if len(dash) != 1 || dash[0].Key != "admin.issue_srv_nic_busy" || dash[0].Link != "/servers/2" || dash[0].Args["server"] != "lb-2" {
		t.Fatalf("dashboard %+v", dash)
	}
}

func TestCertExpiring(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		life, left time.Duration
		want       bool
	}{
		{90 * 24 * time.Hour, 30 * 24 * time.Hour, false},
		{90 * 24 * time.Hour, 20 * 24 * time.Hour, true},
		{160 * time.Hour, 80 * time.Hour, false},
		{160 * time.Hour, 39 * time.Hour, true},
	} {
		na := now.Add(c.left)
		if got := expiring(na.Add(-c.life), na, now); got != c.want {
			t.Errorf("life %v, left %v: %v", c.life, c.left, got)
		}
	}
}

func TestPlayPort(t *testing.T) {
	for _, c := range []struct{ url, control, want string }{
		{"http://192.0.2.10", "", "192.0.2.10:80"},
		{"https://192.0.2.10", "", "192.0.2.10:443"},
		{"http://[2001:db8::1]:8080", "", "[2001:db8::1]:8080"},
		{"https://play.example.com", "198.51.100.7", "198.51.100.7:443"},
		{"https://play.example.com", "", ""},
		{"", "198.51.100.7", ""},
	} {
		if got := playPort(Server{PlayURL: c.url}, c.control); got != c.want {
			t.Errorf("%s %s: %q", c.url, c.control, got)
		}
	}
}

func TestWithIssues(t *testing.T) {
	problems := []Problem{
		{Level: "critical", Key: "admin.dash_p_server_away", Args: map[string]string{"server": "lb-1"}},
		{Level: "warning", Key: "admin.dash_p_disk_warn", Args: map[string]string{"server": "lb-3", "pct": "90"}},
		{Level: "warning", Key: "admin.dash_p_agents_behind", Args: map[string]string{"n": "1"}},
	}
	is := func(id uint32, name, kind, level string, alarm bool) ServerIssueOf {
		return ServerIssueOf{ServerID: id, Server: name, ServerIssue: ServerIssue{Kind: kind, Level: level, Alarm: alarm}}
	}
	got := withIssues(problems, []ServerIssueOf{
		is(1, "lb-1", IssueAway, "critical", true),         // shown already
		is(2, "lb-2", IssueUpdateNeeded, "warning", true),  // instead of the count
		is(3, "lb-3", IssueDiskFull, "critical", true),     // its disk is shown already
		is(4, "lb-4", IssueCertExpiring, "warning", false), // the play certificate's own line
		is(5, "lb-5", IssuePort, "critical", true),         // new, critical first
		is(6, "lb-6", IssueSourcesDown, "warning", false),  // the channels' lines
	})
	var keys []string
	for _, p := range got {
		keys = append(keys, p.Key)
	}
	want := "admin.dash_p_server_away,admin.dash_p_disk_warn," + IssueKey(IssuePort) + "," + IssueKey(IssueUpdateNeeded)
	if strings.Join(keys, ",") != want {
		t.Fatalf("got %v", keys)
	}
	if got[2].Link != "/servers/5" || got[2].Args["server"] != "lb-5" {
		t.Fatalf("problem %+v", got[2])
	}
	// without per-server updates the count stays
	if got := withIssues(problems, nil); len(got) != 3 {
		t.Fatalf("got %v", got)
	}
}

func TestIssueArgs(t *testing.T) {
	a := IssueArgs(ServerIssueOf{Server: "lb-1", ServerIssue: ServerIssue{Reason: ReasonNoUpdater, Detail: "exit 22", Args: map[string]string{"version": "2.0.0"}}})
	if a["server"] != "lb-1" || a["reason"] != ReasonNoUpdater || a["error"] != "exit 22" || a["version"] != "2.0.0" {
		t.Fatalf("%v", a)
	}
}

// A server away: an issue after a short grace (an agent's handover
// reconnects at once), with the time it went away.
func TestAwayIssue(t *testing.T) {
	e := &Engine{o: Options{Version: "dev"}}
	now := time.Now()
	s := Server{ID: 3, Name: "lb-3", Role: RoleLB, Status: StatusActive, CertFP: "fp"}
	if got := e.issuesOf(s, &lbLive{lostAt: now.Add(-5 * time.Second)}, playSnap{}, now); len(got) != 0 {
		t.Fatalf("within the grace %+v", got)
	}
	lost := now.Add(-time.Minute)
	got := e.issuesOf(s, &lbLive{lostAt: lost}, playSnap{}, now)
	if len(got) != 1 || got[0].Kind != IssueAway || !got[0].Since.Equal(lost) || got[0].Level != "critical" {
		t.Fatalf("away %+v", got)
	}
	// waiting for its enrollment, cancelled: not an error
	for _, st := range []Server{{ID: 4, Status: StatusPending}, {ID: 5, Status: StatusCancelled, CertFP: "fp"}} {
		if got := e.issuesOf(st, nil, playSnap{}, now); len(got) != 0 {
			t.Fatalf("%s: %+v", st.Status, got)
		}
	}
}

func TestRolloutLogLines(t *testing.T) {
	if (Rollout{}).LogLines() != nil {
		t.Fatal("lines without updates")
	}
	r := Rollout{Target: "2.1.0", Updates: []AgentUpdate{
		{Name: "a", From: "2.0.0", State: UpdUpdated},
		{Name: "b", From: "2.0.0", State: UpdUpdating},
		{Name: "c", From: "2.0.0", State: UpdSkipped, Reason: ReasonAway},
		{Name: "d", From: "2.0.0", State: UpdFailed, Reason: ReasonUpdateFailed, Detail: "exit 21: not signed"},
	}}
	got := strings.Join(r.LogLines(), "\n")
	for _, want := range []string{"==> Load balancers: updating their agents to 2.1.0", "==> Load balancer a: agent updated to 2.1.0",
		"==> Load balancer b: updating agent 2.0.0 -> 2.1.0", "==> Load balancer c: skipped: not connected",
		"==> Load balancer d: update failed: the update failed (exit 21: not signed)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q in\n%s", want, got)
		}
	}
}

// An agent before K-251's protocol gets no channels and no viewers, and its
// server says "Update needed" as a critical issue (ViewerProtocol).
func TestOldProtocolServesNothing(t *testing.T) {
	e := &Engine{o: Options{Version: "dev"}}
	now := time.Now()
	e.servers = map[uint32]Server{
		1: {ID: 1, Name: "new", Role: RoleLB, Status: StatusActive, CertFP: "fp", PlayURL: "https://one"},
		2: {ID: 2, Name: "old", Role: RoleLB, Status: StatusActive, CertFP: "fp", PlayURL: "https://two"},
	}
	live := func(proto int) *lbLive {
		return &lbLive{connected: true, repAt: now, rep: uplink.Report{Protocol: proto, AgentVersion: "dev"}, carry: map[string]bool{"c1": true}}
	}
	e.live = map[uint32]*lbLive{1: live(ViewerProtocol), 2: live(ViewerProtocol - 1)}
	if !e.usable(1, now) || !e.servable(1, "c1", now) {
		t.Fatal("an agent of the current protocol serves")
	}
	if e.usable(2, now) || e.servable(2, "c1", now) {
		t.Fatal("an agent before protocol 21 must get no channels and no viewers")
	}
	if got := e.issuesOf(e.servers[1], e.live[1], playSnap{}, now); len(got) != 0 {
		t.Fatalf("current agent: %+v", got)
	}
	got := e.issuesOf(e.servers[2], e.live[2], playSnap{}, now)
	if len(got) != 1 || got[0].Kind != IssueUpdateNeeded || got[0].Level != "critical" || got[0].Reason != ReasonTooOld || !got[0].Alarm {
		t.Fatalf("old agent: %+v, want a critical update_needed (too_old)", got)
	}
}
