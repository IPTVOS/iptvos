package agent

// The agent's channel list. Standalone it comes from the config file; in LB
// mode Main sends it over the control stream (`channels`, uplink protocol
// 3) and the agent applies it: new channels are known at once (they start on
// demand, as always), removed ones stop, a running channel takes a new source
// list over without a cut, and one whose source being read changed stops and
// starts again with the new config on its next viewer (a player reconnects
// with its LB session). The table is replaced as a whole, so
// readers never need a lock: they take a.tab() once.

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// chanTable is one version of the channel list. It is never changed after
// it is stored; the byte and start counters are carried from version to
// version and never dropped, so a counter looked up by an id of an older
// version is always there.
type chanTable struct {
	configs  map[string]channel.Config
	byNum    map[uint64]string // channel num → id
	bytesOut map[string]*atomic.Uint64
	starts   map[string]*atomic.Uint64
	ready    []string // channels whose lower qualities are always ready (ladder.go)
}

func newChanTable(list []channel.Config, prev *chanTable) *chanTable {
	t := &chanTable{configs: map[string]channel.Config{}, byNum: map[uint64]string{},
		bytesOut: map[string]*atomic.Uint64{}, starts: map[string]*atomic.Uint64{}}
	if prev != nil {
		for id, c := range prev.bytesOut {
			t.bytesOut[id] = c
		}
		for id, c := range prev.starts {
			t.starts[id] = c
		}
	}
	for _, c := range list {
		t.configs[c.ID] = c
		if t.bytesOut[c.ID] == nil {
			t.bytesOut[c.ID] = &atomic.Uint64{}
		}
		if t.starts[c.ID] == nil {
			t.starts[c.ID] = &atomic.Uint64{}
		}
		if c.Num != 0 {
			t.byNum[c.Num] = c.ID
		}
		if c.QualitiesReady && len(c.Qualities) > 0 {
			t.ready = append(t.ready, c.ID)
		}
	}
	return t
}

// tab is the current channel list.
func (a *Agent) tab() *chanTable { return a.chans.Load() }

// maxSources is how many sources a channel may have: the main one and ten
// backups (Main sends no more, streamlink's channelSources).
const maxSources = 11

// checkChannel applies the config file's rules to one channel.
func checkChannel(ch channel.Config) error {
	if ch.ID == "" || strings.ContainsAny(ch.ID, "/. ") {
		return fmt.Errorf("bad channel id %q", ch.ID)
	}
	if len(ch.Sources) == 0 || len(ch.Sources) > maxSources {
		return fmt.Errorf("channel %q needs 1 to %d sources", ch.ID, maxSources)
	}
	for i, s := range ch.Sources {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("channel %q source %d: %w", ch.ID, i+1, err)
		}
	}
	if err := ch.Options.Check(); err != nil {
		return fmt.Errorf("channel %q: %w", ch.ID, err)
	}
	if err := checkIngest(ch); err != nil {
		return fmt.Errorf("channel %q: %w", ch.ID, err)
	}
	if ch.Direct() && ch.Record {
		return fmt.Errorf("channel %q: a direct source or direct stream is not recorded", ch.ID)
	}
	return ch.Settings.Validate()
}

