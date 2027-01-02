package agent

// Recording, catch-up (timeshift) and Minute Delay.
//
//	/timeshift/<user>/<pass>/<min>/<YYYY-MM-DD:HH-MM>/<ch>.ts     catch-up as one MPEG-TS stream
//	/timeshift/<user>/<pass>/<min>/<YYYY-MM-DD:HH-MM>/<ch>.m3u8   catch-up as HLS (EVENT while running, else VOD)
//	/timeshift/…/<ch>/<seq>.ts                                    its segments
//	/streaming/timeshift.php?username=&password=&stream=&start=&duration=   redirected to the first form
//	/live/<ch>.ts, /live/<ch>.m3u8 on a channel with minute_delay  played from the recording, N min behind
//	/live/<ch>/delay.m3u8, /live/<ch>/d<seq>.ts                    the delayed HLS playlist and segments
//
// Viewers are admitted as for live: standalone without a check (user and
// password are not checked, as for /live/), in LB mode by Main's token
// (?t=) or an LB session (?s=), or by line login from the cache while Main
// is away.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
)

// RecordConfig is the node's recording ("record" in the agent config).
type RecordConfig struct {
	Dir      string  `json:"dir"`      // recording directory (its own disk); required when a channel is recorded here
	Node     string  `json:"node"`     // this node's name for a channel's record_node (LB mode default: the LB id)
	Timezone string  `json:"timezone"` // of the start time in timeshift URLs (default UTC)
	WarnPct  float64 `json:"warn_pct"` // 85
	PrunePct float64 `json:"prune_pct"`
	StopPct  float64 `json:"stop_pct"`
	FloorGB  float64 `json:"floor_gb"` // 5
}

// RecordTuning holds the recording's timing; zero fields take the defaults.
// Tests shorten Minute so that delays and retention run in milliseconds.
type RecordTuning struct {
	Minute    time.Duration  // the unit of minute_delay and timeshift_days (default 1 min)
	DelayLead time.Duration  // a delayed GOP is sent this much before it is due (default 1 s)
	Retry     time.Duration  // the recorder retries a channel it could not record after this (default 5 s)
	Yield     time.Duration  // a recording that gave its connection to a viewer's channel is left alone for this long (default 30 s)
	Options   record.Options // the store (clock, chunk span, disk usage)
}

// recorder runs the recordings of this node. Its channels follow the
// channel list: StartRecording reads the list at the start, and every
// later list (Main's `channels` message) starts, stops and re-tunes the
// recordings (sync) without restarting the channels.
type recorder struct {
	a      *Agent
	store  *record.Store // nil: no recording directory on this node
	node   string
	loc    *time.Location
	minute time.Duration
	lead   time.Duration
	retry  time.Duration
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex // one sync at a time; recChan.stop, done
	closed bool
	done   map[string]chan struct{} // per channel: closed when its last recording goroutine ended
	set    atomic.Pointer[recSet]
}

// recSet is one version of the recorder's channels; never changed after it
// is stored.
type recSet struct {
	chans map[string]*recChan // channels recorded here
	delay map[string]*recChan // every channel with minute_delay
}

type recChan struct {
	id         string
	here       bool // recorded on this node
	stop       context.CancelFunc
	mu         sync.Mutex
	s          record.Settings
	state      string
	since      time.Time
	lastFall   time.Time
	until      time.Time          // a recording that yields: left alone until then
	pause      context.CancelFunc // ends the recording that runs now (yield)
	fallbacks  atomic.Uint64
	delayed    atomic.Int64 // delayed MPEG-TS viewers
	timeshifts atomic.Uint64
}

func (c *recChan) setState(s string) {
	c.mu.Lock()
	if c.state != s {
		c.state, c.since = s, time.Now()
	}
	c.mu.Unlock()
}

// settings are the channel's recording settings as last applied.
func (c *recChan) settings() record.Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s
}

// retention is how long the channel's recording is kept, in minutes.
func retention(s record.Settings) int64 {
	if s.RecordMinutes > 0 {
		return int64(s.RecordMinutes)
	}
	return int64(s.TimeshiftDays) * 24 * 60
}

// yield pauses the recording of channel id for a while when it is one that gives
// its provider connection to a viewer's channel (Settings.Yields): the
// channel is then nobody's and Main's yield stops it.
func (r *recorder) yield(id string) {
	c := r.recorded(id)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.s.Yields {
		return
	}
	c.until = time.Now().Add(cmp.Or(r.a.RecordTuning.Yield, 30*time.Second))
	if c.pause != nil {
		c.pause()
	}
}

