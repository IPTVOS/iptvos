package streamlink

// The sources the engine reads since protocol 8 (#81): udp, rtmp(s), srt,
// MP4/MOV/FLV over http(s) (FFmpeg) and 24/7 channels as playout lists of
// the servers' VOD library files; since protocol 9 (#89) HLS playlists
// (.m3u8). An older agent gets the channel without those sources (or not
// at all, when none is left).

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// sourcesProtocol is the first agent protocol that reads the #81 sources,
// hlsProtocol the first that reads HLS playlists.
const (
	sourcesProtocol = 8
	hlsProtocol     = 9
)

// A custom channel's source server that goes away is waited for (playoutGrace)
// before another one with other titles plays, and one that is back must have
// stayed for playoutSettled before it plays again: a control stream that drops
// for a moment moves nobody. Tests shorten both.
var playoutGrace, playoutSettled = 30 * time.Second, time.Minute

// playoutPrefix is a 24/7 channel's streams.source_url (internal/playout).
const playoutPrefix = "playout:"

// sourceProtocol is the first agent protocol that reads s (0: every one).
func sourceProtocol(s uplink.Source) int {
	switch {
	case source.IsHLS(s.URL) || s.HLSMaxBandwidth > 0:
		return hlsProtocol
	case s.Playout != nil || source.IsUDP(s.URL) || source.ViaFFmpeg(source.Spec{URL: s.URL}):
		return sourcesProtocol
	}
	return 0
}

// needProtocol is the first agent protocol that reads a source of c: a
// server below it cannot carry the channel at all, so it cannot be its seed
// or a parent either.
func needProtocol(c uplink.Channel) int {
	need := 0
	for i, s := range c.Sources {
		if p := sourceProtocol(s); i == 0 || p < need {
			need = p
		}
	}
	return need
}

// forProtocol is c as an agent of protocol proto can read it; false: it
// has no source that agent reads.
func forProtocol(c uplink.Channel, proto int) (uplink.Channel, bool) {
	keep := make([]uplink.Source, 0, len(c.Sources))
	for _, s := range c.Sources {
		if sourceProtocol(s) <= proto {
			keep = append(keep, s)
		}
	}
	if len(keep) == 0 {
		return c, false
	}
	if len(keep) < len(c.Sources) {
		c.Sources = keep
	}
	return c, true
}

// playoutLists is what each server of a custom channel plays: the titles it
// has, as store.PlayoutPlans makes the guide too.
type playoutLists struct {
	home   uint32                     // the server that should play them
	last   uint32                     // the one that played them last, as noted (else home)
	on     map[uint32]*uplink.Playout // every server with a title
	titles map[uint32]int
}

// list is what a server is sent: its own list, or the home's when it has no
// title (it relays the channel).
func (l playoutLists) list(server uint32) *uplink.Playout {
	if p := l.on[server]; p != nil {
		return p
	}
	return l.on[l.home]
}

// serverSeen is how long a server has been usable, or not.
type serverSeen struct {
	up    bool
	since time.Time
}

// source is the server that plays the files now: cur (the one that did, 0 =
// not known), unless it is away for longer than playoutGrace or another should:
// the operator's choice, else the home, once that one has stayed for
// playoutSettled. Without either it is the server that is there with the most
// titles (in the channel's order). can: a server is there and carries the
// channel; seen: since when, or since when it is away. waits: the server is
// away for a moment. 0: the plan decides.
func (l playoutLists) source(cur, chosen uint32, order []uint32, can func(uint32) bool, seen map[uint32]serverSeen, now time.Time) (server uint32, waits bool) {
	want := chosen
	if l.titles[want] == 0 {
		want = l.home
	}
	wanted := want != 0 && slices.Contains(order, want) && can(want)
	if cur == 0 {
		cur = l.last
	}
	if l.titles[cur] > 0 && slices.Contains(order, cur) {
		st, ok := seen[cur]
		if can(cur) || ok && !st.up && now.Sub(st.since) < playoutGrace {
			if wanted && now.Sub(seen[want].since) >= playoutSettled {
				return want, false
			}
			return cur, !can(cur)
		}
	}
	if wanted {
		return want, false
	}
	best := uint32(0)
	for _, id := range order {
		if can(id) && l.titles[id] > l.titles[best] {
			best = id
		}
	}
	if best == 0 && slices.Contains(order, want) {
		return want, false
	}
	return best, false
}

// playoutLists returns the custom channels' playout lists. A channel without
// a title that plays has none.
func (d db) playoutLists(ctx context.Context) (map[int64]playoutLists, error) {
	plans, err := store.PlayoutPlans(ctx, d.pool, 0)
	if err != nil {
		return nil, err
	}
	out := map[int64]playoutLists{}
	var known []int64
	for id, plan := range plans {
		if plan.Undecided() && plan.Reported() {
			known = append(known, id)
		}
		l := playoutLists{home: uint32(plan.Home), last: uint32(plan.Source), on: map[uint32]*uplink.Playout{}, titles: map[uint32]int{}}
		for server, n := range plan.Titles {
			on := plan.On(server)
			p := &uplink.Playout{Epoch: plan.Epoch}
			for _, pos := range on.Order {
				if f := on.Files[pos]; f.Reason == "" && len(p.Files) < source.MaxPlayoutFiles {
					p.Files = append(p.Files, uplink.PlayoutFile{VOD: f.FileID, DurationMS: f.DurationMS})
				}
			}
			if len(p.Files) > 0 {
				l.on[uint32(server)], l.titles[uint32(server)] = p, n
			}
		}
		if len(l.on) > 0 {
			out[id] = l
		}
	}
	if len(known) > 0 {
		if err := store.PlayoutCodecsKnown(ctx, d.pool, known); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func isPlayout(src string) bool { return strings.HasPrefix(src, playoutPrefix) }

// applyOptions puts a channel's settings of plan §8 (#102, protocol 10)
// into its channels message: an agent before protocol 10 ignores them and
// runs the channel as before. Custom SID and Allow Recording stay in the
// panel (the Xtream API; no recording, db.channels).
func applyOptions(ch *uplink.Channel, o store.ChannelOptions) {
	ch.AllStreams = o.AllStreams
	ch.GenPTS, ch.NativeFrames, ch.Probesize = o.GenPTS, o.NativeFrames, o.Probesize
	ch.DirectSource, ch.DirectStream = o.DirectSource, o.DirectStream
	ch.FPSRestart = o.FPSRestart
	if o.FPSRestart {
		ch.FPSThreshold = o.FPSThreshold
	}
	if o.AutoRestart {
		ch.AutoRestart = o.AutoRestartTime
	}
	ch.LLOD, ch.RestartOnEdit = o.LLOD, o.RestartOnEdit
	// a direct channel keeps its backups in the message: an agent of
	// protocol 10 reads only the first, an older one runs it as before
}
