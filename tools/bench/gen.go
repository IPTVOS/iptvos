package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/tools/bench/report"
)

// config is one generator run.
type config struct {
	scenario     string
	name         string
	panel        string // Xtream base URL (panel mode)
	lines        *linePool
	agents       []string // agent base URLs (engine-only mode)
	channels     []string // in popularity order
	levels       []int
	step         time.Duration
	hls, steady  float64
	watch        time.Duration
	zipf         float64
	jitter       time.Duration
	joinRate     float64
	insecure     bool
	execCmd      string
	execAt       time.Duration
	lineCooldown time.Duration
	tick         time.Duration
	cmdline      string

	// bench zap (zap.go)
	need      time.Duration            // the player model starts with this much media in hand
	userAgent string                   // "": the bench's own
	edges     map[string]*atomic.Int64 // per channel: the newest media time a reader at the live edge got
	kept      func(report.Play)        // every finished play
}

type gen struct {
	cfg    config
	client *http.Client
	out    *recWriter
	track  *tracker

	step, target              atomic.Int64
	viewers, playing          atomic.Int64
	started, failed, received atomic.Int64
}

func newGen(cfg config, out *recWriter) *gen {
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          4096,
		MaxIdleConnsPerHost:   1024,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		DisableCompression:    true,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: cfg.insecure}, //nolint:gosec // test setups with their own certificates, by flag
	}
	return &gen{cfg: cfg, out: out, track: newTracker(),
		client: &http.Client{Transport: tr}} // redirects are followed (token, then the LB session)
}

// run plays the levels one after the other and returns when the last step
// is over or ctx ends.
func (g *gen) run(ctx context.Context) {
	start := time.Now()
	meta := report.Meta{K: "meta", Gen: g.cfg.name, Scenario: g.cfg.scenario, Start: start.UnixMilli(),
		Target: "agent", Servers: g.cfg.agents, Channels: len(g.cfg.channels), Levels: g.cfg.levels,
		StepMS: g.cfg.step.Milliseconds(), HLS: g.cfg.hls, Steady: g.cfg.steady, WatchMS: g.cfg.watch.Milliseconds(),
		Zipf: g.cfg.zipf, JitterMS: g.cfg.jitter.Milliseconds(), Version: version(), CmdLine: g.cfg.cmdline}
	if g.cfg.panel != "" {
		meta.Target, meta.Servers, meta.Lines = "panel", []string{hostOf(g.cfg.panel)}, g.cfg.lines.size()
	}
	g.out.write(meta)

	tctx, stopTicks := context.WithCancel(context.Background())
	tickDone := make(chan struct{})
	go func() { g.ticks(tctx); close(tickDone) }()
	var wg sync.WaitGroup
	execCtx, stopExec := context.WithCancel(ctx) // a command still running at the end is ended
	defer stopExec()
	if g.cfg.execCmd != "" {
		wg.Add(1)
		go func() { defer wg.Done(); g.runExec(execCtx, start) }()
	}
	var cancels []context.CancelFunc
	id := 0
	for i, level := range g.cfg.levels {
		g.step.Store(int64(i))
		g.target.Store(int64(level))
		g.out.write(report.Event{K: "event", T: time.Now().UnixMilli(), Name: "step", Detail: fmt.Sprintf("%d viewers", level), Gen: g.cfg.name})
		end := start.Add(time.Duration(i+1) * g.cfg.step)
		for len(cancels) > level {
			cancels[len(cancels)-1]()
			cancels = cancels[:len(cancels)-1]
		}
		gap := time.Duration(float64(time.Second) / g.cfg.joinRate)
		for len(cancels) < level && ctx.Err() == nil && time.Now().Before(end) {
			vctx, cancel := context.WithCancel(ctx)
			cancels = append(cancels, cancel)
			wg.Add(1)
			id++
			go func(n int) { defer wg.Done(); g.viewer(vctx, n) }(id)
			sleep(ctx, gap)
		}
		sleep(ctx, time.Until(end))
		if ctx.Err() != nil {
			break
		}
	}
	for _, c := range cancels {
		c()
	}
	stopExec()
	wg.Wait()
	stopTicks()
	<-tickDone
	meta.StopT = time.Now().UnixMilli()
	g.out.write(meta)
}

