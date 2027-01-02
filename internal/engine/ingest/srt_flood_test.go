package ingest

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// An induction flood beside a running encoder: what share of the encoder's
// packets the listener still takes.
func TestInductionFlood(t *testing.T) {
	if testing.Short() {
		t.Skip("three seconds of a flood")
	}
	floodAt(t, 50000)
}

func floodAt(t *testing.T, rate int) {
	s := testServer(t, Entry{Channel: "c1", Proto: SRT, Ingest: source.Ingest{Key: testKey}})
	k, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey})
	if err != nil {
		t.Fatal(err)
	}
	p := pubOf(s, "c1")
	p.attach(&reader{sink: func(b []byte) { source.PutBatch(b) }})
	ua, _ := net.ResolveUDPAddr("udp", s.Addr(SRT))
	var stop atomic.Bool
	var sent atomic.Int64
	for range 3 {
		go func() {
			u, _ := net.DialUDP("udp", nil, ua)
			defer u.Close()
			b := make([]byte, 64)
			b[0] = 0x80
			b[srtHeader+23] = 1
			for !stop.Load() {
				t0 := time.Now()
				for range rate / 3 / 100 {
					if _, err := u.Write(b); err == nil {
						sent.Add(1)
					}
				}
				if d := 10*time.Millisecond - time.Since(t0); d > 0 {
					time.Sleep(d)
				}
			}
		}()
	}
	data := stream(8)
	before := p.bytes.Load()
	n := 0
	start := time.Now()
	for time.Since(start) < 3*time.Second { // 1000 packets a second
		k.send(k.seq+uint32(n), data[n%len(data)])
		n++
		time.Sleep(time.Millisecond)
	}
	stop.Store(true)
	time.Sleep(200 * time.Millisecond)
	got := p.bytes.Load() - before
	if want := uint64(n * len(data[0])); got < want*8/10 {
		t.Errorf("beside %d inductions a second the encoder got %d of %d bytes through", sent.Load()/3, got, want)
	}
	t.Logf("flood: %d inductions/s sent; encoder sent %d packets, lost (as counted) %d, dropped %d, bytes taken %d of %d", sent.Load()/3, n, p.lost.Load(), p.dropped.Load(), got, n*len(data[0]))
}
