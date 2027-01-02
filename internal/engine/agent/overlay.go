package agent

// The visible fingerprint (#108): while a line Main named watches a
// channel on this server, one FFmpeg encodes that channel with the line's
// text in the picture (fpmark.FilterArgs) and the line's viewers of the
// channel, MPEG-TS and HLS, get that copy. The encode starts with the
// line's first viewer of the channel and stops OverlayLinger after its
// last; the channel goes on for everyone else unchanged. At most
// MaxOverlays encodes run at once (a line beyond it gets the channel
// without the text, reported as refused; an encode being stopped, its
// FFmpeg still ending, does not count); a failed encode is not started
// again for OverlayRetry (its line gets the channel without the text). The
// encodes are FFmpeg filters of the agent's FFmpeg runner: the same process
// group, memory limit and stop rules as the FFmpeg sources (2.0 plan §2).

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font/gofont/gobold"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Overlay timing.
const (
	OverlayLinger = 15 * time.Second // the encode outlives its last viewer this long (a player reconnecting)
	OverlayRetry  = time.Minute      // a failed encode is not started again for this long
)

// errOverlay is an overlay the line cannot get now (limit, failure).
var errOverlay = errors.New("visible fingerprint not available")

type overlayMgr struct {
	a   *Agent
	max int
	// OverlayLinger and OverlayRetry (tests: shorter; set before the agent runs)
	linger, retry time.Duration

	mu      sync.Mutex
	gen     uint64 // the last job's number
	jobs    map[ovKey]*ovJob
	refused map[ovKey]int       // viewers that got the channel without the text by the limit, now
	failed  map[ovKey]ovFailure // the last failure of an encode
	dir     string              // the font and the texts ("" until the first job)
}

type ovFailure struct {
	at  time.Time
	err string
}

// ovJob is one running encode.
type ovJob struct {
	m    *overlayMgr
	key  ovKey
	id   string // the agent's channel id
	spec fpmark.Overlay
	buf  *buffer.Buffer
	gen  uint64 // the job's number: its HLS output's sequence numbers

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	// under m.mu
	refs   int
	linger *time.Timer
	hlsOut *hls.Output
	pid    int
}

func newOverlayMgr(a *Agent, c FingerprintConfig) *overlayMgr {
	n := c.MaxOverlays
	switch {
	case n == 0:
		n = 4
	case n < 0:
		n = 0
	}
	return &overlayMgr{a: a, max: n, linger: OverlayLinger, retry: OverlayRetry, jobs: map[ovKey]*ovJob{}, refused: map[ovKey]int{}, failed: map[ovKey]ovFailure{}}
}

func (j *ovJob) ended() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// stopping reports a job that ends or has ended: cancelled (its linger ran
// out, Main ended its overlay, the agent stops) or gone. Its FFmpeg may
// still run and its buffer still hold data, but it is closed soon: a new
// viewer must not join it (#157).
func (j *ovJob) stopping() bool { return j.ctx.Err() != nil || j.ended() }

// acquire returns the running encode of line's visible fingerprint on
// channel id, starting it; nil (and errOverlay when the line has one) when
// the line has none or cannot get it now. release must be called when the
// viewer leaves.
func (m *overlayMgr) acquire(id string, line uint64) (*ovJob, func(), error) {
	st := m.a.fingerprint()
	if st == nil || line == 0 {
		return nil, nil, nil
	}
	num := m.a.tab().configs[id].Num
	k := ovKey{line, num}
	spec, ok := st.overlays[k]
	if !ok {
		return nil, nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[k]; j != nil && !j.stopping() && j.spec == spec && j.id == id {
		j.refs++
		if j.linger != nil {
			j.linger.Stop()
			j.linger = nil
		}
		return j, m.releaser(j), nil
	}
	if f, ok := m.failed[k]; ok && time.Since(f.at) < m.retry {
		return nil, nil, errOverlay
	}
	running := 0
	for _, j := range m.jobs {
		if !j.stopping() { // a cancelled encode's FFmpeg is on its way out
			running++
		}
	}
	if running >= m.max {
		m.refused[k]++
		var once sync.Once
		return nil, func() {
			once.Do(func() {
				m.mu.Lock()
				if m.refused[k]--; m.refused[k] <= 0 {
					delete(m.refused, k)
				}
				m.mu.Unlock()
			})
		}, errOverlay
	}
	ch, err := m.a.channel(id)
	if err != nil {
		return nil, nil, err
	}
	m.gen++
	j := &ovJob{m: m, key: k, id: id, spec: spec, gen: m.gen, buf: buffer.New(m.a.timing.Window, 32<<20), done: make(chan struct{}), refs: 1}
	j.ctx, j.cancel = context.WithCancel(m.a.ctx)
	if old := m.jobs[k]; old != nil {
		old.cancel()
	}
	m.jobs[k] = j
	go j.run(ch)
	return j, m.releaser(j), nil
}

func (m *overlayMgr) releaser(j *ovJob) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if j.refs--; j.refs > 0 || j.ended() {
				return
			}
			var t *time.Timer
			t = time.AfterFunc(m.linger, func() {
				// under m.mu: acquire cannot take the job between the check
				// and the cancel, and sees it stopping after it; a timer
				// acquire stopped too late (no longer j.linger) does nothing
				m.mu.Lock()
				defer m.mu.Unlock()
				if j.linger == t && j.refs == 0 {
					j.linger = nil
					j.cancel()
				}
			})
			j.linger = t
		})
	}
}

