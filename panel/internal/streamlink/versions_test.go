package streamlink

import (
	"net/netip"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Another language of a film is another title (store/titleworks.go), so on
// the stream servers a change of language is a viewer's next title. On a
// line with one connection it takes the place of the version before at the
// same address. On a line with room both count until the server lets go of
// the one that was left; nothing that is read is ended, and no other address
// gets a place that is still held.
func TestLanguageChangeOnStreamServers(t *testing.T) {
	const german, english, other = 100_000_007, 100_000_008, 100_000_050
	home, away := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	en := int64(uplink.VODChannel(english))

	// a line with one connection: the English version ends the German session
	e, now := poolEngine(), time.Now()
	l := e.live[5]
	l.rep.Sessions = []uplink.ReportSession{titleSession("de", 1, german, "192.0.2.1", now)}
	limited, old := e.overLimit(1, home, en, 1, now)
	if limited || len(old) != 1 || old[0].sid != "de" {
		t.Fatal("the change of language on a line with one connection:", limited, old)
	}
	e.replaceSessions(old, now)
	l.rep.Sessions = append(l.rep.Sessions, titleSession("en", 1, english, "192.0.2.1", now.Add(time.Second)))
	if n, _, _ := e.lineUse(1, away, int64(uplink.VODChannel(other)), now); n != 1 {
		t.Fatal("after the change the line has", n, "connections")
	}
	// the English version from another address is a second viewer: refused
	if limited, _ := e.overLimit(1, away, en, 1, now); !limited {
		t.Fatal("a second address on a line with one connection")
	}

	// a line with two connections: the English version plays beside the German
	// session, which nobody is known to have left
	e, now = poolEngine(), time.Now()
	l = e.live[5]
	de := titleSession("de", 1, german, "192.0.2.1", now)
	l.rep.Sessions = []uplink.ReportSession{de}
	if limited, old := e.overLimit(1, home, en, 2, now); limited || len(old) != 0 {
		t.Fatal("a session was ended although the line has room:", limited, old)
	}
	l.rep.Sessions = []uplink.ReportSession{de, titleSession("en", 1, english, "192.0.2.1", now.Add(time.Second))}
	// as long as a server holds the German session both count, read or not: a
	// device elsewhere waits, as after any change of title
	elsewhere := int64(uplink.VODChannel(other))
	if limited, _ := e.overLimit(1, away, elsewhere, 2, now); !limited {
		t.Fatal("a third device while two sessions of the line are read")
	}
	l.rep.Sessions[0].Idle = true // the viewer had changed the language: nobody reads the German one
	if limited, _ := e.overLimit(1, away, elsewhere, 2, now); !limited {
		t.Fatal("a third device got the place of a session its server still holds")
	}
	// the address itself takes the place of what it left, and of nothing that is read
	if limited, old := e.overLimit(1, home, elsewhere, 2, now); limited || len(old) != 1 || old[0].sid != "de" {
		t.Fatal("the next title of the address:", limited, old)
	}
	// the server let go of it: the place is free for anybody
	l.rep.Sessions = l.rep.Sessions[1:]
	if limited, old := e.overLimit(1, away, elsewhere, 2, now); limited || len(old) != 0 {
		t.Fatal("the place of the version that was left is not free:", limited, old)
	}
	l.rep.Sessions = []uplink.ReportSession{de, titleSession("en", 1, english, "192.0.2.1", now.Add(time.Second))}
	// two viewers behind the address, each reading a version: both stay, and nobody else gets in
	if d := e.reconnections(now, map[uint64]int{1: 2}); len(d) != 0 {
		t.Fatal("a version somebody reads was ended:", d)
	}
}