func (g *gen) runExec(ctx context.Context, start time.Time) {
	if !sleep(ctx, time.Until(start.Add(g.cfg.execAt))) {
		return
	}
	startName, doneName := "exec_start", "exec_done"
	if g.cfg.scenario == "upgrade" {
		startName, doneName = "upgrade_start", "upgrade_done"
	}
	// the command and its output stay out of the results (they may name
	// hosts or hold credentials); only whether it worked is noted
	g.out.write(report.Event{K: "event", T: time.Now().UnixMilli(), Name: startName, Detail: "-exec", Gen: g.cfg.name})
	out, err := exec.CommandContext(ctx, "sh", "-c", g.cfg.execCmd).CombinedOutput()
	os.Stderr.Write(out)
	detail := "ok"
	if err != nil {
		detail = "failed: " + err.Error()
	}
	g.out.write(report.Event{K: "event", T: time.Now().UnixMilli(), Name: doneName, Detail: detail, Gen: g.cfg.name})
}

// ticks writes the generator's state at every multiple of the tick.
func (g *gen) ticks(ctx context.Context) {
	last := time.Now()
	var lastBytes int64
	for {
		next := time.Now().Truncate(g.cfg.tick).Add(g.cfg.tick)
		if !sleep(ctx, time.Until(next)) {
			return
		}
		now := time.Now()
		b := g.received.Load()
		g.out.write(report.Tick{K: "tick", Gen: g.cfg.name, T: next.UnixMilli(), Step: int(g.step.Load()), Target: int(g.target.Load()),
			Viewers: int(g.viewers.Load()), Playing: int(g.playing.Load()), Started: int(g.started.Swap(0)), Failed: int(g.failed.Swap(0)),
			Bytes: b - lastBytes, Ms: now.Sub(last).Milliseconds()})
		g.out.flush()
		last, lastBytes = now, b
	}
}

// viewer zaps through channels until ctx ends.
func (g *gen) viewer(ctx context.Context, id int) {
	g.viewers.Add(1)
	defer g.viewers.Add(-1)
	rng := rand.New(rand.NewPCG(uint64(id), uint64(time.Now().UnixNano())))
	pick := func() string { return g.cfg.channels[rng.IntN(len(g.cfg.channels))] }
	if len(g.cfg.channels) > 1 && g.cfg.zipf > 1 {
		z := rand.NewZipf(rng, g.cfg.zipf, 1, uint64(len(g.cfg.channels)-1))
		pick = func() string { return g.cfg.channels[z.Uint64()] }
	}
	isHLS := rng.Float64() < g.cfg.hls
	steady := rng.Float64() < g.cfg.steady
	fixed := ""
	for ctx.Err() == nil {
		ch := pick()
		var watch time.Duration
		if steady {
			if fixed == "" {
				fixed = ch
			}
			ch = fixed
		} else {
			watch = time.Duration(rng.ExpFloat64() * float64(g.cfg.watch))
			watch = min(max(watch, 5*time.Second), 10*g.cfg.watch)
		}
		if !g.play(ctx, ch, isHLS, steady, watch, rng) {
			sleep(ctx, time.Second+time.Duration(rng.IntN(1000))*time.Millisecond)
		}
	}
}