// sync stops the encodes whose overlay Main ended or changed.
func (m *overlayMgr) sync(overlays map[ovKey]fpmark.Overlay) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, j := range m.jobs {
		if o, ok := overlays[k]; !ok || o != j.spec {
			j.cancel()
		}
	}
	for k := range m.failed {
		if _, ok := overlays[k]; !ok {
			delete(m.failed, k)
		}
	}
}

// stopAll stops every encode and waits for them (Close).
func (m *overlayMgr) stopAll() {
	m.mu.Lock()
	jobs := make([]*ovJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		j.cancel()
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		<-j.done
	}
	m.mu.Lock()
	if m.dir != "" {
		_ = os.RemoveAll(m.dir)
		m.dir = ""
	}
	m.mu.Unlock()
}

// running counts the encodes that run.
func (m *overlayMgr) running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, j := range m.jobs {
		if !j.stopping() {
			n++
		}
	}
	return n
}

// states lists the encodes and the refused and failed lines (the report).
func (m *overlayMgr) states() []uplink.OverlayState {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []uplink.OverlayState
	seen := map[ovKey]bool{}
	for k, j := range m.jobs {
		if j.ended() {
			if _, failed := m.failed[k]; !failed {
				delete(m.jobs, k)
			}
			continue
		}
		if j.stopping() {
			continue
		}
		seen[k] = true
		out = append(out, uplink.OverlayState{Line: k.line, Channel: k.ch, State: uplink.OverlayRunning, Viewers: j.refs})
	}
	for k, n := range m.refused {
		if !seen[k] {
			seen[k] = true
			out = append(out, uplink.OverlayState{Line: k.line, Channel: k.ch, State: uplink.OverlayRefused, Viewers: n})
		}
	}
	for k, f := range m.failed {
		if !seen[k] && time.Since(f.at) < m.retry {
			out = append(out, uplink.OverlayState{Line: k.line, Channel: k.ch, State: uplink.OverlayFailed, Error: f.err})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Channel < out[j].Channel
	})
	return out
}

// files writes the font once and the job's text; it returns their paths.
func (m *overlayMgr) files(j *ovJob) (text, font string, err error) {
	m.mu.Lock()
	if m.dir == "" {
		d, err := os.MkdirTemp("", "iptv-overlay-")
		if err != nil {
			m.mu.Unlock()
			return "", "", err
		}
		if err := os.WriteFile(filepath.Join(d, "font.ttf"), gobold.TTF, 0o600); err != nil {
			os.RemoveAll(d)
			m.mu.Unlock()
			return "", "", err
		}
		m.dir = d
	}
	dir := m.dir
	m.mu.Unlock()
	// a file of its own: an earlier job of the same line ends while this one starts
	f, err := os.CreateTemp(dir, "text-"+strconv.FormatUint(j.key.line, 10)+"-*.txt")
	if err != nil {
		return "", "", err
	}
	_, err = f.WriteString(j.spec.Text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), filepath.Join(dir, "font.ttf"), nil
}

// fail records why the job's encode ended, unless it was cancelled (a
// cancelled job's failure must not hold back the encode replacing it).
func (j *ovJob) fail(err string) {
	if j.ctx.Err() == nil {
		j.m.fail(j.key, err)
	}
}

// fail records why an encode ended.
func (m *overlayMgr) fail(k ovKey, err string) {
	m.mu.Lock()
	m.failed[k] = ovFailure{at: time.Now(), err: err}
	m.mu.Unlock()
}

