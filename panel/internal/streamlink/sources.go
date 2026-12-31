package streamlink

// The sources the engine reads since protocol 8 (#81): udp, rtmp(s), srt,
// MP4/MOV/FLV over http(s) (FFmpeg) and 24/7 channels as playout lists of
// the servers' VOD library files; since protocol 9 (#89) HLS playlists
// (.m3u8). An older agent gets the channel without those sources (or not
// at all, when none is left).

import (
	"context"
	"strings"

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

// playoutLists returns the custom channels' playout lists as
// store.PlayoutPlans makes them (the guide is made of the same), and the
// server each plays on: the channel's seed goes there. A channel without a
// title that plays has no list.
func (d db) playoutLists(ctx context.Context) (map[int64]*uplink.Playout, map[int64]uint32, error) {
	plans, err := store.PlayoutPlans(ctx, d.pool, 0)
	if err != nil {
		return nil, nil, err
	}
	out, homes := map[int64]*uplink.Playout{}, map[int64]uint32{}
	for id, plan := range plans {
		p := &uplink.Playout{Epoch: plan.Epoch}
		for _, pos := range plan.Order {
			if f := plan.Files[pos]; f.Reason == "" && len(p.Files) < source.MaxPlayoutFiles {
				p.Files = append(p.Files, uplink.PlayoutFile{VOD: f.FileID, DurationMS: f.DurationMS})
			}
		}
		if len(p.Files) > 0 {
			out[id], homes[id] = p, uint32(plan.Source)
		}
	}
	return out, homes, nil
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
