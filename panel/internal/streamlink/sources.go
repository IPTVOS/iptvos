package streamlink

// The sources the engine reads since protocol 8 (#81): udp, rtmp(s), srt,
// MP4/MOV/FLV over http(s) (FFmpeg) and 24/7 channels as playout lists of
// the servers' VOD library files; since protocol 9 (#89) HLS playlists
// (.m3u8). An older agent gets the channel without those sources (or not
// at all, when none is left).

import (
	"cmp"
	"context"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// sourcesProtocol is the first agent protocol that reads the #81 sources,
// hlsProtocol the first that reads HLS playlists.
const (
	sourcesProtocol = 8
	hlsProtocol     = 9
	dashProtocol    = 28 // source.IsDASH
)

// A custom channel's source server that goes away is waited for (playoutGrace)
// before another one with other titles plays, and one that is back must have
// stayed for playoutSettled before it plays again: a control stream that drops
// for a moment moves nobody. Tests shorten both.
var playoutGrace, playoutSettled = duration(30 * time.Second), duration(time.Minute)

// duration is a time the tests change while an engine of an earlier one may
// still be running.
func duration(d time.Duration) *atomic.Int64 {
	x := new(atomic.Int64)
	x.Store(int64(d))
	return x
}

// playoutPrefix is a 24/7 channel's streams.source_url (internal/playout).
const playoutPrefix = "playout:"

// sourceProtocol is the first agent protocol that reads s (0: every one).
func sourceProtocol(s uplink.Source) int {
	switch {
	case isIngest(s.URL):
		return ingestProtocol
	case s.Via != nil && s.Proxy == "": // only through its proxies, and no single HTTP proxy says the same
		return viaProtocol
	case s.Playout != nil && s.Playout.Zone != "":
		return timetable.Protocol
	case source.IsDASH(s.URL):
		return dashProtocol
	case source.IsHLS(s.URL) || s.HLSMaxBandwidth > 0:
		return hlsProtocol
	case s.Playout != nil || source.IsUDP(s.URL) || source.ViaFFmpeg(source.Spec{URL: s.URL}):
		return sourcesProtocol
	}
	return 0
}

// agentURL is a source address as it goes to the servers: rtp:// as the
// udp:// it is, which every agent reads (an older one refuses rtp://).
func agentURL(u string) string {
	if len(u) > 6 && strings.EqualFold(u[:6], "rtp://") {
		return "udp://" + u[6:]
	}
	return u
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
		if isIngest(u) { // an own encoder: the main source only, and nothing is fetched
			if i == 0 {
				out, rows = append(out, uplink.Source{URL: u}), append(rows, i)
			}
			continue
		}
		id := c.provider(i)
		p := provs[id]
		if p.Off {
			off = true
			continue
		}
		s := uplink.Source{URL: agentURL(u), UserAgent: p.UA, HLSMaxBandwidth: c.maxBandwidth(i), Provider: id, Pool: id != 0 && pooled(id)}
		if v, err := url.Parse(u); err == nil && (v.Scheme == "http" || v.Scheme == "https") {
			s.Proxy, s.Via = p.Proxy, p.Via
		}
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

// mayBeside tells whether a server may open one of the first n sources of ch
// beside another one (a main source that is slow to start: the first two; a
// source that plays badly: all): not when a provider has a limit
// that the panel does not enforce, as then nobody knows whether a second
// connection is free. An enforced one is asked for (pool.go).
func mayBeside(ch uplink.Channel, provs map[int64]sourceProvider, n int) bool {
	if len(ch.Sources) < 2 || ch.DirectSource || ch.DirectStream {
		return false
	}
	for _, s := range ch.Sources[:min(n, len(ch.Sources))] {
		if s.Playout != nil || !s.Pool && provs[s.Provider].MaxConn > 0 {
			return false
		}
	}
	return true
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
		if u == "" || isIngest(u) || len(out.list) == firstSources {
			continue
		}
		id := c.provider(i)
		s := uplink.Source{URL: agentURL(u), UserAgent: c.UA, HLSMaxBandwidth: c.maxBandwidth(i), Provider: id, Pool: id != 0 && pooled(id)}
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
		sent := sentSources(src.list, srcProto(rep))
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

// playoutLists is what each server of a custom channel plays: the titles it
// has, as store.PlayoutPlans makes the guide too.
type playoutLists struct {
	home   uint32                     // the server that should play them
	last   uint32                     // the one that played them last, as noted (else home)
	on     map[uint32]*uplink.Playout // every server with a title that plays
	titles map[uint32]int             // how many it would play now
	ready  map[uint32]int             // how many of them as the channel's settings say
	waits  map[uint32]int             // how many wait for their copy there
}

// list is what a server is sent: its own list, or the home's (else the one
// of the server that plays them) when it has no title (it relays the channel).
func (l playoutLists) list(server uint32) *uplink.Playout {
	for _, id := range []uint32{server, l.home, l.last} {
		if p := l.on[id]; p != nil {
			return p
		}
	}
	if len(l.on) == 0 {
		return nil
	}
	return l.on[slices.Min(slices.Collect(maps.Keys(l.on)))]
}

// serverSeen is how long a server has been usable, or not.
type serverSeen struct {
	up    bool
	since time.Time
}

// source is the server that plays the files now: cur (the one that did, 0 =
// not known), unless it is away for longer than playoutGrace or another should:
// the operator's choice, else the home, once that one has stayed for
// playoutSettled and can play as many titles (or has no copy left to make).
// Without either it is the server that is there with the most titles (in the
// channel's order). can: a server is there and carries the channel; seen: since
// when, or since when it is away. waits: the server is away for a moment.
// 0: the plan decides.
func (l playoutLists) source(cur, chosen uint32, order []uint32, can func(uint32) bool, seen map[uint32]serverSeen, now time.Time) (server uint32, waits bool) {
	want := chosen
	if l.titles[want] == 0 && l.waits[want] == 0 {
		want = l.home
	}
	// as good: the wanted one plays no fewer titles than n, or all it ever will
	good := func(has, n int) bool { return has > 0 && (has >= n || l.waits[want] == 0) }
	wanted := want != 0 && slices.Contains(order, want) && can(want)
	if cur == 0 {
		cur = l.last
	}
	if l.titles[cur] > 0 && slices.Contains(order, cur) {
		st, ok := seen[cur]
		if can(cur) || ok && !st.up && now.Sub(st.since) < time.Duration(playoutGrace.Load()) {
			if wanted && cur != want && now.Sub(seen[want].since) >= time.Duration(playoutSettled.Load()) && good(l.ready[want], l.titles[cur]) {
				return want, false
			}
			return cur, !can(cur)
		}
	}
	best := uint32(0)
	for _, id := range order {
		if can(id) && l.titles[id] > l.titles[best] {
			best = id
		}
	}
	if wanted && (best == 0 || good(l.titles[want], l.titles[best])) {
		return want, false
	}
	if best == 0 && slices.Contains(order, want) {
		return want, false
	}
	return best, false
}

// playoutCache is what the last look at the custom channels found, for as
// long as nothing they are made of has changed.
type playoutCache struct {
	rev   string
	until time.Time
	lists map[int64]playoutLists
	wants []store.PlayoutCopyWant
}

// playoutKept is how long the lists are kept at most though nothing changed.
const playoutKept = time.Minute

// playoutLists returns the custom channels' playout lists, and the prepared
// copies they need, in the order they are needed. A channel without a title
// that plays has none. A list that is another one than the last time goes on
// from the title on air (store.AnchorPlayout). Nobody may change the lists:
// they are kept until something changed.
func (e *Engine) playoutLists(ctx context.Context, now time.Time) (map[int64]playoutLists, []store.PlayoutCopyWant, error) {
	rev, err := store.PlayoutRevision(ctx, e.d.pool) // before the lists: a change meanwhile is seen the next time
	if err != nil {
		return nil, nil, err
	}
	if c := e.playouts; c != nil && c.rev == rev && now.Before(c.until) {
		return c.lists, c.wants, nil
	}
	lists, wants, until, err := e.d.playoutLists(ctx, now)
	if err != nil {
		e.playouts = nil
		return nil, nil, err
	}
	if end := now.Add(playoutKept); until.IsZero() || until.After(end) {
		until = end
	}
	e.playouts = &playoutCache{rev, until, lists, wants}
	return lists, wants, nil
}

// playoutLists makes them anew; until: when they are others though nothing
// was changed (zero: not by themselves).
func (d db) playoutLists(ctx context.Context, now time.Time) (out map[int64]playoutLists, wants []store.PlayoutCopyWant, until time.Time, err error) {
	plans, err := store.PlayoutPlansAt(ctx, d.pool, 0, now)
	if err != nil {
		return nil, nil, until, err
	}
	out = map[int64]playoutLists{}
	var known []int64
	type copyKey struct {
		row int64
		key string
	}
	at := map[copyKey]int{}
	again := func(t time.Time) {
		if !t.IsZero() && (until.IsZero() || t.Before(until)) {
			until = t
		}
	}
	for id, plan := range plans {
		if plan.Undecided() {
			again(now) // a deadline passes without a change
			if plan.Reported() {
				known = append(known, id)
			}
		}
		if plan.Auto() && !plan.Undecided() { // the format most titles have is the channel's from now on
			home := plan
			if plan.Home != 0 {
				home = plan.On(plan.Home)
			}
			if err := store.PinPlayoutFormat(ctx, d.pool, id, home.Chosen()); err != nil {
				return nil, nil, until, err
			}
		}
		if err := store.AnchorPlayout(ctx, d.pool, id, plan); err != nil {
			return nil, nil, until, err
		}
		l := playoutLists{home: uint32(plan.Home), last: uint32(plan.Source), on: map[uint32]*uplink.Playout{}, titles: map[uint32]int{},
			ready: map[uint32]int{}, waits: map[uint32]int{}}
		for server := range plan.Servers {
			on := plan
			if server != plan.Source {
				on = plan.On(server)
			}
			n := uint32(server)
			l.ready[n], l.waits[n] = on.Ready(), on.Preparing
			if p := wirePlayout(on.Line); len(p.Files) > 0 {
				l.on[n], l.titles[n] = p, len(p.Files)
			}
		}
		if len(l.on) > 0 {
			out[id] = l
		}
		mine := plan.Wants()
		if len(l.on) > 1 || slices.ContainsFunc(mine, func(w store.PlayoutCopyWant) bool { return !w.Ready }) {
			again(plan.Until()) // the others' lists, and the order of the copies, follow what is on air
		}
		for _, w := range mine {
			k := copyKey{w.Row, w.Key}
			if i, ok := at[k]; ok { // two channels share it
				wants[i].Rank = min(wants[i].Rank, w.Rank)
				continue
			}
			at[k], wants = len(wants), append(wants, w)
		}
	}
	slices.SortFunc(wants, func(a, b store.PlayoutCopyWant) int { // every channel's next title first
		return cmp.Or(cmp.Compare(a.Rank, b.Rank), cmp.Compare(a.Row, b.Row), cmp.Compare(a.Key, b.Key))
	})
	if len(known) > 0 {
		if err := store.PlayoutCodecsKnown(ctx, d.pool, known); err != nil {
			return nil, nil, until, err
		}
	}
	return out, wants, until, nil
}

// wirePlayout is a line as the servers are sent it. An older agent never has
// anything in it that it does not know (store.PlayoutPlan.On).
func wirePlayout(l store.PlayoutLine) *uplink.Playout {
	file := func(t store.PlayingTitle) uplink.PlayoutFile {
		return uplink.PlayoutFile{VOD: t.File, DurationMS: t.MS, At: t.At, Days: uint8(t.Days), Next: t.Next, Copy: t.Copy, Audio: t.Sel}
	}
	p := &uplink.Playout{Epoch: l.Epoch, Zone: l.Zone, From: l.From}
	for _, t := range l.List {
		p.Files = append(p.Files, file(t))
	}
	if x := l.Lead; x != nil {
		p.Lead = &uplink.PlayoutLead{PlayoutFile: file(x.PlayingTitle), Start: x.Start, Until: x.Until}
	}
	return p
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
	if !o.Direct() {
		ch.Transcode = o.Transcode
		ch.Qualities, ch.QualitiesReady = o.Qualities, o.QualitiesReady
	}
	// a direct channel keeps its backups in the message: an agent of
	// protocol 10 reads only the first, an older one runs it as before
}