// run feeds the channel into FFmpeg and FFmpeg's output into the job's
// buffer until the job is cancelled, FFmpeg ends or the channel stops.
func (j *ovJob) run(ch *channel.Channel) {
	defer close(j.done)
	defer j.buf.Close()
	defer j.cancel()
	log := j.m.a.log.With("channel", j.id, "line", j.key.line)
	release := ch.AddViewer() // the encode keeps the channel running
	defer release()
	text, font, err := j.m.files(j)
	if err != nil {
		j.fail(err.Error())
		log.Warn("visible fingerprint not started", "err", err)
		return
	}
	defer os.Remove(text)
	args, err := fpmark.FilterArgs(j.spec, text, font)
	if err != nil {
		j.fail(err.Error())
		return
	}
	rd, err := ch.Tap(j.ctx, j.m.a.StartWait)
	if err != nil {
		if j.ctx.Err() == nil {
			j.m.fail(j.key, "channel not ready: "+err.Error())
		}
		return
	}
	f, err := j.m.a.ff.StartFilter(args)
	if err != nil {
		j.fail(err.Error())
		log.Warn("visible fingerprint: FFmpeg not started", "err", err)
		return
	}
	j.m.mu.Lock()
	j.pid = f.Pid()
	j.m.mu.Unlock()
	log.Info("visible fingerprint started", "pid", f.Pid())
	go func() { // the channel into FFmpeg
		defer f.In().Close()
		b := make([]byte, 64*ts.PacketSize)
		for {
			n, err := rd.Read(j.ctx, b, j.m.a.GapClose)
			if err != nil {
				return
			}
			if _, err := f.In().Write(b[:n]); err != nil {
				return
			}
		}
	}()
	out := make(chan error, 1)
	go func() { // FFmpeg's output into the buffer, through a normalizer (start points, fixed PIDs)
		nz := norm.New(norm.Options{AllStreams: true}, func(p []byte, start bool) { j.buf.Append(p, start) })
		b := make([]byte, 64*ts.PacketSize)
		have := 0
		for {
			n, err := f.Out().Read(b[have:])
			have += n
			if whole := have / ts.PacketSize * ts.PacketSize; whole > 0 {
				nz.Write(b[:whole])
				j.buf.Flush()
				have = copy(b, b[whole:have])
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = nil
				}
				out <- err
				return
			}
		}
	}()
	select {
	case <-j.ctx.Done():
		f.Stop()
		<-out
		log.Info("visible fingerprint stopped")
	case <-ch.Done():
		f.Stop()
		<-out
	case err := <-out:
		f.Stop()
		msg := f.Err()
		if msg == "" && err != nil {
			msg = err.Error()
		}
		if msg == "" {
			msg = "ffmpeg ended"
		}
		if j.ctx.Err() == nil {
			j.m.fail(j.key, msg)
			log.Warn("visible fingerprint: FFmpeg ended", "err", msg)
		}
	}
}

