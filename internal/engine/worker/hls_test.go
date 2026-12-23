package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestPoolHLSJoint: an HTTPS HLS source runs in a worker and its
// discontinuity reaches the agent's sink as an empty batch (a joint), with
// every packet in between.
func TestPoolHLSJoint(t *testing.T) {
	if !Uses(source.Spec{URL: "https://h/live.m3u8"}) || Uses(source.Spec{URL: "http://h/live.m3u8"}) {
		t.Fatal("HLS over HTTPS goes to a worker, over HTTP it stays in the agent")
	}
	g1, g2 := &tstest.Gen{}, &tstest.Gen{Base: 40 * ts.ClockHz}
	segs := [][]byte{g1.Frames(25), g1.Frames(25), g2.Frames(25)}
	src := newTLSSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/live.m3u8" {
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\ns0.ts\n#EXTINF:1,\ns1.ts\n#EXT-X-DISCONTINUITY\n#EXTINF:1,\ns2.ts\n#EXT-X-ENDLIST\n")
			return
		}
		var i int
		if _, err := fmt.Sscanf(r.URL.Path, "/s%d.ts", &i); err != nil || i < 0 || i >= len(segs) {
			http.NotFound(w, r)
			return
		}
		w.Write(segs[i])
	}))
	p := testPool(t, Config{CAFile: src.caFile})
	var mu sync.Mutex
	var got []byte
	at := -1
	err := p.Run(context.Background(), "hls", source.Spec{URL: src.URL + "/live.m3u8"}, stallOf(2*time.Second), func(b []byte) {
		mu.Lock()
		if len(b) == 0 {
			if at >= 0 {
				t.Error("more than one joint")
			}
			at = len(got)
		}
		got = append(got, b...)
		mu.Unlock()
		source.PutBatch(b)
	})
	if source.KindOf(err) != source.KindTransient || !strings.Contains(err.Error(), "ENDLIST") {
		t.Fatalf("session ended %v, want the playlist's end", err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := bytes.Join(segs, nil)
	if !bytes.Equal(got, want) || at != len(segs[0])+len(segs[1]) {
		t.Fatalf("got %d bytes with the joint at %d, want %d with it at %d", len(got), at, len(want), len(segs[0])+len(segs[1]))
	}
}

// TestRunnerMovesMixedHLSToWorker: an HLS playlist over plain HTTP whose
// segments are HTTPS starts in the agent's reader, which stops at the first
// HTTPS request (source.ErrNeedsWorker); the same session goes on in a
// worker, which reads every segment, and the next session starts there (a
// retry of the ended playlist there has nothing more to play).
func TestRunnerMovesMixedHLSToWorker(t *testing.T) {
	g := &tstest.Gen{}
	segs := [][]byte{g.Frames(25), g.Frames(25), g.Frames(25)}
	tlsSrv := newTLSSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var i int
		if _, err := fmt.Sscanf(r.URL.Path, "/s%d.ts", &i); err != nil || i < 0 || i >= len(segs) {
			http.NotFound(w, r)
			return
		}
		w.Write(segs[i])
	}))
	var hits atomic.Int64
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\n%[1]s/s0.ts\n#EXTINF:1,\n%[1]s/s1.ts\n#EXTINF:1,\n%[1]s/s2.ts\n#EXT-X-ENDLIST\n", tlsSrv.URL)
	}))
	defer plain.Close()
	local := source.NewReader()
	local.HLSTLSInWorker = true
	spec := source.Spec{URL: plain.URL + "/live.m3u8"}
	if Uses(spec) {
		t.Fatal("an HTTP playlist goes to a worker by its URL")
	}
	r := testPool(t, Config{CAFile: tlsSrv.caFile}).Runner("mixed", local)
	for round, wantHits := range []int64{2, 3} { // the agent's and the worker's request, then the worker's
		var mu sync.Mutex
		var got []byte
		err := r.Run(context.Background(), spec, stallOf(2*time.Second), func(b []byte) {
			mu.Lock()
			got = append(got, b...)
			mu.Unlock()
			source.PutBatch(b)
		})
		if source.KindOf(err) != source.KindTransient || !strings.Contains(err.Error(), "ENDLIST") {
			t.Fatalf("round %d ended %v, want the playlist's end", round, err)
		}
		if !local.NeedsWorker(spec) {
			t.Fatal("the reader did not remember the source needs a worker")
		}
		if hits.Load() != wantHits {
			t.Fatalf("round %d: %d playlist requests, want %d", round, hits.Load(), wantHits)
		}
		mu.Lock()
		if round == 0 && !bytes.Equal(got, bytes.Join(segs, nil)) {
			t.Fatalf("%d bytes, want every segment (%d)", len(got), len(bytes.Join(segs, nil)))
		}
		mu.Unlock()
	}

	// without workers the agent reads it itself
	rd := source.NewReader()
	err := (&Runner{local: rd}).Run(context.Background(), spec, stallOf(2*time.Second), func(b []byte) { source.PutBatch(b) })
	if errors.Is(err, source.ErrNeedsWorker) || rd.NeedsWorker(spec) {
		t.Fatalf("a reader without HLSTLSInWorker moved the source: %v", err)
	}
}
