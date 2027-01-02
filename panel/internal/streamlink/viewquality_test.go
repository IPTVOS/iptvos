package streamlink

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

type qualStep struct {
	bytes              int64 // sent in the five seconds
	need               int64 // what the output had for it in them; 0: full
	startMS            int64
	quietMS            int64
	skips, late, miss  int
	lagMS              int64
	idle, archive, hls bool
}

// qualityOf feeds one session's reports and returns the verdict after them.
func qualityOf(t *testing.T, steps []qualStep) ViewQuality {
	t.Helper()
	e := &Engine{chanInfo: map[string]liveChannel{"c7": {Name: "Seven"}}, live: map[uint32]*lbLive{}}
	at := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	s := uplink.ReportSession{Session: "a", Line: 5, Channel: 7, Started: at.Add(-time.Minute)}
	// the source sends a third more than the output carries (null packets, more audio tracks)
	states := []uplink.ChannelState{{ID: "c7", State: uplink.ChannelRunning, InBps: 4_000_000 * 4 / 3}}
	s.StartMS = steps[0].startMS
	e.qualityReport(1, uplink.Report{Protocol: uplink.ProtocolVersion, At: at, Sessions: []uplink.ReportSession{s}, ChannelStates: states}, at)
	for _, st := range steps {
		at = at.Add(5 * time.Second)
		s.Bytes += st.bytes
		s.Skips += st.skips
		s.Late += st.late
		s.Missed += st.miss
		s.LagMS, s.StartMS, s.Idle, s.Archive = st.lagMS, st.startMS, st.idle, st.archive
		if st.hls {
			s.QuietMS = max(st.quietMS, 1500)
		} else if st.need < 0 { // not reported
		} else if st.need > 0 {
			s.NeedBytes += st.need
		} else if !st.idle {
			s.NeedBytes += full
		}
		e.qualityReport(1, uplink.Report{Protocol: uplink.ProtocolVersion, At: at, Sessions: []uplink.ReportSession{s}, ChannelStates: states}, at)
	}
	return e.quality(1, "a", at)
}

func steps(n int, st qualStep) []qualStep {
	out := make([]qualStep, n)
	for i := range out {
		out[i] = st
	}
	return out
}

const full = 4_000_000 / 8 * 5 // what the channel needs in five seconds