// attach returns a reader of the encode's output at its newest start
// point, waiting up to wait for the first.
func (j *ovJob) attach(ctx context.Context, wait time.Duration) (*buffer.Reader, error) {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		if r, ok := j.buf.NewReader(); ok {
			return r, nil
		}
		select {
		case <-j.buf.Wait():
		case <-j.done:
			return nil, errOverlay
		case <-t.C:
			return nil, channel.ErrNotReady
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// attachViewer attaches an MPEG-TS viewer of channel ch (id) watching for
// line: to the line's visible fingerprint when Main has one for it and it
// runs, else to the channel (own) with attach.
func (a *Agent) attachViewer(ctx context.Context, ch *channel.Channel, id string, line uint64, attach attachFunc) (rd *buffer.Reader, release func(), own bool, err error) {
	j, rel, _ := a.ov.acquire(id, line)
	if j != nil {
		rd, err := j.attach(ctx, a.StartWait)
		if err == nil {
			viewer := ch.AddViewer()
			return rd, func() { viewer(); rel() }, false, nil
		}
		rel()
		rel = nil
		a.log.Warn("visible fingerprint not ready: the channel without it", "channel", id, "line", line, "err", err)
	}
	rd, release, err = attach(ctx, a.StartWait)
	if err != nil || rel == nil {
		if rel != nil {
			rel()
		}
		return rd, release, true, err
	}
	leave := release
	return rd, func() { leave(); rel() }, true, nil // refused by the limit: counted while it watches
}

// attachFunc is how a viewer begins on a channel (Channel.AttachFirst, or
// behind of its output: playerBehind).
type attachFunc func(ctx context.Context, wait time.Duration) (*buffer.Reader, func(), error)

// playerBehind attaches a new player, behind of the channel's output at once
// (startbuffer.go).
func playerBehind(ch *channel.Channel, behind time.Duration) attachFunc {
	return func(ctx context.Context, wait time.Duration) (*buffer.Reader, func(), error) {
		return ch.AttachPlayerBehind(ctx, wait, behind)
	}
}

// ovSeqSpan is the media sequence numbers each encode's HLS output has of
// its own: a new encode of the line (the old one stopping) never reuses the
// old one's segment numbers.
const ovSeqSpan = 1 << 20

// hlsOutput returns the encode's HLS output, starting it with the first
// HLS viewer; nil when the encode stops before it has one.
func (m *overlayMgr) hlsOutput(j *ovJob) *hls.Output {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j.hlsOut == nil {
		if j.stopping() {
			return nil
		}
		h := m.a.hls
		opt := m.a.HLSOptions
		opt.Dir = filepath.Join(h.dir, hlsDirName(j.id+"-fp"+strconv.FormatUint(j.key.line, 10)))
		opt.Log = m.a.log.With("channel", j.id, "line", j.key.line)
		opt.FirstSeq = h.base + j.gen*ovSeqSpan
		j.hlsOut = hls.Start(j.ctx, opt, func(ctx context.Context) (*buffer.Reader, error) {
			return j.attach(ctx, m.a.StartWait)
		})
	}
	return j.hlsOut
}

// job returns the running encode of k, or nil.
func (m *overlayMgr) job(k ovKey) *ovJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[k]; j != nil && !j.stopping() {
		return j
	}
	return nil
}

// serveOverlayHLS serves an HLS request of a session whose line has a
// visible fingerprint on channel id from the encode's own HLS output; false:
// the line has none, or cannot get it now (the channel's output serves it).
// The session holds the encode until it ends.
func (a *Agent) serveOverlayHLS(w http.ResponseWriter, r *http.Request, id, sid string, line uint64, file string) bool {
	st := a.fingerprint()
	k := ovKey{line, a.tab().configs[id].Num}
	if st == nil || !validSID(sid) {
		return false
	}
	if _, ok := st.overlays[k]; !ok {
		return false
	}
	if file != "index.m3u8" {
		seq, err := strconv.ParseUint(strings.TrimSuffix(file, ".ts"), 10, 64)
		if err != nil || !strings.HasSuffix(file, ".ts") {
			return false
		}
		j := a.hls.overlayOf(id, sid)
		if j == nil { // the session got the channel without the text (limit, failure): its segments
			return false
		}
		out := a.ov.hlsOutput(j)
		if out == nil || j.stopping() { // its encode is gone or going: the playlist again
			hlsRejoin(w, r, sid, "")
			return true
		}
		path, state := out.Lookup(seq)
		a.serveSegment(w, r, id, sid, "", line, seq, path, state, out)
		return true
	}
	ch, err := a.channel(id)
	if err != nil {
		a.fail(w, r, id, err)
		return true
	}
	j := a.hls.overlayOf(id, sid)
	if j == nil || j.stopping() {
		nj, rel, _ := a.ov.acquire(id, line)
		if nj == nil {
			if rel != nil {
				rel()
			}
			return false
		}
		if !a.hls.holdOverlay(id, sid, ch, nj, rel) {
			return false // not counted (the session limit): the channel's output
		}
		j = nj
	} else {
		a.hls.touch(id, sid, ch)
	}
	out := a.ov.hlsOutput(j)
	if out == nil { // stopped since (Main ended the overlay): the client asks again
		a.fail(w, r, id, channel.ErrStopped)
		return true
	}
	t := time.NewTimer(a.HLSReadyWait)
	defer t.Stop()
	select {
	case <-out.Ready():
	case <-out.Done():
		a.fail(w, r, id, channel.ErrStopped)
		return true
	case <-t.C:
		a.fail(w, r, id, channel.ErrNotReady)
		return true
	case <-r.Context().Done():
		return true
	}
	w.Header().Set("Content-Type", playlistType)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(out.Playlist("?s=" + sid))
	return true
}

// overlaid tells whether LB session sid's line has a visible fingerprint on
// channel id.
func (a *Agent) overlaid(id, sid string) bool {
	st := a.fingerprint()
	if st == nil || len(st.overlays) == 0 {
		return false
	}
	_, ok := st.overlays[ovKey{a.sessionLine(sid), a.tab().configs[id].Num}]
	return ok
}

// overlayOf returns the visible fingerprint session sid of channel id
// holds, or nil.
func (h *hlsServer) overlayOf(id, sid string) *ovJob {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.sess[id+"/"+sid]; s != nil {
		s.seen = time.Now()
		return s.ov
	}
	return nil
}

// holdOverlay records a request of session sid on channel id that watches
// the encode j; the session keeps j (rel) until it ends.
func (h *hlsServer) holdOverlay(id, sid string, ch *channel.Channel, j *ovJob, rel func()) bool {
	h.touch(id, sid, ch)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sess[id+"/"+sid]
	if s == nil { // the session limit: not counted, nothing held
		rel()
		return false
	}
	if s.ovRel != nil {
		s.ovRel()
	}
	s.ov, s.ovRel = j, rel
	return true
}
