package report

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPercentile(t *testing.T) {
	v := []float64{5, 1, 4, 2, 3}
	for _, c := range []struct{ p, want float64 }{{0, 1}, {50, 3}, {100, 5}, {25, 2}, {90, 4.6}} {
		if got := Percentile(v, c.p); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("p%v = %v, want %v", c.p, got, c.want)
		}
	}
	if !math.IsNaN(Percentile(nil, 50)) {
		t.Fatal("empty is not NaN")
	}
	// one failure in 100: p95 stays finite; ten: p95 is infinite
	var w []float64
	for i := 0; i < 99; i++ {
		w = append(w, 1)
	}
	w = append(w, math.Inf(1))
	if got := Percentile(w, 95); got != 1 {
		t.Fatalf("p95 with 1 %% failures = %v", got)
	}
	for i := 0; i < 9; i++ {
		w[i] = math.Inf(1)
	}
	if got := Percentile(w, 95); !math.IsInf(got, 1) {
		t.Fatalf("p95 with 10 %% failures = %v", got)
	}
}

func TestZapAndRebuffer(t *testing.T) {
	plays := []Play{
		{Ch: "1", Hot: true, Zap: 400, Watch: 60_000},
		{Ch: "1", Hot: true, Zap: 600, Watch: 60_000, StallMS: 300},
		{Ch: "2", Hot: false, Zap: -1},
		{Ch: "2", Hot: false, Zap: 2000, Watch: 30_000},
		{Ch: "3", Hot: false, Zap: -1, Aborted: true},
		{Ch: "9", Hot: true, Zap: 500, Watch: 60_000, StallMS: 30_000},
	}
	h := Zap(plays, true)
	if h.N != 3 || h.Failed != 0 || h.Max != 0.6 {
		t.Fatalf("hot %+v", h)
	}
	c := Zap(plays, false)
	if c.N != 2 || c.Failed != 1 || !math.IsInf(c.P95, 1) {
		t.Fatalf("cold %+v (an aborted play does not count, a failed one is infinite)", c)
	}
	r, stall, watch := Rebuffer(plays, map[string]bool{"9": true})
	if stall != 300 || watch != 150_000 || math.Abs(r-0.002) > 1e-12 {
		t.Fatalf("rebuffer %v %d %d", r, stall, watch)
	}
}

func agentAt(node string, t int64, up bool, ch ...ChanSample) AgentSample {
	return AgentSample{K: "agent", Node: node, T: t, Up: up, Uptime: float64(t) / 1000, Channels: ch}
}

func TestAvailability(t *testing.T) {
	s := []AgentSample{
		agentAt("a", 0, true, ChanSample{ID: "1", Running: true, Viewers: 2, InBytes: 100}, ChanSample{ID: "2", Running: true, Viewers: 1, InBytes: 10}),
		agentAt("a", 5000, true, ChanSample{ID: "1", Running: true, Viewers: 2, InBytes: 200}, ChanSample{ID: "2", Running: true, Viewers: 1, InBytes: 10}),
		agentAt("a", 10000, false),
		agentAt("a", 15000, true, ChanSample{ID: "1", Running: true, Viewers: 2, InBytes: 50}),
	}
	a := Availability(s, nil)
	// 0-5 s: ch1 up, ch2 down (no input); 5-15 s: both down (agent away until it answers)
	if a.UpMS != 5000 || a.DownMS != 25000 {
		t.Fatalf("%+v", a)
	}
	// a scripted fault on channel 2 leaves its time out
	a = Availability(s, []SrcEvent{{T: 1000, Ch: 2, Kind: "silent"}})
	if a.UpMS != 5000 || a.DownMS != 10000 || a.ExcludedMS != 15000 {
		t.Fatalf("with a fault: %+v", a)
	}
	// an input counter that starts over (new process) is up
	s2 := []AgentSample{
		agentAt("b", 0, true, ChanSample{ID: "1", Running: true, Viewers: 1, InBytes: 1000}),
		agentAt("b", 5000, true, ChanSample{ID: "1", Running: true, Viewers: 1, InBytes: 10}),
	}
	if a := Availability(s2, nil); a.Ratio != 1 {
		t.Fatalf("counter reset: %+v", a)
	}
}