func TestViewQuality(t *testing.T) {
	skipAfter := func(st qualStep) qualStep { st.skips = 1; return st }
	play := qualStep{bytes: full, lagMS: 300}
	hls := qualStep{bytes: full, hls: true}
	cases := []struct {
		name    string
		steps   []qualStep
		verdict string
		reason  string
	}{
		{"keeps up, and the source sends more than goes out", steps(12, qualStep{bytes: full, lagMS: 1500}), QualityGood, ""},
		{"too few reports", steps(2, play), "", ""},
		{"skipped once", append(steps(6, play), skipAfter(play)), QualityFair, QReasonSkips},
		{"skipped again and again", steps(6, skipAfter(play)), QualityPoor, QReasonSkips},
		{"an old skip is forgotten", append([]qualStep{{bytes: full, skips: 3}}, steps(12, play)...), QualityGood, ""},
		{"far behind", steps(6, qualStep{bytes: full, lagMS: 20_000}), QualityPoor, QReasonBehind},
		{"a little behind", steps(6, qualStep{bytes: full, lagMS: 8_000}), QualityFair, QReasonBehind},
		{"a start buffer of 8 s is not behind", steps(12, qualStep{bytes: full, lagMS: 8_000, startMS: 8_000}), QualityGood, ""},
		{"5 s with a keyframe every 4 s neither", steps(12, qualStep{bytes: full, lagMS: 9_200, startMS: 8_900}), QualityGood, ""},
		{"behind more than it began with", steps(12, qualStep{bytes: full, lagMS: 15_000, startMS: 8_000}), QualityFair, QReasonBehind},
		{"far behind where it began", steps(12, qualStep{bytes: full, lagMS: 24_000, startMS: 8_000}), QualityPoor, QReasonBehind},
		{"took the start into its own buffer, then fell behind", append(steps(3, qualStep{bytes: full, lagMS: 200, startMS: 8_000}), steps(9, qualStep{bytes: full, lagMS: 7_500, startMS: 8_000})...), QualityFair, QReasonBehind},
		{"goes on 20 s later after a pause", append(append(steps(6, play), steps(4, qualStep{lagMS: 20_000})...), steps(6, qualStep{bytes: full, lagMS: 20_000})...), QualityGood, ""},
		{"takes three quarters", steps(8, qualStep{bytes: full * 3 / 4}), QualityPoor, QReasonRate},
		{"takes nine tenths", steps(8, qualStep{bytes: full * 9 / 10}), QualityFair, QReasonRate},
		{"a copy of the channel with fewer bytes", steps(8, qualStep{bytes: full / 4, need: full / 4}), QualityGood, ""},
		{"HLS: rate and lag say nothing", steps(8, qualStep{bytes: full / 2, lagMS: 18_000, hls: true}), QualityGood, ""},
		{"HLS: segments left out", steps(4, qualStep{bytes: full, miss: 1, hls: true}), QualityPoor, QReasonSegments},
		{"HLS: asked late", append(steps(4, hls), steps(2, qualStep{bytes: full, late: 1, hls: true})...), QualityFair, QReasonSegments},
		{"paused, its connection closed", append(steps(6, qualStep{bytes: full / 10}), qualStep{idle: true}), "", ""},
		{"paused, its connection open", append(steps(6, play), qualStep{lagMS: 5_000}), "", ""},
		{"goes on after a pause", append(append(steps(6, play), steps(2, qualStep{lagMS: 9_000})...), append([]qualStep{skipAfter(play)}, steps(3, play)...)...), QualityGood, ""},
		{"HLS: paused for a short while", append(steps(6, hls), qualStep{hls: true, quietMS: 14_000}), "", ""},
		{"HLS: goes on after a pause", append(append(steps(6, hls), qualStep{hls: true, idle: true}), append([]qualStep{{bytes: full, hls: true, miss: 10}}, steps(3, hls)...)...), QualityGood, ""},
		{"HLS: and leaves segments out again", append(append(steps(6, hls), qualStep{hls: true, idle: true}), steps(5, qualStep{bytes: full, hls: true, miss: 1})...), QualityPoor, QReasonSegments},
		{"nothing to compare with (an older agent, a Direct Stream)", steps(8, qualStep{bytes: full, need: -1}), "", ""},
		{"a recording", steps(8, qualStep{bytes: full / 10, archive: true}), "", ""},
	}
	for _, c := range cases {
		got := qualityOf(t, c.steps)
		if got.Verdict != c.verdict || got.Reason != c.reason {
			t.Errorf("%s: %s/%s (%+v), want %s/%s", c.name, got.Verdict, got.Reason, got, c.verdict, c.reason)
		}
	}
}

// A session that goes on over another connection: what its reader had before
// says nothing of the new one.
func TestViewQualityNewConnection(t *testing.T) {
	e := &Engine{chanInfo: map[string]liveChannel{}, live: map[uint32]*lbLive{}}
	at := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	s := uplink.ReportSession{Session: "a", Line: 5, Channel: 7, Started: at.Add(-time.Hour)}
	for i := range 14 {
		at = at.Add(5 * time.Second)
		s.Bytes += full
		if s.NeedBytes += full; i == 8 {
			s.NeedBytes = full / 2
		}
		e.qualityReport(1, uplink.Report{Protocol: uplink.ProtocolVersion, At: at, Sessions: []uplink.ReportSession{s}}, at)
	}
	if q := e.quality(1, "a", at); q.Verdict != QualityGood || q.RatePct < 95 || q.RatePct > 105 {
		t.Fatalf("%+v", q)
	}
}

