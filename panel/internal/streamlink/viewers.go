package streamlink

import (
	"net/netip"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Who watches on a server: what its limits (Max viewers, Max bandwidth) and
// the pages count.

// viewerAt is a viewer who asks for a channel or a title.
type viewerAt struct {
	line, ch uint64
	ip       string
}

func viewerFor(line uint64, addr netip.Addr, ch int64) viewerAt {
	return viewerAt{line: line, ch: uint64(ch), ip: addr.Unmap().String()}
}

// watches: the viewer has a session on this channel or title on server id,
// or a token for it on its way there (e.mu held). A seek or a reconnect of
// such a viewer adds nothing to the server.
func (e *Engine) watches(id uint32, v viewerAt) bool {
	if v.line == PreviewLine {
		return false
	}
	for _, s := range e.live[id].rep.Sessions {
		if v.has(s) {
			return true
		}
	}
	for _, t := range e.tokens {
		if t.lb == id && v.line == t.line && v.ch == t.ch && v.ip == t.ip.String() && e.pending(t) {
			return true
		}
	}
	return false
}

func (v viewerAt) has(s uplink.ReportSession) bool {
	return s.Line == v.line && s.Channel == v.ch && s.IP == v.ip
}

// busyFor: server id sends at its bandwidth limit and v does not watch there
// yet (e.mu held).
func (e *Engine) busyFor(id uint32, v viewerAt) bool {
	return overBandwidth(e.servers[id], e.live[id].rep) && !e.watches(id, v)
}
