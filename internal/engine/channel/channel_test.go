package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func fast() Timing {
	return Timing{IdleStop: time.Minute, StallWarm: 400 * time.Millisecond, StallNormal: 400 * time.Millisecond,
		PrimaryRetry: time.Hour, PrimaryKeyWait: 2 * time.Second, MinPlay: 200 * time.Millisecond, Backoff: 10 * time.Millisecond, BreakerAfter: time.Millisecond}
}

// readFor reads a viewer for d and returns what came.
func readFor(t *testing.T, r *buffer.Reader, d time.Duration) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	var out []byte
	dst := make([]byte, 64*188)
	for {
		n, err := r.Read(ctx, dst, d)
		out = append(out, dst[:n]...)
		if err != nil {
			return out
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second) // a loaded machine is several times slower
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestDeadSourceGoesToNextAndOpensBreaker(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: dead.URL}, {URL: live.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := readFor(t, r, 500*time.Millisecond)
	rep, err := tstest.Check(out, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Keyframes == 0 {
		t.Fatal("no keyframe reached the viewer")
	}
	st := c.Status()
	if st.ActiveSource != 1 || !st.BreakerOpen[0] || st.BreakerOpen[1] {
		t.Fatalf("status %+v", st)
	}
}

func TestTransientSourceRetriedOnceThenNext(t *testing.T) {
	var hits atomic.Int32
	flaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(503)
	}))
	defer flaky.Close()
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: flaky.URL}, {URL: live.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if n := hits.Load(); n != 2 {
		t.Fatalf("the 503 source was tried %d times before the next one, want 2 (once more at once)", n)
	}
	if st := c.Status(); st.ActiveSource != 1 || st.BreakerOpen[0] {
		t.Fatalf("status %+v: one 503 round must not open the breaker yet", st)
	}
}

func TestViewerStaysOnAcrossSourceEnd(t *testing.T) {
	// source 1 plays 60 frames and ends; source 2 has another timeline
	a := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 1_000_000}, 60, 4*time.Millisecond))
	defer a.Close()
	b := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 77_000, VideoPID: 0x401, AudioPID: 0x402, PMTPID: 0x400}, -1, 4*time.Millisecond))
	defer b.Close()
	tm := fast()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: a.URL}, {URL: b.URL}}}, tm, source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := readFor(t, r, 1500*time.Millisecond)
	rep, err := tstest.Check(out, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatalf("output broke across the source change: %v", err)
	}
	if st := c.Status(); st.Joints < 1 {
		t.Fatalf("no joint: %+v", st)
	}
	if r.Skips != 0 {
		t.Fatalf("viewer skipped %d times", r.Skips)
	}
	if rep.Keyframes < 3 {
		t.Fatalf("keyframes %d", rep.Keyframes)
	}
}

func TestPrimaryTakesOverAtKeyframe(t *testing.T) {
	var up atomic.Bool
	var mu sync.Mutex
	g := &tstest.Gen{Base: 9_000_000}
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(502)
			return
		}
		mu.Lock()
		h := tstest.Serve(g, -1, 4*time.Millisecond)
		mu.Unlock()
		h(w, r)
	}))
	defer primary.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 100}, -1, 4*time.Millisecond))
	defer backup.Close()
	tm := fast()
	tm.PrimaryRetry = 300 * time.Millisecond
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: primary.URL}, {URL: backup.URL}}}, tm, source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitFor(t, "the backup", func() bool { return c.Status().ActiveSource == 1 })
	up.Store(true)
	waitFor(t, "the primary to come back", func() bool { return c.Status().ActiveSource == 0 })
	out := readFor(t, r, 400*time.Millisecond)
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
}

func TestIdleStopNeverWithViewer(t *testing.T) {
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	tm := fast()
	tm.IdleStop = 300 * time.Millisecond
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: live.URL}}}, tm, source.NewReader(), nil)
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Done():
		t.Fatal("stopped with a viewer attached")
	case <-time.After(1500 * time.Millisecond):
	}
	release()
	select {
	case <-c.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop after the last viewer left")
	}
}

func TestBreakerOpensAfterThreeFailures(t *testing.T) {
	var hits atomic.Int32
	flaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(503)
	}))
	defer flaky.Close()
	var bHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		bHits.Add(1)
		w.WriteHeader(503)
	}))
	defer other.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: flaky.URL}, {URL: other.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	waitFor(t, "both breakers", func() bool { st := c.Status(); return st.BreakerOpen[0] && st.BreakerOpen[1] })
	if hits.Load() != 3 || bHits.Load() != 3 {
		t.Fatalf("tries before the breakers opened: %d and %d, want 3 each", hits.Load(), bHits.Load())
	}
}

