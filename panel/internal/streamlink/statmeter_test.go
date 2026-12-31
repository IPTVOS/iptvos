package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestStatStarts: a session counts as started once, when it began – not
// again for every viewer when the panel restarts or a server was away.
func TestStatStarts(t *testing.T) {
	now := time.Now()
	l := &lbLive{connected: true, repAt: now}
	l.rep.Sessions = []uplink.ReportSession{{Session: "old", Line: 1, Channel: 7, Started: now.Add(-time.Hour)}, {Session: "new", Line: 2, Channel: 7, Started: now.Add(-2 * time.Second)}}
	e := &Engine{servers: map[uint32]Server{2: {ID: 2, Role: RoleLB, Status: StatusActive}}, live: map[uint32]*lbLive{2: l}}
	sample := func(after time.Duration) int {
		now = now.Add(after)
		e.statSample(now)
		if c := e.stat.chans[7]; c != nil {
			return c.starts
		}
		return 0
	}
	if n := sample(0); n != 1 {
		t.Fatalf("after a restart of the panel: %d starts, want the one new session", n)
	}
	sample(10 * time.Minute) // the server is away: no fresh report
	l.repAt = now.Add(statEvery)
	if n := sample(statEvery); n != 1 {
		t.Fatalf("after the server was away: %d starts, want 1", n)
	}
}
