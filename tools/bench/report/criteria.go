package report

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Status of one criterion.
const (
	Pass        = "pass"
	PassScaled  = "pass (scaled)"
	Fail        = "FAIL"
	NotMeasured = "not measured"
	Info        = "info"
)

// Targets of plan 21 §12.
const (
	TargetAvailability = 0.999
	TargetZapHot       = 1.2 // s, p95
	TargetZapCold      = 4.0 // s, p95
	TargetRebuffer     = 0.005
	TargetDetectHot    = 1.5 // s
	TargetDetectNormal = 2.5 // s
	TargetRecover      = 1.0 // s
	TargetPause        = 3.5 // s
	TargetMemChannel   = 4.0 // MB per channel
	TargetMemWorker    = 24  // MB per worker (50 channels)
	SoakHours          = 72
	HLSMinutes         = 30
	// DetectSlack allows for the poll and timer granularity on top of the
	// stall timer itself.
	DetectSlack = 0.2 // s
	// MinSample: fewer measurements than this make a pass "scaled".
	MinSample = 20
)

// Row is one line of the criteria table.
type Row struct {
	Criterion, Target, Measured, Status, Note, Chart string
}

// Evaluate checks the run against every row of §12.
func Evaluate(d *Data) []Row {
	start, stop := d.Span()
	runMS := stop - start
	scenario := d.Scenario()
	faultCh := FaultChannels(d.Src)
	upgrades := UpgradeWindows(d.Events, 90_000)
	var rows []Row

	// availability
	{
		a := Availability(d.Agents, d.Src)
		r := Row{Criterion: "Channel availability (while the source delivers)", Target: "≥ 99.9 % / month", Chart: "availability.png"}
		if math.IsNaN(a.Ratio) {
			r.Measured, r.Status = "no collector data", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("%s of %s channel time with viewers (%s down, %s left out around source faults)",
				pct(a.Ratio), dur(a.UpMS+a.DownMS), dur(a.DownMS), dur(a.ExcludedMS))
			r.Status = judge(a.Ratio >= TargetAvailability, runMS < 30*24*3600*1000)
			r.Note = "a run shorter than a month is scaled"
		}
		rows = append(rows, r)
	}

	// zapping
	for _, hot := range []bool{true, false} {
		z := Zap(d.Plays, hot)
		name, target, limit := "Zapping p95, hot channel", "≤ 1.2 s", TargetZapHot
		if !hot {
			name, target, limit = "Zapping p95, cold channel (on demand)", "≤ 4 s", TargetZapCold
		}
		r := Row{Criterion: name, Target: target, Chart: "zapping.png"}
		if z.N == 0 {
			r.Measured, r.Status = "no plays", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("p95 %s, p50 %s, max %s over %d plays, %d without picture", secs(z.P95), secs(z.P50), secs(z.Max), z.N, z.Failed)
			var parts []string
			for _, f := range []string{"ts", "hls"} {
				if zf := ZapOf(d.Plays, hot, f); zf.N > 0 {
					parts = append(parts, fmt.Sprintf("%s p95 %s (%d)", strings.ToUpper(f), secs(zf.P95), zf.N))
				}
			}
			r.Measured += "; " + strings.Join(parts, ", ")
			r.Status = judge(z.P95 <= limit, z.N < MinSample)
			if z.N < MinSample {
				r.Note = fmt.Sprintf("fewer than %d plays", MinSample)
			}
		}
		rows = append(rows, r)
	}

	// rebuffer
	{
		ratio, stall, watch := Rebuffer(d.Plays, faultCh)
		r := Row{Criterion: "Rebuffer", Target: "≤ 0.5 % of watch time", Chart: "rebuffer.png"}
		if math.IsNaN(ratio) {
			r.Measured, r.Status = "no watch time", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("%s (%s stalled in %s watched)", pct(ratio), dur(stall), dur(watch))
			r.Status = judge(ratio <= TargetRebuffer, false)
			if len(faultCh) > 0 {
				r.Note = fmt.Sprintf("%d channels with scripted source faults left out", len(faultCh))
			}
		}
		rows = append(rows, r)
	}

	// detection and recovery
	det := Detections(d.Agents, d.Src, d.Nodes, d.Plays)
	{
		var hot, cold, rec []float64
		for _, x := range det {
			if x.Hot {
				hot = append(hot, float64(x.DetectMS)/1000)
			} else {
				cold = append(cold, float64(x.DetectMS)/1000)
			}
			if x.RecoverMS >= 0 {
				rec = append(rec, float64(x.RecoverMS)/1000)
			}
		}
		r := Row{Criterion: "Stall detection", Target: "1.5 s with viewers / 2.5 s without", Chart: "detection.png"}
		if len(det) == 0 {
			r.Measured, r.Status = "no scripted source silences", NotMeasured
		} else {
			ok := true
			r.Measured = ""
			if len(hot) > 0 {
				r.Measured += fmt.Sprintf("with viewers: p95 %s, max %s (%d)", secs(Percentile(hot, 95)), secs(Percentile(hot, 100)), len(hot))
				ok = ok && Percentile(hot, 95) <= TargetDetectHot+DetectSlack
			}
			if len(cold) > 0 {
				if r.Measured != "" {
					r.Measured += "; "
				}
				r.Measured += fmt.Sprintf("without: p95 %s, max %s (%d)", secs(Percentile(cold, 95)), secs(Percentile(cold, 100)), len(cold))
				ok = ok && Percentile(cold, 95) <= TargetDetectNormal+DetectSlack
			}
			r.Status = judge(ok, len(det) < MinSample)
			r.Note = fmt.Sprintf("from the source's last data to the agent's failure time; %.1f s allowed for timers", DetectSlack)
		}
		rows = append(rows, r)
		r = Row{Criterion: "Recovery (detection to the first packet)", Target: "≤ 1 s", Chart: "detection.png"}
		if len(rec) == 0 {
			r.Measured, r.Status = "no viewer gap across a detection", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("p95 %s, max %s (%d detections with TS viewers)", secs(Percentile(rec, 95)), secs(Percentile(rec, 100)), len(rec))
			r.Status = judge(Percentile(rec, 95) <= TargetRecover, len(rec) < MinSample)
			r.Note = "the viewers' next data after the agent's failure time (median over the viewers of that channel)"
		}
		rows = append(rows, r)
	}

	// user-visible pause
	{
		v := StallLengths(d.Plays)
		r := Row{Criterion: "Pause a viewer sees", Target: "≤ 3.5 s", Chart: "stalls.png"}
		if len(v) == 0 {
			r.Measured, r.Status = "no stall at all", Pass
			if len(d.Plays) == 0 {
				r.Status = NotMeasured
			}
		} else {
			mx := Percentile(v, 100)
			r.Measured = fmt.Sprintf("%d stalls: p95 %s, max %s", len(v), secs(Percentile(v, 95)), secs(mx))
			r.Status = judge(mx <= TargetPause, false)
		}
		rows = append(rows, r)
	}

	// upgrade
	{
		r := Row{Criterion: "Source drops during an agent upgrade", Target: "0"}
		if len(upgrades) == 0 {
			r.Measured, r.Status = "no upgrade in this run", NotMeasured
			if scenario == "upgrade" {
				r.Status = Fail
				r.Note = "the upgrade scenario ran without an upgrade event"
			}
		} else {
			closes, connects := SourceDrops(d.Src, upgrades)
			recon := 0
			for _, p := range d.Plays {
				for _, w := range upgrades {
					if p.Reconnects > 0 && p.Start <= w.To && p.End >= w.From {
						recon++
						break
					}
				}
			}
			r.Measured = fmt.Sprintf("%d upgrades: %d source connections ended, %d opened; %d viewers reconnected", len(upgrades), closes, connects, recon)
			r.Status = judge(closes == 0, false)
			if len(d.Src) == 0 {
				r.Status, r.Note = NotMeasured, "no test source events"
			}
			for _, e := range d.Events {
				if e.Name == "upgrade_done" && e.Detail != "" {
					r.Note = e.Detail
				}
			}
		}
		rows = append(rows, r)
	}

	// memory
	m := Memory(d.Agents, d.Procs)
	{
		r := Row{Criterion: "Processing memory per channel (RSS without buffers)", Target: "≤ 4 MB / channel", Chart: "memory.png"}
		if m.AtChannels == 0 {
			r.Measured, r.Status = fmt.Sprintf("no sample with %d channels running", minChannels), NotMeasured
		} else {
			r.Measured = fmt.Sprintf("%.2f MB at %d channels (anonymous RSS %.1f MB, buffers %.1f MB)", m.PerChannelMB, m.AtChannels, m.AgentAnonMB, m.BufferMB)
			r.Status = judge(m.PerChannelMB <= TargetMemChannel, false)
			r.Note = "the agent's anonymous RSS less the channel buffers, divided by the channels running, where the most channels ran (the runtime's fixed cost included)"
		}
		rows = append(rows, r)
		r = Row{Criterion: "Worker process memory", Target: "≤ ~24 MB / 50 channels", Chart: "memory.png"}
		if m.Workers == 0 {
			r.Measured, r.Status = "no worker process (no HTTPS/RTSP sources)", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("largest RSS %.1f MB (%d sessions)", m.WorkerMaxMB, m.WorkerAt)
			r.Status = judge(m.WorkerMaxMB <= TargetMemWorker, m.WorkerAt < 50)
			if m.WorkerAt < 50 {
				r.Note = "fewer than 50 sessions on the worker"
			}
		}
		rows = append(rows, r)
	}

	// buffer (info)
	{
		var mx float64
		for _, a := range d.Agents {
			if a.ChannelsRunning > 0 {
				mx = math.Max(mx, float64(a.BufferBytes)/float64(a.ChannelsRunning)/(1<<20))
			}
		}
		r := Row{Criterion: "Buffer", Target: "last IDR to now + 1 s, own budget", Status: Info}
		if mx == 0 {
			r.Measured, r.Status = "no collector data", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("largest mean buffer %.2f MB per running channel", mx)
			r.Note = "the buffer rule itself is covered by the engine's tests"
		}
		rows = append(rows, r)
	}

	// restarts
	{
		ar, wl := Restarts(d.Agents, d.Procs, upgrades)
		r := Row{Criterion: "72 h soak", Target: "0 restarts", Chart: "load.png"}
		if len(d.Agents) == 0 {
			r.Measured, r.Status = "no collector data", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("%d agent restarts, %d workers lost with sessions in %s", ar, wl, dur(runMS))
			r.Status = judge(ar == 0 && wl == 0, runMS < SoakHours*3600*1000)
			if runMS < SoakHours*3600*1000 {
				r.Note = "shorter than 72 h"
			}
		}
		rows = append(rows, r)
	}

	// HLS
	{
		var n, fatal int
		var longest int64
		for _, p := range d.Plays {
			if p.Fmt != "hls" || p.Aborted {
				continue
			}
			n++
			if p.Fatal {
				fatal++
			}
			longest = max(longest, p.End-p.Start)
		}
		r := Row{Criterion: "HLS 30 min automatic playback", Target: "0 fatal errors"}
		if n == 0 {
			r.Measured, r.Status = "no HLS plays", NotMeasured
		} else {
			r.Measured = fmt.Sprintf("%d fatal in %d HLS plays, longest %s", fatal, n, dur(longest))
			r.Status = judge(fatal == 0, longest < HLSMinutes*60*1000)
			if longest < HLSMinutes*60*1000 {
				r.Note = "no HLS play reached 30 min"
			}
		}
		rows = append(rows, r)
	}

	rows = append(rows, Row{Criterion: "Chaos tests", Target: "in CI; no release when red", Status: Info,
		Measured: "not part of a bench run", Note: "scripts/ci.sh runs internal/engine/chaos and the agent's TestChaos*"})
	return rows
}

func judge(ok, scaled bool) string {
	switch {
	case !ok:
		return Fail
	case scaled:
		return PassScaled
	}
	return Pass
}

func secs(s float64) string {
	if math.IsInf(s, 1) {
		return "∞"
	}
	if math.IsNaN(s) {
		return "–"
	}
	if s < 1 {
		return fmt.Sprintf("%.3f s", s)
	}
	return fmt.Sprintf("%.2f s", s)
}

func dur(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%.1f h", d.Hours())
	case d >= time.Minute:
		return fmt.Sprintf("%.1f min", d.Minutes())
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}
