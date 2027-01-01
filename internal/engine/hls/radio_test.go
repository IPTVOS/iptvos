package hls

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// A radio channel (sound, no picture) gives segments of the usual length, one
// after the other, and goes on after a pause of its source.
func TestRadioOutput(t *testing.T) {
	t.Parallel()
	src := &gapSource{g: &tstest.Gen{NoVideo: true, FPS: testFPS}}
	c := startChannel(t, src)
	o := startOutput(t, c, testOptions(t.TempDir()))
	until := func(what string, n int) playlist {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if p := parsePlaylist(t, o.Playlist("")); p.seq+len(p.entries) >= n {
				return p
			}
		}
		t.Fatalf("%s: %s", what, o.Playlist(""))
		return playlist{}
	}
	p := until("segments", 5)
	for _, e := range p.entries {
		if e.dur < 0.4 || e.dur > 2.5 || e.disc {
			t.Fatalf("segment %+v in %+v", e, p)
		}
	}
	src.paused.Store(true)
	time.Sleep(300 * time.Millisecond)
	src.paused.Store(false)
	until("segments after a pause", p.seq+len(p.entries)+3)
}
