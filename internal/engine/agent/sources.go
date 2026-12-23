package agent

// Source routing: FFmpeg reads RTMP(S), SRT, MP4/FLV/MOV over HTTP(S) and
// playout lists (internal/engine/ffsrc); HTTPS and RTSP(S) go to the worker
// processes; plain HTTP and UDP are read in the agent.

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

type sourceRunner struct {
	ff    *ffsrc.Runner
	inner *worker.Runner
}

// sourceRunner is a channel's runner before the seed tree's relay.
func (a *Agent) sourceRunner(id string) channel.Runner {
	return &sourceRunner{ff: a.ff, inner: a.pool.Runner(id, a.rd)}
}

func (s *sourceRunner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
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

// CheckFFmpeg reports an FFmpeg setup that cannot work when a channel of
// the config has a source FFmpeg reads.
func (a *Agent) CheckFFmpeg() error {
	for _, c := range a.tab().configs {
		for _, s := range c.Sources {
			if ffsrc.Uses(s) {
				return a.ff.Check()
			}
		}
	}
	return nil
}

// CollectFFmpeg stops the FFmpeg processes an agent that is gone left
// running (an agent that crashed; one that stopped ends its own).
func (a *Agent) CollectFFmpeg() int { return ffsrc.Collect(a.ff.Dir, a.log) }
