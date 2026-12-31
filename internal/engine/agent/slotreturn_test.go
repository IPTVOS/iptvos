package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// accountSource serves one provider's channels and records the most
// connections its account had open at once.
type accountSource struct {
	*httptest.Server
	mu        sync.Mutex
	open, max int
	mainUp    atomic.Bool
	cutBackup chan struct{}
}

func newAccountSource(t *testing.T) *accountSource {
	s := &accountSource{cutBackup: make(chan struct{})}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		main := r.URL.Path == "/live/line/pw/main.ts" || r.URL.Path == "/live/acc7/pw7/main.ts"
		if main && !s.mainUp.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		s.mu.Lock()
		s.open++
		s.max = max(s.max, s.open)
		s.mu.Unlock()
		defer func() { s.mu.Lock(); s.open--; s.mu.Unlock() }()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		if !main {
			go func() {
				select {
				case <-s.cutBackup:
					cancel()
				case <-ctx.Done():
				}
			}()
		}
		tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)(w, r.WithContext(ctx))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *accountSource) most() int { s.mu.Lock(); defer s.mu.Unlock(); return s.max }

// TestReturnToPrimarySlot: main and backup are at one provider. With one
// connection the primary is never opened beside the backup: it is the next
// source when the backup ends. With two, it comes back beside the backup on a
// slot of its own and the other slot goes back at once.
func TestReturnToPrimarySlot(t *testing.T) {
	for _, conns := range []int{1, 2} {
		s := newAccountSource(t)
		a := New(Config{BufferBudgetMB: 64}, channel.Timing{PrimaryRetry: 200 * time.Millisecond, BreakerAfter: time.Hour, Backoff: 10 * time.Millisecond},
			slog.New(slog.NewTextHandler(io.Discard, nil)))
		m := &fakeMain{n: conns, held: map[string]bool{}}
		a.slots.ask = m.ask
		spec := func(n string) source.Spec { return source.Spec{URL: s.URL + "/live/line/pw/" + n + ".ts"} }
		a.ApplyChannels([]channel.Config{{ID: "c1", Num: 1, Sources: []source.Spec{spec("main"), spec("backup")}, Providers: []int64{3, 3}, Pools: []bool{true, true}}})
		c, err := a.channel("c1")
		if err != nil {
			t.Fatal(err)
		}
		release := c.Hold()
		eventually(t, "the backup", 5*time.Second, func() bool { return c.Status().ActiveSource == 1 })
		s.mainUp.Store(true)
		if conns == 1 {
			asks := func() int { m.mu.Lock(); defer m.mu.Unlock(); return m.asks }
			was := asks()
			eventually(t, "refused attempts", 5*time.Second, func() bool { return asks() >= was+3 })
			if c.Status().ActiveSource != 1 || s.most() != 1 || a.slotRefused("c1") {
				t.Fatalf("one connection: %d open at once, %+v", s.most(), c.Status())
			}
			close(s.cutBackup)
		}
		eventually(t, "the primary", 5*time.Second, func() bool { return c.Status().ActiveSource == 0 })
		if got := s.most(); got > conns {
			t.Fatalf("%d connections open at once, the provider allows %d", got, conns)
		}
		eventually(t, "one slot left", 5*time.Second, func() bool { return m.holding() == 1 && len(a.slotReport()) == 1 })
		release()
		a.Close()
		eventually(t, "no slot left", 5*time.Second, func() bool { return len(a.slotReport()) == 0 })
	}
}
