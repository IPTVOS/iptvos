package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestInputMeter(t *testing.T) {
	var c source.Counters
	var m inputMeter
	m.follow(&c)
	for range 200 { // a healthy source is never marked
		if in := m.tick(); in != (Input{}) || in.Damaged() {
			t.Fatalf("a clean source: %+v", in)
		}
	}
	c.Tell(ts.Faults{Lost: 4, Dropped: 2, Realigned: 1}) // one hiccup, however many packets
	if in := m.tick(); in.Seconds != 1 || in.Damaged() || in.Lost != 4 || in.Dropped != 2 || in.Realigned != 1 {
		t.Fatalf("one hiccup: %+v", in)
	}
	m.tick()
	c.Tell(ts.Faults{Flagged: 1})
	m.tick()
	c.Tell(ts.Faults{Lost: 1})
	if in := m.tick(); in.Seconds != 3 || !in.Damaged() || in.Errors() != 8 {
		t.Fatalf("three errored seconds: %+v", in)
	}
	if n := m.seconds(2); n != 2 {
		t.Fatalf("errored of the last two seconds: %d", n)
	}
	for range InputWindow - 4 {
		m.tick()
	}
	if in := m.tick(); in.Seconds != 2 || in.Damaged() || in.Lost != 1 || in.Dropped != 0 {
		t.Fatalf("the hiccup left the window: %+v", in)
	}
	for range 3 {
		m.tick()
	}
	if in := m.tick(); in != (Input{}) {
		t.Fatalf("a minute later: %+v", in)
	}
}

// damagedSource serves the pattern with a packet without sync byte every
// `every` frames (0: never), 250 frames a second.
func damagedSource(t *testing.T, every *atomic.Int32) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := &tstest.Gen{}
		tick := time.NewTicker(4 * time.Millisecond)
		defer tick.Stop()
		for n := 1; ; n++ {
			frame := g.Next()
			g.FrameSize = 700 + n*37%97 // a picture that moves
			if e := int(every.Load()); e > 0 && n%e == 0 {
				frame = tstest.Damage("flip", frame)
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-tick.C:
			case <-r.Context().Done():
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// inputTiming: the meters' second lasts 20 ms, so their minute 1.2 s.
func inputTiming() Timing {
	tm := fast()
	tm.qualityWindow, tm.PoorFor, tm.JudgeFor, tm.PrimaryRetry = 300*time.Millisecond, 500*time.Millisecond, 4*time.Second, 2*time.Second
	tm.inputTick = 20 * time.Millisecond
	return tm
}

func startDamaged(t *testing.T, leave bool, every ...int32) (*Channel, []*atomic.Int32) {
	t.Helper()
	cfg := Config{ID: "t", LeavePoor: leave}
	var knobs []*atomic.Int32
	for _, e := range every {
		k := new(atomic.Int32)
		k.Store(e)
		knobs = append(knobs, k)
		cfg.Sources = append(cfg.Sources, source.Spec{URL: damagedSource(t, k)})
	}
	ch := Start(context.Background(), cfg, inputTiming(), source.NewReader(), nil)
	t.Cleanup(ch.Stop)
	r, release, err := ch.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	go readFor(t, r, 30*time.Second)
	return ch, knobs
}

func TestDamagedInputIsReported(t *testing.T) {
	t.Parallel()
	ch, knobs := startDamaged(t, false, 0)
	time.Sleep(2 * time.Second)
	if in := ch.Status().Input; in != (Input{}) {
		t.Fatalf("a clean source: %+v", in)
	}
	knobs[0].Store(10) // a bad packet every 40 ms
	waitFor(t, "the damage in the status", func() bool {
		in := ch.Status().Input
		return in.Damaged() && in.Dropped > 0 && in.Lost > 0 && in.Realigned == 0
	})
	knobs[0].Store(0)
	waitFor(t, "a clean minute", func() bool { return ch.Status().Input == Input{} })
	if s := ch.Status(); s.Switches != 0 || s.Failures != 0 {
		t.Fatalf("damage alone ended a session: %+v", s)
	}
}

func TestLeavesDamagedInput(t *testing.T) {
	t.Parallel()
	ch, knobs := startDamaged(t, true, 10, 0)
	waitFor(t, "the clean backup", func() bool { return ch.Status().ActiveSource == 1 })
	if e := ch.Status().SourceErrors[0]; e != whyInput {
		t.Errorf("the main source's error: %q", e)
	}
	// the main source is tried again and is still damaged: the backup stays
	time.Sleep(5 * time.Second)
	if s := ch.Status(); s.ActiveSource != 1 || s.Switches != 1 {
		t.Fatalf("source %d plays after %d switches", s.ActiveSource, s.Switches)
	}
	knobs[0].Store(0) // repaired: it comes back after a trial without damage
	waitFor(t, "the main source", func() bool { return ch.Status().ActiveSource == 0 })
	if s := ch.Status(); s.Switches != 2 {
		t.Fatalf("%d switches", s.Switches)
	}
}

// Never to one that is no better, and never without the setting.
func TestStaysOnDamagedInput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		leave bool
		every []int32
	}{
		{"the backup is as bad", true, []int32{10, 10}},
		{"the backup is worse", true, []int32{12, 5}},
		{"a hiccup now and then", true, []int32{200, 0}}, // every 800 ms: two errored seconds of sixty
		{"off", false, []int32{10, 0}},
		{"no other source", true, []int32{10}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ch, _ := startDamaged(t, c.leave, c.every...)
			time.Sleep(7 * time.Second)
			if s := ch.Status(); s.ActiveSource != 0 || s.Switches != 0 {
				t.Fatalf("source %d plays after %d switches", s.ActiveSource, s.Switches)
			}
		})
	}
}

// An answer of 200 without any data: once more, then the source counts as
// refusing and the next one plays.
func TestEmptyAnswerTwiceIsARefusal(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	empty := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer empty.Close()
	good := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer good.Close()
	ch := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: empty.URL}, {URL: good.URL}}}, fast(), source.NewReader(), nil)
	defer ch.Stop()
	waitFor(t, "the backup", func() bool { return ch.Status().ActiveSource == 1 })
	if s := ch.Status(); asked.Load() != 2 || !s.BreakerOpen[0] {
		t.Fatalf("the empty source was asked %d times, its breaker open: %v", asked.Load(), s.BreakerOpen[0])
	}
}
