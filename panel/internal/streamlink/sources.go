package streamlink

// The sources the engine reads since protocol 8 (#81): udp, rtmp(s), srt,
// MP4/MOV/FLV over http(s) (FFmpeg) and 24/7 channels as playout lists of
// the servers' VOD library files; since protocol 9 (#89) HLS playlists
// (.m3u8). An older agent gets the channel without those sources (or not
// at all, when none is left).

import (
	"context"
	"math"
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

// maxSources is how many sources a server takes per channel: the main one
// and the ten backups the editor allows. Agents before backupsProtocol take
// firstSources, refuse a channel with more and stop a channel whose list
// differs in anything: they get it as before (firstChannelSources).
const (
	maxSources      = 11
	firstSources    = 10
	backupsProtocol = 26
)

// channelSources builds the sources the servers read for channel c, in order:
// the one place where a source gets what its provider says. Each source's
// own provider decides: its user agent (the main source's own one, when the
// channel names it, wins) and whether it is read at all (a disabled
// provider's sources are left out). The user agent and the referer of the
// channel are the main source's only. pl is a 24/7 channel's file list,
// pooled tells which providers hand out their connections (pool.go). rows
// names each source's place in the channel's own list (0 the main one,
// n backup n; nil: the same). off: there is no source, and a disabled
// provider is why.
func channelSources(c liveChannel, pl *uplink.Playout, provs map[int64]sourceProvider, pooled func(int64) bool) (out []uplink.Source, rows []int, off bool) {
	if isPlayout(c.Source) { // a 24/7 channel: its files; no backups
		if pl == nil {
			return nil, nil, false
		}
		return []uplink.Source{{URL: playoutPrefix, Playout: pl}}, nil, false
	}
	for i, u := range append([]string{c.Source}, c.Backups...) {
		if u == "" || isPlayout(u) || len(out) == maxSources {
			continue
		}
		id := c.provider(i)
		p := provs[id]
		if p.Off {
			off = true
			continue
		}
		s := uplink.Source{URL: u, UserAgent: p.UA, HLSMaxBandwidth: c.maxBandwidth(i), Provider: id, Pool: id != 0 && pooled(id)}
		s.Headers = sourceHeaders(c.Source, u, c.Headers)
		if i == 0 {
			if c.UA != "" {
				s.UserAgent = c.UA
			}
			if c.Referer != "" {
				if s.Headers == nil {
					s.Headers = map[string]string{}
				}
				s.Headers["Referer"] = c.Referer
			}
		}
		out, rows = append(out, s), append(rows, i)
	}
	if len(rows) > 0 && rows[len(rows)-1] == len(rows)-1 { // none left out
		rows = nil
	}
	return out, rows, off && len(out) == 0
}

// chanSources is a channel's source list and the sources' places in the
// channel's own list (nil: the same).
type chanSources struct {
	list []uplink.Source
	rows []int
}

// firstChannelSources is channel c's list for agents before backupsProtocol,
// built by the rules they always got it by, so that a panel update alone
// stops no channel on them: the channel's user agent and referer with every
// source, the provider's user agent with none, a disabled provider's sources
// too.
func firstChannelSources(c liveChannel, pooled func(int64) bool) chanSources {
	var out chanSources
	for i, u := range append([]string{c.Source}, c.Backups...) {
		if isPlayout(u) {
			break
		}
		if u == "" || len(out.list) == firstSources {
			continue
		}
		id := c.provider(i)
		s := uplink.Source{URL: u, UserAgent: c.UA, HLSMaxBandwidth: c.maxBandwidth(i), Provider: id, Pool: id != 0 && pooled(id)}
		if c.Referer != "" {
			s.Headers = map[string]string{"Referer": c.Referer}
		}
		for k, v := range sourceHeaders(c.Source, u, c.Headers) {
			if s.Headers == nil {
				s.Headers = map[string]string{}
			}
			s.Headers[k] = v
		}
		out.list, out.rows = append(out.list, s), append(out.rows, i)
	}
	return out
}

// asFirst is c with its list for agents before backupsProtocol.
func asFirst(c uplink.Channel, first map[string]chanSources) uplink.Channel {
	if old, ok := first[c.ID]; ok {
		c.Sources = old.list
	}
	return c
}

// sourcesFor is channel ch's list for an agent of protocol proto (e.mu
// held). 24/7 channels have one list.
func (e *Engine) sourcesFor(ch string, proto int) chanSources {
	if old, ok := e.chanFirst[ch]; ok && proto < backupsProtocol {
		return old
	}
	return chanSources{e.chanSrc[ch], e.chanRows[ch]}
}

// sourceRows turns the source numbers of a server's report into the places
// in the channels' own lists, as the editor numbers them: a server counts
// the sources it was sent, without those of disabled providers and those
// its protocol does not read (e.mu held).
func (e *Engine) sourceRows(rep *uplink.Report) {
	for i := range rep.ChannelStates {
		cs := &rep.ChannelStates[i]
		src := e.sourcesFor(cs.ID, rep.Protocol)
		sent := sentSources(src.list, rep.Protocol)
		if len(sent) != cs.Sources { // a relay, or a list it does not have yet
			continue
		}
		row := func(n int) int {
			if n < 0 || n >= len(sent) {
				return n
			}
			n = sent[n]
			if n < len(src.rows) {
				n = src.rows[n]
			}
			return n
		}
		cs.Source, cs.FailedSource = row(cs.Source), row(cs.FailedSource)
	}
}

// sentSources are the places of the sources in list that an agent of
// protocol proto gets.
func sentSources(list []uplink.Source, proto int) []int {
	out := make([]int, 0, len(list))
	for i, s := range list {
		if sourceProtocol(s) <= proto && (proto >= backupsProtocol || len(out) < firstSources) {
			out = append(out, i)
		}
	}
	return out
}

// needProtocol is the first agent protocol that reads a source of c: a
// server below it cannot carry the channel at all, so it cannot be its seed
// or a parent either. Without a source none can.
func needProtocol(c uplink.Channel) int {
	if len(c.Sources) == 0 {
		return math.MaxInt
	}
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
	sent := sentSources(c.Sources, proto)
	if len(sent) == 0 {
		return c, false
	}
	if len(sent) < len(c.Sources) {
		keep := make([]uplink.Source, len(sent))
		for i, n := range sent {
			keep[i] = c.Sources[n]
		}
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
