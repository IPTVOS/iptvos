package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// What a viewer's bytes are compared with is the channel's output: a source
// that pads its stream (a null packet after every two) sends half as much
// again, and its viewers still get all there is for them.
func TestNeedIsTheOutput(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		null := make([]byte, ts.PacketSize)
		null[0], null[1], null[2], null[3] = 0x47, 0x1F, 0xFF, 0x10
		g, rc := &tstest.Gen{FPS: 100, ADTS: true}, http.NewResponseController(w)
		n := 0
		for r.Context().Err() == nil {
			b := g.Next()
			out := make([]byte, 0, 2*len(b))
			for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
				out = append(out, b[:ts.PacketSize]...)
				if n++; n%2 == 0 {
					out = append(out, null...)
				}
			}
			if _, err := w.Write(out); err != nil {
				return
			}
			_ = rc.Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	t.Cleanup(src.Close)
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, func(a *Agent) {
		a.ApplyChannels([]channel.Config{{ID: "demo", Num: testNum, Sources: []source.Spec{{URL: src.URL}}}})
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	v := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 1, testNum, "127.0.0.1"))
	var rs uplink.ReportSession
	var cs uplink.ChannelState
	waitUntil(t, "a megabyte for the viewer", 20*time.Second, func() bool {
		rep, _ := m.lastReport(7)
		for _, x := range rep.Sessions {
			if x.Session == v.sid {
				rs = x
			}
		}
		for _, x := range rep.ChannelStates {
			cs = x
		}
		return rs.NeedBytes > 1<<20 && cs.InBps > 0
	})
	if pct := rs.Bytes * 100 / rs.NeedBytes; pct < 95 || pct > 130 {
		t.Errorf("a viewer that takes everything has %d%% of what it needs (%d of %d bytes)", pct, rs.Bytes, rs.NeedBytes)
	}
	if need := rs.NeedBytes * 8 * 1000 / max(1, time.Since(rs.Started).Milliseconds()); need > cs.InBps*85/100 {
		t.Errorf("the output needs %d bit/s, the padded source sends %d: the padding was counted", need, cs.InBps)
	}
	if rs.LagMS > 3000 {
		t.Errorf("a viewer that reads everything is %d ms behind", rs.LagMS)
	}
}

// Where a connection began is reported with it: a viewer that starts seconds
// behind live is not late by them.
func TestStartIsReported(t *testing.T) {
	b := buffer.New(time.Second, 1<<20)
	defer b.Close()
	pkt := make([]byte, ts.PacketSize)
	b.Append(pkt, true)
	rd, ok := b.NewReader()
	if !ok {
		t.Fatal("no start point")
	}
	time.Sleep(1100 * time.Millisecond) // this far behind is where it begins
	b.Append(pkt, false)
	l := &LB{}
	sid := newSID()
	defer l.noteReader(sid, rd)()
	rs := uplink.ReportSession{Session: sid}
	l.qualityReport(&rs)
	if rs.StartMS < 1000 || rs.LagMS < rs.StartMS || rs.NeedBytes != 0 {
		t.Fatalf("began %d ms behind, is %d ms behind", rs.StartMS, rs.LagMS)
	}
}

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

// A viewer that gets a start buffer begins that far behind live, and the
// report says so: what it is behind then is no fault of its line.
func TestStartBufferIsReported(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, func(a *Agent) {
		ch := a.tab().configs["demo"]
		ch.Options.StartBuffer = 4
		a.ApplyChannels([]channel.Config{ch})
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	first := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 1, testNum, "127.0.0.1"))
	waitUntil(t, "seconds in the channel's buffer", 20*time.Second, func() bool { return first.bytes.Load() > 0 && ofSession(m, first.sid).NeedBytes > 2<<20 })
	v := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 2, testNum, "127.0.0.1"))
	waitUntil(t, "its report", 10*time.Second, func() bool { return ofSession(m, v.sid).StartMS > 0 })
	if rs := ofSession(m, v.sid); rs.StartMS < 3000 || rs.StartMS > 7000 {
		t.Errorf("began %d ms behind, want the channel's 4 s", rs.StartMS)
	}
}

func ofSession(m *testMain, sid string) uplink.ReportSession {
	rep, _ := m.lastReport(7)
	for _, x := range rep.Sessions {
		if x.Session == sid {
			return x
		}
	}
	return uplink.ReportSession{}
}
