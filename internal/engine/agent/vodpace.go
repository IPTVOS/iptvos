package agent

// Films at about watching speed (package pace, protocol 28). Main says the
// multiple of a film's bitrate and the lines that are never paced in its
// `policy` message; until it did, and for an agent on its own, films go out
// as fast as they are read. A new message reaches the answers on their way.
//
// Paced are a line's viewers of a file of the library whose length Main
// knows from the file itself, and of a title that is passed on when Main
// says the same of it. In doubt a title is not paced: the variant made for
// older players (another file than the one measured), the HLS pieces of a
// file that has such a variant, the pieces of a provider's HLS title. Never
// paced: a staff preview (line 0), another server that fills its cache or
// copies a file (/vod-origin/), playlists, pictures and subtitles.
//
// The same writer tells which parts of a file went out to a session
// (Report: ReportSession.Parts), so that Main can tell a file that was
// fetched from one whose beginning was read many times.

import (
	"context"
	"net/http"
	"net/netip"
	"strconv"
	"sync/atomic"

	"github.com/IPTVOS/iptvos/internal/engine/pace"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

type vodPace struct {
	cur atomic.Pointer[vodPaceRule]
	set pace.Set
}

type vodPaceRule struct {
	multiple int
	free     map[uint64]bool
}

func (v *vodPace) apply(p uplink.VODPace) {
	r := &vodPaceRule{multiple: p.Multiple, free: make(map[uint64]bool, len(p.Free))}
	for _, l := range p.Free {
		r.free[l] = true
	}
	v.cur.Store(r)
}

// multiple is what the line's films go out at now (0: as fast as they are read).
func (v *vodPace) multiple(line uint64) int {
	if r := v.cur.Load(); r != nil && line != 0 && !r.free[line] {
		return r.multiple
	}
	return 0
}

// vodPaced paces what goes out through w to the session sid: the line's
// viewer at ip of the title ch. A viewer is the line at an address (an IPv6
// address by its /64) on a title, as Main counts it: a title asked for
// again, on a new session, is on the same budget. t is the title's size and
// measured length (zero: not paced). With parts the writer notes which parts
// of the file went out. The caller ends the writer.
func (a *Agent) vodPaced(ctx context.Context, w http.ResponseWriter, sid string, line, ch uint64, ip netip.Addr, t pace.Title, parts bool) *pace.Writer {
	key := strconv.FormatUint(line, 10) + "/" + strconv.FormatUint(ch, 10) + "/" + pace.Viewer(ip)
	out := a.vodPace.set.Writer(ctx, w, key, sid, t, func() int { return a.vodPace.multiple(line) })
	if parts && a.lb != nil && line != 0 {
		var got *atomic.Uint64
		out.Sent = func(off int64, n int) {
			bits := uplink.FileParts(out.Size(), off, int64(n))
			if bits == 0 {
				return
			}
			if got == nil {
				v, _ := a.lb.parts.LoadOrStore(sid, new(atomic.Uint64))
				got = v.(*atomic.Uint64)
			}
			if got.Load()&bits != bits {
				got.Or(bits)
			}
		}
	}
	return out
}
