package worker

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestPoolDASH: a DASH source over HTTPS runs in a worker like any other TLS
// source: every picture of an ended presentation reaches the agent's sink.
func TestPoolDASH(t *testing.T) {
	if !Uses(source.Spec{URL: "https://h/live.mpd"}) || Uses(source.Spec{URL: "http://h/live.mpd"}) {
		t.Fatal("DASH over HTTPS goes to a worker, over HTTP it stays in the agent")
	}
	mux := http.NewServeMux()
	(&tstest.DASH{SegDur: time.Second}).Register(mux)
	src := newTLSSource(t, mux)
	p := testPool(t, Config{CAFile: src.caFile})
	var mu sync.Mutex
	pictures, frames := 0, 0
	err := p.Run(context.Background(), "dash", source.Spec{URL: src.URL + "/dash/static/1/manifest.mpd"}, stallOf(2*time.Second), func(b []byte) {
		mu.Lock()
		for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
			if pkt := b[i : i+ts.PacketSize]; ts.PUSI(pkt) {
				if _, _, ok := ts.PESTimes(pkt); ok && ts.Payload(pkt)[3]&0xF0 == 0xE0 {
					pictures++
				} else if ok {
					frames++
				}
			}
		}
		mu.Unlock()
		source.PutBatch(b)
	})
	if source.KindOf(err) != source.KindTransient || !strings.Contains(err.Error(), "presentation ended") {
		t.Fatalf("session ended %v, want the presentation's end", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if pictures != 5*25 || frames < 5*46 {
		t.Fatalf("%d pictures and %d audio frames of 5 s", pictures, frames)
	}
}