// ApplyChannels replaces the channel list (LB mode: Main's `channels`
// message). A channel that breaks the config file's rules, repeats an id
// or a num, or has an id that is another channel's num is left out and
// logged. It returns how many channels the new list has.
func (a *Agent) ApplyChannels(list []channel.Config) int {
	var ok []channel.Config
	ids, nums := map[string]bool{}, map[uint64]string{}
	for _, c := range list {
		if err := checkChannel(c); err != nil {
			a.log.Warn("channel from Main left out", "channel", c.ID, "err", err)
			continue
		}
		if ids[c.ID] || (c.Num != 0 && nums[c.Num] != "") {
			a.log.Warn("channel from Main left out: id or num twice", "channel", c.ID, "num", c.Num)
			continue
		}
		ids[c.ID] = true
		if c.Num != 0 {
			nums[c.Num] = c.ID
		}
		ok = append(ok, c)
	}
	keep := ok[:0]
	for _, c := range ok { // a path id must name one channel
		if n, err := strconv.ParseUint(c.ID, 10, 64); err == nil && nums[n] != "" && nums[n] != c.ID {
			a.log.Warn("channel from Main left out: its id is another channel's num", "channel", c.ID)
			continue
		}
		keep = append(keep, c)
	}
	ok = keep
	a.mu.Lock()
	old := a.tab()
	t := newChanTable(ok, old)
	a.chans.Store(t) // before the channels get their sources: a session looks its source's provider up in it
	var stop []*channel.Channel
	for id, c := range a.running {
		// the recording settings are the recorder's (syncRecording): a
		// change of them does not restart the channel. A new source list
		// is taken over while it plays, unless the source it reads was
		// replaced (SetSources). Its other settings restart it only with
		// Restart on Edit, else they apply when it next starts (stale)
		nc, still := t.configs[id]
		take := c.SetSources
		if a.relay.pulls(id) { // the source node's stream plays here, whatever its source
			take = c.SetSourcesRelayed
		}
		if !still || nc.Num != c.Config().Num || !take(nc) || (nc.RestartOnEdit && !sameStream(nc, c.Config())) {
			stop = append(stop, c)
			delete(a.running, id)
		}
	}
	a.failures.Keep(func(id string) bool { _, ok := t.configs[id]; return ok })
	a.mainChans = append([]channel.Config{}, ok...)
	lists := map[string]*source.Playout{}
	for _, c := range ok {
		for _, s := range c.Sources {
			if s.Playout != nil && s.Playout.Key != "" {
				lists[s.Playout.Key] = s.Playout
			}
		}
	}
	a.ff.SetPlayouts(lists)
	a.mu.Unlock()
	for _, c := range stop {
		c.Stop()
	}
	// Direct Stream viewers read the first source themselves: a change of it (or
	// of the delivery, a setting with Restart on Edit, the channel's removal)
	// ends them too, they
	// reconnect to what the channel is now
	for _, v := range a.direct.snapshot() {
		oc := old.configs[v.id]
		if nc, still := t.configs[v.id]; !still || !nc.DirectStream || !sameDirect(nc, oc) || (nc.RestartOnEdit && !sameStream(nc, oc)) {
			if a.direct.endChannel(v.id) {
				a.log.Info("direct stream viewers ended by Main's list (source changed)", "channel", v.id)
			}
		}
	}
	if len(stop) > 0 {
		a.log.Info("channels stopped by Main's list (removed or changed)", "count", len(stop))
	}
	a.syncRecording()
	a.syncIngest()
	a.syncKeep()
	return len(ok)
}

// sameStream tells whether two configs of a channel give the same stream
// (everything but the recording settings, Auto-Restart, Restart on Edit and
// the fingerprint, which the viewers' writers apply).
func sameStream(x, y channel.Config) bool {
	x.Settings, y.Settings = record.Settings{}, record.Settings{}
	// when and how it restarts is no part of the stream
	x.AutoRestart, y.AutoRestart, x.RestartOnEdit, y.RestartOnEdit = "", "", false, false
	x.Providers, y.Providers = nil, nil // whose connection it is: counted, not played (providers.go)
	x.Pools, y.Pools = nil, nil         // where the connection comes from (slots.go)
	x.Fingerprint, y.Fingerprint = false, false
	x.KeepRunning, y.KeepRunning = false, false // who holds it, not what plays (keep.go)
	x.Ingest, y.Ingest = nil, nil               // who may send it: the ingest cuts an encoder off itself (ingest.go)
	x.Race, y.Race = false, false
	x.LeavePoor, y.LeavePoor = false, false
	if len(x.Sources) == len(y.Sources) { // a file list that changed is followed while it plays (ffsrc)
		xs := slices.Clone(x.Sources)
		for i := range xs {
			if channel.SameSource(xs[i], y.Sources[i]) {
				xs[i].Playout = y.Sources[i].Playout
			}
		}
		x.Sources = xs
	}
	// where the next viewer begins (startbuffer.go)
	x.StartBuffer, y.StartBuffer = 0, 0
	// made beside it (ladder.go)
	x.Qualities, y.Qualities, x.QualitiesReady, y.QualitiesReady = nil, nil, false, false
	if x.Direct() && y.Direct() && sameDirect(x, y) { // they read the first source only
		x.Sources, y.Sources = nil, nil
	}
	return reflect.DeepEqual(x, y)
}