// StartRecording opens the recording directory and starts recording every
// channel that is recorded on this node. Call it after EnableLB in LB mode.
func (a *Agent) StartRecording(cfg RecordConfig) error {
	t := a.RecordTuning
	if t.Minute <= 0 {
		t.Minute = time.Minute
	}
	if t.DelayLead <= 0 {
		t.DelayLead = time.Second
	}
	if t.Retry <= 0 {
		t.Retry = 5 * time.Second
	}
	node := cfg.Node
	if node == "" && a.lb != nil {
		node = strconv.FormatUint(uint64(a.lb.id.LB), 10)
	}
	loc := time.UTC
	if cfg.Timezone != "" {
		l, err := time.LoadLocation(cfg.Timezone)
		if err != nil {
			return fmt.Errorf("record: timezone: %w", err)
		}
		loc = l
	}
	r := &recorder{a: a, node: node, loc: loc, minute: t.Minute, lead: t.DelayLead, retry: t.Retry, ctx: a.ctx}
	r.set.Store(&recSet{chans: map[string]*recChan{}, delay: map[string]*recChan{}})
	if cfg.Dir == "" {
		// the config file's channels need the directory; Main's list does
		// not stop the agent: its channels report the missing directory
		if a.mainChannels() == nil {
			for _, c := range a.tab().configs {
				if c.Record && (c.RecordNode == "" || c.RecordNode == node) {
					return errors.New(`record: channels are recorded on this node but "record.dir" is not set`)
				}
			}
		}
		a.setRecorder(r) // delayed channels recorded elsewhere fall back
		r.sync()
		return nil
	}
	opt := t.Options
	opt.Log = a.log
	opt.Disk.WarnPct, opt.Disk.PrunePct, opt.Disk.StopPct = cfg.WarnPct, cfg.PrunePct, cfg.StopPct
	if cfg.FloorGB > 0 {
		opt.Disk.FloorBytes = uint64(cfg.FloorGB * (1 << 30))
	}
	st, err := record.Open(cfg.Dir, opt)
	if err != nil {
		return fmt.Errorf("record: %w", err)
	}
	r.store = st
	r.ctx, r.cancel = context.WithCancel(a.ctx)
	r.wg.Add(1)
	go func() { defer r.wg.Done(); st.Run(r.ctx) }()
	a.setRecorder(r)
	if err := r.sync(); err != nil && a.mainChannels() == nil {
		r.close()
		a.setRecorder(nil)
		return err
	}
	a.log.Info("recording", "dir", cfg.Dir, "node", node, "channels", len(r.set.Load().chans))
	return nil
}

// recr is the agent's recorder; nil before StartRecording.
func (a *Agent) recr() *recorder { return a.recP.Load() }

// setRecorder makes r the agent's recorder.
func (a *Agent) setRecorder(r *recorder) { a.recP.Store(r) }

// syncRecording applies the channel list to the recordings (after
// ApplyChannels).
func (a *Agent) syncRecording() {
	if r := a.recr(); r != nil {
		r.sync()
	}
}

// sync applies the current channel list: recordings start and stop, the
// retention and the delays follow the settings. It reads the list itself,
// so the last sync always sees the newest list. The first error is
// returned (a channel's archive that cannot be opened); the others go on.
func (r *recorder) sync() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	configs := r.a.tab().configs
	old := r.set.Load()
	next := &recSet{chans: map[string]*recChan{}, delay: map[string]*recChan{}}
	ids := make([]string, 0, len(configs))
	for id := range configs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := configs[id].Settings
		if !s.Record {
			continue
		}
		here := s.RecordNode == "" || s.RecordNode == r.node
		c := old.chans[id]
		if c == nil {
			c = old.delay[id]
		}
		if c == nil || c.here != here {
			c = &recChan{id: id, here: here, state: "elsewhere", since: time.Now()}
		}
		c.mu.Lock()
		c.s = s
		c.mu.Unlock()
		if here {
			next.chans[id] = c
		}
		if s.MinuteDelay > 0 {
			next.delay[id] = c
		}
	}
	for id, c := range old.chans {
		if next.chans[id] != c && c.stop != nil {
			c.stop()
			c.stop = nil
			r.a.log.Info("record: channel no longer recorded here", "channel", id)
		}
	}
	if r.store != nil {
		// an archive whose channel is not recorded here any more stays (its
		// range is still served) and expires by its own retention
		for _, arch := range r.store.Archives() {
			if next.chans[arch.ID()] == nil {
				r.store.Release(arch.ID())
			}
		}
	}
	var first error
	for _, id := range ids {
		c := next.chans[id]
		if c == nil {
			continue
		}
		if r.store == nil {
			c.setState("error: no recording directory (record.dir) on this node")
			continue
		}
		keep := retention(c.settings()) * r.minute.Milliseconds()
		if c.settings().RecordMinutes > 0 {
			// a planned recording never cuts what the archive holds: a longer
			// plan before it, or the channel's catch-up from before it was
			// switched off, expires by the time it was recorded with
			if a := r.store.Lookup(id); a != nil {
				if _, _, holds := a.Span(); holds && (a.Retention() == 0 || a.Retention() > keep) {
					keep = a.Retention()
				}
			}
		}
		if _, err := r.store.Use(id, keep, configs[id].Num); err != nil {
			c.setState("error: " + err.Error())
			if first == nil {
				first = fmt.Errorf("record: channel %s: %w", id, err)
			}
			continue
		}
		if c.stop == nil {
			ctx, cancel := context.WithCancel(r.ctx)
			c.stop = cancel
			c.setState("starting")
			if r.done == nil {
				r.done = map[string]chan struct{}{}
			}
			// a recording just stopped may still hold the archive: wait for it
			prev, done := r.done[id], make(chan struct{})
			r.done[id] = done
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				defer close(done)
				if prev != nil {
					<-prev
				}
				r.run(ctx, c)
			}()
		}
	}
	r.set.Store(next)
	return first
}

