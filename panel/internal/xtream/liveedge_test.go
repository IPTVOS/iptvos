package xtream

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Only a restreamer's MPEG-TS address is marked: it gets no start buffer.
func TestLiveEdge(t *testing.T) {
	const dest = "http://lb.example/live/7.ts?t=abc"
	for _, c := range []struct {
		kind, format, want string
	}{
		{"restream", "ts", dest + "&edge=1"},
		{"restream", "m3u8", dest},
		{"standard", "ts", dest},
		{"", "ts", dest},
	} {
		if got := liveEdge(dest, &store.User{Kind: c.kind}, c.format); got != c.want {
			t.Errorf("%s line, %s: %s", c.kind, c.format, got)
		}
	}
}
