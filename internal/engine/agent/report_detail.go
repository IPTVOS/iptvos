package agent

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The report's channel and process detail (protocol 6, #73): the panel's
// dashboard and process view.

// maxRestartMarks caps the failure times kept per channel for the 24 h count.
const maxRestartMarks = 1000

// meter keeps what the detail needs from one report to the next: the byte
// counters for the rates and the failure times of the last 24 h.
type meter struct {
	mu    sync.Mutex
	at    time.Time                   // the last report
	in    map[*channel.Channel]uint64 // bytes read, per running channel (a new channel starts at 0)
	out   map[string]uint64           // bytes sent, per channel id (counts on over restarts)
	fails map[*channel.Channel]uint64 // failures seen, per running channel
	marks map[string][]time.Time      // failure times of the last 24 h, per channel id
	probe map[*channel.Channel]probed // the output's tracks, per running channel (protocol 7)
	din   map[string]uint64           // bytes read, per Direct Stream channel with viewers (direct.go)
}

// probed is a channel's last probe.
type probed struct {
	at       time.Time
	pmt      uint8  // the output's PMT version then
	joints   uint64 // its joints then (a new source may bring another picture size)
	complete bool
	tracks   *uplink.Tracks
}

// Probing (#82): how much of the output is read, how soon an incomplete
// probe (a stream with no parameter sets yet) is tried again, and how often
// a complete one is read again anyway.
const (
	probeBytes = 2 << 20
	probeRetry = 30 * time.Second
	probeAgain = 10 * time.Minute
	// probesPerReport caps the probes of one report (an agent that starts
	// with many channels running probes them over several reports)
	probesPerReport = 16
)

// probeDue tells whether a channel's output is probed now.
func probeDue(p probed, seen bool, st channel.Status, now time.Time) bool {
	switch {
	case !seen:
		return true
	case p.pmt != st.PMTVersion || p.joints != st.Joints:
		return true
	case p.tracks == nil: // nothing to read yet (no start point): the next report
		return true
	case !p.complete:
		return now.Sub(p.at) >= probeRetry
	}
	return now.Sub(p.at) >= probeAgain
}

// tracksOf turns a probe into the report's tracks (nil: nothing read).
func tracksOf(r probe.Result) *uplink.Tracks {
	if r.Video == nil && len(r.Audio) == 0 {
		return nil
	}
	t := &uplink.Tracks{}
	if v := r.Video; v != nil {
		t.Video = &uplink.VideoTrack{Codec: v.Codec, Width: v.Width, Height: v.Height, FPS: v.FPS, Profile: v.Profile}
	}
	for _, a := range r.Audio {
		t.Audio = append(t.Audio, uplink.AudioTrack{Codec: a.Codec, Language: a.Language, Channels: a.Channels, SampleRate: a.SampleRate})
	}
	for _, x := range r.Subtitles {
		t.Subtitles = append(t.Subtitles, uplink.SubtitleTrack{Codec: x.Codec, Language: x.Language})
	}
	return t
}

// failureFresh is how long after its last failure a channel without a
// playing source counts as down (later: starting, an ordinary reconnect).
const failureFresh = 30 * time.Second

// channelState is the state of a started channel as the report says it.
func channelState(st channel.Status, now time.Time) (state, reason string) {
	if st.ActiveSource >= 0 {
		return uplink.ChannelRunning, ""
	}
	open := len(st.BreakerOpen) > 0
	for _, b := range st.BreakerOpen {
		open = open && b
	}
	switch {
	case open:
		return uplink.ChannelDown, uplink.ReasonBreakerOpen
	case st.Failures > 0 && now.Sub(st.LastFailedAt) < failureFresh:
		return uplink.ChannelDown, uplink.ReasonSourceFailed
	}
	return uplink.ChannelStarting, ""
}

