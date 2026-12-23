package report

import (
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
)

// Percentile is the p-th percentile (0–100) of v with linear interpolation
// between the closest ranks; NaN for no values. +Inf values (failures) sort
// last, so a p95 over a sample with more than 5 % failures is +Inf.
func Percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if p <= 0 {
		return s[0]
	}
	if p >= 100 {
		return s[len(s)-1]
	}
	r := p / 100 * float64(len(s)-1)
	lo := int(math.Floor(r))
	hi := lo + 1
	if hi >= len(s) || s[lo] == s[hi] {
		return s[lo]
	}
	if math.IsInf(s[hi], 1) {
		if r == float64(lo) {
			return s[lo]
		}
		return math.Inf(1)
	}
	return s[lo] + (r-float64(lo))*(s[hi]-s[lo])
}

// ZapStats is the zapping time (request to the first keyframe) of a set of
// plays, in seconds. A play that never got a picture counts as +Inf.
type ZapStats struct {
	N, Failed     int
	P50, P95, Max float64
}

// Zap measures plays of hot (true) or cold channels. Plays the run cut off
// before their first keyframe are left out.
func Zap(plays []Play, hot bool) ZapStats { return ZapOf(plays, hot, "") }

// ZapOf is Zap for one format ("ts", "hls"; "" both).
func ZapOf(plays []Play, hot bool, format string) ZapStats {
	var v []float64
	var z ZapStats
	for _, p := range plays {
		if p.Hot != hot || p.Aborted || (format != "" && p.Fmt != format) {
			continue
		}
		z.N++
		if p.Zap < 0 {
			z.Failed++
			v = append(v, math.Inf(1))
			continue
		}
		v = append(v, float64(p.Zap)/1000)
	}
	z.P50, z.P95, z.Max = Percentile(v, 50), Percentile(v, 95), Percentile(v, 100)
	return z
}

// Rebuffer is the share of watch time spent stalled, over the plays whose
// channel is not in exclude (channels with scripted source faults).
func Rebuffer(plays []Play, exclude map[string]bool) (ratio float64, stallMS, watchMS int64) {
	for _, p := range plays {
		if exclude[p.Ch] {
			continue
		}
		stallMS += p.StallMS
		watchMS += p.Watch
	}
	if watchMS == 0 {
		return math.NaN(), stallMS, 0
	}
	return float64(stallMS) / float64(watchMS), stallMS, watchMS
}

// faultKinds are the test source events that are scripted faults.
var faultKinds = map[string]bool{"silent": true, "end": true, "jump": true}

// FaultChannels are the channels (as strings) with a scripted source fault.
func FaultChannels(src []SrcEvent) map[string]bool {
	m := map[string]bool{}
	for _, e := range src {
		if faultKinds[e.Kind] {
			m[strconv.Itoa(e.Ch)] = true
		}
	}
	return m
}

// Avail is channel availability measured on the agents: of the time a
// channel had viewers on a node, the share in which its input grew.
type Avail struct {
	UpMS, DownMS, ExcludedMS int64
	Ratio                    float64
	Down                     map[string]int64 // node/channel -> ms down
}

// faultWindow: time around a scripted fault that availability leaves out
// (the source was not delivering).
const faultWindow = 10_000

