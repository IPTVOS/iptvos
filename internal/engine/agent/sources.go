package agent

// Source routing: FFmpeg reads RTMP(S), SRT, MP4/FLV/MOV over HTTP(S) and
// playout lists (internal/engine/ffsrc); HTTPS and RTSP(S) go to the worker
// processes; plain HTTP and UDP are read in the agent; an own encoder sends
// to the agent's ingest (internal/engine/ingest, ingest.go).

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

type sourceRunner struct {
	id     string
	ff     *ffsrc.Runner
	ingest *ingest.Server
	inner  *worker.Runner
}

// sourceRunner is a channel's runner before the seed tree's relay.
func (a *Agent) sourceRunner(id string) *sourceRunner {
	return &sourceRunner{id: id, ff: a.ff, ingest: a.ingest, inner: a.pool.Runner(id, a.rd)}
}

// counts counts by channel id.
type counts struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *counts) add(id string, by int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	if c.n[id] += by; c.n[id] <= 0 {
		delete(c.n, id)
	}
}

func (c *counts) has(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[id] > 0
}

// transcoder converts what a channel's source sends (Options.Transcode). Only
// the server that reads the source does it: the relays pass its output on.
// The profile is looked up when a session starts, so a changed profile needs
// the sources read again (Restart), not another channel.
type transcoder struct {
	*sourceRunner
	a        *Agent
	id       string
	name     string // the profile's
	allAudio bool

	mu    sync.Mutex
	loops map[string]*channel.LoopMeter // by source
}

// converted is the runner of channel cfg with its conversion, if it has one.
func (a *Agent) converted(cfg channel.Config) channel.Runner {
	rd := a.sourceRunner(cfg.ID)
	if cfg.Transcode == "" {
		a.tcs.Delete(cfg.ID)
		return rd
	}
	a.ff.Detect()
	t := &transcoder{sourceRunner: rd, a: a, id: cfg.ID, name: cfg.Transcode, allAudio: cfg.EveryStream(), loops: map[string]*channel.LoopMeter{}}
	a.tcs.Store(cfg.ID, t)
	return t
}

// profile is the profile of that name now: an own one of Main's, or a
// built-in one.
func (a *Agent) profile(name string) (ffsrc.Profile, bool) {
	if own := a.profiles.Load(); own != nil {
		if p, ok := (*own)[name]; ok {
			return p, true
		}
	}
	p, ok := ffsrc.Profiles[name]
	return p, ok
}

// sourceLoops is how often the sources of converted channel id looped (0:
// not converted here).
func (a *Agent) sourceLoops(id string, now time.Time) int {
	v, ok := a.tcs.Load(id)
	if !ok {
		return 0
	}
	t := v.(*transcoder)
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, l := range t.loops {
		n = max(n, l.Loops(now))
	}
	return n
}

func (t *transcoder) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	p, ok := t.a.profile(t.name)
	if !ok {
		t.a.log.Warn("unknown transcoding profile: the channel is passed on as it is", "channel", t.id, "profile", t.name)
		return t.sourceRunner.Run(ctx, spec, stall, sink)
	}
	t.mu.Lock()
	loop := t.loops[spec.URL]
	if loop == nil {
		loop = channel.NewLoopMeter()
		t.loops[spec.URL] = loop
	}
	t.mu.Unlock()
	loop.Restart()
	behind := false // this session's word; another one may run beside it
	slow := func(on bool) {
		if on == behind {
			return
		}
		behind = on
		if on {
			t.a.transcodeSlow.add(t.id, 1)
			t.a.log.Warn("this server converts the channel more slowly than it plays", "channel", t.id)
		} else {
			t.a.transcodeSlow.add(t.id, -1)
		}
	}
	ctx = source.WithoutHandoff(ctx) // what FFmpeg holds of the stream cannot go to another process
	job := ffsrc.Job{Channel: t.id, Profile: p, AllAudio: t.allAudio, Slow: slow, Tap: loop.Packet, Jumps: loop.Jumped}
	return t.a.ff.Transcode(ctx, job, sink, func(ctx context.Context, sink func([]byte)) error {
		return t.sourceRunner.Run(ctx, spec, stall, sink)
	})
}

// profileGap is the time between two channels that start again because
// their profile changed: the server does not start all their FFmpeg at once.
const profileGap = 2 * time.Second