// bps is the rate of a counter that went from prev to cur in dt; a counter
// that went back (restarted) counts from zero.
func bps(prev, cur uint64, dt time.Duration) int64 {
	if dt <= 0 {
		return 0
	}
	d := cur
	if cur >= prev {
		d = cur - prev
	}
	return int64(float64(d) * 8 / dt.Seconds())
}

// keepMarks drops the times older than 24 h and caps the list.
func keepMarks(m []time.Time, now time.Time) []time.Time {
	cut := now.Add(-24 * time.Hour)
	i := 0
	for i < len(m) && m[i].Before(cut) {
		i++
	}
	m = m[i:]
	if len(m) > maxRestartMarks {
		m = m[len(m)-maxRestartMarks:]
	}
	return m
}

// inputOf is a channel's input meter as the report and the status page
// carry it.
func inputOf(in channel.Input) *uplink.ChannelInput {
	return &uplink.ChannelInput{Seconds: in.Seconds, Lost: in.Lost, Dropped: in.Dropped, Flagged: in.Flagged, Realigned: in.Realigned}
}

// detailReport adds the channel states, the processes and the rates to a
// report.
func (a *Agent) detailReport(rep *uplink.Report, now time.Time) {
	a.mu.Lock()
	running := make(map[string]*channel.Channel, len(a.running))
	for id, c := range a.running {
		running[id] = c
	}
	a.mu.Unlock()
	pids := map[string]int{}
	var procs []uplink.ProcessState
	for _, w := range a.Workers() {
		for _, ch := range w.Channels {
			pids[ch] = w.PID
		}
		procs = append(procs, uplink.ProcessState{PID: w.PID, Kind: "worker", RSSBytes: rss(w.PID), Channels: len(w.Channels), Sessions: w.Sessions})
	}

	m := &a.meter
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.in == nil {
		m.in, m.out, m.fails, m.marks = map[*channel.Channel]uint64{}, map[string]uint64{}, map[*channel.Channel]uint64{}, map[string][]time.Time{}
	}
	probes := map[*channel.Channel]probed{}
	nprobe := 0
	dt := time.Duration(0)
	if !m.at.IsZero() {
		dt = now.Sub(m.at)
	}
	in, out, fails := map[*channel.Channel]uint64{}, map[string]uint64{}, map[*channel.Channel]uint64{}
	own := 0
	for id, c := range running {
		st := c.Status()
		if !st.Running {
			continue
		}
		cs := uplink.ChannelState{ID: id, Viewers: st.Viewers, Source: st.ActiveSource, Sources: len(st.BreakerOpen),
			WorkerPID: pids[id], LastFailure: st.LastFailure, Failures: st.Failures,
			FirstPictureMS: st.FirstPicture.Milliseconds()}
		if st.LastFailure != "" {
			cs.FailedSource = st.FailedSource
		}
		p, seen := m.probe[c]
		if st.ActiveSource >= 0 && nprobe < probesPerReport && probeDue(p, seen, st, now) {
			nprobe++
			r := probe.Probe(c.Peek(probeBytes))
			p = probed{at: now, pmt: st.PMTVersion, joints: st.Joints, complete: r.Complete, tracks: tracksOf(r)}
			seen = true
		}
		if seen {
			probes[c] = p
			cs.Tracks = p.tracks
		}
		cs.State, cs.Reason = channelState(st, now)
		cs.TranscodeSlow = a.transcodeSlow.has(id)
		if cs.State == uplink.ChannelRunning {
			if q := c.Quality(); q != (channel.Quality{}) || a.sourceLoops(id, now) > 0 {
				// a converted channel's loops show in its source, before FFmpeg
				q.Loops = max(q.Loops, a.sourceLoops(id, now))
				cs.Quality = &uplink.ChannelQuality{Frozen: q.Frozen, NoAudio: q.NoAudio, Silent: q.Silent, Loops: q.Loops}
			}
			if in := st.Input; in.Damaged() {
				cs.Input = inputOf(in)
			}
		}
		cs.LastFailure = redactURLs(cs.LastFailure)
		if !st.Since.IsZero() {
			cs.UptimeSeconds = int64(now.Sub(st.Since).Seconds())
		}
		if cs.WorkerPID == 0 {
			own++
		}
		// failures since the last report: one mark each, at this report
		prev, seen := m.fails[c]
		if seen && st.Failures > prev {
			for range min(st.Failures-prev, maxRestartMarks) {
				m.marks[id] = append(m.marks[id], now)
			}
		} else if !seen && st.Failures > 0 {
			for range min(st.Failures, maxRestartMarks) {
				m.marks[id] = append(m.marks[id], now)
			}
		}
		fails[c] = st.Failures
		m.marks[id] = keepMarks(m.marks[id], now)
		cs.Restarts24h = len(m.marks[id])

		var o uint64
		if p := a.tab().bytesOut[id]; p != nil {
			o = p.Load()
		}
		in[c], out[id] = st.BytesIn, o
		if dt > 0 {
			if p, ok := m.in[c]; ok {
				cs.InBps = bps(p, st.BytesIn, dt)
			}
			if p, ok := m.out[id]; ok {
				cs.OutBps = bps(p, o, dt)
			}
		}
		rep.InBps += cs.InBps
		rep.OutBps += cs.OutBps
		rep.ChannelStates = append(rep.ChannelStates, cs)
	}
	rep.ChannelStates = append(rep.ChannelStates, a.noRoom()...)
	for id, mk := range m.marks { // channels that stopped keep their count for a day
		if _, ok := out[id]; !ok {
			if mk = keepMarks(mk, now); len(mk) == 0 {
				delete(m.marks, id)
			} else {
				m.marks[id] = mk
			}
		}
	}
	din := map[string]uint64{}
	a.directReport(rep, m.din, m.out, din, out, now, dt)
	m.at, m.in, m.out, m.fails, m.probe, m.din = now, in, out, fails, probes, din
	rep.Processes = append([]uplink.ProcessState{{PID: os.Getpid(), Kind: "agent", RSSBytes: rss(os.Getpid()), Channels: own}}, procs...)
}