// Availability walks each node's samples: an interval in which a channel had
// viewers counts as up when the channel's input bytes grew (or its counter
// started over with a new process), down otherwise, also when the agent did
// not answer. Intervals within faultWindow after a scripted fault of that
// channel's source are left out.
func Availability(agents []AgentSample, src []SrcEvent) Avail {
	faults := map[string][]int64{}
	for _, e := range src {
		if faultKinds[e.Kind] {
			k := strconv.Itoa(e.Ch)
			faults[k] = append(faults[k], e.T)
		}
	}
	faulted := func(ch string, from, to int64) bool {
		for _, t := range faults[ch] {
			if t <= to && t+faultWindow >= from {
				return true
			}
		}
		return false
	}
	a := Avail{Down: map[string]int64{}}
	for _, samples := range byNode(agents) {
		var demand []ChanSample // channels with viewers at the last answer, while the agent is away
		for i := 1; i < len(samples); i++ {
			prev, cur := samples[i-1], samples[i]
			dt := cur.T - prev.T
			if dt <= 0 || dt > 60_000 { // a gap in the collection: not judged
				continue
			}
			if !prev.Up { // still away: the channels it had are down
				for _, c := range demand {
					if faulted(c.ID, prev.T, cur.T) {
						a.ExcludedMS += dt
						continue
					}
					a.DownMS += dt
					a.Down[prev.Node+"/"+c.ID] += dt
				}
				continue
			}
			demand = demand[:0]
			in := map[string]ChanSample{}
			for _, c := range cur.Channels {
				in[c.ID] = c
			}
			for _, c := range prev.Channels {
				if c.Viewers == 0 {
					continue
				}
				demand = append(demand, c)
				if faulted(c.ID, prev.T, cur.T) {
					a.ExcludedMS += dt
					continue
				}
				n, ok := in[c.ID]
				up := cur.Up && ok && n.Running && (n.InBytes > c.InBytes || (n.InBytes < c.InBytes && n.InBytes > 0))
				if up {
					a.UpMS += dt
				} else {
					a.DownMS += dt
					a.Down[prev.Node+"/"+c.ID] += dt
				}
			}
		}
	}
	a.Ratio = math.NaN()
	if a.UpMS+a.DownMS > 0 {
		a.Ratio = float64(a.UpMS) / float64(a.UpMS+a.DownMS)
	}
	return a
}

func byNode(agents []AgentSample) map[string][]AgentSample {
	m := map[string][]AgentSample{}
	for _, s := range agents {
		m[s.Node] = append(m[s.Node], s)
	}
	return m
}

// Detection is one stall an agent detected on a source with a scripted
// silence, and what its viewers saw.
type Detection struct {
	Node      string
	Ch        string
	Fault     int64 // the source's last data (Unix ms)
	Detected  int64 // the agent's failure time
	Hot       bool  // the channel had viewers
	DetectMS  int64
	RecoverMS int64 // detection to the viewers' first data; -1 unknown
}

// maxDetect: a failure later than this after a silence is not its detection.
const maxDetect = 10_000