// recorded returns channel id when it is recorded on this node.
func (r *recorder) recorded(id string) *recChan {
	if r == nil {
		return nil
	}
	return r.set.Load().chans[id]
}

// delayed returns channel id when it has minute_delay.
func (r *recorder) delayed(id string) *recChan {
	if r == nil {
		return nil
	}
	return r.set.Load().delay[id]
}

// close stops the recordings (the open GOP is kept).
func (r *recorder) close() { r.end(false) }

// end is close; leaves: the next process goes on with the recordings and gets
// what the channels' buffers hold.
func (r *recorder) end(leaves bool) {
	if r == nil {
		return
	}
	if leaves && r.store != nil {
		r.store.Leave()
	}
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	if r.cancel == nil {
		return
	}
	r.cancel()
	r.wg.Wait()
}

// upTo is how far channel id's archive reaches. A start point is read a
// moment after it came, so the one the archive ends at may be a little older.
func (r *recorder) upTo(id string) time.Time {
	if a := r.store.Lookup(id); a != nil {
		if _, last, ok := a.Span(); ok {
			return time.UnixMilli(last).Add(-100 * time.Millisecond)
		}
	}
	return time.Now()
}

// run keeps one channel recorded: the channel is held running (it does not
// idle-stop) and its buffer is read by the store's writer.
func (r *recorder) run(ctx context.Context, c *recChan) {
	pause := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	for ctx.Err() == nil {
		c.mu.Lock()
		wait := time.Until(c.until)
		c.mu.Unlock()
		if wait > 0 { // it gave its connection to a viewer's channel
			c.setState("stopped")
			if !pause(wait) {
				return
			}
			continue
		}
		if r.a.lb != nil && r.a.lb.decide().Stop {
			c.setState("stopped: Main away or server cancelled")
			if !pause(r.retry) {
				return
			}
			continue
		}
		if !r.store.Writable() {
			c.setState("stopped: disk full")
			if !pause(r.retry) {
				return
			}
			continue
		}
		ch, err := r.a.channel(c.id)
		if err != nil {
			c.setState("waiting: " + err.Error())
			if !pause(r.retry) {
				return
			}
			continue
		}
		release := ch.Hold()
		rctx, yielded := context.WithCancel(ctx)
		c.mu.Lock()
		c.pause = yielded
		c.mu.Unlock()
		rd, err := ch.TapSince(rctx, r.a.StartWait, r.upTo(c.id))
		if err != nil {
			release()
			yielded()
			if !errors.Is(err, channel.ErrStopped) {
				c.setState("waiting: " + err.Error())
			}
			if !pause(r.retry) { // also after a stop: a channel that stops at once is not restarted in a loop
				return
			}
			continue
		}
		c.setState("recording")
		err = r.store.Record(rctx, c.id, rd)
		release()
		paused := rctx.Err() != nil
		yielded()
		switch {
		case ctx.Err() != nil:
			c.setState("stopped")
			return
		case paused: // the loop waits
		case errors.Is(err, buffer.ErrClosed): // the channel stopped: start it again
			c.setState("starting")
			r.a.log.Info("record: channel stopped, restarting it", "channel", c.id)
			if !pause(100 * time.Millisecond) {
				return
			}
		case errors.Is(err, record.ErrDiskFull):
			c.setState("stopped: disk full")
			r.a.log.Warn("record: disk full, recording stopped", "channel", c.id)
		default:
			c.setState("error: " + err.Error())
			r.a.log.Warn("record: recording ended", "channel", c.id, "err", err)
			if !pause(r.retry) {
				return
			}
		}
	}
}

// archive returns channel id's archive when it is recorded on this node.
func (r *recorder) archive(id string) *record.Archive {
	if r == nil || r.store == nil || r.recorded(id) == nil {
		return nil
	}
	return r.store.Lookup(id)
}

