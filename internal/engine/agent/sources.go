package agent

// Source routing: FFmpeg reads RTMP(S), SRT, MP4/FLV/MOV over HTTP(S) and
// playout lists (internal/engine/ffsrc); HTTPS and RTSP(S) go to the worker
// processes; plain HTTP and UDP are read in the agent; an own encoder sends
// to the agent's ingest (internal/engine/ingest, ingest.go).

import (
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/source"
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
type transcoder struct {
	*sourceRunner
	a        *Agent
	id       string
	profile  ffsrc.Profile
	allAudio bool
}

// converted is the runner of channel cfg with its conversion, if it has one.
func (a *Agent) converted(cfg channel.Config) channel.Runner {
	rd := a.sourceRunner(cfg.ID)
	if cfg.Transcode == "" {
		return rd
	}
	p, ok := ffsrc.Profiles[cfg.Transcode]
	if !ok {
		a.log.Warn("unknown transcoding profile: the channel is passed on as it is", "channel", cfg.ID, "profile", cfg.Transcode)
		return rd
	}
	return &transcoder{sourceRunner: rd, a: a, id: cfg.ID, profile: p, allAudio: cfg.EveryStream()}
}

func (t *transcoder) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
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
	return t.a.ff.Transcode(ctx, t.profile, t.allAudio, slow, sink, func(ctx context.Context, sink func([]byte)) error {
		return t.sourceRunner.Run(ctx, spec, stall, sink)
	})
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
			if ffsrc.Uses(s) || c.Transcode != "" {
				return a.ff.Check()
			}
		}
	}
	return nil
}

// CollectFFmpeg stops the FFmpeg processes an agent that is gone left
// running (an agent that crashed; one that stopped ends its own).
func (a *Agent) CollectFFmpeg() int { return ffsrc.Collect(a.ff.Dir, a.log) }
