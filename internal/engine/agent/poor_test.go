package agent

import (
	"context"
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

// The main source is dead and the backup's picture stands still: the second
// backup takes over, at the main source's provider as well as at another.
func TestPoorSourceMainsProvider(t *testing.T) {
	for _, provs := range [][]int64{{3, 4, 3}, {3, 4, 5}} {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/1.ts") {
					http.NotFound(w, r)
					return
				}
				g := &tstest.Gen{}
				for n := 0; r.Context().Err() == nil; n++ {
					if strings.HasSuffix(r.URL.Path, "/3.ts") {
						g.FrameSize = 700 + n*37%97
					}
					if _, err := w.Write(g.Next()); err != nil {
						return
					}
					w.(http.Flusher).Flush()
					time.Sleep(40 * time.Millisecond)
				}
			}))
			defer srv.Close()
			log := slog.New(slog.DiscardHandler)
			a := New(Config{}, channel.Timing{}, log)
			defer a.Close()
			m := &fakeMain{n: 5, held: map[string]bool{}}
			a.slots.ask = m.ask
			cfg := channel.Config{ID: "c1", Num: 1, LeavePoor: true, Providers: provs, Pools: []bool{true, true, true}}
			for _, n := range []string{"1", "2", "3"} {
				cfg.Sources = append(cfg.Sources, source.Spec{URL: srv.URL + "/live/line/pw/" + n + ".ts"})
			}
			a.ApplyChannels([]channel.Config{cfg})
			ch := channel.Start(context.Background(), cfg, channel.Timing{PoorFor: time.Second}, a.relayRunner("c1", source.NewReader()), log)
			defer ch.Stop()
			_, rel, err := ch.Attach(context.Background(), 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer rel()
			for end := time.Now().Add(50 * time.Second); ch.Status().ActiveSource != 2; time.Sleep(50 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("providers %v: source %d plays, %d of 5 connections held", provs, ch.Status().ActiveSource, m.holding())
				}
			}
		})
	}
}
