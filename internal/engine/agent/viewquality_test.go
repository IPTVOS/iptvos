package agent

import (
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// An HLS session's segment requests: a player at the live edge is neither
// late nor misses anything; one that falls back is late; one that leaves
// segments out missed them.
func TestSegmentQuality(t *testing.T) {
	l := &LB{}
	sid := newSID()
	st := func(newest uint64) hls.Status {
		return hls.Status{MediaSequence: newest - 5, Segments: 6, TargetDuration: 4, SegmentSeconds: 4}
	}
	report := func() uplink.ReportSession {
		rs := uplink.ReportSession{Session: sid}
		l.qualityReport(&rs)
		return rs
	}
	for seq := uint64(100); seq < 110; seq++ { // always the newest one
		l.noteSegment(sid, seq, st(seq))
		l.noteSegment(sid, seq, st(seq)) // a range request for the same one
	}
	if rs := report(); rs.LagMS != 0 || rs.Late != 0 || rs.Missed != 0 {
		t.Fatalf("a player at the live edge: %+v", rs)
	}
	l.noteSegment(sid, 110, st(115)) // five behind
	if rs := report(); rs.LagMS != 20000 || rs.Late != 1 || rs.Missed != 0 {
		t.Fatalf("a player that fell back: %+v", rs)
	}
	l.noteSegment(sid, 114, st(115)) // left 111–113 out
	l.noteSegmentGone(sid)
	if rs := report(); rs.LagMS != 4000 || rs.Late != 1 || rs.Missed != 4 {
		t.Fatalf("a player that left segments out: %+v", rs)
	}
	l.noteSegment(sid, 5000, st(5000)) // away for long: one jump counts at most maxMissed
	if rs := report(); rs.Missed != 4+maxMissed {
		t.Fatalf("a long jump: %+v", rs)
	}
	var none *LB // an agent without Main
	none.noteSegment(sid, 1, st(1))
	none.noteSegmentGone(sid)
	none.noteReader(sid, nil)()
}