// ApplyTranscoding takes Main's own profiles and limits (nil: none). The
// running channels of a profile that changed read their sources again with
// it, one after another; their viewers stay. So do those of a profile this
// agent hears of for the first time: they ran passed on as they are.
func (a *Agent) ApplyTranscoding(t *uplink.Transcoding) {
	a.transcoding.Store(t)
	next := map[string]ffsrc.Profile{}
	var limits ffsrc.Limits
	if t != nil {
		limits = ffsrc.Limits{Channels: t.MaxChannels, CPU: t.MaxCPU}
		for _, u := range t.Profiles {
			p := ffsrc.Profile{Codec: u.Codec, Height: u.Height, FPS: u.FPS, Quality: u.Quality, MaxKbps: u.MaxKbps, Keyframe: u.Keyframe,
				Deinterlace: u.Deinterlace, AudioCodec: u.AudioCodec, AudioKbps: u.AudioKbps, AudioChannels: u.AudioChannels, Normalize: u.Normalize, Hardware: u.Hardware}
			if l := u.Logo; l != nil {
				p.Logo = &ffsrc.Logo{PNG: l.PNG, Corner: l.Corner, Size: l.Size, Margin: l.Margin, Opacity: l.Opacity}
			}
			if _, builtin := ffsrc.Profiles[u.ID]; builtin || u.ID == "" {
				continue
			}
			if err := p.Check(); err != nil {
				a.log.Warn("transcoding profile from Main left out: its channels are passed on as they are", "profile", u.ID, "err", err)
				continue
			}
			next[u.ID] = p
		}
	}
	a.ff.SetLimits(limits)
	var logos [][]byte
	for _, p := range next {
		if p.Logo != nil {
			logos = append(logos, p.Logo.PNG)
		}
	}
	a.ff.KeepLogos(logos)
	var changed []string
	old := map[string]ffsrc.Profile{}
	if o := a.profiles.Load(); o != nil {
		old = *o
	}
	for id, n := range next {
		if p, known := old[id]; !known || !reflect.DeepEqual(n, p) {
			changed = append(changed, id)
		}
	}
	a.profiles.Store(&next)
	if len(changed) == 0 {
		return
	}
	a.mu.Lock()
	var ids []string
	for id, c := range a.running {
		if slices.Contains(changed, c.Config().Transcode) && !a.relay.pulls(id) {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	slices.Sort(ids)
	if len(ids) == 0 {
		return
	}
	a.log.Info("a transcoding profile changed: its channels read their sources again, one after another", "channels", len(ids))
	go func() {
		for i, id := range ids {
			if i > 0 {
				select {
				case <-time.After(a.profileGap):
				case <-a.ctx.Done():
					return
				}
			}
			if c := a.runningChannel(id); c != nil && slices.Contains(changed, c.Config().Transcode) {
				c.Restart()
			}
		}
	}()
}

func (s *sourceRunner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if source.IsIngest(spec.URL) {
		return s.ingest.Run(ctx, s.id, stall, sink)
	}
	if ffsrc.Uses(spec) {
		return s.ff.Run(ctx, spec, stall, sink)
	}
	return s.inner.Run(ctx, spec, stall, sink)
}

// Quarantined forwards to the worker runner (status page).
func (s *sourceRunner) Quarantined() bool { return s.inner.Quarantined() }

// libraryFile finds a playout file of this server's VOD library.
func (a *Agent) libraryFile(id string) (string, bool) {
	if a.vod == nil {
		return "", false
	}
	return a.vod.node.LocalFile(id)
}

// preparedFile finds the ready prepared copy of a library file (a playout
// list names it by the file's id and the copy's key).
func (a *Agent) preparedFile(id, key string) (string, bool) {
	if a.vod == nil || a.vod.node.Copies() == nil {
		return "", false
	}
	return a.vod.node.Copies().Path(id, key)
}

// CheckFFmpeg reports an FFmpeg setup that cannot work when a channel of
// the config has a source FFmpeg reads.
func (a *Agent) CheckFFmpeg() error {
	for _, c := range a.tab().configs {
		for _, s := range c.Sources {
			if ffsrc.Uses(s) || c.Transcode != "" || len(c.Qualities) > 0 {
				return a.ff.Check()
			}
		}
	}
	return nil
}

// CollectFFmpeg stops the FFmpeg processes an agent that is gone left
// running (an agent that crashed; one that stopped ends its own).
func (a *Agent) CollectFFmpeg() int { return ffsrc.Collect(a.ff.Dir, a.log) }
