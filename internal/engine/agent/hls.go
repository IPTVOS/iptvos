package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/admission"
	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
)

// HLS output (RFC 8216, MPEG-TS segments):
//
//	GET /live/<id>.m3u8            master playlist; opens a session
//	GET /live/<id>/index.m3u8?s=…  live media playlist
//	GET /live/<id>/<seq>.ts?s=…    segment (Range requests work)
//
// The session id rides in the URIs (no cookie). A session counts as a
// viewer of the channel until it has made no request for HLSSession; a
// channel with only HLS viewers does not idle-stop. A segment that has
// left the window is answered with a redirect to the live playlist. A
// media playlist requested without a session is counted once per client
// address. At most maxHLSSessions sessions exist; beyond that a request is
// served but not counted.
//
// Media sequence numbers start at the agent's start time in seconds, so
// they keep going up across agent restarts (a segment lasts more than a
// second on average) and a cached segment URL never names other content.

const maxHLSSessions = 20000

// HLSConfig is the HLS part of the agent config.
type HLSConfig struct {
	// Dir holds the segment files, one directory per running output. It
	// should be a tmpfs; default /dev/shm/iptv-hls on Linux, else a
	// directory under the system's temporary directory.
	Dir    string `json:"dir,omitempty"`
	Window int    `json:"window,omitempty"` // segments in the playlist, at least 6
}

func defaultHLSDir() string {
	if runtime.GOOS == "linux" {
		if fi, err := os.Stat("/dev/shm"); err == nil && fi.IsDir() {
			return "/dev/shm/iptv-hls"
		}
	}
	return filepath.Join(os.TempDir(), "iptv-hls")
}

type hlsOutput struct {
	ch  *channel.Channel
	out *hls.Output
	lad ladderOn // the channel's lower qualities (ladder.go)
}

type hlsSession struct {
	ch      *channel.Channel
	release func()
	seen    time.Time
	ov      *ovJob // the line's visible fingerprint it watches (overlay.go)
	ovRel   func()
}

// end releases what the session holds.
func (s *hlsSession) end() {
	s.release()
	if s.ovRel != nil {
		s.ovRel()
		s.ov, s.ovRel = nil, nil
	}
}

// hlsServer holds the agent's HLS outputs and sessions.
type hlsServer struct {
	a      *Agent
	dir    string
	base   uint64 // first media sequence of a channel
	n      atomic.Uint64
	mu     sync.Mutex
	outs   map[string]*hlsOutput
	resume map[string][2]uint64 // a channel's next media and discontinuity sequence
	sess   map[string]*hlsSession
	stop   chan struct{}
	wg     sync.WaitGroup
	once   sync.Once // starts the janitor with the first session
	closed sync.Once
}

func newHLSServer(a *Agent, cfg HLSConfig) *hlsServer {
	dir := cfg.Dir
	if dir == "" {
		dir = defaultHLSDir()
	}
	a.HLSOptions.Window = cfg.Window
	h := &hlsServer{a: a, dir: dir, base: uint64(time.Now().Unix()), outs: map[string]*hlsOutput{}, resume: map[string][2]uint64{},
		sess: map[string]*hlsSession{}, stop: make(chan struct{})}
	// outputs of an earlier run that did not end cleanly
	if old, _ := filepath.Glob(filepath.Join(dir, "*.hls")); len(old) > 0 {
		for _, d := range old {
			if hlsDirOfLiveAgent(d) { // the agent this one takes over from (handover.go)
				continue
			}
			_ = os.RemoveAll(d)
		}
	}
	return h
}

// close ends the sessions and waits for the outputs to remove their files
// (their channels are stopped by then).
func (h *hlsServer) close() {
	h.once.Do(func() {}) // no janitor from now on
	h.closed.Do(func() { close(h.stop) })
	h.wg.Wait()
	h.mu.Lock()
	for k, s := range h.sess {
		s.end()
		delete(h.sess, k)
	}
	outs := make([]*hls.Output, 0, len(h.outs))
	for _, o := range h.outs {
		outs = append(outs, o.out)
	}
	h.mu.Unlock()
	for _, o := range outs {
		<-o.Done()
	}
}

// janitor ends sessions without requests.
func (h *hlsServer) janitor() {
	defer h.wg.Done()
	every := min(time.Second, h.a.HLSSession/4)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-h.stop:
			return
		case now := <-t.C:
			h.mu.Lock()
			for k, s := range h.sess {
				if now.Sub(s.seen) >= h.a.HLSSession {
					s.end()
					delete(h.sess, k)
				}
			}
			h.mu.Unlock()
		}
	}
}