var urlRe = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"']+`)

// redactURLs keeps only the scheme and host of the URLs in an error (a
// provider's user name and password often sit in the path).
func redactURLs(s string) string {
	return urlRe.ReplaceAllStringFunc(s, sourceAddress)
}

// rss is a process's resident memory in bytes from /proc (0 where there is
// none, as on macOS).
func rss(pid int) int64 {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	pages, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return 0
	}
	return pages * int64(os.Getpagesize())
}

// transcodeReport adds what this server converts with and what its
// conversions take: the server's part, and each converted channel's.
func (a *Agent) transcodeReport(rep *uplink.Report, now time.Time) {
	a.ff.Detect() // the first report starts the look for cards; it is told when it is done
	st := a.ff.State(now)
	tr := &uplink.TranscodeReport{Detected: st.Detected, Running: st.Running, Qualities: st.Extras, CPUPct: round1(st.CPU)}
	for _, c := range st.Cards {
		tc := uplink.TranscodeCard{Kind: c.Kind, Name: c.Name, Driver: c.Driver, Codecs: c.Codecs, Why: c.Why, MaxSessions: c.Max, InUse: c.InUse}
		if c.Sessions >= 0 {
			tc.Sessions = &c.Sessions
		}
		if c.Load >= 0 {
			tc.LoadPct = &c.Load
		}
		tr.Cards = append(tr.Cards, tc)
	}
	for i := range rep.ChannelStates {
		cs := &rep.ChannelStates[i]
		if j, ok := st.Jobs[cs.ID]; ok {
			cs.Transcode = &uplink.ChannelTranscode{Encoder: j.Encoder, Note: j.Note, Detail: j.Detail, CPUPct: round1(j.CPU)}
			if j.Encoder == "" {
				tr.PassedOn++
			}
		}
	}
	rep.Transcode = tr
	a.renditionReport(rep)
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
