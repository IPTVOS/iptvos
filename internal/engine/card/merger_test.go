package card

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

const chanVideo = norm.OutFirstPID // the channel's picture after the normalizer

// fakeFrame is one picture of a stand-in variant: a single packet on PID
// 0x0200 with the channel picture's PTS, a keyframe marked as FFmpeg marks it.
func fakeFrame(pts int64, key bool, cc uint8) []byte {
	p := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
	p[0], p[1], p[2], p[3] = ts.SyncByte, 0x42, 0x00, 0x30|cc&0x0F
	pes := []byte{0, 0, 1, 0xE0, 0, 0, 0x80, 0x80, 5, 0, 0, 0, 0, 0, 0xAA, 0xBB}
	pes[9] = 0x21 | byte(pts>>29)&0x0E
	pes[10] = byte(pts >> 22)
	pes[11] = byte(pts>>14) | 1
	pes[12] = byte(pts >> 7)
	pes[13] = byte(pts<<1) | 1
	af := ts.PacketSize - 4 - 1 - len(pes)
	p[4] = byte(af)
	p[5] = 0x10 // a PCR, as FFmpeg writes one with a keyframe
	if key {
		p[5] |= 0x40
	}
	copy(p[6:12], []byte{0, 0, 0, 0, 0x7E, 0})
	copy(p[ts.PacketSize-len(pes):], pes)
	return p
}

func fakeTables() []byte {
	b := make([]byte, 2*ts.PacketSize)
	ts.BuildPAT(b[:ts.PacketSize], 1, 0x1000, 0, 0)
	ts.BuildPMT(b[ts.PacketSize:], 0x1000, ts.PMT{Program: 1, PCRPID: 0x200, Streams: []ts.Stream{{Type: 0x1B, PID: 0x200}}}, 0, 0)
	return b
}

type picture struct {
	pts int64
	key bool
}

// channelOf fills a buffer with seconds of a test channel and returns its
// packets from the first start point on, the pictures in the order they are
// shown and the start points.
func channelOf(t *testing.T, g *tstest.Gen, frames int) (*buffer.Reader, []byte, []picture, []point) {
	t.Helper()
	buf := buffer.New(time.Hour, 64<<20)
	buf.Lag(time.Hour, nil)
	var rd *buffer.Reader // at the first start point, holding everything after it
	var all []byte
	var pics []picture
	var starts []point
	wantKey := false
	nz := norm.New(norm.Options{}, func(p []byte, start bool) {
		if start {
			starts = append(starts, point{seq: buf.Seq(), pts: -1})
			wantKey = true
		}
		if len(starts) > 0 {
			all = append(all, p...)
		}
		if ts.PID(p) == chanVideo && ts.PUSI(p) {
			if pts, _, ok := ts.PESTimes(p); ok && len(starts) > 0 {
				pics = append(pics, picture{pts, wantKey})
				if wantKey {
					starts[len(starts)-1].pts = pts
				}
				wantKey = false
			}
		}
		buf.Append(p, start)
		if rd == nil && start {
			rd, _ = buf.NewReader()
			rd.Hold()
		}
	})
	nz.Write(g.Frames(frames))
	buf.Flush()
	return rd, all, pics, starts
}

