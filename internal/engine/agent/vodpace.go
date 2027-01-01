package agent

// Films at about watching speed (package pace, protocol 28). Main says the
// multiple of a film's bitrate and the lines that are never paced in its
// `policy` message; until it did, and for an agent on its own, films go out
// as fast as they are read.
//
// Paced are a line's viewers of a file, of its HLS pieces and of a title
// that is passed on. Never paced: a staff preview (line 0), another server
// that fills its cache or copies a file (/vod-origin/), playlists, pictures
// and subtitles.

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

// vodPaced paces what goes out through w for the line's viewer at ip of the
// title ch. A viewer is the line at an address on a title, as Main counts
// it: a title asked for again, on a new session, is on the same budget.
func (a *Agent) vodPaced(ctx context.Context, w http.ResponseWriter, line, ch uint64, ip netip.Addr, t pace.Title) *pace.Writer {
	if r := a.vodPace.cur.Load(); r != nil && line != 0 && !r.free[line] {
		t.Multiple = r.multiple
	}
	key := strconv.FormatUint(line, 10) + "/" + strconv.FormatUint(ch, 10) + "/" + ip.String()
	return a.vodPace.set.Writer(ctx, w, key, t)
}