func outputDone(o *hls.Output) bool {
	select {
	case <-o.Done():
		return true
	default:
		return false
	}
}

// output returns the channel's running output, starting the channel and
// the output when needed.
func (h *hlsServer) output(id string) (*hlsOutput, error) {
	ch, err := h.a.channel(id)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if o := h.outs[id]; o != nil {
		if o.ch == ch && !outputDone(o.out) {
			return o, nil
		}
		seq, disc := o.out.Resume()
		h.resume[id] = [2]uint64{seq, disc}
	}
	opt := h.a.HLSOptions
	opt.Dir = filepath.Join(h.dir, hlsDirName(id))
	opt.Log = h.a.log.With("channel", id)
	opt.FirstSeq = h.base
	early := true // the output's first segments; one that goes on repeats nothing
	if r, ok := h.resume[id]; ok {
		early = false
		opt.FirstSeq, opt.FirstDisc = r[0], r[1]
	}
	o := &hlsOutput{ch: ch, out: hls.Start(h.a.ctx, opt, func(ctx context.Context) (*buffer.Reader, error) {
		if early {
			early = false
			return ch.TapEarly(ctx, h.a.StartWait)
		}
		return ch.Tap(ctx, h.a.StartWait)
	})}
	h.outs[id] = o
	return o, nil
}

// running returns the channel's output without starting anything.
func (h *hlsServer) running(id string) *hlsOutput {
	h.mu.Lock()
	defer h.mu.Unlock()
	if o := h.outs[id]; o != nil && !outputDone(o.out) {
		return o
	}
	return nil
}

func validSID(s string) bool {
	if len(s) < 8 || len(s) > 32 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_') { // LB session ids are base64url
			return false
		}
	}
	return true
}

