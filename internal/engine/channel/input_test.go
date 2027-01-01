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
	if in := m.sum; in.Proven != 2 {
		t.Fatalf("seconds with proof beside a counter: %+v", in)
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

// What makes a source poor: much damage, proof beside the counters, and
// that it still goes on.
func TestInputPoor(t *testing.T) {
	run := func(secs int, f ts.Faults, quiet int) *inputMeter {
		var c source.Counters
		m := new(inputMeter)
		m.follow(&c)
		for range secs {
			c.Tell(f)
			m.tick()
		}
		for range quiet {
			m.tick()
		}
		return m
	}
	if m := run(30, ts.Faults{Lost: 3}, 0); m.poor() || !m.sum.Damaged() {
		t.Errorf("gaps in the counters alone made a source poor (or were not told): %+v", m.sum)
	}
	if m := run(30, ts.Faults{Lost: 3, Broken: 1}, 0); !m.poor() {
		t.Errorf("gaps that broke PES packets did not: %+v", m.sum)
	}
	if m := run(30, ts.Faults{Dropped: 1}, 0); !m.poor() {
		t.Errorf("dropped packets did not: %+v", m.sum)
	}
	if m := run(InputPoor-1, ts.Faults{Dropped: 9}, 0); m.poor() {
		t.Errorf("%d errored seconds did: %+v", InputPoor-1, m.sum)
	}
	if m := run(30, ts.Faults{Dropped: 1}, inputJudge); m.poor() || m.sum.Seconds != 30 {
		t.Errorf("a burst that was over for %d s did: %+v", inputJudge, m.sum)
	}
}

// The verdict on a source that is read beside the playing one.
func TestCleaner(t *testing.T) {
	meter := func(errored, clean int) inputMeter {
		var c source.Counters
		var m inputMeter
		m.follow(&c)
		for i := range errored + clean {
			if i < errored {
				c.Tell(ts.Faults{Dropped: 1})
			}
			m.tick()
		}
		return m
	}
	c := &Channel{}
	for _, tc := range []struct {
		name                string
		ours, theirs        inputMeter
		damaged, wasDamaged bool
		good, ok            bool
	}{
		{"too early", meter(10, 0), meter(0, 10), true, false, false, false},
		{"damaged all the time, the other clean", meter(40, 0), meter(0, inputJudge), true, false, true, true},
		{"the other half as bad", meter(40, 0), meter(inputJudge/2, inputJudge/2), true, false, true, true},
		{"the other as bad", meter(40, 0), meter(inputJudge, 0), true, false, false, true},
		{"the burst was over when the other was opened", meter(30, inputJudge), meter(0, inputJudge), true, false, false, true},
		{"the main source comes back clean", meter(0, 60), meter(0, inputJudge), false, true, true, true},
		{"it comes back no worse than the one that plays", meter(60, 0), meter(inputJudge, 0), false, true, true, true},
		{"it is still damaged and the one that plays is not", meter(0, 60), meter(inputJudge, 0), false, true, false, true},
		{"beside a frozen picture, a damaged one", meter(0, 60), meter(40, 0), false, false, false, true},
	} {
		c.in = tc.ours
		if good, ok := c.cleaner(&tc.theirs, tc.damaged, tc.wasDamaged); good != tc.good || ok != tc.ok {
			t.Errorf("%s: good %v, decided %v", tc.name, good, ok)
		}
	}
}

// Damage on most channels of a server at once is the server's: nobody
// opens another source for it, and never many at the same time.
func TestInputGuard(t *testing.T) {
	g := &inputGuard{}
	ch := make([]*Channel, 8)
	for i := range ch {
		ch[i] = &Channel{}
		g.plays(ch[i], 1)
	}
	g.tell(ch[0], true)
	g.tell(ch[1], true)
	g.tell(ch[2], true)
	if g.server() {
		t.Fatal("three of eight: not the server")
	}
	if !g.open() || !g.open() || g.open() {
		t.Fatal("two channels may read a second source at the same time, not three")
	}
	g.done()
	if !g.open() {
		t.Fatal("a place was given back")
	}
	g.tell(ch[3], true)
	if !g.server() {
		t.Fatal("four of eight are poor at once")
	}
	g.done()
	if g.open() {
		t.Fatal("while it is the server, nobody opens another source")
	}
	g.tell(ch[3], false)
	g.plays(ch[2], -1)
	if g.server() || !g.open() {
		t.Fatal("two of seven")
	}
}

// damagedSource serves the pattern with a damaged frame every `every` frames
// (0: never; above 10000: a packet is missing whole, every-10000 frames),
// 250 frames a second.
func damagedSource(t *testing.T, every *atomic.Int32) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := &tstest.Gen{}
		tick := time.NewTicker(4 * time.Millisecond)
		defer tick.Stop()
		for n := 1; ; n++ {
			frame := g.Next()
			g.FrameSize = 700 + n*37%97 // a picture that moves
			switch e := int(every.Load()); {
			case e > 10000 && n%(e-10000) == 0:
				frame = tstest.Damage("lose", frame)
			case e > 0 && e < 10000 && n%e == 0:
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
	tm.inputGuard = &inputGuard{} // the tests run side by side: each its own server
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
		return in.Damaged() && in.Dropped > 0 && in.Proven > 0 && in.Realigned == 0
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
		{"packets missing, which nothing but a counter tells", true, []int32{10010, 0}},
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

// An answer of 200 without any data: once more, then the next source
// plays. The breaker follows the rule of every failure: two answers do not
// close a source for half an hour.
func TestEmptyAnswerTwiceIsNextSource(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	empty := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer empty.Close()
	good := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer good.Close()
	ch := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: empty.URL}, {URL: good.URL}}}, fast(), source.NewReader(), nil)
	defer ch.Stop()
	r, release, err := ch.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	go readFor(t, r, 10*time.Second)
	waitFor(t, "the backup", func() bool { return ch.Status().ActiveSource == 1 })
	if s := ch.Status(); asked.Load() != 2 || s.BreakerOpen[0] {
		t.Fatalf("the empty source was asked %d times, its breaker open: %v", asked.Load(), s.BreakerOpen[0])
	}
}

// A channel with one source that answers without data: asked again like
// every source that brings nothing, with its pauses; never in a tight loop.
func TestEmptyAnswerOfAnOnlySource(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	empty := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer empty.Close()
	ch := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: empty.URL}}}, fast(), source.NewReader(), nil)
	defer ch.Stop()
	_, release, _ := ch.Attach(context.Background(), 3*time.Second)
	if release != nil {
		defer release()
	}
	if n := asked.Load(); n < 2 || n > 40 {
		t.Fatalf("asked %d times in 3 s", n)
	}
}
