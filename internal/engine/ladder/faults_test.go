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