// An agent that reports no bytes is not judged, and sessions that ended are forgotten.
func TestViewQualityOlderAgentAndSweep(t *testing.T) {
	e := &Engine{chanInfo: map[string]liveChannel{}, live: map[uint32]*lbLive{}}
	at := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	sess := []uplink.ReportSession{{Session: "a", Line: 5, Channel: 7, Started: at}}
	e.qualityReport(1, uplink.Report{Protocol: adminProtocol - 1, At: at, Sessions: sess}, at)
	if len(e.qual.by) != 0 {
		t.Fatal("an older agent's sessions are tracked")
	}
	e.qualityReport(1, uplink.Report{Protocol: uplink.ProtocolVersion, At: at, Sessions: sess}, at)
	for i := 1; i <= 40; i++ {
		at = at.Add(5 * time.Second)
		e.qualityReport(1, uplink.Report{Protocol: uplink.ProtocolVersion, At: at}, at)
	}
	if len(e.qual.by) != 0 {
		t.Fatalf("%d ended sessions kept", len(e.qual.by))
	}
}

// One viewer's bad line does not make a server bad; many poor viewers do.
func TestQualitySummary(t *testing.T) {
	e := &Engine{chanInfo: map[string]liveChannel{"c7": {Name: "Seven"}}, live: map[uint32]*lbLive{}, servers: map[uint32]Server{1: {ID: 1, Name: "one"}, 2: {ID: 2, Name: "two"}}}
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	var rep [3]uplink.Report
	for lb := uint32(1); lb <= 2; lb++ {
		for i := 0; i < 9; i++ {
			rep[lb].Sessions = append(rep[lb].Sessions, uplink.ReportSession{Session: fmt.Sprint(i), Line: uint64(10*lb) + uint64(i), Channel: 7, Started: at.Add(-time.Hour), IP: fmt.Sprintf("198.51.100.%d", i)})
		}
	}
	for n := 0; n <= 8; n++ {
		at = at.Add(5 * time.Second)
		for lb := uint32(1); lb <= 2; lb++ {
			r := &rep[lb]
			r.Protocol, r.At = uplink.ProtocolVersion, at
			for i := range r.Sessions {
				r.Sessions[i].Bytes += full
				r.Sessions[i].NeedBytes += full
				if n > 0 && ((lb == 1 && i == 0) || (lb == 2 && i < 5)) {
					r.Sessions[i].Skips++
				}
			}
			e.qualityReport(lb, *r, time.Now())
			e.live[lb] = &lbLive{connected: true, repAt: time.Now(), rep: *r}
		}
	}
	sum := e.QualitySummary(nil)
	if len(sum.Servers) != 2 || sum.Poor != 6 || sum.Good != 12 || !sum.Judged {
		t.Fatalf("%+v", sum)
	}
	for _, g := range sum.Servers {
		if want := g.Server == 2; g.Bad != want {
			t.Errorf("server %d: bad = %v (%+v)", g.Server, g.Bad, g)
		}
	}
	// a reseller's own lines only
	own := e.QualitySummary(map[int64]bool{10: true, 11: true})
	if own.Poor != 1 || own.Good != 1 {
		t.Fatalf("own lines: %+v", own)
	}
}

// What a report costs with many viewers.
func BenchmarkQualityReport(b *testing.B) {
	e := &Engine{chanInfo: map[string]liveChannel{}, live: map[uint32]*lbLive{}}
	at := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	rep := uplink.Report{Protocol: uplink.ProtocolVersion}
	for c := 0; c < 2000; c++ {
		id := fmt.Sprintf("c%d", c+1)
		e.chanInfo[id] = liveChannel{Name: id}
		rep.ChannelStates = append(rep.ChannelStates, uplink.ChannelState{ID: id, State: uplink.ChannelRunning, InBps: 4_000_000})
	}
	for i := 0; i < 50_000; i++ {
		rep.Sessions = append(rep.Sessions, uplink.ReportSession{Session: fmt.Sprintf("s%06d", i), Line: uint64(i + 1), Channel: uint64(i%2000 + 1), Started: at})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		at = at.Add(5 * time.Second)
		rep.At = at
		for i := range rep.Sessions {
			rep.Sessions[i].Bytes += full
			rep.Sessions[i].NeedBytes += full
		}
		e.qualityReport(1, rep, at)
	}
}
