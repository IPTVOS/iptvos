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

// playoutLists returns the 24/7 channels' playout lists: the loop's
// programmes in order, each with a ready file of the 2.0 VOD library (the
// newest one of its movie or episode). Programmes without one (not
// imported into the 2.0 library yet, a single 1.x file, a folder) are left
// out; a channel without any has no list. The files play on the server
// that holds them, so the list's home (the server most of its files are on)
// is returned too: the channel's seed goes there unless the operator chose
// a source server.
func (d db) playoutLists(ctx context.Context) (map[int64]*uplink.Playout, map[int64]uint32, error) {
	rows, err := d.pool.Query(ctx, `SELECT p.stream_id, p.epoch, f.file_id, f.duration, COALESCE(f.home_lb, 0)
		FROM playout_channels p JOIN playout_items i ON i.stream_id = p.stream_id
		JOIN LATERAL (SELECT ef.file_id, ef.duration, ef.home_lb FROM engine_vod_files ef
			WHERE ef.state = 'ready' AND ef.file_id IS NOT NULL AND i.item_id IS NOT NULL
			  AND ((i.episode_id IS NOT NULL AND ef.episode_id = i.episode_id)
			    OR (i.episode_id IS NULL AND ef.kind = 'movie' AND ef.item_id = i.item_id))
			ORDER BY ef.ready_at DESC NULLS LAST, ef.id DESC LIMIT 1) f ON true
		ORDER BY p.stream_id, i.position`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := map[int64]*uplink.Playout{}
	count := map[int64]map[uint32]int{}
	for rows.Next() {
		var id int64
		var pf uplink.PlayoutFile
		var dur float64
		var home int32
		p := &uplink.Playout{}
		if err := rows.Scan(&id, &p.Epoch, &pf.VOD, &dur, &home); err != nil {
			return nil, nil, err
		}
		if out[id] == nil {
			out[id], count[id] = p, map[uint32]int{}
		}
		if len(out[id].Files) >= source.MaxPlayoutFiles {
			continue
		}
		pf.DurationMS = int64(dur * 1000)
		out[id].Files = append(out[id].Files, pf)
		if home > 0 {
			count[id][uint32(home)]++
		}
	}
	homes := map[int64]uint32{}
	for id, c := range count {
		best := 0
		for h, n := range c {
			if n > best || (n == best && h < homes[id]) {
				best, homes[id] = n, h
			}
		}
	}
	return out, homes, rows.Err()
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
