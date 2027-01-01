package streamlink

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestBuildMetrics(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cpu, out, at := 42.5, int64(8_000_000), now.Add(-7*time.Second)
	servers := []ServerStatus{
		{DashServer: DashServer{ID: 1, Name: `Main "A"\`, Role: "main", State: dashUp, Viewers: 3, OutBps: &out, LastReportAt: &at, AgentVersion: "2.1.0"}, CPUPct: &cpu,
			Issues: []ServerIssue{{Kind: "disk", Level: "warning", Detail: "192.0.2.9"}}},
		{DashServer: DashServer{ID: 2, Name: "LB\n2", Role: "lb", State: dashAway, Viewers: 9, OutBps: &out}},
	}
	chans := []ChannelView{{ID: 7, Name: "Muster 1", State: "running", Viewers: 3}, {ID: 8, Name: "Muster 2", State: "down"}, {ID: 9, Name: "Muster 3", State: "idle"}}
	got := buildMetrics(servers, chans, true, now)
	for _, want := range []string{
		`iptvos_server_up{server="1",name="Main \"A\"\\"} 1`,
		`iptvos_server_up{server="2",name="LB\n2"} 0`,
		`iptvos_server_cpu_ratio{server="1",name="Main \"A\"\\"} 0.425`,
		`iptvos_server_send_bits_per_second{server="1",name="Main \"A\"\\"} 8e+06`,
		`iptvos_server_report_age_seconds{server="1",name="Main \"A\"\\"} 7`,
		`iptvos_server_issues{server="1",name="Main \"A\"\\",level="warning"} 1`,
		`iptvos_channels{state="idle"} 1`,
		`iptvos_channel_up{channel="7",name="Muster 1"} 1`,
		`iptvos_channel_up{channel="8",name="Muster 2"} 0`,
		`iptvos_channel_viewers{channel="7",name="Muster 1"} 3`,
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("missing %s", want)
		}
	}
	for _, no := range []string{"192.0.2.9", "Muster 3", `viewers{server="2"`, `second{server="2"`, "iptvos_server_viewers_limit{"} {
		if strings.Contains(got, no) {
			t.Errorf("there is %s", no)
		}
	}
	// every line is a comment or a sample, and a family is described once
	sample := regexp.MustCompile(`^[a-z_]+(\{([a-z]+="([^"\\]|\\.)*",?)+\})? [0-9.e+-]+$`)
	seen := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
		if name, ok := strings.CutPrefix(l, "# TYPE "); ok {
			if seen[name] {
				t.Errorf("twice: %s", name)
			}
			seen[name] = true
		} else if !strings.HasPrefix(l, "# HELP ") && !sample.MatchString(l) {
			t.Errorf("no sample: %s", l)
		}
	}
	if few := buildMetrics(servers, chans, false, now); strings.Contains(few, "Muster") || !strings.Contains(few, `iptvos_channels{state="running"} 1`) {
		t.Error("channels=0 still names channels")
	}
}
