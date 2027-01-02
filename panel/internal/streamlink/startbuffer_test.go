package streamlink

import "testing"

// The start buffer a stream server gets: the channel's own setting before
// the panel's; -1 automatic, 0 off, else seconds.
func TestStartBuffer(t *testing.T) {
	for _, c := range []struct {
		channel, panel string
		want           int
	}{
		{"", "auto", -1}, {"", "off", 0}, {"", "3", 3}, {"", "", -1},
		{"auto", "off", -1}, {"off", "auto", 0}, {"8", "off", 8}, {"2", "5", 2},
	} {
		if got := startBuffer(c.channel, c.panel); got != c.want {
			t.Errorf("channel %q, panel %q: %d, want %d", c.channel, c.panel, got, c.want)
		}
	}
}
