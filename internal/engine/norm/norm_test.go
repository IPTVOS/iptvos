package norm

import (
	"bytes"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

type sink struct {
	out    []byte
	starts []int // packet index of each start mark
}

func (s *sink) emit(p []byte, start bool) {
	if start {
		s.starts = append(s.starts, len(s.out)/ts.PacketSize)
	}
	s.out = append(s.out, p...)
}

// feed writes b one packet at a time through a reused buffer, as a reader
// would: held packets must survive the reuse.
func feed(n *Normalizer, b []byte) {
	var scratch [ts.PacketSize]byte
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		copy(scratch[:], b[i:i+ts.PacketSize])
		n.Write(scratch[:])
		for j := range scratch {
			scratch[j] = 0
		}
	}
}

func TestFirstSessionKeepsSourceTimeline(t *testing.T) {
	g := &tstest.Gen{Base: 1_000_000}
	var s sink
	n := New(Options{}, s.emit)
	feed(n, g.Frames(60))
	r, err := tstest.Check(s.out, OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if r.FirstDTS != 1_000_000 {
		t.Fatalf("first DTS %d, want the source's 1000000", r.FirstDTS)
	}
	if len(s.starts) == 0 || s.starts[0] != 0 {
		t.Fatalf("output must begin with a start point, starts=%v", s.starts)
	}
	if p := s.out[:ts.PacketSize]; ts.PID(p) != ts.PIDPAT {
		t.Fatal("first packet is not the PAT")
	}
	for pid := range r.PIDs {
		switch pid {
		case ts.PIDPAT, OutPMTPID, OutFirstPID, OutFirstPID + 1:
		default:
			t.Fatalf("unexpected output PID %#x", pid)
		}
	}
	if r.Keyframes != 3 {
		t.Fatalf("keyframes %d, want 3", r.Keyframes)
	}
}

func TestJointContinuesTimeline(t *testing.T) {
	a := &tstest.Gen{Base: 5_000_000}
	// the second source: other PIDs, a timeline near the 33-bit wrap, and
	// it starts in the middle of a GOP
	b := &tstest.Gen{Base: ts.TimeMask - 30_000, PMTPID: 0x300, VideoPID: 0x301, AudioPID: 0x302}
	var s sink
	n := New(Options{}, s.emit)
	feed(n, a.Frames(40))
	before := len(s.out)
	lastA, _ := tstest.Check(s.out, OutFirstPID, 0x1B)

	b.Frames(10) // dropped: the session joins mid-GOP
	mid := b.Frames(5)
	n.NewSession()
	feed(n, mid) // no PAT/PMT/keyframe yet in this part: nothing may come out
	if len(s.out) != before {
		t.Fatalf("%d packets before the new session's keyframe", (len(s.out)-before)/ts.PacketSize)
	}
	feed(n, b.Frames(60))
	r, err := tstest.Check(s.out, OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	firstB := r.DTS[len(lastA.DTS)]
	if got := ts.Diff(firstB, lastA.LastDTS); got < 3600 || got > 3600+90_000 {
		t.Fatalf("joint gap %d ticks, want the guard (3600) plus at most the PCR margin", got)
	}
	if st := n.Stats(); st.Joints != 1 || st.PMTVersion != 0 {
		t.Fatalf("stats %+v: one joint, same PMT version", st)
	}
	if len(r.PMTVers) == 0 {
		t.Fatal("no PMT")
	}
}

func TestPMTVersionRisesWhenStreamsChange(t *testing.T) {
	a := &tstest.Gen{Base: 90_000}
	b := &tstest.Gen{Base: 7_000_000, VideoType: 0x24}
	var s sink
	n := New(Options{}, s.emit)
	feed(n, a.Frames(30))
	n.NewSession()
	feed(n, b.Frames(30))
	if v := n.Stats().PMTVersion; v != 1 {
		t.Fatalf("PMT version %d, want 1 after H.264 -> HEVC", v)
	}
	r, err := tstest.Check(s.out, OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if r.PMTVers[0] != 0 || r.PMTVers[len(r.PMTVers)-1] != 1 {
		t.Fatalf("PMT versions in output %v", r.PMTVers)
	}
}

func TestReconnectSameSourceKeepsOutputMonotonic(t *testing.T) {
	// the same source reconnects and restarts its own clock at zero
	a := &tstest.Gen{Base: 50_000_000}
	var s sink
	n := New(Options{}, s.emit)
	feed(n, a.Frames(50))
	for i := 0; i < 3; i++ {
		n.NewSession()
		feed(n, (&tstest.Gen{}).Frames(50))
	}
	r, err := tstest.Check(s.out, OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if n.Stats().Joints != 3 || r.Keyframes != 8 {
		t.Fatalf("joints %d keyframes %d", n.Stats().Joints, r.Keyframes)
	}
}

func TestDropsTransportErrorsAndGarbage(t *testing.T) {
	a := &tstest.Gen{}
	in := a.Frames(30)
	in[ts.PacketSize*5+1] |= 0x80 // TEI on one packet
	var s sink
	n := New(Options{}, s.emit)
	n.Write(append(bytes.Repeat([]byte{0xAB}, ts.PacketSize), in...))
	if _, err := tstest.Check(s.out, OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	if n.Stats().Dropped == 0 {
		t.Fatal("nothing dropped")
	}
}

func TestJointWithAudioMuxedAheadStaysMonotonic(t *testing.T) {
	a := &tstest.Gen{Base: 5_000_000}
	b := &tstest.Gen{Base: 900_000, AudioSkew: -45_000} // audio 0.5 s before its video
	var s sink
	n := New(Options{}, s.emit)
	feed(n, a.Frames(40))
	n.NewSession()
	feed(n, b.Frames(60))
	r, err := tstest.Check(s.out, OutFirstPID, 0x1B) // checks every PID's DTS
	if err != nil {
		t.Fatal(err)
	}
	if r.PIDs[OutFirstPID+1] < 60 {
		t.Fatalf("audio packets %d: audio must continue after the joint", r.PIDs[OutFirstPID+1])
	}
}

// TestJointDoesNotOverlapAudio: after a joint the new session's first audio
// PES may start after the last one's start but before it ended; it is
// dropped, so no audio frame is played twice (decoders reject that).
func TestJointDoesNotOverlapAudio(t *testing.T) {
	a := &tstest.Gen{Base: 5_000_000}
	b := &tstest.Gen{Base: 900_000, AudioSkew: -1800} // audio half a frame before its video
	checkNoAudioOverlap(t, a, b)
}

// TestJointKeepsWholeKeyframeBelow25FPS: the step rule is not applied to the
// key stream (the guard is less than a frame at 24 or 15 fps).
func TestJointKeepsWholeKeyframeBelow25FPS(t *testing.T) {
	for _, fps := range []int{24, 15} {
		a := &tstest.Gen{Base: 5_000_000, FPS: fps, GOP: fps}
		b := &tstest.Gen{Base: 900_000, FPS: fps, GOP: fps}
		var s sink
		n := New(Options{}, s.emit)
		feed(n, a.Frames(2*fps))
		n.NewSession()
		mark := len(s.out)
		src := b.Frames(fps)
		feed(n, src)
		want, got := 0, 0
		for i := 0; i+ts.PacketSize <= len(src); i += ts.PacketSize {
			if ts.PID(src[i:]) == 0x101 {
				want++
			}
		}
		for i := mark; i+ts.PacketSize <= len(s.out); i += ts.PacketSize {
			if ts.PID(s.out[i:]) == OutFirstPID {
				got++
			}
		}
		if got != want {
			t.Fatalf("%d fps: %d of %d video packets after the joint", fps, got, want)
		}
		if _, err := tstest.Check(s.out, OutFirstPID, 0x1B); err != nil {
			t.Fatal(err)
		}
		checkNoAudioOverlap(t, &tstest.Gen{Base: 5_000_000, FPS: fps, GOP: fps}, &tstest.Gen{Base: 900_000, FPS: fps, GOP: fps, AudioSkew: -1800})
	}
}

func checkNoAudioOverlap(t *testing.T, a, b *tstest.Gen) {
	t.Helper()
	var s sink
	n := New(Options{}, s.emit)
	feed(n, a.Frames(40))
	n.NewSession()
	feed(n, b.Frames(60))
	if _, err := tstest.Check(s.out, OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	var last int64 = -1
	for i := 0; i+ts.PacketSize <= len(s.out); i += ts.PacketSize {
		p := s.out[i : i+ts.PacketSize]
		if ts.PID(p) != OutFirstPID+1 || !ts.PUSI(p) {
			continue
		}
		_, dts, ok := ts.PESTimes(p)
		if !ok {
			continue
		}
		if last >= 0 && ts.Diff(dts, last) < a.FrameTicks() {
			t.Fatalf("audio PES at %d starts %d ticks after the one at %d, which lasts %d", dts, ts.Diff(dts, last), last, a.FrameTicks())
		}
		last = dts
	}
}

// TestJointKeepsShorterAudioSteps: the overlap rule after a joint stops at
// a PID's first PES that goes out. An HLS audio rendition's PES vary in
// length (a short one ends each segment); the old session's last step must
// not drop the new session's shorter ones (it dropped about 0.4 s of audio
// a second for the 3 s window).
func TestJointKeepsShorterAudioSteps(t *testing.T) {
	a := &tstest.Gen{Base: 5_000_000}
	b := &tstest.Gen{Base: 900_000}
	var s sink
	n := New(Options{}, s.emit)
	// the old session's audio has every other PES: its step is two frames
	old, drop, k := a.Frames(40), false, 0
	var kept []byte
	for i := 0; i+ts.PacketSize <= len(old); i += ts.PacketSize {
		p := old[i : i+ts.PacketSize]
		if ts.PID(p) == a.AudioPID && ts.PUSI(p) {
			drop, k = k%2 == 1, k+1
		}
		if ts.PID(p) == a.AudioPID && drop {
			continue
		}
		kept = append(kept, p...)
	}
	feed(n, kept)
	n.NewSession()
	feed(n, b.Frames(60))
	in, out := 0, 0
	for i := 0; i+ts.PacketSize <= len(s.out); i += ts.PacketSize {
		if p := s.out[i : i+ts.PacketSize]; ts.PID(p) == OutFirstPID+1 && ts.PUSI(p) {
			out++
		}
	}
	for i := 0; i+ts.PacketSize <= len(kept); i += ts.PacketSize {
		if p := kept[i : i+ts.PacketSize]; ts.PID(p) == a.AudioPID && ts.PUSI(p) {
			in++
		}
	}
	// the new session's 60 audio PES, less at most the first (it may
	// overlap the old session's last one)
	if got := out - in; got < 59 {
		t.Fatalf("%d of the new session's 60 audio PES went out", got)
	}
}

func TestKeyframeDecidedAcrossPackets(t *testing.T) {
	// the IDR slice comes three packets after the PES start: the held path
	g := &tstest.Gen{PreKey: 500}
	var s sink
	n := New(Options{}, s.emit)
	feed(n, g.Frames(60))
	if _, err := tstest.Check(s.out, OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	if len(s.starts) != 3 || n.Stats().Keyframes != 3 {
		t.Fatalf("starts %d keyframes %d, want 3", len(s.starts), n.Stats().Keyframes)
	}
	// each start point is PAT, PMT, then the held keyframe packet
	for _, i := range s.starts {
		if p := s.out[(i+2)*ts.PacketSize:]; ts.PID(p) != OutFirstPID || !ts.PUSI(p) {
			t.Fatal("the keyframe does not follow PAT and PMT")
		}
	}
}

func TestPMTChangeWhileDecidingDoesNotLeakPackets(t *testing.T) {
	g := &tstest.Gen{PreKey: 500}
	var s sink
	n := New(Options{}, s.emit)
	feed(n, g.Frames(30))
	in := g.Frames(25)
	// a new PMT (other PIDs) arrives right after the next keyframe's first packet
	other := &tstest.Gen{VideoPID: 0x501, AudioPID: 0x502, PMTPID: 0x100}
	pmt := other.Frames(1)[ts.PacketSize : 2*ts.PacketSize]
	cut := 3 * ts.PacketSize // PAT, PMT, first video packet of the keyframe
	feed(n, in[:cut])
	feed(n, pmt)
	feed(n, in[cut:])
	if ts.PID(s.out) != ts.PIDPAT {
		t.Fatal("no PAT")
	}
	for i := 0; i+ts.PacketSize <= len(s.out); i += ts.PacketSize {
		p := s.out[i : i+ts.PacketSize]
		if ts.PID(p) == ts.PIDPAT && !ts.PUSI(p) {
			t.Fatal("a held stream packet went out on the PAT PID")
		}
	}
}

func TestUnknownVideoCodecUsesRandomAccess(t *testing.T) {
	g := &tstest.Gen{VideoType: 0xEA} // VC-1: RAI marks the keyframes
	var s sink
	n := New(Options{}, s.emit)
	feed(n, g.Frames(60))
	if len(s.starts) != 3 {
		t.Fatalf("starts %d, want 3", len(s.starts))
	}
}

func TestPCROnItsOwnPID(t *testing.T) {
	g := &tstest.Gen{PCRPID: 0x1F0}
	var s sink
	n := New(Options{}, s.emit)
	feed(n, g.Frames(60))
	r, err := tstest.Check(s.out, OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if r.PIDs[OutPCRPID] == 0 || len(r.PCR) == 0 {
		t.Fatal("PCR-only packets missing")
	}
	for i := 0; i+ts.PacketSize <= len(s.out); i += ts.PacketSize {
		if p := s.out[i:]; ts.PID(p) == OutPCRPID && ts.HasPayload(p) {
			t.Fatal("a PCR-only packet carries a payload")
		}
	}
}

func TestAudioOnlyStartsAboutEverySecond(t *testing.T) {
	g := &tstest.Gen{NoVideo: true, FPS: 50} // 50 audio frames a second
	var s sink
	n := New(Options{}, s.emit)
	feed(n, g.Frames(250)) // five seconds
	if _, err := tstest.Check(s.out, OutFirstPID, 0x0F); err != nil {
		t.Fatal(err)
	}
	if got := len(s.starts); got < 4 || got > 6 {
		t.Fatalf("%d start points in 5 s of audio, want about 5", got)
	}
}

func TestClockJumpInsideSessionRejoins(t *testing.T) {
	for _, base := range []int64{1_000_000, 5_000_000 - 4*ts.ClockHz, 5_000_000 + 3*ts.ClockHz*3600} { // back, a little back, far forward
		a := &tstest.Gen{Base: 5_000_000}
		var s sink
		n := New(Options{}, s.emit)
		feed(n, a.Frames(50))
		before := len(s.out)
		b := &tstest.Gen{Base: base} // same PIDs, same connection: no NewSession
		feed(n, b.Frames(250))
		r, err := tstest.Check(s.out, OutFirstPID, 0x1B)
		if err != nil {
			t.Fatalf("base %d: %v", base, err)
		}
		if n.Stats().Jumps != 1 {
			t.Fatalf("base %d: jumps %d", base, n.Stats().Jumps)
		}
		if got := (len(s.out) - before) / ts.PacketSize; got < 1500 {
			t.Fatalf("base %d: only %d packets after the jump: the channel went silent", base, got)
		}
		if r.PIDs[OutFirstPID+1] < 250 {
			t.Fatalf("base %d: audio packets %d", base, r.PIDs[OutFirstPID+1])
		}
	}
}

func TestJointKeepsPresentationOrderWithBFrames(t *testing.T) {
	// pictures shown two frames after they are decoded (B-frame reordering):
	// the last PTS before the joint is ahead of the last DTS
	a := &tstest.Gen{Base: 5_000_000, PTSDelay: 3}
	b := &tstest.Gen{Base: 900_000, PTSDelay: 1} // the new source reorders less
	var s sink
	n := New(Options{}, s.emit)
	feed(n, a.Frames(40))
	maxPTS := int64(-1)
	for i := 0; i+ts.PacketSize <= len(s.out); i += ts.PacketSize {
		p := s.out[i:]
		if ts.PID(p) == OutFirstPID && ts.PUSI(p) {
			if pts, _, ok := ts.PESTimes(p); ok && (maxPTS < 0 || ts.Diff(pts, maxPTS) > 0) {
				maxPTS = pts
			}
		}
	}
	before := len(s.out)
	n.NewSession()
	feed(n, b.Frames(30))
	for i := before; i+ts.PacketSize <= len(s.out); i += ts.PacketSize {
		p := s.out[i:]
		if ts.PID(p) == OutFirstPID && ts.PUSI(p) {
			pts, _, _ := ts.PESTimes(p)
			if ts.Diff(pts, maxPTS) <= 0 {
				t.Fatalf("first picture after the joint shown at %d, not after %d", pts, maxPTS)
			}
			return
		}
	}
	t.Fatal("no video after the joint")
}