func TestMerger(t *testing.T) {
	for _, tc := range []struct {
		name string
		gen  tstest.Gen
		drop int // the variant makes no keyframe at this start point (0: at every one)
	}{
		{"plain", tstest.Gen{}, 0},
		{"reordered pictures, sound ahead", tstest.Gen{PTSDelay: 3, AudioSkew: -9000}, 0},
		{"clock on its own PID", tstest.Gen{PCRPID: 0x1FFE}, 0},
		{"a start point without a keyframe of the variant", tstest.Gen{GOP: 12}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := tc.gen
			rd, all, pics, starts := channelOf(t, &g, 250)
			if len(starts) < 5 {
				t.Fatalf("%d start points", len(starts))
			}
			// the variant, in the order pictures are shown
			shown := append([]picture(nil), pics...)
			for i := range shown {
				for j := i + 1; j < len(shown) && j < i+8; j++ {
					if ts.Diff(shown[j].pts, shown[i].pts) < 0 {
						shown[i], shown[j] = shown[j], shown[i]
					}
				}
			}
			out := buffer.New(time.Hour, 64<<20)
			m := NewMerger(rd, chanVideo, out)
			var got []byte
			marks := map[int64]int64{} // the carded stream's start points → the channel's
			m.Tee = func(p []byte, start bool, at int64) {
				if start {
					marks[int64(len(got)/ts.PacketSize)] = at
				}
				got = append(got, p...)
			}
			for _, s := range starts {
				m.Start(s.seq, s.pts)
			}
			ctx := context.Background()
			if err := m.Variant(ctx, fakeTables()); err != nil {
				t.Fatal(err)
			}
			dropPTS := int64(-1)
			if tc.drop > 0 {
				dropPTS = starts[tc.drop].pts
			}
			var cc uint8
			for _, p := range shown {
				key := p.key && p.pts != dropPTS
				if err := m.Variant(ctx, fakeFrame(p.pts, key, cc)); err != nil {
					t.Fatal(err)
				}
				cc++
			}
			b := make([]byte, 64*ts.PacketSize)
			// 1. everything but the picture is the channel's, byte for byte and in order
			var wantRest, gotRest []byte
			var gotPTS []int64
			lastCC, pcrs := -1, 0
			for p := got; len(p) > 0; p = p[ts.PacketSize:] {
				q := p[:ts.PacketSize]
				if ts.PID(q) != chanVideo {
					gotRest = append(gotRest, q...)
					continue
				}
				if !ts.HasPayload(q) {
					if _, ok := ts.PCR(q); !ok {
						t.Fatal("a packet of the picture without payload and without a clock")
					}
					if lastCC >= 0 && int(ts.CC(q)) != lastCC {
						t.Fatalf("a clock packet with counter %d after %d", ts.CC(q), lastCC)
					}
					pcrs++
					continue
				}
				if _, ok := ts.PCR(q); ok {
					t.Fatal("the variant's clock was passed on")
				}
				if lastCC >= 0 && int(ts.CC(q)) != (lastCC+1)&0x0F {
					t.Fatalf("picture counter %d after %d", ts.CC(q), lastCC)
				}
				lastCC = int(ts.CC(q))
				pts, _, _ := ts.PESTimes(q)
				gotPTS = append(gotPTS, pts)
			}
			for p := all; len(p) > 0; p = p[ts.PacketSize:] {
				if ts.PID(p[:ts.PacketSize]) != chanVideo {
					wantRest = append(wantRest, p[:ts.PacketSize]...)
				}
			}
			if len(gotRest) == 0 || !bytes.HasPrefix(wantRest, gotRest) {
				t.Fatalf("sound and tables differ from the channel's (%d of %d bytes)", len(gotRest), len(wantRest))
			}
			if rest := len(wantRest) - len(gotRest); rest > 600*ts.PacketSize {
				t.Fatalf("%d packets of the channel not passed on", rest/ts.PacketSize)
			}
			if g.PCRPID == 0 && pcrs == 0 {
				t.Fatal("the channel's clock is gone")
			}
			// 2. every picture of the variant from the first start point on, once
			if len(gotPTS) != len(shown) {
				t.Fatalf("%d pictures, want %d", len(gotPTS), len(shown))
			}
			for i, p := range shown {
				if gotPTS[i] != p.pts {
					t.Fatalf("picture %d has PTS %d, want %d", i, gotPTS[i], p.pts)
				}
			}
			// 3. the start points belong together
			for i, s := range starts {
				c, st := m.Carded(s.seq)
				if i == tc.drop && tc.drop > 0 {
					if st != Never {
						t.Fatalf("start point %d: state %d, want Never", i, st)
					}
					continue
				}
				if st != Have {
					t.Fatalf("start point %d: state %d", i, st)
				}
				if back, ok := m.Channel(c); !ok || back != s.seq {
					t.Fatalf("start point %d: back to %d, %v", i, back, ok)
				}
				if at, ok := marks[c]; !ok || at != s.seq {
					t.Fatalf("start point %d is none of the carded stream", i)
				}
				n := copy(b, got[c*ts.PacketSize:])
				if n < 3*ts.PacketSize || ts.PID(b) != 0 {
					t.Fatalf("start point %d does not begin with the PAT", i)
				}
				if i == len(starts)-1 {
					if _, ok := out.NewReaderAt(c); !ok {
						t.Fatal("the newest start point is none of the buffer")
					}
				}
				// the first picture after it is the keyframe with the channel's PTS
				for q := b[:n]; len(q) > 0; q = q[ts.PacketSize:] {
					if ts.PID(q) == chanVideo && ts.HasPayload(q) {
						if pts, _, _ := ts.PESTimes(q); pts != s.pts {
							t.Fatalf("start point %d begins with PTS %d, want %d", i, pts, s.pts)
						}
						break
					}
				}
			}
			// 4. sound lies beside its pictures: no picture comes before the channel's
			// packets that were sent before its own
			if tc.gen.PTSDelay <= 1 && tc.gen.AudioSkew == 0 {
				checkBeside(t, all, got)
			}
		})
	}
}