func TestDetections(t *testing.T) {
	agents := []AgentSample{
		agentAt("a", 0, true, ChanSample{ID: "3", Running: true, Viewers: 1}),
		agentAt("a", 5000, true, ChanSample{ID: "3", Running: true, Viewers: 1, Stalls: 1, Failures: 1, LastFailed: 3600}),
		agentAt("b", 0, true, ChanSample{ID: "3", Running: true}),
		agentAt("b", 5000, true, ChanSample{ID: "3", Running: true, Stalls: 1, Failures: 1, LastFailed: 4000}),
		// a failure that is not a stall: not a detection
		agentAt("a", 10000, true, ChanSample{ID: "3", Running: true, Viewers: 1, Stalls: 1, Failures: 2, LastFailed: 9000}),
	}
	src := []SrcEvent{
		{T: 2000, Ch: 3, Kind: "silent", Peer: "10.0.0.1:5000"}, // a's connection
		{T: 1400, Ch: 3, Kind: "silent", Peer: "10.0.0.2:5000"}, // b's
		{T: 3000, Ch: 3, Kind: "silent", Peer: "10.0.0.9:5000"}, // another node's, later
	}
	nodes := []NodeInfo{{Node: "a", Addrs: []string{"10.0.0.1"}}, {Node: "b", Addrs: []string{"10.0.0.2"}}, {Node: "c", Addrs: []string{"10.0.0.9"}}}
	plays := []Play{{Ch: "3", Fmt: "ts", Gaps: [][2]int64{{1900, 4200}}}, {Ch: "3", Fmt: "ts", Gaps: [][2]int64{{1950, 4400}}}}
	d := Detections(agents, src, nodes, plays)
	if len(d) != 2 {
		t.Fatalf("%+v", d)
	}
	for _, x := range d {
		switch x.Node {
		case "a":
			if x.DetectMS != 1600 || !x.Hot || x.RecoverMS != 700 {
				t.Fatalf("a: %+v", x)
			}
		case "b":
			if x.DetectMS != 2600 || x.Hot {
				t.Fatalf("b: %+v", x)
			}
		}
	}
}

func TestRestartsAndDrops(t *testing.T) {
	s := []AgentSample{
		{Node: "a", T: 0, Up: true, Uptime: 100, Workers: []WorkerSample{{PID: 7, Sessions: 3}}},
		{Node: "a", T: 5000, Up: true, Uptime: 105, Workers: []WorkerSample{{PID: 8, Sessions: 3}}}, // worker 7 gone
		{Node: "a", T: 10000, Up: true, Uptime: 2},                                                  // restart
		{Node: "a", T: 60000, Up: true, Uptime: 1},                                                  // during an upgrade
	}
	ev := []Event{{T: 55000, Name: "upgrade_start"}, {T: 58000, Name: "upgrade_done"}}
	ws := UpgradeWindows(ev, 10000)
	if len(ws) != 1 || ws[0].From != 55000 || ws[0].To != 68000 {
		t.Fatalf("%+v", ws)
	}
	ar, wl := Restarts(s, nil, ws)
	if ar != 1 || wl != 1 {
		t.Fatalf("restarts %d worker losses %d", ar, wl)
	}
	closes, connects := SourceDrops([]SrcEvent{{T: 56000, Kind: "close"}, {T: 57000, Kind: "connect"}, {T: 90000, Kind: "close"}}, ws)
	if closes != 1 || connects != 1 {
		t.Fatalf("%d %d", closes, connects)
	}
}

func TestMemory(t *testing.T) {
	agents := []AgentSample{{Node: "a", T: 1, Up: true, ChannelsRunning: 20, BufferBytes: 20 << 20, Workers: []WorkerSample{{PID: 9, Sessions: 50}}}}
	procs := []ProcSample{
		{Node: "a", T: 1, Name: "iptv-agent", Anon: 60 << 20},
		{Node: "a", T: 1, Name: "iptv-worker", PID: 9, RSS: 22 << 20},
	}
	m := Memory(agents, procs)
	if m.PerChannelMB != 2 || m.AtChannels != 20 || m.WorkerMaxMB != 22 || m.WorkerAt != 50 {
		t.Fatalf("%+v", m)
	}
}

func row(rows []Row, prefix string) Row {
	for _, r := range rows {
		if strings.HasPrefix(r.Criterion, prefix) {
			return r
		}
	}
	return Row{}
}

func TestEvaluateRules(t *testing.T) {
	d := &Data{Metas: []Meta{{Scenario: "smoke", Start: 0, StopT: 600_000}}}
	for i := 0; i < 40; i++ {
		d.Plays = append(d.Plays, Play{Ch: "1", Fmt: "ts", Hot: true, Zap: 500, Watch: 60_000, Start: int64(i), End: 60_000})
		d.Plays = append(d.Plays, Play{Ch: "2", Fmt: "hls", Hot: false, Zap: 3000, Watch: 60_000, Start: int64(i), End: 60_000})
	}
	rows := Evaluate(d)
	if r := row(rows, "Zapping p95, hot"); r.Status != Pass {
		t.Fatalf("%+v", r)
	}
	if r := row(rows, "Zapping p95, cold"); r.Status != Pass {
		t.Fatalf("%+v", r)
	}
	if r := row(rows, "Rebuffer"); r.Status != Pass {
		t.Fatalf("%+v", r)
	}
	if r := row(rows, "HLS 30 min"); r.Status != PassScaled {
		t.Fatalf("%+v", r)
	}
	if r := row(rows, "Source drops"); r.Status != NotMeasured {
		t.Fatalf("%+v", r)
	}
	// slow hot zaps and stalls fail
	for i := range d.Plays {
		if d.Plays[i].Hot {
			d.Plays[i].Zap = 1300
			d.Plays[i].StallMS = 1000
			d.Plays[i].Stalls = [][2]int64{{10, 4000}}
		}
	}
	rows = Evaluate(d)
	for _, p := range []string{"Zapping p95, hot", "Rebuffer", "Pause a viewer sees"} {
		if r := row(rows, p); r.Status != Fail {
			t.Fatalf("%s: %+v", p, r)
		}
	}
	// the upgrade scenario without an upgrade fails
	d.Metas[0].Scenario = "upgrade"
	if r := row(Evaluate(d), "Source drops"); r.Status != Fail {
		t.Fatalf("%+v", r)
	}
}