// play watches one channel; false when it never got a picture.
func (g *gen) play(ctx context.Context, ch string, isHLS, steady bool, watch time.Duration, rng *rand.Rand) bool {
	rec := report.Play{K: "play", Gen: g.cfg.name, Step: int(g.step.Load()), Ch: ch, Fmt: "ts", Steady: steady, TTFB: -1, Zap: -1}
	ext := ".ts"
	gapMin := time.Second
	if isHLS {
		rec.Fmt, ext, gapMin = "hls", ".m3u8", 0
	}
	var u string
	if g.cfg.panel != "" {
		l, err := g.cfg.lines.acquire(ctx)
		if err != nil {
			return true // the run ended while waiting for a free line
		}
		defer g.cfg.lines.release(l, g.cfg.lineCooldown)
		u = fmt.Sprintf("%s/live/%s/%s/%s%s", g.cfg.panel, url.PathEscape(l.user), url.PathEscape(l.pass), ch, ext)
	} else {
		u = fmt.Sprintf("%s/live/%s%s", g.cfg.agents[rng.IntN(len(g.cfg.agents))], ch, ext)
	}
	pctx, cancel := ctx, context.CancelFunc(func() {})
	if watch > 0 {
		pctx, cancel = context.WithTimeout(ctx, watch)
	}
	defer cancel()
	start := time.Now()
	rec.Start = start.UnixMilli()
	g.started.Add(1)
	pl := newPlayer(g.cfg.jitter, gapMin)
	pl.need = g.cfg.need
	s := &session{g: g, rec: &rec, pl: pl, ch: ch}
	if isHLS {
		s.hls(pctx, u)
	} else {
		s.ts(pctx, u)
	}
	now := time.Now()
	pl.finish(now)
	s.leave()
	rec.End = now.UnixMilli()
	if !pl.firstByte.IsZero() {
		rec.TTFB = ms(pl.firstByte.Sub(start))
	}
	if pl.started {
		rec.Zap = ms(pl.firstKey.Sub(start))
	} else if ctx.Err() != nil && rec.Err == "" {
		rec.Aborted = true // the run ended first
	} else {
		if rec.Err == "" {
			rec.Err = "no picture within the watch time"
		}
		g.failed.Add(1)
	}
	rec.Watch = pl.watch(now).Milliseconds()
	rec.StallMS, rec.StallN, rec.Stalls = pl.stallSum.Milliseconds(), pl.stallN, pl.stalls
	rec.Gaps, rec.Bytes, rec.Jumps = pl.gaps, pl.bytes, pl.jumps
	if g.cfg.need > 0 {
		rec.Plays = -1
		if pl.playing {
			rec.Plays = ms(pl.t0.Sub(start))
		}
		if e := g.cfg.edges[ch]; e != nil {
			if d, ok := pl.behind(e.Load(), now); ok {
				rec.Behind = ms(d)
			}
		}
	}
	g.out.write(rec)
	if g.cfg.kept != nil {
		g.cfg.kept(rec)
	}
	return pl.started
}

// session is one play's connection state.
type session struct {
	g        *gen
	rec      *report.Play
	pl       *player
	ch       string
	server   string
	pictured bool
}

// served notes the server that answered (after redirects) and whether the
// channel was hot there.
func (s *session) served(host string) {
	if s.server != "" {
		return
	}
	s.server = host
	s.rec.Server = host
	s.rec.Hot = s.g.track.hot(s.key())
}

// key names the output a viewer plays: server, channel and format (the
// HLS output of a channel starts on its own, after the channel).
func (s *session) key() string { return s.server + "/" + s.ch + "/" + s.rec.Fmt }

func (s *session) data(b []byte, now time.Time) {
	s.pl.feed(b, now)
	s.g.received.Add(int64(len(b)))
	if s.pl.started && !s.pictured && s.server != "" {
		s.pictured = true
		s.g.playing.Add(1)
		s.g.track.join(s.key())
	}
}

func (s *session) leave() {
	if s.pictured {
		s.g.playing.Add(-1)
		s.g.track.leave(s.key())
	}
}

func (s *session) fail(status int, err string) {
	if s.rec.Err == "" {
		s.rec.Err, s.rec.Status = err, status
	}
}

// noDataFatal: a viewer that got no data this long gives up.
const noDataFatal = 10 * time.Second

func (s *session) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	ua := "iptvos-bench/1"
	if s.g.cfg.userAgent != "" {
		ua = s.g.cfg.userAgent
	}
	req.Header.Set("User-Agent", ua)
	return s.g.client.Do(req)
}