// sameDirect tells whether two configs of a Direct Stream channel read the
// same source: its first (the channel's other settings and the headers it is
// read with aside).
func sameDirect(x, y channel.Config) bool {
	return x.ID == y.ID && x.Num == y.Num && len(x.Sources) > 0 && len(y.Sources) > 0 && channel.SameSource(x.Sources[0], y.Sources[0])
}

// stale tells whether running channel c plays with settings other than
// its config's now (a change without Restart on Edit): a restart rebuilds
// it instead of reading its sources again.
func (a *Agent) stale(c *channel.Channel) bool {
	cfg, ok := a.tab().configs[c.Config().ID]
	return ok && !sameStream(cfg, c.Config())
}

// mainChannels is Main's list as last applied; nil before the first.
func (a *Agent) mainChannels() []channel.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mainChans
}

// fromUplink turns Main's channel list into channel configs.
func fromUplink(list []uplink.Channel) []channel.Config {
	out := make([]channel.Config, 0, len(list))
	for _, c := range list {
		var ing *source.Ingest
		if g := c.Ingest; g != nil {
			ing = &source.Ingest{Key: g.Key, Passphrase: g.Passphrase, LatencyMS: g.LatencyMS, Allow: g.Allow}
		}
		cfg := channel.Config{ID: c.ID, Num: c.Num, AllStreams: c.AllStreams, Fingerprint: c.Fingerprint, KeepRunning: c.KeepRunning, Race: c.Race, LeavePoor: c.LeavePoor, Ingest: ing, Settings: record.Settings{Record: c.Record,
			TimeshiftDays: c.TimeshiftDays, MinuteDelay: c.MinuteDelay, DelayFallback: c.DelayFallback, RecordMinutes: c.RecordMinutes, Yields: c.RecordYields},
			Options: channel.Options{GenPTS: c.GenPTS, NativeFrames: c.NativeFrames, Probesize: c.Probesize, LLOD: c.LLOD,
				DirectSource: c.DirectSource, DirectStream: c.DirectStream, FPSRestart: c.FPSRestart, FPSThreshold: c.FPSThreshold,
				AutoRestart: c.AutoRestart, RestartOnEdit: c.RestartOnEdit, Transcode: c.Transcode, StartBuffer: c.StartBuffer,
				Qualities: c.Qualities, QualitiesReady: c.QualitiesReady}}
		for _, s := range c.Sources {
			spec := source.Spec{URL: s.URL, Proxy: s.Proxy, UserAgent: s.UserAgent, Cookie: s.Cookie, Headers: s.Headers, HLSMaxBandwidth: s.HLSMaxBandwidth}
			if s.Via != nil { // the channel remembers the proxy it used
				spec.Route, spec.RouteKey, spec.Proxy = s.Via, c.ID, ""
			}
			if p := s.Playout; p != nil {
				file := func(f uplink.PlayoutFile) source.PlayoutFile {
					return source.PlayoutFile{VOD: f.VOD, Path: f.Path, DurationMS: f.DurationMS, At: f.At, Days: f.Days, Next: f.Next, Copy: f.Copy, Audio: f.Audio}
				}
				spec.Playout = &source.Playout{Epoch: p.Epoch, Zone: p.Zone, Key: c.ID, From: p.From}
				for _, f := range p.Files {
					spec.Playout.Files = append(spec.Playout.Files, file(f))
				}
				if l := p.Lead; l != nil {
					spec.Playout.Lead = &source.PlayoutLead{PlayoutFile: file(l.PlayoutFile), Start: l.Start, Until: l.Until}
				}
			}
			cfg.Sources = append(cfg.Sources, spec)
			cfg.Providers = append(cfg.Providers, s.Provider)
			cfg.Pools = append(cfg.Pools, s.Pool)
		}
		if !slices.ContainsFunc(cfg.Providers, func(p int64) bool { return p != 0 }) {
			cfg.Providers = nil
		}
		if !slices.Contains(cfg.Pools, true) {
			cfg.Pools = nil
		}
		out = append(out, cfg)
	}
	return out
}
