package agent

import (
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/ladder"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The lower qualities of a channel (channel.Options.Qualities, package
// ladder) beside the channel as it comes:
//
//	GET /live/<id>/<key>.m3u8?s=…      the quality's live media playlist
//	GET /live/<id>/<key>-<seq>.ts?s=…  its segment
//
// Every server makes them for its own viewers from its own output. They start
// with the first HLS request of the channel and end when none came for a
// while, or go on as long as the channel does (QualitiesReady). A channel
// without the option goes through none of this.

const (
	// maxQualities is how many lower qualities a channel may have.
	maxQualities = 3
	// ladderIdle: the qualities end so long after the channel's last HLS
	// request, and never before two and a half of its segments.
	ladderIdle  = 20 * time.Second
	ladderEvery = 2 * time.Second
)

// bridgeFor: when no quality has run for so long, what a player gets under a
// quality's name is the channel itself, with more than the bit rate the list
// promised. Players known to take another quality then are sent there. Tests
// shorten it.
var bridgeFor = time.Minute

// movesOn are the players known to go to another quality of the list when one
// is refused: browsers (hls.js, Safari), ExoPlayer, Apple's.
var movesOn = []string{"mozilla/", "exoplayer", "media3", "applecoremedia"}

func playerIs(r *http.Request, words ...string) bool {
	ua := strings.ToLower(r.UserAgent())
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(ua, w) })
}

// staysWithOne tells whether a player opens every quality of a list before it
// shows a picture and then stays with one: FFmpeg's reader, which many apps
// play with. The list would only make it start later. It asks even for a
// playlist with the radio stations' Icy-MetaData, under whatever name; VLC may
// do so too and reads lists in its own way.
func staysWithOne(r *http.Request) bool {
	return playerIs(r, "lavf", "mpv") || r.Header.Get("Icy-MetaData") != "" && !playerIs(r, "vlc")
}

// ladderOn is an output's ladder.
type ladderOn struct {
	mu    sync.Mutex
	l     *ladder.Ladder
	qs    []ladder.Quality
	asked time.Time // the last HLS request of the channel
}

var qualityFileRe = regexp.MustCompile(`^([0-9]{3,4}p|p[1-9][0-9]{0,17})(?:-([0-9]{1,20}))?\.(m3u8|ts)$`)

// splitQuality reads the name of a quality's file: its key and the name the
// channel's own file has. No key: it is not one's.
func splitQuality(file string) (key, plain string) {
	m := qualityFileRe.FindStringSubmatch(file)
	switch {
	case m == nil || m[3] == "m3u8" && m[2] != "" || m[3] == "ts" && m[2] == "":
		return "", file
	case m[3] == "m3u8":
		return m[1], "index.m3u8"
	}
	return m[1], m[2] + ".ts"
}

// qualitiesOf are the lower qualities channel id is set to have here.
// A profile this server does not know is left out.
func (a *Agent) qualitiesOf(id string) []ladder.Quality {
	cfg, ok := a.tab().configs[id]
	if !ok || len(cfg.Qualities) == 0 || cfg.Direct() {
		return nil
	}
	var qs []ladder.Quality
	for _, key := range cfg.Qualities {
		p, ok := a.profile(key)
		if !ok || len(qs) == maxQualities || slices.ContainsFunc(qs, func(q ladder.Quality) bool { return q.Key == key }) {
			continue
		}
		p.Logo = nil
		qs = append(qs, ladder.Quality{Key: key, Profile: p})
	}
	return qs
}

