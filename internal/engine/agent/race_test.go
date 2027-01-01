package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A race between a silent main source and its backup takes a second
// connection of the provider, only a free one, and the loser's is back at
// once.
func TestRaceSlots(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		max   int
		provs []int64
		plays bool
	}{{"same provider", 2, []int64{3, 3}, true}, {"two providers", 2, []int64{3, 4}, true}, {"no free connection", 1, []int64{3, 3}, false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			live := tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/1.ts") {
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				live(w, r)
			}))
			t.Cleanup(srv.Close)
			a := New(Config{}, channel.Timing{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			t.Cleanup(a.Close)
			m := &fakeMain{n: c.max, held: map[string]bool{}}
			a.slots.ask, a.slots.linger = m.ask, time.Hour
			cfg := channel.Config{ID: "c1", Num: 1, Race: true, Providers: c.provs, Pools: []bool{true, true},
				Sources: []source.Spec{{URL: srv.URL + "/live/line/pw/1.ts"}, {URL: srv.URL + "/live/line/pw/2.ts"}}}
			a.ApplyChannels([]channel.Config{cfg})
			ch := channel.Start(context.Background(), cfg, channel.Timing{RaceAfter: 200 * time.Millisecond}, a.relayRunner("c1", source.NewReader()), nil)
			defer ch.Stop()
			_, release, err := ch.Attach(context.Background(), 2*time.Second)
			if (err == nil) != c.plays {
				t.Fatalf("the picture: %v", err)
			}
			if err == nil {
				defer release()
			}
			waitUntil(t, "one connection", time.Second, func() bool { return m.holding() == 1 })
			if a.slotRefused("c1") {
				t.Error("a race without a connection refuses viewers")
			}
		})
	}
}

// TestRaceBesideSlowMain: while the panel has not answered the main source's
// request, a backup at the same provider is not opened: both would read one
// connection.
func TestRaceBesideSlowMain(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(srv.Close)
	a := New(Config{}, channel.Timing{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(a.Close)
	m := &fakeMain{n: 1, held: map[string]bool{}}
	var asked atomic.Int32
	a.slots.ask = func(ctx context.Context, req uplink.SlotRequest) (uplink.SlotGrant, error) {
		asked.Add(1)
		time.Sleep(700 * time.Millisecond)
		return m.ask(ctx, req)
	}
	cfg := channel.Config{ID: "c1", Num: 1, Race: true, Providers: []int64{3, 3}, Pools: []bool{true, true},
		Sources: []source.Spec{{URL: srv.URL + "/live/line/pw/1.ts"}, {URL: srv.URL + "/live/line/pw/2.ts"}}}
	a.ApplyChannels([]channel.Config{cfg})
	ch := channel.Start(context.Background(), cfg, channel.Timing{RaceAfter: 100 * time.Millisecond}, a.relayRunner("c1", source.NewReader()), nil)
	defer ch.Stop()
	_, release, err := ch.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if n := asked.Load(); n != 1 || m.holding() != 1 {
		t.Errorf("asked %d times, %d held: want the main source's connection alone", n, m.holding())
	}
}

// TestRaceBackupFails: the connection of a backup that brought nothing goes
// back at once, also at another provider.
func TestRaceBackupFails(t *testing.T) {
	t.Parallel()
	var tried atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/2.ts") {
			tried.Store(true)
			http.NotFound(w, r)
			return
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	a := New(Config{}, channel.Timing{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(a.Close)
	m := &fakeMain{n: 2, held: map[string]bool{}}
	a.slots.ask, a.slots.linger = m.ask, time.Hour
	cfg := channel.Config{ID: "c1", Num: 1, Race: true, Providers: []int64{3, 4}, Pools: []bool{true, true},
		Sources: []source.Spec{{URL: srv.URL + "/live/line/pw/1.ts"}, {URL: srv.URL + "/live/line/pw/2.ts"}}}
	a.ApplyChannels([]channel.Config{cfg})
	ch := channel.Start(context.Background(), cfg, channel.Timing{RaceAfter: 50 * time.Millisecond, FirstData: 5 * time.Second}, a.relayRunner("c1", source.NewReader()), nil)
	defer ch.Stop()
	go ch.Attach(context.Background(), 2*time.Second)
	waitUntil(t, "the backup is tried", 2*time.Second, tried.Load)
	waitUntil(t, "its connection is free", time.Second, func() bool { return m.holding() == 1 })
}