// ts plays MPEG-TS: one connection, reconnecting (to the first URL, as a
// player does) when it ends early.
func (s *session) ts(ctx context.Context, u string) {
	buf := make([]byte, 64<<10)
	lastErr, lastStatus := "", 0
	for ctx.Err() == nil {
		resp, err := s.get(ctx, u)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			lastErr, lastStatus = shortErr(err), 0
		case resp.StatusCode != http.StatusOK:
			lastErr, lastStatus = fmt.Sprintf("HTTP %d", resp.StatusCode), resp.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		default:
			s.served(resp.Request.URL.Host)
			for {
				n, rerr := resp.Body.Read(buf)
				if n > 0 {
					s.data(buf[:n], time.Now())
				}
				if rerr != nil {
					lastErr, lastStatus = "connection ended", 0
					break
				}
			}
			resp.Body.Close()
			if ctx.Err() != nil {
				return
			}
		}
		// refused, failed or ended early
		if s.pl.firstByte.IsZero() {
			s.fail(lastStatus, lastErr) // refused or failed before any data: the zap failed
			return
		}
		if since := time.Since(s.pl.lastData); since > noDataFatal {
			s.rec.Fatal = true
			s.fail(lastStatus, "no data for 10 s (last: "+lastErr+")")
			return
		}
		s.rec.Reconnects++
		s.pl.newConnection()
		sleep(ctx, 300*time.Millisecond)
	}
}

// hls plays HLS: master playlist (through the redirects), then the media
// playlist and its segments from three segments before the live edge.
func (s *session) hls(ctx context.Context, u string) {
	media, err := s.openHLS(ctx, u)
	if err != nil {
		return
	}
	next, lastSeq := int64(-1), int64(-1)
	fails, rejoins := 0, 0
	lastNew := time.Now()
	for ctx.Err() == nil {
		pls, status, err := s.playlist(ctx, media.String())
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			fails++
			if (status == http.StatusForbidden || status == http.StatusNotFound) && rejoins < 3 {
				// the session is gone: open again through the first URL
				rejoins++
				s.rec.Rejoins++
				if m, err := s.openHLS(ctx, u); err == nil {
					media, next, lastSeq = m, -1, -1
					continue
				}
			}
			if fails >= 3 || time.Since(lastNew) > 15*time.Second {
				s.rec.Fatal = true
				s.fail(status, "playlist: "+err.Error())
				return
			}
			sleep(ctx, time.Second)
			continue
		}
		fails = 0
		if lastSeq >= 0 && pls.seq < lastSeq {
			s.rec.Fatal = true
			s.fail(0, fmt.Sprintf("media sequence went back (%d after %d)", pls.seq, lastSeq))
			return
		}
		lastSeq = pls.seq
		if next < 0 {
			next = pls.seq + int64(max(0, len(pls.segs)-3))
		}
		if next < pls.seq { // fell out of the window
			s.rec.Rejoins++
			next = pls.seq
		}
		for i, seg := range pls.segs {
			seq := pls.seq + int64(i)
			if seq < next {
				continue
			}
			ref, err := url.Parse(seg)
			if err != nil {
				continue
			}
			switch s.segment(ctx, media.ResolveReference(ref).String()) {
			case segOK:
				next, lastNew = seq+1, time.Now()
				continue
			case segRejoin:
				s.rec.Rejoins++
				next = -1
			}
			break
		}
		if ctx.Err() != nil {
			return
		}
		if limit := max(15*time.Second, time.Duration(3*pls.target*float64(time.Second))); time.Since(lastNew) > limit {
			s.rec.Fatal = true
			s.fail(0, "no new segment for "+limit.String())
			return
		}
		wait := time.Duration(pls.target / 2 * float64(time.Second))
		sleep(ctx, min(max(wait, 500*time.Millisecond), 5*time.Second))
	}
}

func (s *session) openHLS(ctx context.Context, u string) (*url.URL, error) {
	resp, err := s.get(ctx, u)
	if err != nil {
		if ctx.Err() == nil {
			s.fail(0, shortErr(err))
		}
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		s.fail(resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode))
		return nil, errors.New("status")
	}
	if err != nil {
		s.fail(0, shortErr(err))
		return nil, err
	}
	s.served(resp.Request.URL.Host)
	base := resp.Request.URL
	p := parsePlaylist(string(body))
	if p.variant == "" {
		return base, nil
	}
	ref, err := url.Parse(p.variant)
	if err != nil {
		s.fail(0, "bad variant URI")
		return nil, err
	}
	return base.ResolveReference(ref), nil
}

