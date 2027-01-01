package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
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
