package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/tools/bench/report"
)

// runZap measures a channel change as a player that buffers before it plays
// sees it: every viewer opens one channel once and watches it for -watch.
// Per channel one more MPEG-TS reader runs for the whole time; what it got
// last is the live edge the viewers' delay is measured against. With -warm
// it connects that long before the viewers (a running channel), without it
// together with them (a channel that starts).
func runZap(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("zap", flag.ExitOnError)
	agents := fs.String("agent", "", "agent base URLs, comma-separated")
	channels := fs.String("channels", "", `channel ids ("1-20", "1,5,9"); viewer n opens channel n modulo their number`)
	viewers := fs.Int("viewers", 1, "viewers, each playing once")
	hls := fs.Bool("hls", false, "HLS viewers (else MPEG-TS)")
	need := fs.Duration("need", 2500*time.Millisecond, "media the player holds before it plays")
	watch := fs.Duration("watch", 30*time.Second, "how long each viewer stays, from its request")
	warm := fs.Duration("warm", 0, "the channels run this long before the viewers come (0: they start with them)")
	spread := fs.Duration("spread", 0, "the viewers arrive evenly over this time (0: together)")
	ua := fs.String("user-agent", "", "the viewers' User-Agent (default the bench's own)")
	out := fs.String("out", "", "result file (default: none, only the summary)")
	_ = fs.Parse(args)

	cfg := config{scenario: "zap", name: "zap", need: *need, userAgent: *ua, watch: *watch, edges: map[string]*atomic.Int64{}}
	for _, a := range strings.Split(*agents, ",") {
		if a = strings.TrimRight(strings.TrimSpace(a), "/"); a != "" {
			cfg.agents = append(cfg.agents, a)
		}
	}
	var err error
	if cfg.channels, err = parseChannels(*channels); err != nil || len(cfg.channels) == 0 || len(cfg.agents) != 1 || *viewers < 1 || *need <= 0 {
		return errors.New("zap needs one -agent, -channels, -viewers and -need")
	}
	path := *out
	if path == "" {
		path = os.DevNull
	}
	w, err := newRecWriter(path, path == os.DevNull)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	var plays []report.Play
	cfg.kept = func(p report.Play) { mu.Lock(); plays = append(plays, p); mu.Unlock() }
	g := newGen(cfg, w)

	rctx, stop := context.WithCancel(ctx)
	var refs, wg sync.WaitGroup
	for _, ch := range cfg.channels[:min(len(cfg.channels), *viewers)] {
		e := new(atomic.Int64)
		cfg.edges[ch] = e
		refs.Add(1)
		go func() {
			defer refs.Done()
			pl := newPlayer(0, 0)
			pl.edge = e
			(&session{g: g, rec: &report.Play{Fmt: "ref"}, pl: pl, ch: ch}).ts(rctx, cfg.agents[0]+"/live/"+ch+".ts")
		}()
	}
	sleep(ctx, *warm)
	for i := range *viewers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if sleep(ctx, *spread*time.Duration(i)/time.Duration(*viewers)) {
				g.play(ctx, cfg.channels[i%len(cfg.channels)], *hls, false, *watch, rand.New(rand.NewPCG(uint64(i), 1)))
			}
		}()
	}
	wg.Wait()
	stop()
	refs.Wait()
	if err := w.close(); err != nil {
		return err
	}
	fmt.Println(zapSummary(plays))
	return ctx.Err()
}

// zapSummary is one line: the plays, those that never played, the median and
// 95th percentile in ms of the first byte, the first keyframe and the start
// of playback, the stops after that (plays with one, all of them, their
// length), the median delay behind the live edge at the end, and the
// connections that ended early (a run with any says little: look for the
// cause first).
func zapSummary(plays []report.Play) string {
	var ttfb, key, start, behind []float64
	never, stalled, stalls, stallMS, again := 0, 0, 0, int64(0), 0
	for _, p := range plays {
		again += p.Reconnects + p.Rejoins
		if p.Plays < 0 {
			never++
			continue
		}
		ttfb, key, start, behind = append(ttfb, p.TTFB), append(key, p.Zap), append(start, p.Plays), append(behind, p.Behind)
		if p.StallN > 0 {
			stalled++
		}
		stalls += p.StallN
		stallMS += p.StallMS
	}
	pct := func(v []float64, q float64) float64 {
		if len(v) == 0 {
			return -1
		}
		slices.Sort(v)
		return v[min(len(v)-1, int(q*float64(len(v))))]
	}
	return fmt.Sprintf("plays=%d never=%d ttfb_ms=%.0f/%.0f key_ms=%.0f/%.0f plays_ms=%.0f/%.0f stalled_plays=%d stalls=%d stall_ms=%d behind_ms=%.0f/%.0f reconnects=%d",
		len(plays), never, pct(ttfb, .5), pct(ttfb, .95), pct(key, .5), pct(key, .95), pct(start, .5), pct(start, .95),
		stalled, stalls, stallMS, pct(behind, .5), pct(behind, .95), again)
}