// ladder is the running ladder of output o of channel id, started if the
// channel has lower qualities; nil: it has none. o has a segment.
func (a *Agent) ladder(id string, o *hlsOutput) *ladder.Ladder {
	qs := a.qualitiesOf(id)
	x := &o.lad
	if len(qs) == 0 {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.asked = time.Now()
	if x.l == nil && !outputDone(o.out) && a.ctx.Err() == nil {
		x.qs = qs
		x.l = ladder.Start(ladder.Options{Out: o.out, Runner: a.ff, Channel: id, Log: a.log.With("channel", id), Free: func() (free, total int64, ok bool) {
			u, err := record.DiskUsage(o.out.Dir())
			return int64(u.Free), int64(u.Total), err == nil
		}}, qs)
	}
	return x.l
}

// current is o's ladder without starting one.
func (o *hlsOutput) current() *ladder.Ladder {
	o.lad.mu.Lock()
	defer o.lad.mu.Unlock()
	return o.lad.l
}

// watched: an HLS viewer is there, the ladder goes on.
func (o *hlsOutput) watched() {
	o.lad.mu.Lock()
	o.lad.asked = time.Now()
	o.lad.mu.Unlock()
}

// stopLadder ends o's ladder.
func (o *hlsOutput) stopLadder() {
	o.lad.mu.Lock()
	l := o.lad.l
	o.lad.l, o.lad.qs = nil, nil
	o.lad.mu.Unlock()
	if l != nil {
		l.Close()
	}
}

// ladderLoop ends the ladders nobody needs, gives the others their new
// settings, and keeps those going that are to be always ready.
func (a *Agent) ladderLoop() {
	t := time.NewTicker(ladderEvery)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case now := <-t.C:
			a.tendLadders(now)
		}
	}
}

func (a *Agent) tendLadders(now time.Time) {
	for _, id := range a.tab().ready {
		if a.runningChannel(id) == nil || len(a.qualitiesOf(id)) == 0 || a.recr().delayed(id) != nil { // a delayed channel's viewers get the recording
			continue
		}
		o, err := a.hls.output(id)
		if err != nil {
			continue
		}
		select {
		case <-o.out.Ready():
			a.ladder(id, o)
		default:
		}
	}
	a.hls.mu.Lock()
	outs := make(map[string]*hlsOutput, len(a.hls.outs))
	for id, o := range a.hls.outs {
		outs[id] = o
	}
	a.hls.mu.Unlock()
	for id, o := range outs {
		x := &o.lad
		x.mu.Lock()
		l, asked := x.l, x.asked
		x.mu.Unlock()
		if l == nil {
			continue
		}
		qs := a.qualitiesOf(id)
		idle := max(ladderIdle, time.Duration(o.out.Status().TargetDuration)*time.Second*5/2)
		if len(qs) == 0 || outputDone(o.out) || now.Sub(asked) > idle {
			o.stopLadder()
			continue
		}
		x.mu.Lock()
		if x.l == l && !slices.Equal(x.qs, qs) {
			x.qs = qs
			l.Set(qs)
		}
		x.mu.Unlock()
	}
}

// stopLadders ends them all (the agent's end).
func (h *hlsServer) stopLadders() {
	h.mu.Lock()
	outs := make([]*hlsOutput, 0, len(h.outs))
	for _, o := range h.outs {
		outs = append(outs, o)
	}
	h.mu.Unlock()
	for _, o := range outs {
		o.stopLadder()
	}
}