// kept returns the archive of channel id (or, when id is not known, of
// channel number num) for catch-up, also when the channel is no longer
// recorded here: the range it holds is served until it expires (the
// recording moved to another server, Main routes the old range here).
func (r *recorder) kept(id string, num uint64) *record.Archive {
	if r == nil || r.store == nil {
		return nil
	}
	if id != "" {
		return r.store.Lookup(id)
	}
	// a channel this server no longer carries: by its number, unless the
	// archive belongs to a channel carried here under another number
	a := r.store.ByNum(num)
	if a == nil {
		return nil
	}
	if c, ok := r.a.tab().configs[a.ID()]; ok && c.Num != num {
		return nil
	}
	return a
}

// --- Minute Delay ---

// serveDelayed serves a /live/ request of a channel with minute_delay from
// the recording; false: the caller serves live (no delay, or the fallback).
func (a *Agent) serveDelayed(w http.ResponseWriter, r *http.Request, id string, pass playPass, master bool) bool {
	sid := pass.sid
	rec := a.recr()
	c := rec.delayed(id)
	if c == nil {
		return false
	}
	cs := c.settings()
	delay := time.Duration(cs.MinuteDelay) * rec.minute
	arch := rec.archive(id)
	if arch == nil || !arch.DelayReady(delay) {
		c.fallbacks.Add(1)
		c.mu.Lock()
		c.lastFall = time.Now()
		c.mu.Unlock()
		if cs.Fallback() == record.FallbackStop {
			a.log.Warn("ALARM delayed channel: recording not available, channel stopped", "channel", id, "node", rec.node)
			w.Header().Set("Retry-After", "10")
			http.Error(w, "delayed channel unavailable", http.StatusServiceUnavailable)
			return true
		}
		a.log.Warn("ALARM delayed channel: recording not available, playing live", "channel", id, "node", rec.node)
		return false
	}
	if master {
		if sid == "" {
			sid = newSID()
		}
		w.Header().Set("Content-Type", playlistType)
		w.Header().Set("Cache-Control", "no-cache")
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-STREAM-INF:BANDWIDTH=5000000\n%s/delay.m3u8?s=%s\n", r.PathValue("file")[:len(r.PathValue("file"))-len(".m3u8")], sid)
		return true
	}
	c.delayed.Add(1)
	defer c.delayed.Add(-1)
	a.viewers.Add(1)
	defer a.viewers.Add(-1)
	a.recViewers.Add(1)
	defer a.recViewers.Add(-1)
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	r, kept := a.keepArchive(r, id, pass)
	defer kept.drop()
	var out io.Writer = a.flusher(w, id, sid, kept)
	if v := a.viewerMark(id, a.sessionLine(sid)); v != nil { // the fingerprint
		out = &markWriter{w: out, v: v}
	}
	_, err := arch.Delayed(r.Context(), out, delay, rec.lead, a.GapClose)
	if err != nil && r.Context().Err() == nil {
		a.log.Info("delayed viewer ended", "channel", id, "err", err)
	}
	return true
}

// serveDelayedHLS serves /live/<ch>/delay.m3u8 and /live/<ch>/d<seq>.ts;
// false: not a delayed HLS request.
func (a *Agent) serveDelayedHLS(w http.ResponseWriter, r *http.Request, id, file string, line uint64) bool {
	rec := a.recr()
	c := rec.delayed(id)
	if c == nil {
		return false
	}
	cs := c.settings()
	arch := rec.archive(id)
	seqStr, isSeg := strings.CutPrefix(file, "d")
	isSeg = isSeg && strings.HasSuffix(file, ".ts")
	if file != "delay.m3u8" && !isSeg {
		// the live playlist and segments of a delayed channel only while the
		// fallback to live is in effect: the delay is not bypassed by URL
		if cs.Fallback() == record.FallbackLive && (arch == nil || !arch.DelayReady(time.Duration(cs.MinuteDelay)*rec.minute)) {
			return false
		}
		http.Error(w, "this channel is delayed: use its delay playlist", http.StatusForbidden)
		return true
	}
	if arch == nil {
		http.Error(w, "delayed channel unavailable", http.StatusServiceUnavailable)
		return true
	}
	query := ""
	if sid := r.URL.Query().Get("s"); validSID(sid) {
		query = "?s=" + sid
	}
	if file == "delay.m3u8" {
		delay := time.Duration(cs.MinuteDelay) * rec.minute
		pl, ok, err := arch.DelayPlaylist(delay, max(a.HLSOptions.Window, 6), func(s record.Seg) string {
			return "d" + strconv.FormatUint(s.Seq, 10) + ".ts" + query
		})
		if err != nil || !ok {
			w.Header().Set("Retry-After", "2")
			http.Error(w, "delayed channel unavailable", http.StatusServiceUnavailable)
			return true
		}
		w.Header().Set("Content-Type", playlistType)
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(pl)
		return true
	}
	a.serveArchiveSegment(w, r, arch, strings.TrimSuffix(seqStr, ".ts"), r.URL.Query().Get("s"), line, 0, time.Now().Add(-time.Duration(cs.MinuteDelay)*rec.minute).UnixMilli())
	return true
}

