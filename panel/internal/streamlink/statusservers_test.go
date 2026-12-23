package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The status page's check of a server (#187): away, its play port, an
// agent too old to get viewers, and its channels.
func TestStatusOf(t *testing.T) {
	now := time.Now()
	s := Server{ID: 2, Name: "lb-2", Role: RoleLB, Status: StatusActive}
	ch := func(states ...string) []uplink.ChannelState {
		var out []uplink.ChannelState
		for _, st := range states {
			out = append(out, uplink.ChannelState{State: st})
		}
		return out
	}
	up := func(proto int, states ...string) *lbLive {
		return &lbLive{connected: true, repAt: now, rep: uplink.Report{Protocol: proto, ChannelStates: ch(states...)}}
	}
	for _, c := range []struct {
		name string
		l    *lbLive
		port bool
		want string
		why  string
	}{
		{"never connected", nil, false, StatusDown, "away"},
		{"reconnecting within the grace", &lbLive{lostAt: now.Add(-5 * time.Second)}, false, StatusOK, ""},
		{"away", &lbLive{lostAt: now.Add(-time.Minute)}, false, StatusDown, "away"},
		{"play port", up(ViewerProtocol, "running"), true, StatusDown, "port"},
		{"too old", up(ViewerProtocol-1, "running"), false, StatusDown, "too_old"},
		{"one of ten down", up(ViewerProtocol, "running", "running", "running", "running", "running", "running", "running", "running", "running", "down"), false, StatusOK, ""},
		{"two of ten down", up(ViewerProtocol, "running", "running", "running", "running", "running", "running", "running", "running", "down", "down"), false, StatusDegraded, "channels"},
		{"ok", up(ViewerProtocol, "running", "starting"), false, StatusOK, ""},
	} {
		got := statusOf(s, c.l, c.port, now)
		if got.Result != c.want || got.Why != c.why {
			t.Errorf("%s: %s (%s), want %s (%s)", c.name, got.Result, got.Why, c.want, c.why)
		}
	}
}
