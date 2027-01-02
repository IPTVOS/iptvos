package streamlink

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// BenchmarkChannelStart is the panel's part of a viewer's next channel: the
// line's connections are counted and a server is chosen, with 20,000 lines
// and 6,000 viewers on three servers. No database is asked.
func BenchmarkChannelStart(b *testing.B) {
	t := &testing.T{}
	e := preferRig(t, 3)
	e.snapshot = make(map[int64]lineInfo, 20000)
	for i := int64(1); i <= 20000; i++ {
		e.snapshot[i] = lineInfo{maxConn: 2}
	}
	now := time.Now()
	for id := uint32(1); id <= 3; id++ {
		var ss []uplink.ReportSession
		for i := 0; i < 2000; i++ {
			line := uint64(id)*3000 + uint64(i)
			ss = append(ss, uplink.ReportSession{Session: fmt.Sprint("s", line), Line: line, Channel: 1, IP: fmt.Sprintf("198.51.%d.%d", i/250, i%250+1), Started: now})
		}
		e.live[id].rep.Sessions, e.live[id].rep.Viewers = ss, len(ss)
	}
	// the viewer: line 7 from one address, already watching
	e.live[1].rep.Sessions = append(e.live[1].rep.Sessions, uplink.ReportSession{Session: "mine", Line: 7, Channel: 1, IP: viewerLAN, Started: now})
	b.ResetTimer()
	for range b.N {
		e.tokens = e.tokens[:0]
		if _, _, _, limited, err := e.issue(7, 2, viewerLAN, 1, 0, now); err != nil || limited {
			b.Fatal(limited, err)
		}
	}
}