func TestChartAndWrite(t *testing.T) {
	c := Chart{Title: "t", Series: []Series{{Name: "a", X: []float64{0, 1, 2}, Y: []float64{1, math.NaN(), 3}}, {Name: "b", X: []float64{0, 2}, Y: []float64{2, 2}, Dots: true}},
		HLines: []HLine{{2.5, "target"}}}
	b, err := c.PNG()
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != 960 {
		t.Fatalf("%v %v", img.Bounds(), err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gen.jsonl"), []byte(`{"k":"meta","gen":"g","scenario":"smoke","t":0}
{"k":"meta","gen":"g","scenario":"smoke","t":0,"stop":70000}
{"k":"play","gen":"g","t":1000,"end":61000,"ch":"1","fmt":"ts","hot":true,"ttfb_ms":100,"zap_ms":300,"watch_ms":59700,"stall_ms":0,"stall_n":0,"bytes":1}
{"k":"tick","gen":"g","t":5000,"target":1,"viewers":1,"playing":1,"bytes":100000,"ms":5000}
{"k":"tick","gen":"g","t":10000,"target":1,"viewers":1,"playing":1,"bytes":100000,"ms":5000}
{"k":"agent","node":"lb1","t":5000,"up":true,"uptime":5,"running":12,"ch":[{"id":"1","r":true,"v":1,"in":100}]}
{"k":"agent","node":"lb1","t":10000,"up":true,"uptime":10,"running":12,"ch":[{"id":"1","r":true,"v":1,"in":200}]}
{"k":"proc","node":"lb1","t":5000,"name":"iptv-agent","pid":1,"cpu":1,"rss":1,"anon":10485760}
{"k":"proc","node":"lb1","t":10000,"name":"iptv-agent","pid":1,"cpu":2,"rss":1,"anon":10485760}
{"k":"broken
`), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Plays) != 1 || len(d.Agents) != 2 || d.Skipped != 1 || len(d.Metas) != 1 || d.Metas[0].StopT != 70000 {
		t.Fatalf("plays %d agents %d skipped %d", len(d.Plays), len(d.Agents), d.Skipped)
	}
	out := filepath.Join(dir, "out")
	if _, err := Write(d, out, "Test"); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(out, "report.md"))
	for _, want := range []string{"| Channel availability", "load.png", "cpu.png", "Scenario **smoke**"} {
		if !strings.Contains(string(md), want) {
			t.Fatalf("report.md lacks %q:\n%s", want, md)
		}
	}
}

func TestNormalize(t *testing.T) {
	d := &Data{
		Plays:  []Play{{Ch: "101"}, {Ch: "7"}},
		Agents: []AgentSample{{Channels: []ChanSample{{ID: "c101"}, {ID: "cx"}, {ID: "c"}}}},
	}
	d.Normalize(map[string]string{"101": "3"})
	if d.Plays[0].Ch != "3" || d.Plays[1].Ch != "7" || d.Agents[0].Channels[0].ID != "3" || d.Agents[0].Channels[1].ID != "cx" || d.Agents[0].Channels[2].ID != "c" {
		t.Fatalf("%+v %+v", d.Plays, d.Agents[0].Channels)
	}
}

func TestAvailabilityAgentAway(t *testing.T) {
	ch := ChanSample{ID: "1", Running: true, Viewers: 1, InBytes: 1}
	s := []AgentSample{agentAt("a", 0, true, ch), agentAt("a", 5000, false), agentAt("a", 10000, false), agentAt("a", 15000, false)}
	if a := Availability(s, nil); a.DownMS != 15000 || a.UpMS != 0 {
		t.Fatalf("an agent away 15 s: %+v", a)
	}
}

func TestRestartsByPid(t *testing.T) {
	procs := []ProcSample{
		{Node: "a", T: 1, Name: "iptv-agent", PID: 10},
		{Node: "a", T: 2, Name: "iptv-agent", PID: 10}, {Node: "a", T: 2, Name: "iptv-agent", PID: 11}, // handover: both
		{Node: "a", T: 3, Name: "iptv-agent", PID: 11},
		{Node: "a", T: 4, Name: "iptv-agent", PID: 12}, // crashed and restarted
	}
	ws := []Window{{2, 3}}
	if ar, _ := Restarts(nil, procs, ws); ar != 1 {
		t.Fatalf("restarts %d", ar)
	}
}