func (s *session) playlist(ctx context.Context, u string) (playlist, int, error) {
	resp, err := s.get(ctx, u)
	if err != nil {
		return playlist{}, 0, errors.New(shortErr(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return playlist{}, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err != nil {
		return playlist{}, 0, errors.New(shortErr(err))
	}
	p := parsePlaylist(string(body))
	if !p.ok {
		return p, 0, errors.New("not a media playlist")
	}
	return p, 0, nil
}

const (
	segOK = iota
	segFailed
	segRejoin
)

func (s *session) segment(ctx context.Context, u string) int {
	resp, err := s.get(ctx, u)
	if err != nil {
		return segFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return segFailed
	}
	s.pl.newConnection()
	r := bufio.NewReaderSize(resp.Body, 64<<10)
	if head, _ := r.Peek(7); string(head) == "#EXTM3U" { // left the window: redirected to the playlist
		return segRejoin
	}
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			s.data(buf[:n], time.Now())
		}
		if err == io.EOF {
			return segOK
		}
		if err != nil {
			return segFailed
		}
	}
}

// playlist is a parsed HLS playlist.
type playlist struct {
	ok      bool // a media playlist
	variant string
	target  float64
	seq     int64
	segs    []string
}

func parsePlaylist(body string) playlist {
	var p playlist
	p.target = 2
	streamInf := false
	for _, ln := range strings.Split(body, "\n") {
		ln = strings.TrimSpace(ln)
		switch {
		case ln == "":
		case strings.HasPrefix(ln, "#EXT-X-STREAM-INF"):
			streamInf = true
		case strings.HasPrefix(ln, "#EXT-X-TARGETDURATION:"):
			fmt.Sscanf(strings.TrimPrefix(ln, "#EXT-X-TARGETDURATION:"), "%g", &p.target)
			p.ok = true
		case strings.HasPrefix(ln, "#EXT-X-MEDIA-SEQUENCE:"):
			fmt.Sscanf(strings.TrimPrefix(ln, "#EXT-X-MEDIA-SEQUENCE:"), "%d", &p.seq)
		case strings.HasPrefix(ln, "#"):
		default:
			if streamInf {
				if p.variant == "" {
					p.variant = ln
				}
				streamInf = false
				continue
			}
			p.segs = append(p.segs, ln)
		}
	}
	if p.variant != "" {
		p.ok = false
	}
	return p
}

// tracker knows where this generator's viewers have a picture, so a play is
// hot when its channel already plays on that server in that format (or did
// in the last 55 s: the agent stops a channel 60 s after its last viewer).
type tracker struct {
	mu     sync.Mutex
	active map[string]int
	left   map[string]time.Time
}

const hotLinger = 55 * time.Second

func newTracker() *tracker { return &tracker{active: map[string]int{}, left: map[string]time.Time{}} }

func (t *tracker) hot(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active[key] > 0 {
		return true
	}
	l, ok := t.left[key]
	return ok && time.Since(l) < hotLinger
}

func (t *tracker) join(key string) {
	t.mu.Lock()
	t.active[key]++
	t.mu.Unlock()
}

func (t *tracker) leave(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active[key]--
	if t.active[key] <= 0 {
		delete(t.active, key)
		t.left[key] = time.Now()
	}
}

// recWriter writes JSON lines from many goroutines.
type recWriter struct {
	mu sync.Mutex
	f  *os.File
	w  *bufio.Writer
}

// newRecWriter starts a result file; with appendTo it adds to an existing
// one (bench event).
func newRecWriter(path string, appendTo bool) (*recWriter, error) {
	flags := os.O_CREATE | os.O_WRONLY | os.O_EXCL
	if appendTo {
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("%s exists: a new run needs a new file (-out)", path)
	}
	if err != nil {
		return nil, err
	}
	return &recWriter{f: f, w: bufio.NewWriterSize(f, 256<<10)}, nil
}

func (r *recWriter) write(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.w.Write(b)
	r.w.WriteByte('\n')
}

func (r *recWriter) flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.w.Flush()
}

func (r *recWriter) close() error {
	r.flush()
	return r.f.Close()
}

// sleep waits d or until ctx ends; false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// shortErr drops the URL from a client error (it carries the line's
// password in panel mode).
func shortErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	s := err.Error()
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}

// ms is d in milliseconds, to the microsecond.
func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
