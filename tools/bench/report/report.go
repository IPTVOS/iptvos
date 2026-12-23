package report

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Write evaluates d and writes report.md, summary.json and the charts into
// dir. It returns the rows; any Fail row is a failed run.
func Write(d *Data, dir, title string) ([]Row, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	rows := Evaluate(d)
	start, stop := d.Span()
	charts, err := writeCharts(d, dir, start)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	if title == "" {
		title = "Bench run"
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	scenario := d.Scenario()
	fmt.Fprintf(&b, "Scenario **%s**, %s to %s UTC (%s).", orDash(scenario), utc(start), utc(stop), dur(stop-start))
	var gens []string
	for _, m := range d.Metas {
		gens = append(gens, m.Gen)
	}
	fmt.Fprintf(&b, " Load generators: %s. Plays: %d. Agent samples: %d from %d nodes. Test source events: %d.\n\n",
		orDash(strings.Join(gens, ", ")), len(d.Plays), len(d.Agents), len(byNode(d.Agents)), len(d.Src))
	for _, m := range d.Metas {
		fmt.Fprintf(&b, "- `%s`: target %s (%d servers), %d channels, viewers %v, HLS %.0f %%, steady %.0f %%, mean watch %s, Zipf %.2f, jitter buffer %d ms, version %s",
			m.Gen, m.Target, len(m.Servers), m.Channels, m.Levels, m.HLS*100, m.Steady*100, dur(m.WatchMS), m.Zipf, m.JitterMS, orDash(m.Version))
		if m.Lines > 0 {
			fmt.Fprintf(&b, ", %d lines", m.Lines)
		}
		if m.Unhealthy != "" {
			fmt.Fprintf(&b, " — **%s**", m.Unhealthy)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## Acceptance criteria (plan 21 §12)\n\n| Criterion | Target | Measured | Result | Note |\n|---|---|---|---|---|\n")
	for _, r := range rows {
		res := r.Status
		if res == Fail {
			res = "**FAIL**"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", r.Criterion, r.Target, r.Measured, res, r.Note)
	}
	b.WriteString("\n\"pass (scaled)\": the measurement passed, but the run was shorter or smaller than the criterion asks for " +
		"(a month, 72 h, 30 min, 50 sessions, 20 samples).\n")

	if steps := stepTable(d); steps != "" {
		b.WriteString("\n## Steps\n\n" + steps)
	}
	b.WriteString("\n## Charts\n\n")
	for _, c := range charts {
		fmt.Fprintf(&b, "### %s\n\n![%s](%s)\n\n", c.title, c.title, c.file)
	}
	b.WriteString(errorTable(d))
	b.WriteString("\n## How it was measured\n\n" + method)
	if d.Skipped > 0 {
		fmt.Fprintf(&b, "\n%d lines of the result files were not understood (a cut-off last line, say) and were skipped.\n", d.Skipped)
	}
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(b.String()), 0o644); err != nil {
		return nil, err
	}
	sum, _ := json.MarshalIndent(struct {
		Scenario string `json:"scenario"`
		Start    int64  `json:"start"`
		Stop     int64  `json:"stop"`
		Plays    int    `json:"plays"`
		Rows     []Row  `json:"criteria"`
	}{scenario, start, stop, len(d.Plays), rows}, "", "  ")
	return rows, os.WriteFile(filepath.Join(dir, "summary.json"), append(sum, '\n'), 0o644)
}

const method = `- **Viewers** (` + "`bench`" + `): each opens a channel (Zipf over the channel list), through the panel's Xtream URL and its
  redirects (token, then the LB session) or directly on an agent, as MPEG-TS or HLS, watches it for an exponential
  time and zaps on; steady viewers stay on one channel. Zapping time: request to the first complete keyframe start
  (H.264 IDR). Hot: the channel was already playing on that server for this generator (it had a viewer there in the
  last 55 s); cold otherwise. A stall: the player model (plays from the first keyframe at real time after a jitter
  buffer) has no media left; rebuffer = stalled / watched time. A TS gap: no data for 1 s or more.
- **Agents** (` + "`bench collect`" + `, every 5 s): status.json, and from /proc the RSS (anonymous, file, shared), CPU time, open
  descriptors and sockets of every iptv-agent and iptv-worker process and the interface counters.
- **Sources** (` + "`iptv-testsrc`" + `): synthetic test pattern only; its /events list when a connection opened, ended, went silent
  or jumped its clock. Detection = the agent's failure time minus the source's last data.
`

type chartFile struct{ title, file string }

func mins(t, start int64) float64 { return float64(t-start) / 60000 }

func writeCharts(d *Data, dir string, start int64) ([]chartFile, error) {
	var out []chartFile
	save := func(file string, c Chart) error {
		if len(c.Series) == 0 {
			return nil
		}
		empty := true
		for _, s := range c.Series {
			if len(s.X) > 0 {
				empty = false
			}
		}
		if empty {
			return nil
		}
		b, err := c.PNG()
		if err != nil {
			return err
		}
		out = append(out, chartFile{c.Title, file})
		return os.WriteFile(filepath.Join(dir, file), b, 0o644)
	}
	xl := "minutes since start"

	// load: viewers and target, merged over generators
	type agg struct {
		target, viewers, playing int
		bytes, ms                int64
	}
	buckets := map[int64]*agg{}
	for _, t := range d.Ticks {
		k := t.T / 5000 * 5000
		a := buckets[k]
		if a == nil {
			a = &agg{}
			buckets[k] = a
		}
		a.target += t.Target
		a.viewers += t.Viewers
		a.playing += t.Playing
		a.bytes += t.Bytes
		a.ms = max(a.ms, t.Ms)
	}
	keys := make([]int64, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	var target, viewers, playing, mbps Series
	target.Name, viewers.Name, playing.Name = "target", "viewers", "with picture"
	mbps.Name = "received by the viewers"
	for _, k := range keys {
		a := buckets[k]
		x := mins(k, start)
		target.X, target.Y = append(target.X, x), append(target.Y, float64(a.target))
		viewers.X, viewers.Y = append(viewers.X, x), append(viewers.Y, float64(a.viewers))
		playing.X, playing.Y = append(playing.X, x), append(playing.Y, float64(a.playing))
		if a.ms > 0 {
			mbps.X, mbps.Y = append(mbps.X, x), append(mbps.Y, float64(a.bytes)*8/(float64(a.ms)/1000)/1e6)
		}
	}
	if err := save("load.png", Chart{Title: "Viewers", YLabel: "viewers", XLabel: xl, Series: []Series{target, viewers, playing}}); err != nil {
		return nil, err
	}
	nodes := nodeNames(d)
	tput := []Series{mbps}
	for _, n := range nodes {
		ts, tx, _ := NetMbps(d.Nets, n)
		s := Series{Name: n + " sent"}
		for i, t := range ts {
			s.X, s.Y = append(s.X, mins(t, start)), append(s.Y, tx[i])
		}
		tput = append(tput, s)
	}
	if err := save("throughput.png", Chart{Title: "Throughput", YLabel: "Mbit/s", XLabel: xl, Series: capSeries(tput)}); err != nil {
		return nil, err
	}

	// zapping p95 per minute, hot and cold
	zs := []Series{{Name: "hot p95"}, {Name: "cold p95"}}
	for i, hot := range []bool{true, false} {
		per := map[int64][]Play{}
		for _, p := range d.Plays {
			if p.Hot == hot {
				per[p.Start/60000] = append(per[p.Start/60000], p)
			}
		}
		for _, m := range sortedKeys(per) {
			z := Zap(per[m], hot)
			if z.N == 0 {
				continue
			}
			y := z.P95
			if math.IsInf(y, 1) {
				y = math.NaN()
			}
			zs[i].X, zs[i].Y = append(zs[i].X, mins(m*60000, start)), append(zs[i].Y, y)
		}
	}
	if err := save("zapping.png", Chart{Title: "Zapping time p95 per minute", YLabel: "seconds", XLabel: xl, Series: zs,
		HLines: []HLine{{TargetZapHot, "hot target 1.2 s"}, {TargetZapCold, "cold target 4 s"}}}); err != nil {
		return nil, err
	}

	// rebuffer per minute (by the minute a play ended)
	faultCh := FaultChannels(d.Src)
	per := map[int64][]Play{}
	for _, p := range d.Plays {
		per[p.End/60000] = append(per[p.End/60000], p)
	}
	rb := Series{Name: "rebuffer"}
	for _, m := range sortedKeys(per) {
		r, _, _ := Rebuffer(per[m], faultCh)
		if !math.IsNaN(r) {
			rb.X, rb.Y = append(rb.X, mins(m*60000, start)), append(rb.Y, r*100)
		}
	}
	if err := save("rebuffer.png", Chart{Title: "Rebuffer per minute (plays ending in it)", YLabel: "% of watch time", XLabel: xl,
		Series: []Series{rb}, HLines: []HLine{{TargetRebuffer * 100, "target 0.5 %"}}}); err != nil {
		return nil, err
	}

	// availability: channels with viewers and those delivering, all nodes
	{
		type av struct{ want, ok int }
		m := map[int64]*av{}
		for _, samples := range byNode(d.Agents) {
			for i := 1; i < len(samples); i++ {
				prev, cur := samples[i-1], samples[i]
				in := map[string]ChanSample{}
				for _, c := range cur.Channels {
					in[c.ID] = c
				}
				k := cur.T / 5000 * 5000
				a := m[k]
				if a == nil {
					a = &av{}
					m[k] = a
				}
				for _, c := range prev.Channels {
					if c.Viewers == 0 {
						continue
					}
					a.want++
					if n, ok := in[c.ID]; cur.Up && ok && n.Running && n.InBytes != c.InBytes {
						a.ok++
					}
				}
			}
		}
		w, o := Series{Name: "channels with viewers"}, Series{Name: "of them delivering"}
		for _, k := range sortedKeys(m) {
			w.X, w.Y = append(w.X, mins(k, start)), append(w.Y, float64(m[k].want))
			o.X, o.Y = append(o.X, mins(k, start)), append(o.Y, float64(m[k].ok))
		}
		if err := save("availability.png", Chart{Title: "Channels with viewers, all nodes (5 s samples)", YLabel: "channels", XLabel: xl, Series: []Series{w, o}}); err != nil {
			return nil, err
		}
	}

	// detection and recovery
	{
		det := Detections(d.Agents, d.Src, d.Nodes, d.Plays)
		ds, rs := Series{Name: "detection", Dots: true}, Series{Name: "recovery", Dots: true}
		for _, x := range det {
			ds.X, ds.Y = append(ds.X, mins(x.Detected, start)), append(ds.Y, float64(x.DetectMS)/1000)
			if x.RecoverMS >= 0 {
				rs.X, rs.Y = append(rs.X, mins(x.Detected, start)), append(rs.Y, float64(x.RecoverMS)/1000)
			}
		}
		if err := save("detection.png", Chart{Title: "Source silences: detection and recovery", YLabel: "seconds", XLabel: xl, Series: []Series{ds, rs},
			HLines: []HLine{{TargetDetectHot, "detection 1.5 s"}, {TargetRecover, "recovery 1 s"}}}); err != nil {
			return nil, err
		}
	}

	// stalls
	{
		s := Series{Name: "stall", Dots: true}
		for _, p := range d.Plays {
			for _, st := range p.Stalls {
				s.X, s.Y = append(s.X, mins(st[0], start)), append(s.Y, float64(st[1])/1000)
			}
		}
		if err := save("stalls.png", Chart{Title: "Stalls viewers saw", YLabel: "seconds", XLabel: xl, Series: []Series{s},
			HLines: []HLine{{TargetPause, "limit 3.5 s"}}}); err != nil {
			return nil, err
		}
	}

	// memory and CPU per node
	{
		status := map[[2]string]AgentSample{}
		for _, a := range d.Agents {
			status[[2]string{a.Node, fmt.Sprint(a.T)}] = a
		}
		var per, anon, work, cpu []Series
		for _, n := range nodes {
			p, a, w := Series{Name: n}, Series{Name: n}, Series{Name: n + " largest worker"}
			wmax := map[int64]float64{}
			for _, s := range d.Procs {
				if s.Node != n {
					continue
				}
				x := mins(s.T, start)
				switch {
				case strings.HasPrefix(s.Name, "iptv-agent"):
					a.X, a.Y = append(a.X, x), append(a.Y, float64(s.Anon)/(1<<20))
					if st, ok := status[[2]string{n, fmt.Sprint(s.T)}]; ok && st.ChannelsRunning >= minChannels {
						p.X, p.Y = append(p.X, x), append(p.Y, float64(s.Anon-int64(st.BufferBytes))/float64(st.ChannelsRunning)/(1<<20))
					}
				case strings.HasPrefix(s.Name, "iptv-worker"):
					wmax[s.T] = math.Max(wmax[s.T], float64(s.RSS)/(1<<20))
				}
			}
			for _, t := range sortedKeys(wmax) {
				w.X, w.Y = append(w.X, mins(t, start)), append(w.Y, wmax[t])
			}
			per, anon, work = append(per, p), append(anon, a), append(work, w)
			ts, pc := CPUPercent(d.Procs, n)
			c := Series{Name: n}
			for i, t := range ts {
				c.X, c.Y = append(c.X, mins(t, start)), append(c.Y, pc[i])
			}
			cpu = append(cpu, c)
		}
		if err := save("memory.png", Chart{Title: "Agent memory per running channel (anonymous RSS less buffers)", YLabel: "MB per channel", XLabel: xl,
			Series: capSeries(per), HLines: []HLine{{TargetMemChannel, "target 4 MB"}}}); err != nil {
			return nil, err
		}
		if err := save("agent-rss.png", Chart{Title: "Agent anonymous RSS", YLabel: "MB", XLabel: xl, Series: capSeries(anon)}); err != nil {
			return nil, err
		}
		if err := save("workers.png", Chart{Title: "Worker process RSS (largest per node)", YLabel: "MB", XLabel: xl, Series: capSeries(work),
			HLines: []HLine{{TargetMemWorker, "target 24 MB / 50 channels"}}}); err != nil {
			return nil, err
		}
		if err := save("cpu.png", Chart{Title: "CPU of the agent and its workers", YLabel: "% of one core", XLabel: xl, Series: capSeries(cpu)}); err != nil {
			return nil, err
		}
	}

	// ramp: zapping by step
	if steps := stepStats(d); len(steps) > 1 {
		h, c := Series{Name: "hot p95"}, Series{Name: "cold p95"}
		for _, s := range steps {
			if !math.IsNaN(s.hot.P95) && !math.IsInf(s.hot.P95, 1) {
				h.X, h.Y = append(h.X, float64(s.target)), append(h.Y, s.hot.P95)
			}
			if !math.IsNaN(s.cold.P95) && !math.IsInf(s.cold.P95, 1) {
				c.X, c.Y = append(c.X, float64(s.target)), append(c.Y, s.cold.P95)
			}
		}
		h.Dots, c.Dots = false, false
		if err := save("steps.png", Chart{Title: "Zapping p95 by load step", YLabel: "seconds", XLabel: "viewers (target)", Series: []Series{h, c},
			HLines: []HLine{{TargetZapHot, "hot target 1.2 s"}, {TargetZapCold, "cold target 4 s"}}}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// capSeries keeps the first eight series (the palette's size).
func capSeries(s []Series) []Series {
	if len(s) > len(palette) {
		return s[:len(palette)]
	}
	return s
}

func nodeNames(d *Data) []string {
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, a := range d.Agents {
		add(a.Node)
	}
	for _, p := range d.Procs {
		add(p.Node)
	}
	for _, n := range d.Nets {
		add(n.Node)
	}
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[int64]V) []int64 {
	k := make([]int64, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Slice(k, func(i, j int) bool { return k[i] < k[j] })
	return k
}

type stepStat struct {
	step, target, plays, failed int
	from, to                    int64
	hot, cold                   ZapStats
	rebuffer                    float64
	cpu, txMbps                 float64
}

func stepStats(d *Data) []stepStat {
	m := map[int]*stepStat{}
	for _, t := range d.Ticks {
		s := m[t.Step]
		if s == nil {
			s = &stepStat{step: t.Step, from: t.T}
			m[t.Step] = s
		}
		s.from, s.to = min(s.from, t.T), max(s.to, t.T)
	}
	// targets summed over generators: the largest sum over the step's ticks
	sums := map[[2]int64]int{}
	for _, t := range d.Ticks {
		sums[[2]int64{int64(t.Step), t.T / 5000}] += t.Target
	}
	for k, v := range sums {
		if s := m[int(k[0])]; s != nil {
			s.target = max(s.target, v)
		}
	}
	faultCh := FaultChannels(d.Src)
	byStep := map[int][]Play{}
	for _, p := range d.Plays {
		byStep[p.Step] = append(byStep[p.Step], p)
	}
	nodes := nodeNames(d)
	var out []stepStat
	for _, s := range m {
		ps := byStep[s.step]
		s.plays = len(ps)
		for _, p := range ps {
			if p.Zap < 0 && !p.Aborted {
				s.failed++
			}
		}
		s.hot, s.cold = Zap(ps, true), Zap(ps, false)
		s.rebuffer, _, _ = Rebuffer(ps, faultCh)
		// CPU and traffic: the means over the second half of the step (after the ramp-up)
		mid := s.from + (s.to-s.from)/2
		for _, n := range nodes {
			ts, pc := CPUPercent(d.Procs, n)
			s.cpu += meanIn(ts, pc, mid, s.to)
			ts, tx, _ := NetMbps(d.Nets, n)
			s.txMbps += meanIn(ts, tx, mid, s.to)
		}
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].step < out[j].step })
	return out
}

func meanIn(ts []int64, v []float64, from, to int64) float64 {
	var sum float64
	n := 0
	for i, t := range ts {
		if t >= from && t <= to {
			sum += v[i]
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func stepTable(d *Data) string {
	steps := stepStats(d)
	if len(steps) < 2 {
		return ""
	}
	var b strings.Builder
	b.WriteString("| Step | Viewers | Plays | Without picture | Zap p95 hot | Zap p95 cold | Rebuffer | CPU, all nodes (% of a core) | Sent, all nodes (Mbit/s) |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, s := range steps {
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %s | %s | %s | %.0f | %.0f |\n", s.step+1, s.target, s.plays, s.failed,
			secs(s.hot.P95), secs(s.cold.P95), pct(s.rebuffer), s.cpu, s.txMbps)
	}
	b.WriteString("\nCPU and traffic: means over the second half of each step.\n")
	return b.String()
}

func errorTable(d *Data) string {
	count := map[string]int{}
	for _, p := range d.Plays {
		if p.Err != "" {
			k := p.Err
			if r := []rune(k); len(r) > 80 {
				k = string(r[:80]) + "…"
			}
			count[k]++
		}
	}
	if len(count) == 0 {
		return "## Errors\n\nNone.\n"
	}
	type kv struct {
		k string
		n int
	}
	var l []kv
	for k, n := range count {
		l = append(l, kv{k, n})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].n > l[j].n || (l[i].n == l[j].n && l[i].k < l[j].k) })
	var b strings.Builder
	b.WriteString("## Errors\n\n| Error | Plays |\n|---|---|\n")
	for i, x := range l {
		if i == 20 {
			fmt.Fprintf(&b, "| … %d more kinds | |\n", len(l)-20)
			break
		}
		fmt.Fprintf(&b, "| `%s` | %d |\n", strings.ReplaceAll(x.k, "|", "/"), x.n)
	}
	return b.String()
}

func utc(ms int64) string {
	if ms == 0 {
		return "–"
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04:05")
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}
