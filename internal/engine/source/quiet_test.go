package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// seconds runs the reader on h for d and returns the seconds of content it
// passed on and how it ended.
func seconds(t *testing.T, h http.HandlerFunc, stall, d time.Duration) (float64, Kind) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	var got []byte
	err := NewReader().Run(ctx, Spec{URL: srv.URL}, func() time.Duration { return stall }, func(b []byte) {
		got = append(got, b...)
		PutBatch(b)
	})
	rep, cerr := tstest.Check(got, 0x101, 0x1B)
	if cerr != nil {
		t.Fatal(cerr)
	}
	return float64(rep.LastDTS-rep.FirstDTS) / ts.ClockHz, KindOf(err)
}

// A source that sends 3 s of content every 3 s is not stalled in between;
// once it stops for good, it is.
func TestBurstsAreNoStall(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	secs, kind := seconds(t, func(w http.ResponseWriter, r *http.Request) {
		for range 4 {
			w.Write(g.Frames(75))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
		<-r.Context().Done()
	}, time.Second, 20*time.Second)
	if kind != KindStall || secs < 11 {
		t.Fatalf("%.1f s of 12 s, ended %v: want all of it, then a stall", secs, kind)
	}
}

// A source ten times as fast as real time is slowed down.
func TestFastSourceIsSlowed(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	secs, kind := seconds(t, func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			if _, err := w.Write(g.Frames(50)); err != nil {
				return
			}
			time.Sleep(100 * time.Millisecond) // 20 times
		}
	}, time.Second, 10*time.Second)
	if kind != KindStopped || secs < 30 || secs > 60 {
		t.Fatalf("%.1f s of content in 10 s, ended %v", secs, kind)
	}
}

func TestQuiet(t *testing.T) {
	for _, c := range []struct{ stall, burst, want time.Duration }{
		{1500 * time.Millisecond, 0, 1500 * time.Millisecond},
		{1500 * time.Millisecond, 6 * time.Second, 9 * time.Second},
		{1500 * time.Millisecond, time.Minute, maxQuiet},
		{30 * time.Second, time.Minute, 30 * time.Second},
	} {
		if got := quiet(c.stall, c.burst); got != c.want {
			t.Errorf("quiet(%v, %v) = %v, want %v", c.stall, c.burst, got, c.want)
		}
	}
}

// A target duration far above the real segments loses none of them.
func TestHLSLargeTargetLosesNothing(t *testing.T) {
	t.Parallel()
	h := &tstest.HLS{Segs: genSegs(&tstest.Gen{}, 30), Window: 4, Initial: 4, Target: 6, Start: time.Now()}
	srv := httptest.NewServer(h)
	defer srv.Close()
	bs, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/index.m3u8"}, 12*time.Second, 2500*time.Millisecond)
	if KindOf(err) != KindStopped {
		t.Fatalf("ended %v", err)
	}
	data, joints := joined(bs)
	rep, cerr := tstest.Check(data, 0x101, 0x1B)
	if secs := float64(rep.LastDTS-rep.FirstDTS) / ts.ClockHz; cerr != nil || joints != 0 || secs < 11 {
		t.Fatalf("%.1f s in 12 s, %d joints, %v", secs, joints, cerr)
	}
}
