package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// A radio channel (sound, no picture) with a backup stays on its source: no
// rule that waits for a picture, or judges one, takes it away.
func TestRadioStaysOnItsSource(t *testing.T) {
	t.Parallel()
	moving := new(atomic.Bool)
	for _, c := range []struct {
		name   string
		backup tstest.Gen
	}{{"a radio backup", tstest.Gen{NoVideo: true}}, {"a television backup", tstest.Gen{}}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := poorRun(t, 6*time.Second, picture(moving, tstest.Gen{NoVideo: true}), picture(moving, c.backup))
			if s.ActiveSource != 0 || s.Switches != 0 {
				t.Fatalf("source %d after %d switches: %s", s.ActiveSource, s.Switches, s.LastFailure)
			}
		})
	}
}

// An internet radio station (MP3 over HTTP, at the speed it plays) is a
// channel like any other: a viewer who joins gets sound at once, as MPEG-TS
// with one audio stream, and the channel stays on its source.
func TestInternetRadioPlays(t *testing.T) {
	t.Parallel()
	frame := append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 413)...) // MPEG-1 Layer III, 128 kbit/s, 44.1 kHz
	station := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		for i := 0; r.Context().Err() == nil; i++ {
			if _, err := w.Write(frame); err != nil {
				return
			}
			if i > 80 { // after the burst a station starts with
				w.(http.Flusher).Flush()
				time.Sleep(26 * time.Millisecond)
			}
		}
	}))
	t.Cleanup(station.Close)
	tm := fast()
	tm.qualityWindow, tm.PoorFor, tm.JudgeFor = 300*time.Millisecond, 500*time.Millisecond, 3*time.Second
	ch := Start(context.Background(), Config{ID: "t", LeavePoor: true, Sources: []source.Spec{{URL: station.URL}}}, tm, source.NewReader(), nil)
	t.Cleanup(ch.Stop)
	r, release, err := ch.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	got := readFor(t, r, 1500*time.Millisecond)
	if len(got) < 20*188 {
		t.Fatalf("a viewer got %d bytes in 1.5 s", len(got))
	}
	res := probe.Probe(got)
	if res.Video != nil || len(res.Audio) != 1 || res.Audio[0].Codec != "mp3" {
		t.Fatalf("the channel carries %+v, want one MP3 stream and no picture", res)
	}
	late, release2, err := ch.Attach(context.Background(), 5*time.Second) // someone zapping in later
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release2)
	began := time.Now()
	if n := len(readFor(t, late, 700*time.Millisecond)); n == 0 {
		t.Fatalf("a viewer who joined later got nothing in %s", time.Since(began))
	}
	time.Sleep(3 * time.Second) // long enough for every rule that judges a picture
	if s := ch.Status(); s.ActiveSource != 0 || s.Switches != 0 || s.LastFailure != "" {
		t.Fatalf("source %d after %d switches: %s", s.ActiveSource, s.Switches, s.LastFailure)
	}
	if q := ch.Quality(); q.Frozen || q.NoAudio || q.Loops != 0 {
		t.Fatalf("a radio station is judged like a picture: %+v", q)
	}
}
