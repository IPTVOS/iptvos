package ladder

import (
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestMain(m *testing.M) {
	tstest.Encoder()
	os.Exit(m.Run())
}

// encoder is an FFmpeg that makes H.264 of any picture and leaves out the
// keyframe that follows each n (0: none).
func encoder(t *testing.T, n int) *ffsrc.Runner {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return script(t, tstest.EncoderEnv+"="+strconv.Itoa(n)+" exec '"+self+"'")
}

func soon(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within %s: %s", d, what)
		}
	}
}

// playing keeps r going with g until the test ends, about ten times as fast as it plays.
func (r *rig) playing(g *tstest.Gen) (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			default:
				r.write(g.Frames(5))
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()
	var once atomic.Bool
	stop = func() {
		if once.CompareAndSwap(false, true) {
			close(quit)
		}
		<-done
	}
	r.t.Cleanup(stop)
	return stop
}

var short = hls.Options{Window: 6, MinSegment: 900 * time.Millisecond, SlateAfter: time.Hour}

// The channel's own segments cannot stand in for a quality in another codec.
// Nobody waits for one then: it is offered when a player can begin with it as
// with the channel, and refused at once when it does not go on.
func TestOtherCodecIsNotWaitedFor(t *testing.T) {
	hevc := func() *tstest.Gen { return &tstest.Gen{ADTS: true, VideoType: 0x24} }
	t.Run("a conversion that hangs", func(t *testing.T) {
		r := newRig(t, short)
		r.playing(hevc())
		r.ready()
		l := startLadder(t, r, script(t, "exec sleep 1000"), q480())
		for range 20 {
			began := time.Now()
			_, ok := l.Variant("480p").Playlist("")
			if d := time.Since(began); ok || d > 100*time.Millisecond {
				t.Fatalf("a list of nothing: %v, after %s", ok, d)
			}
			if s := l.States()[0]; s.Listed {
				t.Fatalf("offered without a segment: %+v", s)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	t.Run("one that fails once", func(t *testing.T) {
		r := newRig(t, hls.Options{Window: 60, MinSegment: 900 * time.Millisecond, SlateAfter: time.Hour})
		r.playing(hevc())
		r.ready()
		l := startLadder(t, r, encoder(t, 0), q480())
		v := l.Variant("480p")
		soon(t, "offered", 10*time.Second, func() bool { return l.States()[0].Listed })
		g := l.rungs[0]
		g.mu.Lock()
		j := g.job
		g.mu.Unlock()
		j.mu.Lock()
		ff := j.ff
		j.mu.Unlock()
		ff.Stop() // the next segment gets another one
		lost := uint64(0)
		soon(t, "a segment is lost", 10*time.Second, func() bool {
			s, _, _ := r.out.Newest()
			if s.Age() < lateAfter && v.Own(s.Seq) == "" {
				lost = s.Seq
			}
			return !l.States()[0].Listed
		})
		soon(t, "offered again", 15*time.Second, func() bool { return l.States()[0].Listed })
		b, ok := v.Playlist("")
		if _, still := r.out.Segment(lost); !still {
			t.Fatal("the lost segment has left the list: nothing is tested")
		}
		if !ok || len(uris(b)) < coverOf-1 {
			t.Fatalf("offered, and its list is refused: %v %s", ok, b)
		}
	})
	t.Run("one that ends", func(t *testing.T) {
		r := newRig(t, short)
		stop := r.playing(hevc())
		r.ready()
		l := startLadder(t, r, encoder(t, 0), q480())
		v := l.Variant("480p")
		soon(t, "offered", 10*time.Second, func() bool { return l.States()[0].Listed })
		b, ok := v.Playlist("")
		if list := uris(b); !ok || len(list) < coverOf-1 {
			t.Fatalf("offered with %v", list)
		}
		for _, u := range uris(b) {
			seq, _ := strconv.ParseUint(u[len("480p-"):len(u)-len(".ts")], 10, 64)
			if path, state, own := v.Lookup(seq); !own || state != hls.Found {
				t.Errorf("%s is %s", u, path)
			}
		}
		g := l.rungs[0]
		l.o.Retry = time.Hour
		g.mu.Lock()
		g.outLocked(ffsrc.NoteLimit, "") // as the server's limit does
		g.mu.Unlock()
		soon(t, "the list is refused", 2*time.Second, func() bool {
			newest, _, _ := r.out.Newest()
			b, ok := v.Playlist("")
			if !ok {
				return true
			}
			list := uris(b)
			last, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(list[len(list)-1], "480p-"), ".ts"), 10, 64)
			if last < newest.Seq {
				t.Fatalf("a list that stands still: it ends with %d, the channel with %d", last, newest.Seq)
			}
			return false
		})
		if l.States()[0].Listed {
			t.Error("still offered")
		}
		// it runs again: offered again, without a hole in its list
		l.mu.Lock()
		l.o.Retry = time.Millisecond
		l.mu.Unlock()
		soon(t, "offered again", 10*time.Second, func() bool { return l.States()[0].Listed })
		if _, ok := v.Playlist(""); !ok {
			t.Error("offered without a list")
		}
		stop()
	})
}

const coverOf = 3 // hls's

// The limit of a quality follows the channel's own bit rate: a still picture
// at the start does not hold it down, and a source with less takes it along.
func TestLimitFollowsTheChannel(t *testing.T) {
	r := newRig(t, short)
	stop := r.playing(&tstest.Gen{ADTS: true, KeySize: 500, FrameSize: 100})
	r.ready()
	l := Start(Options{Out: r.out, Runner: script(t, "exec cat"), Channel: "test", Tune: 200 * time.Millisecond}, []Quality{q720(), q480()})
	t.Cleanup(l.Close)
	rates := func() [2]int {
		var out [2]int
		for i, g := range l.rungs {
			g.mu.Lock()
			out[i] = g.p.MaxKbps
			g.mu.Unlock()
		}
		return out
	}
	// the sound alone is more than the lowest limit
	if got := rates(); got[0] > 300 || got[1] != ffsrc.MinKbps {
		t.Fatalf("beside a still picture: %v", got)
	}
	v := l.Variant("480p")
	soon(t, "its own segments", 5*time.Second, func() bool { _, mean := v.Rates(); return mean > 0 })
	stop()
	busy := &tstest.Gen{ADTS: true, KeySize: 100_000, FrameSize: 20_000, Base: 1000 * ts.ClockHz} // about 5 Mbit/s
	r.joint()
	stop = r.playing(busy)
	soon(t, "the profiles' own limits", 15*time.Second, func() bool { return rates() == [2]int{3500, 1500} })
	newest, _, _ := r.out.Newest()
	for seq := newest.Seq; seq < newest.Seq+6; seq++ { // it goes on through the change of FFmpeg
		if own(t, v, seq, 3*time.Second) == nil {
			t.Errorf("segment %d is missing", seq)
		}
	}
	// another quiet scene of the same source changes nothing at once, another source does
	stop()
	r.joint()
	r.playing(&tstest.Gen{ADTS: true, KeySize: 12_000, FrameSize: 2_000, Base: 5000 * ts.ClockHz}) // about 600 kbit/s
	soon(t, "the limits of a weak source", 15*time.Second, func() bool { got := rates(); return got[0] < 700 && got[1] < got[0] })
	if s := l.States()[1]; !s.On || s.Note != "" {
		t.Errorf("state %+v", s)
	}
}

// Nothing of a start is taken for the channel's bit rate while the slate
// stands in.
func TestLimitIgnoresTheSlate(t *testing.T) {
	r := newRig(t, hls.Options{Window: 6, MinSegment: 900 * time.Millisecond, SlateAfter: 100 * time.Millisecond, SlatePicture: 200 * time.Millisecond})
	r.write((&tstest.Gen{ADTS: true, KeySize: 5_000, FrameSize: 20_000}).Frames(30))
	r.ready()
	soon(t, "the slate alone", 20*time.Second, func() bool { st := r.out.Status(); return st.SlateSegments > 8 })
	l := startLadder(t, r, script(t, "exec cat"), q480())
	if g := l.rungs[0]; g.p.MaxKbps != q480().Profile.MaxKbps {
		t.Errorf("held to %d kbit/s by a slate", g.p.MaxKbps)
	}
}

// FFmpeg makes no keyframe where a segment begins (a source that refreshes its
// picture bit by bit, a broken keyframe): no segment holds the pictures of
// two, and when it happens again and again the quality is left out.
func TestMissedKeyframes(t *testing.T) {
	for _, c := range []struct {
		leaveOut int
		out      bool
	}{{1, true}, {9, false}} {
		r := newRig(t, hls.Options{Window: 100, MinSegment: 900 * time.Millisecond, SlateAfter: time.Hour})
		stop := r.playing(&tstest.Gen{ADTS: true})
		r.ready()
		l := Start(Options{Out: r.out, Runner: encoder(t, c.leaveOut), Channel: "test", Retry: time.Hour}, []Quality{q480()})
		t.Cleanup(l.Close)
		if c.out {
			soon(t, "the quality is left out", 10*time.Second, func() bool { s := l.States()[0]; return !s.On && s.Note == NoteKeyframes })
		} else {
			time.Sleep(6 * time.Second)
			if s := l.States()[0]; !s.On {
				t.Errorf("one missed keyframe of ten: %+v", s)
			}
		}
		stop()
		newest, _, _ := r.out.Newest()
		n := 0
		for seq := range newest.Seq {
			path := l.Variant("480p").Own(seq)
			if path == "" {
				continue
			}
			n++
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			src, _ := r.out.Read(seq)
			if x, y := contentOf(src), contentOf(b); len(x.pts) != len(y.pts) || x.pts[0] != y.pts[0] {
				t.Errorf("segment %d holds %d pictures, the channel's %d", seq, len(y.pts), len(x.pts))
			}
		}
		if !c.out && n < int(newest.Seq)/2 {
			t.Errorf("%d segments of its own of %d", n, newest.Seq)
		}
	}
}

// The channel itself goes first in the segments' directory: a quality starts
// only with room to spare and gives its own back when it runs short.
func TestNoRoomForSegments(t *testing.T) {
	r := newRig(t, short)
	r.playing(&tstest.Gen{ADTS: true, KeySize: 100_000, FrameSize: 20_000}) // about 5 Mbit/s, 600 kB a segment
	r.ready()
	soon(t, "the channel has all its segments", 10*time.Second, func() bool { return r.out.Needs() < 2_000_000 })
	var free atomic.Int64
	start := func() *Ladder {
		l := Start(Options{Out: r.out, Runner: script(t, "exec cat"), Channel: "test", Retry: 100 * time.Millisecond,
			Free: func() (int64, int64, bool) { return free.Load(), 100 << 20, true }}, []Quality{q720(), q480()})
		t.Cleanup(l.Close)
		return l
	}
	free.Store(7_500_000) // what the channel needs, a twentieth, and a little
	l := start()
	for _, s := range l.States() {
		if s.On || s.Note != NoteSpace {
			t.Errorf("without room: %+v", s)
		}
	}
	free.Store(10_500_000) // for the smaller one
	soon(t, "the smaller one runs", 10*time.Second, func() bool { s := l.States(); return !s[0].On && s[1].Measured })
	free.Store(90 << 20)
	soon(t, "both run", 10*time.Second, func() bool { s := l.States(); return s[0].Measured && s[1].Measured })
	free.Store(5 << 20)
	soon(t, "their files are gone", 3*time.Second, func() bool {
		ents, _ := os.ReadDir(r.out.Dir())
		for _, e := range ents {
			if qualityOf(e.Name()) != "" {
				return false
			}
		}
		return true
	})
	for _, s := range l.States() {
		if s.On || s.Note != NoteSpace {
			t.Errorf("the room is gone: %+v", s)
		}
	}
	if b, ok := l.Variant("480p").Playlist(""); !ok || !sameButNames(r.out.Playlist(""), b, "480p") {
		t.Errorf("its viewers do not go on with the channel\n%s", b)
	}
}

func qualityOf(name string) string {
	for i := range name {
		if name[i] == '-' {
			return name[:i]
		}
	}
	return ""
}

// The settings change while a conversion hangs: nobody waits for its end.
func TestSetDoesNotWait(t *testing.T) {
	r := newRig(t, short)
	r.playing(&tstest.Gen{ADTS: true})
	r.ready()
	l := startLadder(t, r, script(t, "exec sleep 1000"), q720(), q480())
	time.Sleep(300 * time.Millisecond)
	began := time.Now()
	l.Set([]Quality{q480()})
	if d := time.Since(began); d > 50*time.Millisecond {
		t.Errorf("it took %s", d)
	}
}