// Detections pairs the agents' stall failures (the channel's stall counter
// went up; its last failure time is the detection) with the test source's
// silences of that channel: the newest silence before the detection, from
// the node's own connection when the node's addresses are known. Recovery is
// the median, over the TS viewers of the channel whose data gap spans the
// detection, of the time from the detection to their next data.
func Detections(agents []AgentSample, src []SrcEvent, nodes []NodeInfo, plays []Play) []Detection {
	addrNode := map[string]string{}
	for _, n := range nodes {
		for _, a := range n.Addrs {
			addrNode[a] = n.Node
		}
	}
	silences := map[string][]SrcEvent{}
	for _, e := range src {
		if e.Kind == "silent" {
			k := strconv.Itoa(e.Ch)
			silences[k] = append(silences[k], e)
		}
	}
	gaps := map[string][][2]int64{}
	for _, p := range plays {
		if p.Fmt == "ts" {
			gaps[p.Ch] = append(gaps[p.Ch], p.Gaps...)
		}
	}
	var out []Detection
	for node, samples := range byNode(agents) {
		last := map[string]ChanSample{}
		for _, s := range samples {
			for _, c := range s.Channels {
				p, seen := last[c.ID]
				last[c.ID] = c
				if !seen || c.Stalls <= p.Stalls || c.LastFailed == 0 || c.LastFailed == p.LastFailed {
					continue
				}
				d := Detection{Node: node, Ch: c.ID, Detected: c.LastFailed, Hot: p.Viewers > 0, RecoverMS: -1}
				for _, e := range silences[c.ID] {
					if e.T > d.Detected || d.Detected-e.T > maxDetect {
						continue
					}
					if n, ok := addrNode[peerHost(e.Peer)]; ok && n != node {
						continue
					}
					if e.T > d.Fault {
						d.Fault = e.T
					}
				}
				if d.Fault == 0 {
					continue // a stall without a scripted silence
				}
				d.DetectMS = d.Detected - d.Fault
				var rec []float64
				for _, g := range gaps[c.ID] {
					if g[0] <= d.Detected && g[1] > d.Detected {
						rec = append(rec, float64(g[1]-d.Detected))
					}
				}
				if len(rec) > 0 {
					d.RecoverMS = int64(Percentile(rec, 50))
				}
				out = append(out, d)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Detected < out[j].Detected })
	return out
}

func peerHost(peer string) string {
	h, _, err := net.SplitHostPort(peer)
	if err != nil {
		return peer
	}
	return h
}

// StallLengths are the lengths (s) of every stall viewers saw.
func StallLengths(plays []Play) []float64 {
	var v []float64
	for _, p := range plays {
		for _, s := range p.Stalls {
			v = append(v, float64(s[1])/1000)
		}
	}
	return v
}

// Window is a span of time (Unix ms).
type Window struct{ From, To int64 }

func (w Window) has(t int64) bool { return t >= w.From && t <= w.To }

func inAny(ws []Window, t int64) bool {
	for _, w := range ws {
		if w.has(t) {
			return true
		}
	}
	return false
}

// UpgradeWindows are the spans from each upgrade_start to its upgrade_done
// (plus slack, for what follows the handover).
func UpgradeWindows(ev []Event, slack int64) []Window {
	var out []Window
	start := int64(0)
	for _, e := range ev {
		switch e.Name {
		case "upgrade_start":
			start = e.T
		case "upgrade_done":
			if start != 0 {
				out = append(out, Window{start, e.T + slack})
				start = 0
			}
		}
	}
	if start != 0 {
		out = append(out, Window{start, start + 5*60_000})
	}
	return out
}

// Restarts counts agent restarts (uptime went back or the process id
// changed; not inside an upgrade window) and worker processes that
// disappeared while they had sessions and the agent was up.
func Restarts(agents []AgentSample, procs []ProcSample, upgrades []Window) (agentRestarts, workerLosses int) {
	for _, samples := range byNode(agents) {
		var prev *AgentSample
		for i := range samples {
			s := &samples[i]
			if !s.Up {
				continue
			}
			if prev != nil {
				if s.Uptime+1 < prev.Uptime && !inAny(upgrades, s.T) {
					agentRestarts++
				}
				now := map[int]bool{}
				for _, w := range s.Workers {
					now[w.PID] = true
				}
				for _, w := range prev.Workers {
					if w.Sessions > 0 && !now[w.PID] && !s.Draining && !inAny(upgrades, s.T) && s.Uptime >= prev.Uptime {
						workerLosses++
					}
				}
			}
			prev = s
		}
	}
	// an agent pid that went away between two process samples of its node
	// (the collector polls every few seconds; a crash loop can be faster).
	// Two agents at once (a handover's old process lingering) are no restart.
	pids := map[string]map[int64]map[int]bool{} // node -> time -> agent pids
	for _, p := range procs {
		if !strings.HasPrefix(p.Name, "iptv-agent") {
			continue
		}
		if pids[p.Node] == nil {
			pids[p.Node] = map[int64]map[int]bool{}
		}
		if pids[p.Node][p.T] == nil {
			pids[p.Node][p.T] = map[int]bool{}
		}
		pids[p.Node][p.T][p.PID] = true
	}
	extra := 0
	for _, byT := range pids {
		var prev map[int]bool
		for _, t := range sortedKeys(byT) {
			cur := byT[t]
			if prev != nil && !inAny(upgrades, t) {
				for pid := range prev {
					if !cur[pid] && len(cur) > 0 {
						extra++
						break
					}
				}
			}
			prev = cur
		}
	}
	if extra > agentRestarts {
		agentRestarts = extra
	}
	return agentRestarts, workerLosses
}

// SourceDrops counts source connections that ended (closed by the reader or
// ended by the source) inside the windows, and the reconnects there.
func SourceDrops(src []SrcEvent, ws []Window) (closes, connects int) {
	for _, e := range src {
		if !inAny(ws, e.T) {
			continue
		}
		switch e.Kind {
		case "close", "end":
			closes++
		case "connect":
			connects++
		}
	}
	return
}

// MemStats is the agent's memory per running channel and the largest worker.
type MemStats struct {
	PerChannelMB float64 // at the sample with the most channels running (at least minChannels; the worst of those)
	AtChannels   int
	AgentAnonMB  float64 // at that sample
	BufferMB     float64
	WorkerMaxMB  float64
	WorkerAt     int // sessions of that worker
	Workers      int // worker samples seen
}

const minChannels = 10

// Memory pairs each agent process sample with its node's status sample of
// the same poll: (anonymous RSS - buffer bytes) / channels running, taken
// where the most channels run (the runtime's fixed cost weighs least there).
// Workers: the largest RSS.
func Memory(agents []AgentSample, procs []ProcSample) MemStats {
	type key struct {
		node string
		t    int64
	}
	st := map[key]AgentSample{}
	sessions := map[key]map[int]int{}
	for _, a := range agents {
		k := key{a.Node, a.T}
		st[k] = a
		m := map[int]int{}
		for _, w := range a.Workers {
			m[w.PID] = w.Sessions
		}
		sessions[k] = m
	}
	var m MemStats
	for _, p := range procs {
		k := key{p.Node, p.T}
		switch {
		case strings.HasPrefix(p.Name, "iptv-agent"):
			a, ok := st[k]
			if !ok || a.ChannelsRunning < minChannels {
				continue
			}
			v := float64(p.Anon-int64(a.BufferBytes)) / float64(a.ChannelsRunning) / (1 << 20)
			if a.ChannelsRunning > m.AtChannels || (a.ChannelsRunning == m.AtChannels && v > m.PerChannelMB) {
				m.PerChannelMB, m.AtChannels = v, a.ChannelsRunning
				m.AgentAnonMB, m.BufferMB = float64(p.Anon)/(1<<20), float64(a.BufferBytes)/(1<<20)
			}
		case strings.HasPrefix(p.Name, "iptv-worker"):
			m.Workers++
			if v := float64(p.RSS) / (1 << 20); v > m.WorkerMaxMB {
				m.WorkerMaxMB, m.WorkerAt = v, sessions[k][p.PID]
			}
		}
	}
	return m
}

// CPUPercent is the CPU use of a node's processes between two of its samples
// (100 = one core), keyed by the later sample's time.
func CPUPercent(procs []ProcSample, node string) (ts []int64, pct []float64) {
	type key struct {
		name string
		pid  int
	}
	prev := map[key]ProcSample{}
	sum := map[int64]float64{}
	for _, p := range procs {
		if p.Node != node {
			continue
		}
		k := key{p.Name, p.PID}
		if q, ok := prev[k]; ok && p.T > q.T && p.CPU >= q.CPU {
			sum[p.T] += (p.CPU - q.CPU) / (float64(p.T-q.T) / 1000) * 100
		} else if _, seen := sum[p.T]; !seen {
			sum[p.T] += 0
		}
		prev[k] = p
	}
	for t := range sum {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	for _, t := range ts {
		pct = append(pct, sum[t])
	}
	return ts, pct
}

// NetMbps is a node's transmit and receive rate (Mbit/s, all interfaces but
// loopback) between its samples.
func NetMbps(nets []NetSample, node string) (ts []int64, tx, rx []float64) {
	prev := map[string]NetSample{}
	type acc struct{ tx, rx float64 }
	sum := map[int64]*acc{}
	for _, n := range nets {
		if n.Node != node || n.Iface == "lo" {
			continue
		}
		if q, ok := prev[n.Iface]; ok && n.T > q.T && n.TX >= q.TX && n.RX >= q.RX {
			sec := float64(n.T-q.T) / 1000
			a := sum[n.T]
			if a == nil {
				a = &acc{}
				sum[n.T] = a
			}
			a.tx += float64(n.TX-q.TX) * 8 / sec / 1e6
			a.rx += float64(n.RX-q.RX) * 8 / sec / 1e6
		}
		prev[n.Iface] = n
	}
	for t := range sum {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	for _, t := range ts {
		tx, rx = append(tx, sum[t].tx), append(rx, sum[t].rx)
	}
	return
}