func newSID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// touch records a request of session sid on channel id; a new session
// becomes a viewer of the channel.
func (h *hlsServer) touch(id, sid string, ch *channel.Channel) {
	h.once.Do(func() {
		h.wg.Add(1)
		go h.janitor()
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	k := id + "/" + sid
	s := h.sess[k]
	if s == nil {
		if len(h.sess) >= maxHLSSessions {
			return
		}
		s = &hlsSession{ch: ch, release: ch.AddViewer()}
		h.sess[k] = s
	} else if s.ch != ch { // the channel was started again
		s.release()
		s.ch, s.release = ch, ch.AddViewer()
	}
	s.seen = time.Now()
}

// sessions counts the sessions of a channel.
func (h *hlsServer) sessions(id string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for k := range h.sess {
		if strings.HasPrefix(k, id+"/") {
			n++
		}
	}
	return n
}

// status returns the output's status and the session count.
func (h *hlsServer) status(id string) (hls.Status, int, bool) {
	o := h.running(id)
	if o == nil {
		return hls.Status{}, h.sessions(id), false
	}
	return o.out.Status(), h.sessions(id), true
}

// fail answers a request for a channel that cannot be served.
func (a *Agent) fail(w http.ResponseWriter, r *http.Request, id string, err error) {
	var refusal *admission.Refusal
	switch {
	case errors.Is(err, errUnknown):
		http.NotFound(w, r)
	case errors.As(err, &refusal):
		w.Header().Set("Retry-After", "10")
		http.Error(w, "server full", http.StatusServiceUnavailable)
		a.log.Warn("channel refused", "channel", id, "reason", refusal.Reason)
	case errors.Is(err, errSlotFull) || a.slotRefused(id): // every account of its provider is full (slots.go)
		w.Header().Set("Retry-After", "10")
		http.Error(w, errProviderFull, http.StatusServiceUnavailable)
		a.log.Warn("channel refused: the provider's accounts are full", "channel", id)
	default:
		w.Header().Set("Retry-After", "2")
		http.Error(w, "channel not ready", http.StatusServiceUnavailable)
	}
}

// ready waits for the output's first segment.
func (a *Agent) hlsReady(r *http.Request, o *hlsOutput) error {
	t := time.NewTimer(a.HLSReadyWait)
	defer t.Stop()
	select {
	case <-o.out.Ready():
		return nil
	case <-o.out.Done():
		return channel.ErrStopped
	case <-t.C:
		return channel.ErrNotReady
	case <-r.Context().Done():
		return r.Context().Err()
	}
}

// hlsOutputFor starts what a playlist request needs: the channel, its
// output (once more when the channel stopped just now) and its first
// segment.
func (a *Agent) hlsOutputFor(w http.ResponseWriter, r *http.Request, id string) *hlsOutput {
	if a.tab().configs[id].Direct() { // the source's own bytes: MPEG-TS only (direct.go)
		http.Error(w, "this channel is sent as MPEG-TS only", http.StatusNotFound)
		return nil
	}
	if err := a.slotCheck(r.Context(), id); err != nil { // the provider's account pool (slots.go)
		a.fail(w, r, id, err)
		return nil
	}
	for try := 0; try < 2; try++ {
		began := time.Now()
		o, err := a.hls.output(id)
		if err != nil {
			a.fail(w, r, id, err)
			return nil
		}
		err = a.hlsReady(r, o)
		if err == nil {
			return o
		}
		if errors.Is(err, channel.ErrStopped) && time.Since(began) >= time.Second {
			err = channel.ErrNotReady // its first wait ran out, it did not stop just now
		}
		if !errors.Is(err, channel.ErrStopped) || try == 1 {
			a.fail(w, r, id, err)
			return nil
		}
	}
	return nil
}

const playlistType = "application/vnd.apple.mpegurl"

// serveMaster: GET /live/<id>.m3u8, a master playlist with one variant
// whose URI carries a session: sid (LB mode) or a new one.
func (a *Agent) serveMaster(w http.ResponseWriter, r *http.Request, id, sid string) {
	o := a.hlsOutputFor(w, r, id)
	if o == nil {
		return
	}
	if sid == "" {
		sid = newSID()
	}
	a.hls.touch(id, sid, o.ch)
	bw := o.out.Status().Bandwidth
	if bw <= 0 {
		bw = 5_000_000
	}
	w.Header().Set("Content-Type", playlistType)
	w.Header().Set("Cache-Control", "no-cache")
	// a line with a visible fingerprint gets the one picture it is in
	if !staysWithOne(r) && !a.overlaid(id, sid) {
		if l := a.ladder(id, o); l != nil && a.writeMaster(w, id, sid, o, l) {
			return
		}
	}
	fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-STREAM-INF:BANDWIDTH=%d\n%s/index.m3u8?s=%s\n", bw, id, sid)
}

// serveHLS: GET /live/<id>/index.m3u8 and GET /live/<id>/<seq>.ts, and the
// same of a lower quality (ladder.go).
func (a *Agent) serveHLS(w http.ResponseWriter, r *http.Request) {
	id, file := r.PathValue("id"), r.PathValue("file")
	sid := r.URL.Query().Get("s")
	var line uint64  // the session's line (LB mode): the fingerprint
	if a.lb != nil { // LB mode: only a live LB session
		cid, num, ok := a.lookup(id)
		if !ok || num == 0 { // LB mode serves only channels Main numbered
			http.NotFound(w, r)
			return
		}
		ln, ok := a.lb.continueSession(w, r, num, kindHLS)
		if !ok {
			return
		}
		id, line = cid, ln
		if strings.HasSuffix(file, ".ts") {
			lease, ok := a.lb.holdSegment(w, r, num)
			if !ok {
				return
			}
			defer lease.release()
			w = lease
		}
	}
	quality, file := splitQuality(file)
	if a.serveDelayedHLS(w, r, id, file, line) {
		return
	}
	if line != 0 && a.serveOverlayHLS(w, r, id, sid, line, file) { // the line's visible fingerprint
		return
	}
	if file == "index.m3u8" {
		o := a.hlsOutputFor(w, r, id)
		if o == nil {
			return
		}
		query := ""
		if validSID(sid) {
			a.hls.touch(id, sid, o.ch)
			query = "?s=" + sid
		} else { // a player that keeps this URL: one session per address
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			a.hls.touch(id, "addr:"+host, o.ch)
		}
		var list []byte
		if quality != "" {
			if list = a.qualityPlaylist(r, id, quality, query, o); list == nil {
				w.Header().Set("Cache-Control", "no-cache")
				http.Error(w, "this quality is not ready", http.StatusNotFound)
				return
			}
		} else {
			list = o.out.Playlist(query)
			o.watched()
		}
		w.Header().Set("Content-Type", playlistType)
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(list)
		return
	}
	num, ok := strings.CutSuffix(file, ".ts")
	seq, err := strconv.ParseUint(num, 10, 64)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	if _, known := a.tab().configs[id]; !known {
		http.NotFound(w, r)
		return
	}
	o := a.hls.running(id)
	if o != nil && validSID(sid) {
		a.hls.touch(id, sid, o.ch)
	}
	if o == nil {
		hlsRejoin(w, r, sid, quality)
		return
	}
	if quality == "" && line != 0 && a.serveCardSegment(w, r, id, sid, line, seq, o.out) { // a card shows for the line (hls_cards.go); a lower quality has none
		return
	}
	path, state := o.out.Lookup(seq)
	if quality != "" {
		path, state = o.qualitySegment(quality, seq)
	}
	a.serveSegment(w, r, id, sid, quality, line, seq, path, state, o.out)
}

// hlsRejoin sends a segment request whose output is gone to the live
// playlist, that of the quality it asks for.
func hlsRejoin(w http.ResponseWriter, r *http.Request, sid, quality string) {
	q := ""
	if validSID(sid) {
		q = "?s=" + sid
	}
	w.Header().Set("Cache-Control", "no-cache")
	name := "index"
	if quality != "" {
		name = quality
	}
	http.Redirect(w, r, name+".m3u8"+q, http.StatusFound)
}

// serveSegment serves segment seq of out, whose Lookup gave path and state,
// with line's mark when the channel's fingerprint is on.
func (a *Agent) serveSegment(w http.ResponseWriter, r *http.Request, id, sid, quality string, line, seq uint64, path string, state int, out *hls.Output) {
	rejoin := func() { hlsRejoin(w, r, sid, quality) }
	switch state {
	case hls.NotYet:
		w.Header().Set("Cache-Control", "no-cache")
		http.NotFound(w, r)
		return
	case hls.Gone:
		a.lb.noteSegmentGone(sid)
		rejoin()
		return
	}
	f, err := os.Open(path)
	if err != nil { // deleted just now
		rejoin()
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		rejoin()
		return
	}
	st := out.Status()
	a.lb.noteSegment(sid, seq, st)
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", fmt.Sprintf("max-age=%d, immutable", 2*st.Segments*st.TargetDuration))
	n, marked := a.serveMarkedSegment(w, r, id, line, seq, f, fi)
	if !marked {
		cw := &countWriter{ResponseWriter: w}
		http.ServeContent(cw, r, "", fi.ModTime(), f)
		n = cw.n
	}
	if out := a.tab().bytesOut[id]; out != nil {
		out.Add(uint64(n))
	}
	if a.lb != nil && validSID(sid) {
		a.lb.addSent(sid, n)
		a.lb.noteQuality(sid, qualityOfFile(path))
	}
}

type countWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

// hlsMetrics adds the HLS lines to the metrics.
func (a *Agent) hlsMetrics(sb *strings.Builder, ids []string) {
	type line struct {
		name, help string
		val        func(hls.Status, int) float64
	}
	lines := []line{
		{"iptv_channel_hls_sessions", "HLS sessions", func(_ hls.Status, n int) float64 { return float64(n) }},
		{"iptv_channel_hls_segment_seconds", "mean duration of the source segments in the playlist", func(s hls.Status, _ int) float64 { return s.SegmentSeconds }},
		{"iptv_channel_hls_target_duration_seconds", "EXT-X-TARGETDURATION", func(s hls.Status, _ int) float64 { return float64(s.TargetDuration) }},
		{"iptv_channel_hls_slate", "1 while slate segments fill a source gap", func(s hls.Status, _ int) float64 { return b2f(s.Slate) }},
		{"iptv_channel_hls_slate_segments", "slate segments written by the running output", func(s hls.Status, _ int) float64 { return float64(s.SlateSegments) }},
		{"iptv_channel_hls_disk_bytes", "segment files on disk", func(s hls.Status, _ int) float64 { return float64(s.DiskBytes) }},
	}
	type row struct {
		st hls.Status
		n  int
		on bool
	}
	rows := make([]row, len(ids))
	for i, id := range ids {
		rows[i].st, rows[i].n, rows[i].on = a.hls.status(id)
	}
	for _, l := range lines {
		fmt.Fprintf(sb, "# HELP %s %s\n# TYPE %s gauge\n", l.name, l.help, l.name)
		for i, id := range ids {
			fmt.Fprintf(sb, "%s{channel=%q} %g\n", l.name, id, l.val(rows[i].st, rows[i].n))
		}
	}
}