func TestPrimaryWithoutKeyframeLeavesBackupPlaying(t *testing.T) {
	var up atomic.Bool
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(502)
			return
		}
		g := &tstest.Gen{GOP: 100_000}
		g.Next() // the only keyframe is never sent
		tstest.Serve(g, -1, 4*time.Millisecond)(w, r)
	}))
	defer primary.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer backup.Close()
	tm := fast()
	tm.PrimaryRetry = 200 * time.Millisecond
	tm.PrimaryKeyWait = 300 * time.Millisecond
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: primary.URL}, {URL: backup.URL}}}, tm, source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitFor(t, "the backup", func() bool { return c.Status().ActiveSource == 1 })
	up.Store(true)
	waitFor(t, "a failed return attempt", func() bool { return c.Status().SourceErrors[0] == "no keyframe within the switch wait" })
	out := readFor(t, r, 500*time.Millisecond)
	rep, err := tstest.Check(out, norm.OutFirstPID, 0x1B)
	if err != nil || rep.Packets == 0 || c.Status().ActiveSource != 1 {
		t.Fatalf("the backup must keep playing: packets %d active %d err %v", rep.Packets, c.Status().ActiveSource, err)
	}
}

func TestNoGoroutineLeakOnFailedPrimaryRetries(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) }))
	defer primary.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer backup.Close()
	tm := fast()
	tm.PrimaryRetry = 30 * time.Millisecond
	tm.FailStreak = 1_000_000 // keep retrying the primary
	before := runtime.NumGoroutine()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: primary.URL}, {URL: backup.URL}}}, tm, source.NewReader(), nil)
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // dozens of failed retries
	release()
	c.Stop()
	primary.CloseClientConnections()
	backup.CloseClientConnections()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+3 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+3 {
		t.Fatalf("%d goroutines after stop, %d before", n, before)
	}
}

func TestShortOutageOfOnlySourceRecovers(t *testing.T) {
	var down atomic.Bool
	g := &tstest.Gen{}
	var mu sync.Mutex
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(503)
			return
		}
		mu.Lock()
		h := tstest.Serve(g, -1, 4*time.Millisecond)
		mu.Unlock()
		h(w, r)
	}))
	defer src.Close()
	tm := fast()
	tm.BreakerAfter = time.Minute // as in production: a short outage never opens it
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: src.URL}}}, tm, source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	down.Store(true)
	src.CloseClientConnections()
	time.Sleep(time.Second) // many failures, all within a second
	if st := c.Status(); st.BreakerOpen[0] {
		t.Fatal("a one-second outage opened the breaker")
	}
	down.Store(false)
	waitFor(t, "the source back", func() bool { return c.Status().ActiveSource == 0 })
}

func TestViewersRetryWhenEveryBreakerIsOpen(t *testing.T) {
	var up atomic.Bool
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(404) // dead: the breaker opens at once
			return
		}
		tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)(w, r)
	}))
	defer src.Close()
	tm := fast()
	tm.ViewerRetry = 200 * time.Millisecond
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: src.URL}}}, tm, source.NewReader(), nil)
	defer c.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitFor(t, "the breaker", func() bool { return c.Status().BreakerOpen[0] })
	go c.Attach(ctx, 10*time.Second) // a viewer arrives during the breaker wait
	up.Store(true)
	waitFor(t, "a retry for the waiting viewer", func() bool { return c.Status().ActiveSource == 0 })
}

// One 404 closes the only source for half an hour. A recorder without a
// viewer gets it back too: it asks every RecorderRetry.
func TestRecorderRetriesWhenEveryBreakerIsOpen(t *testing.T) {
	var hits atomic.Int32
	var up atomic.Bool
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !up.Load() {
			w.WriteHeader(404)
			return
		}
		tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)(w, r)
	}))
	defer src.Close()
	tm := fast()
	tm.ViewerRetry, tm.RecorderRetry = 100*time.Millisecond, 800*time.Millisecond
	c := Start(context.Background(), cfgOf(source.Spec{URL: src.URL}), tm, source.NewReader(), nil)
	defer c.Stop()
	defer c.Hold()()
	waitFor(t, "the breaker", func() bool { return c.Status().BreakerOpen[0] })
	time.Sleep(500 * time.Millisecond) // five steps of a viewer
	if n := hits.Load(); n != 1 {
		t.Fatalf("the source was asked %d times before RecorderRetry", n)
	}
	up.Store(true)
	waitFor(t, "a retry for the recorder", func() bool { return c.Status().ActiveSource == 0 })
}