// --- catch-up ---

// timeshiftReq is a parsed timeshift URL.
type timeshiftReq struct {
	id       string
	pathID   string
	num      uint64
	from, to int64 // unix ms
	arch     *record.Archive
}

// parseTimeshift reads /timeshift/<user>/<pass>/<min>/<start>/<ch>…; it
// answers the request itself when false.
func (a *Agent) parseTimeshift(w http.ResponseWriter, r *http.Request, pathID string) (timeshiftReq, bool) {
	rec := a.recr()
	q := timeshiftReq{pathID: pathID}
	cid, num, ok := a.lookup(pathID)
	if !ok && a.lb != nil {
		// a channel this server no longer carries: its archive may still be
		// here (the recording moved on); openArchive looks after admission
		if n, err := strconv.ParseUint(pathID, 10, 64); err == nil && n > 0 {
			cid, num, ok = "", n, true
		}
	}
	if !ok || (a.lb != nil && num == 0) {
		http.NotFound(w, r)
		return q, false
	}
	q.id, q.num = cid, num
	mins, err := strconv.Atoi(r.PathValue("dur"))
	if err != nil || mins <= 0 || mins > 24*60 {
		http.Error(w, "bad duration", http.StatusBadRequest)
		return q, false
	}
	loc := time.UTC
	if rec != nil {
		loc = rec.loc
	}
	start, err := parseStart(r.PathValue("start"), loc)
	if err != nil {
		http.Error(w, "bad start time", http.StatusBadRequest)
		return q, false
	}
	q.from, q.to = start.UnixMilli(), start.Add(time.Duration(mins)*time.Minute).UnixMilli()
	return q, true
}

// openArchive finds the request's archive (after admission, so an
// unadmitted request learns nothing about the recordings).
func (a *Agent) openArchive(w http.ResponseWriter, q *timeshiftReq) bool {
	if q.arch = a.recr().kept(q.id, q.num); q.arch == nil {
		http.Error(w, "channel not recorded here", http.StatusNotFound)
		return false
	}
	q.id = q.arch.ID()
	return true
}

// archiveMiss answers a span without recording: 404 when it is outside the
// archive, 503 when it falls into a hole (or is not recorded yet).
func archiveMiss(w http.ResponseWriter, arch *record.Archive, from, to int64) {
	first, last, ok := arch.Span()
	w.Header().Set("Cache-Control", "no-store")
	if !ok || to <= first || from > last+60_000 {
		http.Error(w, "not in the archive", http.StatusNotFound)
		return
	}
	w.Header().Set("Retry-After", "10")
	http.Error(w, "archive hole: not recorded", http.StatusServiceUnavailable)
}

// serveTimeshift: GET /timeshift/<user>/<pass>/<min>/<start>/<ch>.ts|.m3u8
func (a *Agent) serveTimeshift(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	pathID, hlsForm := strings.CutSuffix(file, ".m3u8")
	if !hlsForm {
		var ok bool
		if pathID, ok = strings.CutSuffix(file, ".ts"); !ok {
			http.NotFound(w, r)
			return
		}
	}
	q, ok := a.parseTimeshift(w, r, pathID)
	if !ok {
		return
	}
	sid := ""
	var pass playPass
	if a.lb != nil {
		kind := kindTS
		if hlsForm {
			kind = kindHLS
		}
		v := r.URL.Query()
		if v.Get("t") == "" && v.Get("s") == "" { // a line login: never here (K-251)
			a.lb.refuseLineLogin(w)
			return
		}
		p, ok := a.lb.admit(w, r, q.num, kind|kindArchive)
		if !ok {
			return
		}
		if p.fresh { // the token is spent: reconnects and playlist reloads use the session
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, file+"?s="+p.sid, http.StatusFound)
			return
		}
		if !hlsForm {
			ctx, end := a.lb.hold(r.Context(), p)
			defer end()
			r = r.WithContext(ctx)
		}
		sid, pass = p.sid, p
	}
	if !a.openArchive(w, &q) {
		return
	}
	if c := a.recr().recorded(q.id); c != nil {
		c.timeshifts.Add(1)
	}
	if hlsForm {
		query := ""
		if sid != "" {
			query = "?s=" + sid
		}
		pl, _, ok, err := q.arch.CatchupPlaylist(q.from, q.to, func(s record.Seg) string {
			return q.pathID + "/" + strconv.FormatUint(s.Seq, 10) + ".ts" + query
		})
		if err != nil {
			http.Error(w, "archive error", http.StatusInternalServerError)
			return
		}
		if !ok {
			archiveMiss(w, q.arch, q.from, q.to)
			return
		}
		w.Header().Set("Content-Type", playlistType)
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(pl)
		return
	}
	if recs, err := q.arch.Range(q.from, q.to); err != nil || len(recs) == 0 {
		archiveMiss(w, q.arch, q.from, q.to)
		return
	}
	a.viewers.Add(1)
	defer a.viewers.Add(-1)
	a.recViewers.Add(1)
	defer a.recViewers.Add(-1)
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	r, kept := a.keepArchive(r, q.id, pass)
	defer kept.drop()
	var out io.Writer = a.flusher(w, q.id, sid, kept)
	if v := a.viewerMark(q.id, a.sessionLine(sid)); v != nil { // the fingerprint
		out = &markWriter{w: out, v: v}
	}
	if _, err := q.arch.Stream(r.Context(), out, q.from, q.to, a.GapClose); err != nil && r.Context().Err() == nil {
		a.log.Info("timeshift viewer ended", "channel", q.id, "err", err)
	}
}

