package channel

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// picture serves a stream whose picture moves while *still is false.
func picture(still *atomic.Bool, gen tstest.Gen) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g := gen
		tick := time.NewTicker(4 * time.Millisecond)
		defer tick.Stop()
		for n := 0; ; n++ {
			g.FrameSize = 800
			if !still.Load() {
				g.FrameSize = 700 + n*37%97
			}
			if _, err := w.Write(g.Next()); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-tick.C:
			case <-r.Context().Done():
				return
			}
		}
	}
}

func TestLeavePoor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		stills       []bool // which sources show a still picture
		off, full    bool
		plays        int
		mainRecovers bool
	}{
		{name: "the backup moves", stills: []bool{true, false}, plays: 1},
		{name: "the second backup moves", stills: []bool{true, true, false}, plays: 2},
		{name: "a still broadcast", stills: []bool{true, true}, plays: 0},
		{name: "the main source moves again", stills: []bool{true, false}, plays: 0, mainRecovers: true},
		{name: "a moving picture", stills: []bool{false, false}, plays: 0},
		{name: "off", stills: []bool{true, false}, off: true, plays: 0},
		{name: "no free connection", stills: []bool{true, false}, full: true, plays: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			still := make([]atomic.Bool, len(c.stills))
			cfg := Config{ID: "t", LeavePoor: !c.off}
			for i, s := range c.stills {
				still[i].Store(s)
				srv := httptest.NewServer(picture(&still[i], tstest.Gen{}))
				defer srv.Close()
				cfg.Sources = append(cfg.Sources, source.Spec{URL: srv.URL})
			}
			rd := &raceRunner{Runner: source.NewReader(), full: c.full}
			tm := fast()
			tm.qualityWindow, tm.PoorFor, tm.JudgeFor, tm.PrimaryRetry = 300*time.Millisecond, 500*time.Millisecond, 3*time.Second, 1500*time.Millisecond
			ch := Start(context.Background(), cfg, tm, rd, nil)
			defer ch.Stop()
			r, release, err := ch.Attach(context.Background(), 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			go readFor(t, r, 20*time.Second)
			if c.mainRecovers {
				waitFor(t, "the backup", func() bool { return ch.Status().ActiveSource == 1 })
				time.Sleep(2500 * time.Millisecond) // the main source was tried, and is still poor
				if s := ch.Status(); s.ActiveSource != 1 || s.Switches != 1 {
					t.Fatalf("source %d plays after %d switches", s.ActiveSource, s.Switches)
				}
				still[0].Store(false)
				waitFor(t, "the main source", func() bool { return ch.Status().ActiveSource == 0 })
			} else if c.plays != 0 {
				waitFor(t, "a better source", func() bool { return ch.Status().ActiveSource == c.plays })
				if e := ch.Status().SourceErrors[0]; e != "the picture stood still" {
					t.Errorf("the main source's error: %q", e)
				}
			} else {
				time.Sleep(6 * time.Second)
				if s := ch.Status(); s.ActiveSource != 0 || s.Switches != 0 {
					t.Fatalf("source %d plays after %d switches", s.ActiveSource, s.Switches)
				}
			}
			waitFor(t, "one open source", func() bool { return rd.open.Load() == 1 })
		})
	}
}

func TestPoorOf(t *testing.T) {
	for _, c := range []struct {
		q     Quality
		heard bool
		poor  bool
	}{
		{Quality{}, true, false}, {Quality{Frozen: true}, false, true}, {Quality{NoAudio: true}, true, true},
		{Quality{NoAudio: true}, false, false}, // a channel without sound
		{Quality{Silent: true, Loops: 3}, true, false},
	} {
		if got := poorOf(c.q, c.heard) != ""; got != c.poor {
			t.Errorf("%+v, heard %v: %v", c.q, c.heard, got)
		}
	}
}

// poorRun plays sources for d and returns the channel's state.
func poorRun(t *testing.T, d time.Duration, hs ...http.HandlerFunc) Status {
	t.Helper()
	cfg := Config{ID: "t", LeavePoor: true}
	for _, h := range hs {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		cfg.Sources = append(cfg.Sources, source.Spec{URL: srv.URL})
	}
	tm := fast()
	tm.qualityWindow, tm.PoorFor, tm.JudgeFor, tm.PrimaryRetry = 300*time.Millisecond, 500*time.Millisecond, 3*time.Second, 1500*time.Millisecond
	ch := Start(context.Background(), cfg, tm, source.NewReader(), nil)
	t.Cleanup(ch.Stop)
	r, release, err := ch.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	go readFor(t, r, d+time.Second)
	time.Sleep(d)
	return ch.Status()
}

// Two still pictures with more time between their keyframes than the window:
// neither is better, and the channel stays where it is.
func TestLeavePoorLongGOP(t *testing.T) {
	t.Parallel()
	still := new(atomic.Bool)
	still.Store(true)
	h := picture(still, tstest.Gen{GOP: 100})
	if s := poorRun(t, 9*time.Second, h, h); s.ActiveSource != 0 || s.Switches != 0 {
		t.Fatalf("source %d plays after %d switches", s.ActiveSource, s.Switches)
	}
	if s := poorRun(t, 6*time.Second, h, picture(new(atomic.Bool), tstest.Gen{GOP: 100})); s.ActiveSource != 1 || s.Switches != 1 {
		t.Fatalf("a moving backup: source %d plays after %d switches", s.ActiveSource, s.Switches)
	}
}

// Sound alone is no better than a still picture with sound.
func TestLeavePoorSoundOnlyBackup(t *testing.T) {
	t.Parallel()
	still := new(atomic.Bool)
	still.Store(true)
	if s := poorRun(t, 5*time.Second, picture(still, tstest.Gen{}), picture(still, tstest.Gen{NoVideo: true})); s.ActiveSource != 0 || s.Switches != 0 {
		t.Fatalf("source %d plays after %d switches", s.ActiveSource, s.Switches)
	}
}

// The next run knows that the main source was poor and judges it.
func TestPoorRemembered(t *testing.T) {
	f := &Failures{}
	two := []source.Spec{{URL: "http://a.test"}, {URL: "http://b.test"}}
	c := &Channel{cfg: Config{ID: "c1", Sources: two, LeavePoor: true}, src: make([]sourceState, 2), mem: f, t: Timing{}.withDefaults()}
	c.leftPoor(0, "the picture stood still")
	f.failed("c1", two[0], "no answer", time.Now())
	n := &Channel{cfg: c.cfg, src: make([]sourceState, 2), mem: f, t: c.t, log: slog.New(slog.DiscardHandler)}
	n.recall()
	if n.cur != 1 || !n.mainWasPoor() {
		t.Fatalf("starts with %d, the main source was poor: %v", n.cur, n.mainWasPoor())
	}
}