// A held channel whose sources rest gets back whichever works again first,
// within one RecorderRetry: not one source per round, and not only when the
// last of them has opened its breaker too.
func TestHeldChannelTriesEverySource(t *testing.T) {
	for _, second := range []int{404, 500} { // dead as well, or failing for less than BreakerAfter
		var up [3]atomic.Bool
		var specs []source.Spec
		for i := range up {
			src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !up[i].Load() {
					w.WriteHeader(map[bool]int{true: second, false: 404}[i == 1])
					return
				}
				tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)(w, r)
			}))
			defer src.Close()
			specs = append(specs, source.Spec{URL: src.URL})
		}
		for works := range up {
			if works == 1 {
				continue
			}
			tm := fast()
			tm.RecorderRetry, tm.ViewerRetry, tm.BreakerAfter = 600*time.Millisecond, 600*time.Millisecond, time.Hour
			c := Start(context.Background(), cfgOf(specs...), tm, source.NewReader(), nil)
			release := c.Hold()
			waitFor(t, "the breakers", func() bool { s := c.Status(); return s.BreakerOpen[0] && s.BreakerOpen[2] })
			up[works].Store(true)
			at := time.Now()
			waitFor(t, "the source that works again", func() bool { return c.Status().ActiveSource == works })
			if d := time.Since(at); d > 3*time.Second {
				t.Errorf("source %d came back after %v, RecorderRetry is %v", works, d, tm.RecorderRetry)
			}
			up[works].Store(false)
			release()
			c.Stop()
		}
	}
}

// A source counts as playing (ActiveSource) from its first data, not from
// the moment it is opened: a report taken in between said "running" for a
// channel whose only source then failed (TestAdminViews).
func TestActiveSourceFromFirstData(t *testing.T) {
	asked, send := make(chan struct{}, 1), make(chan struct{})
	gen := tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case asked <- struct{}{}:
		default:
		}
		w.Header().Set("Content-Type", "video/mp2t")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-send:
		case <-r.Context().Done():
			return
		}
		gen.ServeHTTP(w, r)
	}))
	defer src.Close()
	defer func() {
		select {
		case <-send:
		default:
			close(send)
		}
	}()
	tm := fast()
	tm.StallWarm, tm.StallNormal = time.Minute, time.Minute // the silent source is not dropped meanwhile
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: src.URL}}}, tm, source.NewReader(), nil)
	defer c.Stop()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the source was not opened")
	}
	time.Sleep(200 * time.Millisecond) // open, answered, no data yet
	if st := c.Status(); st.ActiveSource != -1 {
		t.Fatalf("a source without data counts as playing: %+v", st)
	}
	close(send)
	waitFor(t, "the source playing", func() bool { return c.Status().ActiveSource == 0 })
}

// TestSilentPrimaryGoesToNextAtOnce: a source that takes a connection and
// never answers is not tried a second time before the backup plays.
func TestSilentPrimaryGoesToNextAtOnce(t *testing.T) {
	var hits atomic.Int32
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-r.Context().Done()
	}))
	defer silent.Close()
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: silent.URL}, {URL: live.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 8*time.Second) // the agent's StartWait
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if n := hits.Load(); n != 1 {
		t.Errorf("the silent source was tried %d times", n)
	}
}

// TestNoPictureGoesToNext: data without a picture is a failure when there is
// another source.
func TestNoPictureGoesToNext(t *testing.T) {
	null := make([]byte, 188)
	null[0], null[1], null[2], null[3] = 0x47, 0x1F, 0xFF, 0x10
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			for range 64 {
				_, _ = w.Write(null)
			}
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer empty.Close()
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: empty.URL}, {URL: live.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if st := c.Status(); st.ActiveSource != 1 || !strings.Contains(st.SourceErrors[0], "no picture") {
		t.Errorf("%+v", st)
	}
}

// PrimaryNow brings a primary back whose breaker is open and whose turn by
// the clock is an hour away: beside the backup that plays, and for a channel
// that waits with every breaker open.
func TestPrimaryNow(t *testing.T) {
	var up atomic.Bool
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(404) // dead: its breaker opens at once
			return
		}
		tstest.Serve(&tstest.Gen{Base: 9_000_000}, -1, 4*time.Millisecond)(w, r)
	}))
	defer primary.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 100}, -1, 4*time.Millisecond))
	defer backup.Close()
	for _, sources := range [][]source.Spec{{{URL: primary.URL}, {URL: backup.URL}}, {{URL: primary.URL}}} {
		up.Store(false)
		c := Start(context.Background(), Config{ID: "t", Sources: sources}, fast(), source.NewReader(), nil)
		release := c.Hold()
		waitFor(t, "the primary's breaker", func() bool { return c.Status().BreakerOpen[0] })
		if len(sources) > 1 {
			waitFor(t, "the backup", func() bool { return c.Status().ActiveSource == 1 })
		}
		up.Store(true)
		c.PrimaryNow()
		waitFor(t, "the primary", func() bool { return c.Status().ActiveSource == 0 })
		release()
		c.Stop()
	}
}