// serveTimeshiftSegment: GET /timeshift/<user>/<pass>/<min>/<start>/<ch>/<seq>.ts
func (a *Agent) serveTimeshiftSegment(w http.ResponseWriter, r *http.Request) {
	q, ok := a.parseTimeshift(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	var line uint64
	if a.lb != nil {
		line, ok = a.lb.continueSession(w, r, q.num, kindHLS|kindArchive)
		if !ok {
			return
		}
		lease, ok := a.lb.holdSegment(w, r, q.num)
		if !ok {
			return
		}
		defer lease.release()
		w = lease
	}
	if !a.openArchive(w, &q) {
		return
	}
	seq, ok := strings.CutSuffix(r.PathValue("seg"), ".ts")
	if !ok {
		http.NotFound(w, r)
		return
	}
	a.serveArchiveSegment(w, r, q.arch, seq, r.URL.Query().Get("s"), line, q.from, q.to-1)
}

// serveArchiveSegment serves one complete HLS segment of the recording to
// session sid, admitted already in LB mode.
func (a *Agent) serveArchiveSegment(w http.ResponseWriter, r *http.Request, arch *record.Archive, seqStr, sid string, line uint64, from, to int64) {
	seq, err := strconv.ParseUint(seqStr, 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	recs, complete, err := arch.Segment(seq)
	if err != nil || !complete || len(recs) == 0 || recs[0].Start > to || (from != 0 && recs[len(recs)-1].Start+recs[len(recs)-1].Wall <= from) {
		http.NotFound(w, r)
		return
	}
	var size int64
	for _, rc := range recs {
		size += rc.Size
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "private, no-store")
	var dst io.Writer = w
	if _, on := a.markOn(arch.ID()); on && line != 0 {
		v := a.viewerMark(arch.ID(), line)
		if v != nil {
			v.segmentAt = time.UnixMilli(recs[0].Start)
			v.seq = seq
		}
		dst = &markWriter{w: w, v: v}
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	if r.Method == http.MethodHead {
		return
	}
	n, err := arch.Copy(dst, recs)
	if out := a.tab().bytesOut[arch.ID()]; out != nil { // nil: a channel no longer carried here
		out.Add(uint64(n))
	}
	if a.lb != nil {
		a.lb.addSent(sid, n)
	}
	if err != nil {
		a.log.Info("archive segment cut short", "channel", arch.ID(), "seq", seq, "err", err)
	}
}

// flushWriter flushes each write to a viewer with a write deadline and
// counts the bytes, for the channel and for the viewer's session.
type flushWriter struct {
	w   http.ResponseWriter
	rc  *http.ResponseController
	out *atomic.Uint64
	lb  *LB // nil: not in LB mode
	sid string
	to  time.Duration

	kept *keptAnswer
}

func (a *Agent) flusher(w http.ResponseWriter, id, sid string, kept *keptAnswer) io.Writer {
	return &flushWriter{w: w, kept: kept, rc: http.NewResponseController(w), out: a.tab().bytesOut[id], lb: a.lb, sid: sid, to: a.WriteTimeout}
}

// keepArchive notes an answer from the recording as one that ends in this
// process (kept.go).
func (a *Agent) keepArchive(r *http.Request, id string, p playPass) (*http.Request, *keptAnswer) {
	ctx, end := context.WithCancel(r.Context())
	return r.WithContext(ctx), a.keepAnswer(keptView{Kind: keptArchive, Channel: id, SID: p.sid, Num: p.num, IP: ipString(p.ip)}, nil, end)
}

func (f *flushWriter) Write(p []byte) (int, error) {
	_ = f.rc.SetWriteDeadline(time.Now().Add(f.to))
	n, err := f.w.Write(p)
	if f.out != nil { // nil: a channel no longer carried here (its kept archive)
		f.out.Add(uint64(n))
	}
	if f.lb != nil {
		f.lb.addSent(f.sid, int64(n))
	}
	f.kept.sent(n)
	if err == nil {
		_ = f.rc.Flush()
	}
	return n, err
}

// recordingHLS counts the HLS sessions that play from the recording now:
// catch-up, and channels with a Minute Delay (unless they play live as the
// fallback, where the channel counts them).
func (l *LB) recordingHLS(now time.Time) int {
	rec := l.a.recr()
	list := l.sess.Snapshot()
	kinds := make([]byte, len(list))
	l.mu.Lock()
	for i, s := range list {
		kinds[i] = l.kinds[s.ID]
	}
	l.mu.Unlock()
	n := 0
	for i, s := range list {
		if now.Sub(s.LastSeen) > segmentGap {
			continue
		}
		switch kinds[i] {
		case kindHLS | kindArchive:
			n++
		case kindHLS:
			if id, _, ok := l.a.lookup(strconv.FormatUint(s.Channel, 10)); ok && rec.delayed(id) != nil && !l.a.hls.has(id, s.ID) {
				n++
			}
		}
	}
	return n
}

// --- status and metrics ---

// RecordView is the node's recording on the status page.
type RecordView struct {
	Node     string              `json:"node,omitempty"`
	Disk     *record.DiskStatus  `json:"disk,omitempty"`
	Channels []RecordChannelView `json:"channels"`
	// Kept are the archives of channels no longer recorded here: still
	// served, deleted by their retention or for space.
	Kept []record.ArchiveStatus `json:"kept,omitempty"`
}

// RecordChannelView is one recorded or delayed channel.
type RecordChannelView struct {
	ID              string                `json:"id"`
	Here            bool                  `json:"recorded_here"`
	State           string                `json:"state"`
	Since           time.Time             `json:"since"` // when the state began
	TimeshiftDays   int                   `json:"timeshift_days"`
	MinuteDelay     int                   `json:"minute_delay,omitempty"`
	DelayFallback   string                `json:"delay_fallback,omitempty"`
	DelayViewers    int64                 `json:"delay_viewers,omitempty"`
	DelayFallbacks  uint64                `json:"delay_fallbacks,omitempty"`
	LastFallback    *time.Time            `json:"last_fallback,omitempty"`
	Timeshifts      uint64                `json:"timeshift_requests"`
	Archive         *record.ArchiveStatus `json:"archive,omitempty"`
	ArchiveSeconds  float64               `json:"archive_seconds"`
	HoleSeconds     float64               `json:"hole_seconds"`
	HolesTotal      int                   `json:"holes_total"`
	ArchiveFirstUTC *time.Time            `json:"archive_first,omitempty"`
	ArchiveLastUTC  *time.Time            `json:"archive_last,omitempty"`
}

// recordView collects the recording's status; nil without recording.
func (a *Agent) recordView() *RecordView {
	r := a.recr()
	if r == nil {
		return nil
	}
	set := r.set.Load()
	var kept []record.ArchiveStatus
	if r.store != nil {
		for _, arch := range r.store.Archives() {
			if set.chans[arch.ID()] == nil {
				st := arch.Status()
				if len(st.Holes) > 20 {
					st.Holes = st.Holes[len(st.Holes)-20:]
				}
				kept = append(kept, st)
			}
		}
	}
	if len(set.chans) == 0 && len(set.delay) == 0 && len(kept) == 0 {
		return nil
	}
	v := &RecordView{Node: r.node, Channels: []RecordChannelView{}, Kept: kept}
	if r.store != nil {
		d := r.store.Disk()
		v.Disk = &d
	}
	all := map[string]*recChan{}
	for id, c := range set.chans {
		all[id] = c
	}
	for id, c := range set.delay {
		all[id] = c
	}
	ids := make([]string, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c := all[id]
		c.mu.Lock()
		cv := RecordChannelView{ID: id, Here: c.here, State: c.state, Since: c.since, TimeshiftDays: c.s.TimeshiftDays,
			MinuteDelay: c.s.MinuteDelay, DelayViewers: c.delayed.Load(), DelayFallbacks: c.fallbacks.Load(),
			Timeshifts: c.timeshifts.Load()}
		if c.s.MinuteDelay > 0 {
			cv.DelayFallback = c.s.Fallback()
		}
		if !c.lastFall.IsZero() {
			t := c.lastFall
			cv.LastFallback = &t
		}
		c.mu.Unlock()
		if arch := r.archive(id); arch != nil {
			st := arch.Status()
			cv.HolesTotal = len(st.Holes)
			cv.HoleSeconds = float64(st.HoleMs) / 1000
			if st.Chunks > 0 {
				cv.ArchiveSeconds = float64(st.Last-st.First) / 1000
				f, l := time.UnixMilli(st.First).UTC(), time.UnixMilli(st.Last).UTC()
				cv.ArchiveFirstUTC, cv.ArchiveLastUTC = &f, &l
			}
			if len(st.Holes) > 20 { // the newest ones
				st.Holes = st.Holes[len(st.Holes)-20:]
			}
			cv.Archive = &st
		}
		v.Channels = append(v.Channels, cv)
	}
	return v
}

// recordMetrics adds the recording lines to the metrics.
func (a *Agent) recordMetrics(sb *strings.Builder) {
	v := a.recordView()
	if v == nil {
		return
	}
	type line struct {
		name, help, typ string
		val             func(RecordChannelView) float64
	}
	lines := []line{
		{"iptv_record_recording", "1 while the channel is being recorded on this node", "gauge", func(c RecordChannelView) float64 { return b2f(c.State == "recording") }},
		{"iptv_record_archive_seconds", "span of the channel's recording", "gauge", func(c RecordChannelView) float64 { return c.ArchiveSeconds }},
		{"iptv_record_archive_bytes", "bytes of the channel's recording", "gauge", func(c RecordChannelView) float64 {
			if c.Archive == nil {
				return 0
			}
			return float64(c.Archive.Bytes)
		}},
		{"iptv_record_holes", "holes in the channel's recording", "gauge", func(c RecordChannelView) float64 { return float64(c.HolesTotal) }},
		{"iptv_record_hole_seconds", "seconds missing inside the recording", "gauge", func(c RecordChannelView) float64 { return c.HoleSeconds }},
		{"iptv_record_delay_viewers", "MPEG-TS viewers of the delayed channel", "gauge", func(c RecordChannelView) float64 { return float64(c.DelayViewers) }},
		{"iptv_record_delay_fallbacks_total", "delayed requests the recording could not serve (fallback to live or stop)", "counter", func(c RecordChannelView) float64 { return float64(c.DelayFallbacks) }},
		{"iptv_record_timeshift_requests_total", "catch-up requests", "counter", func(c RecordChannelView) float64 { return float64(c.Timeshifts) }},
	}
	for _, l := range lines {
		fmt.Fprintf(sb, "# HELP %s %s\n# TYPE %s %s\n", l.name, l.help, l.name, l.typ)
		for _, c := range v.Channels {
			fmt.Fprintf(sb, "%s{channel=%q} %g\n", l.name, c.ID, l.val(c))
		}
	}
	if d := v.Disk; d != nil {
		lvl := map[string]int{"ok": 0, "warn": 1, "prune": 2, "stop": 3}[d.Level]
		fmt.Fprintf(sb, "# HELP iptv_record_disk_used_ratio used share of the recording disk\n# TYPE iptv_record_disk_used_ratio gauge\niptv_record_disk_used_ratio %g\n", d.UsedPct/100)
		fmt.Fprintf(sb, "# HELP iptv_record_disk_free_bytes free bytes on the recording disk\n# TYPE iptv_record_disk_free_bytes gauge\niptv_record_disk_free_bytes %d\n", d.Free)
		fmt.Fprintf(sb, "# HELP iptv_record_disk_level 0 ok, 1 warning (%g %%), 2 deleting the oldest catch-up (%g %%), 3 recording stopped (%g %% or below the floor)\n# TYPE iptv_record_disk_level gauge\niptv_record_disk_level %d\n", d.WarnPct, d.PrunePct, d.StopPct, lvl)
		fmt.Fprintf(sb, "# HELP iptv_record_pruned_chunks_total chunks deleted for disk space\n# TYPE iptv_record_pruned_chunks_total counter\niptv_record_pruned_chunks_total %d\n", d.Pruned)
		fmt.Fprintf(sb, "# HELP iptv_record_expired_chunks_total chunks deleted by age\n# TYPE iptv_record_expired_chunks_total counter\niptv_record_expired_chunks_total %d\n", d.Expired)
	}
}

// timeshiftRoutes adds the catch-up routes.
func (a *Agent) timeshiftRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /timeshift/{user}/{pass}/{dur}/{start}/{file}", a.serveTimeshift)
	mux.HandleFunc("GET /timeshift/{user}/{pass}/{dur}/{start}/{id}/{seg}", a.serveTimeshiftSegment)
	mux.HandleFunc("GET /streaming/timeshift.php", a.serveTimeshiftPHP)
}