// writeMaster writes the master playlist of a channel with lower qualities:
// the channel itself first, where players begin, then each quality a player
// can begin with as well as with the channel (ladder.State.Listed). false:
// there is none, and the channel's list is the one of every other channel.
func (a *Agent) writeMaster(w http.ResponseWriter, id, sid string, o *hlsOutput, l *ladder.Ladder) bool {
	src, states := l.Source(), l.States()
	if !slices.ContainsFunc(states, func(s ladder.State) bool { return s.Listed }) {
		return false
	}
	peak, mean := o.out.Status().Bandwidth, o.out.MeanRate()
	if peak <= 0 {
		peak = 5_000_000
	}
	sound, known := soundTag(src.Audio)
	known = known && src.Video != nil && src.Video.Tag != ""
	line := func(peak, mean int64, video string, width, height int, fps float64, uri string) {
		fmt.Fprintf(w, "#EXT-X-STREAM-INF:BANDWIDTH=%d", peak)
		if mean > 0 {
			fmt.Fprintf(w, ",AVERAGE-BANDWIDTH=%d", min(mean, peak))
		}
		if known {
			fmt.Fprintf(w, ",CODECS=\"%s%s\"", video, sound)
		}
		if width > 0 && height > 0 {
			fmt.Fprintf(w, ",RESOLUTION=%dx%d", width, height)
		}
		if fps > 0 {
			fmt.Fprintf(w, ",FRAME-RATE=%.3f", fps)
		}
		fmt.Fprintf(w, "\n%s/%s?s=%s\n", id, uri, sid)
	}
	fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	v := src.Video
	if v == nil {
		v = &probe.Video{}
	}
	line(peak, mean, v.Tag, v.Width, v.Height, v.FPS, "index.m3u8")
	for _, s := range states {
		if s.Listed {
			line(s.Peak, s.Mean, s.Tag, s.Width, s.Height, s.FPS, s.Key+".m3u8")
		}
	}
	return true
}

// soundTag is the sound's part of CODECS. false: a browser may not know the
// sound and would leave out qualities it plays without it today; the list
// then names no codecs at all.
func soundTag(audio []probe.Audio) (string, bool) {
	if len(audio) == 0 {
		return "", true
	}
	if audio[0].Codec != "aac" {
		return "", false
	}
	return "," + audio[0].Tag(), true
}

// qualityPlaylist is a quality's playlist; nil: it has nothing to play, and the
// player is to take another quality of its list. It never waits.
func (a *Agent) qualityPlaylist(r *http.Request, id, key, query string, o *hlsOutput) []byte {
	l := a.ladder(id, o)
	if l != nil {
		if v := l.Variant(key); v != nil {
			if l.Silent(time.Now()) > bridgeFor && playerIs(r, movesOn...) {
				return nil
			}
			b, _ := v.Playlist(query)
			return b
		}
	}
	return o.out.PlaylistAs(key, query) // taken away since the player read the list: the channel itself
}

// qualitySegment finds segment seq of quality key. A quality that is gone
// has the channel's own segments, if their picture is in its codec.
func (o *hlsOutput) qualitySegment(key string, seq uint64) (path string, state int) {
	if l := o.current(); l != nil {
		if v := l.Variant(key); v != nil {
			path, state, _ = v.Lookup(seq)
			return path, state
		}
	}
	if s, ok := o.out.Segment(seq); ok && !s.StandsIn() {
		return "", hls.NotYet // refused: the player takes another quality
	}
	return o.out.Lookup(seq)
}

// qualityOfFile tells by a segment file's name which quality it is of ("":
// the channel itself).
func qualityOfFile(path string) string {
	name, _, _ := strings.Cut(filepath.Base(path), ".")
	if key, _, ok := strings.Cut(name, "-"); ok {
		return key
	}
	return ""
}

// noteQuality keeps which quality an HLS viewer gets (the report's Quality).
func (l *LB) noteQuality(sid, key string) {
	if was, ok := l.quality.Load(sid); ok && was == key || !ok && key == "" {
		return
	}
	l.quality.Store(sid, key)
}

// renditionReport adds the running lower qualities to the channels' states.
func (a *Agent) renditionReport(rep *uplink.Report) {
	for i := range rep.ChannelStates {
		cs := &rep.ChannelStates[i]
		o := a.hls.running(cs.ID)
		if o == nil {
			continue
		}
		l := o.current()
		if l == nil {
			continue
		}
		for _, s := range l.States() {
			q := uplink.ChannelRendition{Key: s.Key, On: s.On, Encoder: s.Encoder, Note: s.Note, Detail: s.Detail, CPUPct: round1(s.CPU)}
			if s.On {
				q.Width, q.Height = s.Width, s.Height
				if s.Measured {
					q.Kbps = int(s.Mean / 1000)
				}
			}
			cs.Qualities = append(cs.Qualities, q)
		}
	}
}