// checkBeside: between two pictures the carded stream has the channel's
// packets that lay between the same two pictures there.
func checkBeside(t *testing.T, all, got []byte) {
	t.Helper()
	count := func(b []byte) (n []int) {
		c := 0
		for p := b; len(p) > 0; p = p[ts.PacketSize:] {
			q := p[:ts.PacketSize]
			switch {
			case ts.PID(q) != chanVideo:
				c++
			case ts.PUSI(q) && ts.HasPayload(q):
				n = append(n, c)
			}
		}
		return n
	}
	a, b := count(all), count(got)
	for i := 0; i < len(a) && i < len(b); i++ {
		if d := a[i] - b[i]; d < -40 || d > 40 {
			t.Fatalf("picture %d: %d packets of the channel before it, the channel has %d", i, b[i], a[i])
		}
	}
}

// TestMergerEnd: the card's seconds begin where the variant has caught up
// with the channel and end at a keyframe; a viewer enters before the last
// three of them, and not before the first keyframe of the variant.
func TestMergerEnd(t *testing.T) {
	g := tstest.Gen{GOP: 25}
	rd, _, pics, starts := channelOf(t, &g, 400)
	if len(starts) < 12 {
		t.Fatalf("%d start points", len(starts))
	}
	m := NewMerger(rd, chanVideo, buffer.New(time.Hour, 64<<20))
	m.Seconds = 5
	ctx := context.Background()
	if err := m.Variant(ctx, fakeTables()); err != nil {
		t.Fatal(err)
	}
	// FFmpeg took a while to start: the first three keyframes come at once
	for _, s := range starts[:3] {
		m.Start(s.seq, s.pts)
	}
	next, cc := 3, uint8(0)
	if _, st := m.Carded(starts[0].seq); st != Early {
		t.Fatalf("before the variant's first picture: state %d, want Early", st)
	}
	for _, p := range pics {
		if next < len(starts) && ts.Diff(p.pts, starts[next].pts) >= 0 {
			m.Start(starts[next].seq, starts[next].pts)
			next++
		}
		if err := m.Variant(ctx, fakeFrame(p.pts, p.key, cc)); err != nil {
			t.Fatal(err)
		}
		cc++
		if next == 5 { // the seconds began at the third keyframe
			if _, st := m.Carded(starts[3].seq); st != Have && st != Soon {
				t.Fatalf("a viewer does not get in: %d", st)
			}
		}
	}
	end, ok := m.End()
	if !ok || end != starts[2+5].seq {
		t.Fatalf("the card ends at %d (%v), want %d, five seconds after the keyframe it caught up at", end, ok, starts[7].seq)
	}
	select {
	case <-m.Done():
	default:
		t.Error("Done is not closed")
	}
	for i, want := range []int{Have, Have, Have, Have, Have, Never, Never, Never} {
		if _, st := m.Carded(starts[i].seq); st != want {
			t.Errorf("start point %d: state %d, want %d", i, st, want)
		}
	}
	if _, st := m.Carded(starts[0].seq - 1); st != Early {
		t.Errorf("before the variant: state %d, want Early", st)
	}
}

func TestPlaceAndArgs(t *testing.T) {
	for _, pos := range Positions {
		cw, chh, x, y := Place(1920, 1080, 960, 160, pos)
		if cw%2 != 0 || chh%2 != 0 || x < 0 || y < 0 || x+cw > 1920 || y+chh > 1080 {
			t.Fatalf("%s: %dx%d at %d,%d", pos, cw, chh, x, y)
		}
	}
	if _, ch, _, y := Place(720, 576, 300, 900, "bottom"); ch > 576/2 || y < 0 {
		t.Fatalf("a tall card takes %d of 576 lines", ch)
	}
}
