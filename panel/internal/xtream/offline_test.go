package xtream

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A dead channel that was on air a moment ago is in an outage: no offline
// clip until outageGrace has passed (IPT-281).
func TestOfflineAfterOutageGrace(t *testing.T) {
	now := time.Now()
	at := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	cases := []struct {
		name string
		hl   *store.StreamHealth
		want bool
	}{
		{"no record", nil, false},
		{"ok", &store.StreamHealth{Status: "ok", OKAt: at(time.Hour)}, false},
		{"failing", &store.StreamHealth{Status: "failing"}, false},
		{"dead, never on air", &store.StreamHealth{Status: "dead"}, true},
		{"dead, on air 40 s ago", &store.StreamHealth{Status: "dead", OKAt: at(40 * time.Second)}, false},
		{"dead, on air 2 min ago", &store.StreamHealth{Status: "dead", OKAt: at(2 * time.Minute)}, false},
		{"dead, on air outageGrace ago", &store.StreamHealth{Status: "dead", OKAt: at(outageGrace)}, true},
		{"dead, on air an hour ago", &store.StreamHealth{Status: "dead", OKAt: at(time.Hour)}, true},
	}
	for _, c := range cases {
		if got := offline(c.hl, now); got != c.want {
			t.Errorf("%s: offline = %v, want %v", c.name, got, c.want)
		}
	}
}
