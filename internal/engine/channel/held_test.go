package channel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestHeldChannelReachesItsLastBackup: with a dead main source and nine
// backups that hang, a round takes longer than RecorderRetry; the good one at
// the end is reached all the same, as without a hold.
func TestHeldChannelReachesItsLastBackup(t *testing.T) {
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/main" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer hang.Close()
	good := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer good.Close()
	specs := []source.Spec{{URL: hang.URL + "/main"}}
	for i := range 9 {
		specs = append(specs, source.Spec{URL: fmt.Sprintf("%s/%d", hang.URL, i)})
	}
	specs = append(specs, source.Spec{URL: good.URL})
	tm := fast()
	tm.FirstData, tm.RecorderRetry, tm.ViewerRetry = 200*time.Millisecond, 500*time.Millisecond, 500*time.Millisecond
	c := Start(context.Background(), cfgOf(specs...), tm, source.NewReader(), nil)
	defer c.Stop()
	defer c.Hold()()
	waitFor(t, "the last backup", func() bool { return c.Status().ActiveSource == len(specs)-1 })
}

// TestHeldChannelAsksRarely: a provider that refuses is asked once per
// RecorderRetry and, when that has not helped for long, more rarely still; a
// viewer is not kept waiting for it, and the channel is back within one pause.
func TestHeldChannelAsksRarely(t *testing.T) {
	for _, code := range []int{403, 404, 500, 200} { // 200: an empty answer
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			t.Parallel()
			var asked atomic.Int64
			var up atomic.Bool
			var mu sync.Mutex
			var at []time.Duration
			began := time.Now()
			src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				mu.Lock()
				at = append(at, time.Since(began))
				mu.Unlock()
				if up.Load() {
					tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)(w, r)
					return
				}
				w.WriteHeader(code)
			}))
			defer src.Close()
			tm := fast()
			tm.Backoff, tm.RecorderRetry, tm.ViewerRetry, tm.BreakerAfter = 10*time.Millisecond, 300*time.Millisecond, 300*time.Millisecond, 1200*time.Millisecond
			c := Start(context.Background(), cfgOf(source.Spec{URL: src.URL}), tm, source.NewReader(), nil)
			defer c.Stop()
			defer c.Hold()()
			in := func(from, to time.Duration) int64 {
				time.Sleep(time.Until(began.Add(from)))
				n := asked.Load()
				time.Sleep(time.Until(began.Add(to)))
				return asked.Load() - n
			}
			if n := in(0, 1500*time.Millisecond); n > 14 {
				t.Errorf("asked %d times at first", n)
			}
			if n := in(2*time.Second, 5*time.Second); n < 4 || n > 11 {
				t.Errorf("asked %d times in ten RecorderRetry", n)
			}
			if n := in(7*time.Second, 10*time.Second); n < 2 || n > 7 {
				t.Errorf("after a long time: asked %d times in ten RecorderRetry", n)
			}
			mu.Lock()
			for i := 1; i < len(at); i++ {
				if gap := at[i] - at[i-1]; at[i] > 1500*time.Millisecond && gap < 250*time.Millisecond {
					t.Errorf("asked again after %v, %v after the start", gap, at[i])
				}
			}
			mu.Unlock()
			up.Store(true)
			back := time.Now()
			waitFor(t, "the source that is back", func() bool { return c.Status().ActiveSource == 0 })
			if d := time.Since(back); d > 1500*time.Millisecond {
				t.Errorf("back after %v", d)
			}
		})
	}
}

// TestHeldChannelAndItsFirstViewer: a viewer who comes during a long pause
// does not wait for its end.
func TestHeldChannelAndItsFirstViewer(t *testing.T) {
	var up atomic.Bool
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(403)
			return
		}
		tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)(w, r)
	}))
	defer src.Close()
	tm := fast()
	tm.Backoff, tm.RecorderRetry, tm.ViewerRetry, tm.BreakerAfter = 10*time.Millisecond, time.Hour, time.Hour, 200*time.Millisecond
	c := Start(context.Background(), cfgOf(source.Spec{URL: src.URL}), tm, source.NewReader(), nil)
	defer c.Stop()
	defer c.Hold()()
	waitFor(t, "the breaker", func() bool { return c.Status().BreakerOpen[0] })
	up.Store(true)
	_, leave, err := c.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatalf("the first viewer: %v", err)
	}
	leave()
}

// TestHeldChannelsDoNotCutEachOther: three Live channels of a provider that
// allows one connection and ends the older one: each asks at most once per
// RecorderRetry, so what plays is not cut all the time.
func TestHeldChannelsDoNotCutEachOther(t *testing.T) {
	var mu sync.Mutex
	var cut context.CancelFunc
	var asked atomic.Int64
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		ctx, cancel := context.WithCancel(r.Context())
		mu.Lock()
		if cut != nil {
			cut()
		}
		cut = cancel
		mu.Unlock()
		tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)(w, r.WithContext(ctx))
	}))
	defer src.Close()
	tm := fast()
	tm.Backoff, tm.MinPlay, tm.RecorderRetry, tm.ViewerRetry, tm.BreakerAfter = 10*time.Millisecond, 100*time.Millisecond, 500*time.Millisecond, 500*time.Millisecond, time.Second
	for i := range 3 {
		cfg := cfgOf(source.Spec{URL: src.URL})
		cfg.ID = fmt.Sprint("c", i)
		c := Start(context.Background(), cfg, tm, source.NewReader(), nil)
		defer c.Stop()
		defer c.Hold()()
	}
	time.Sleep(3 * time.Second)
	n := asked.Load()
	time.Sleep(5 * time.Second)
	if n = asked.Load() - n; n < 3 || n > 33 {
		t.Fatalf("%d connections in ten RecorderRetry of three channels", n)
	}
	t.Logf("%d connections in ten RecorderRetry of three channels", n)
}
