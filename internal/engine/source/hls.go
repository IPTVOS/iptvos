package source

// HLS sources (an http(s) URL ending in .m3u8, or a playlist served as
// application/vnd.apple.mpegurl) are read natively: master playlist →
// variant (the highest bandwidth, or Spec.HLSMaxBandwidth), media playlist
// polling, segment download over keep-alive connections, AES-128
// decryption, and the segments' MPEG-TS handed on like an HTTP TS source.
//
// Rules (2.0 plan, 3.2 and 12):
//   - the session starts hlsLiveSegments segments before the live edge (an
//     ended playlist from its start; with Spec.LiveEdge at the newest one)
//   - a stall is the playlist not advancing in two reloads in a row (reloads
//     follow the target duration; after an unchanged one the next comes
//     after half of it with viewers, after all of it without), or a segment
//     that cannot be downloaded (tried twice). The packet-gap rule of TS
//     sources is not used
//   - 404/410 of the playlist or of a key: dead; other playlist failures
//     count as a reload without a new segment
//   - EXT-X-DISCONTINUITY, segments that left the playlist before they were
//     read and a media sequence that went back (a restarted packager) are
//     joints: the sink gets an empty batch, which the channel joins like a
//     new session
//   - fMP4/CMAF segments (EXT-X-MAP) and packed audio (raw AAC, MP3, AC-3,
//     E-AC-3 after an ID3 tag) are written as MPEG-TS here (hls_remux.go);
//     a segment's format is told by its first bytes
//   - SAMPLE-AES, common encryption (DRM) and other codecs in fMP4 are
//     refused (dead) with the reason
//   - the packets go out in real time by their PCR (at most hlsLead ahead),
//     so a downloaded segment is not one burst; up to hlsQueueBytes are
//     read ahead, which bridges the next segment's request
//   - an alternate audio rendition (EXT-X-MEDIA TYPE=AUDIO with a URI) is
//     read as a second track and merged with the video (hls_mux.go)
//   - a media sequence that went back is a joint, unless the playlist is an
//     older copy of the last one (the segments both have are the same;
//     once: twice in a row is a restart)
//   - with Reader.HLSTLSInWorker, a session over HTTP that needs an HTTPS
//     request ends with ErrNeedsWorker (the worker reads it)
//   - addresses that ran out (a token in them): when a media playlist, or a
//     segment, its key or its EXT-X-MAP twice in a row, is answered 401, 403,
//     404 or 410, the source's address is asked again inside the session and
//     the track goes on with the addresses it gets for the same media
//     sequence numbers: no joint, no gap (hlsTrack.renew). Each track does it
//     for itself, at most once in hlsRenewGap; a refusal sooner after it
//     ends the session as before
//   - User-Agent, cookie and headers of the source go with every request
//     (playlists, keys, segments); cookies the server sets are kept for the
//     session; redirects are followed and relative URIs resolve against
//     the address that answered

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

const (
	hlsLiveSegments = 3                // segments before the live edge to start with
	hlsLead         = time.Second      // how far ahead of real time packets may go out
	hlsQueueBytes   = 2 << 20          // read ahead of the paced output
	hlsHotStall     = 2 * time.Second  // a stall time below this means viewers: reload after half a target duration
	hlsMinIdle      = 2 * time.Second  // a segment body silent this long (at least) fails
	hlsMaxReload    = 10 * time.Second // the longest wait between two reloads
	hlsResumeFor    = 3                // target durations: a new session continues after the last segment played this recently
	hlsRenewGap     = 10 * time.Second // a track asks for its addresses again at most this often (or every three target durations, when that is longer)
)

// hlsResume is the last segment a session of a media playlist began to
// play (a retry skips the rest of a segment rather than repeat its start): a
// session of the same playlist that starts within hlsResumeFor target
// durations (a retry) continues after it instead of playing segments the
// viewers saw already, but never further from the live edge than a fresh
// start; a playlist that stopped advancing then has nothing new and stalls
// again without repeating its last segments.
type hlsResume struct {
	seq int64
	at  time.Time
}

func (r *Reader) resumeAt(key string, maxAge time.Duration) (int64, bool) {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	v, ok := r.hlsLast[key]
	if !ok || time.Since(v.at) > maxAge {
		return 0, false
	}
	return v.seq, true
}

func (r *Reader) setResume(key string, seq int64) {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	if r.hlsLast == nil {
		r.hlsLast = map[string]hlsResume{}
	}
	now := time.Now()
	if len(r.hlsLast) > 1000 {
		for k, v := range r.hlsLast {
			if now.Sub(v.at) > time.Hour {
				delete(r.hlsLast, k)
			}
		}
	}
	r.hlsLast[key] = hlsResume{seq: seq, at: now}
}

// markNeedsWorker remembers that an HLS source over HTTP leads to HTTPS
// (ErrNeedsWorker), so its next sessions go to a worker at once.
func (r *Reader) markNeedsWorker(rawURL string) {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	if r.hlsTLS == nil || len(r.hlsTLS) > 1000 {
		r.hlsTLS = map[string]time.Time{}
	}
	r.hlsTLS[rawURL] = time.Now()
}

// NeedsWorker reports whether an HLS session of spec in this reader ended
// with ErrNeedsWorker in the last hour: its playlist is plain HTTP, but it
// leads to HTTPS.
func (r *Reader) NeedsWorker(spec Spec) bool {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	at, ok := r.hlsTLS[spec.URL]
	return ok && time.Since(at) < time.Hour
}

// IsHLS reports whether a source URL names an HLS playlist: http(s) with a
// path ending in .m3u8.
func IsHLS(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	s := strings.ToLower(u.Scheme)
	return (s == "http" || s == "https") && strings.EqualFold(path.Ext(u.Path), ".m3u8")
}

// isPlaylistType tells whether a Content-Type is an HLS playlist's.
func isPlaylistType(ct string) bool { return strings.Contains(strings.ToLower(ct), "mpegurl") }

// setHeaders puts the source's User-Agent, cookie and headers on a request.
func setHeaders(req *http.Request, spec Spec) {
	ua := spec.UserAgent
	if ua == "" {
		ua = "Mozilla/5.0"
	}
	req.Header.Set("User-Agent", ua)
	if spec.Cookie != "" {
		req.Header.Set("Cookie", spec.Cookie)
	}
	for k, v := range spec.Headers {
		req.Header.Set(k, v)
	}
}

// hlsTransport is the reader's transport with keep-alive (segments come one
// after another from the same hosts).
// With a proxy the session gets its own.
func (r *Reader) hlsTransport(spec Spec) (http.RoundTripper, error) {
	if spec.Proxy != "" {
		c, err := r.client(spec)
		if err != nil {
			return nil, err
		}
		t := c.Transport.(*http.Transport).Clone()
		t.DisableKeepAlives = false
		t.MaxIdleConnsPerHost = 8
		t.IdleConnTimeout = 30 * time.Second
		return t, nil
	}
	r.hlsOnce.Do(func() {
		var base http.RoundTripper
		if r.Client != nil {
			base = r.Client.Transport
		}
		if t, ok := base.(*http.Transport); ok {
			c := t.Clone()
			c.DisableKeepAlives = false
			c.MaxIdleConnsPerHost = 8
			c.IdleConnTimeout = 30 * time.Second
			r.hlsTr = c
			return
		}
		if base == nil {
			base = http.DefaultTransport
		}
		r.hlsTr = base
	})
	return r.hlsTr, nil
}

// hlsFetched is a playlist the TS reader already got (served as a playlist
// from a URL without .m3u8).
type hlsFetched struct {
	url  *url.URL // the address that answered
	body []byte
	jar  http.CookieJar // the cookies set on the way to it
}

type hlsSession struct {
	r      *Reader
	spec   Spec
	client *http.Client
	way    *way // the operator's proxies (nil: none)
	ctx    context.Context
	end    context.CancelCauseFunc // ends the session at once with an *Error
	stall  func() time.Duration
	batchN int
	resume string // the key of Reader.hlsLast

	keysMu sync.Mutex
	keys   map[string][]byte // AES-128 keys by URI (both tracks)

	renewMu sync.Mutex // one track at a time asks the source again (renew)
	variant hlsVariant // the one chosen from the master playlist (renewMu once the tracks run)

	remuxed atomic.Bool // segments that are not MPEG-TS were read (deliver)

	// the way to and from another agent process (hls_handoff.go)
	hand  *Handoff      // nil: it stays (DASH)
	leave chan struct{} // closed: the session goes to the next process
	begin chan struct{} // closed when the process before has downloaded what it began (nil: nothing to wait for)
	// gives up the tie to the caller's context; false: that has ended
	release func() bool
	gone    bool // it goes on in the background for the next process (play)

	dash *dashState // a DASH source: where the tracks' playlists come from (dash.go); nil: HLS

	busy atomic.Int64 // when something was last asked of the source, came from it or was handed on (UnixNano): watch
}

// hlsQuiet is how long a session may go without asking the source for
// anything, getting or handing anything on before it is ended (at least;
// twice the stall time when that is longer). A live playlist is reloaded at
// least every hlsMaxReload, so a session that is this quiet waits for
// something that cannot come any more.
const hlsQuiet = 2*hlsMaxReload + 5*time.Second

// watch ends a session that went quiet.
func (s *hlsSession) watch() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		limit := max(hlsQuiet, 2*s.stall())
		if s.r.quiet > 0 {
			limit = s.r.quiet
		}
		if quiet := time.Since(time.Unix(0, s.busy.Load())); quiet > limit {
			s.fail(&Error{Kind: KindStall, Err: fmt.Errorf("nothing was asked of the source or sent on for %v", limit)})
			return
		}
	}
}

// liveSegments is how many segments before the live edge a session
// starts: hlsLiveSegments, or only the newest one for a channel with
// low latency on demand (Spec.LiveEdge, LLOD v3): its first keyframe is
// the live edge's, at the cost of less reserve against a slow source.
func (s *hlsSession) liveSegments() int {
	if s.spec.LiveEdge {
		return 1
	}
	return hlsLiveSegments
}

// firstSegments is liveSegments for a playlist that may ask for more.
func (s *hlsSession) firstSegments(m *hlsMedia) int {
	if s.spec.LiveEdge {
		return 1
	}
	return max(hlsLiveSegments, m.back)
}

// hlsTrack is one media playlist of a session: the video variant (or the
// only playlist), or an alternate audio rendition.
type hlsTrack struct {
	s     *hlsSession
	audio bool

	mu      sync.Mutex
	url     *url.URL  // reloads go here
	renewed int       // how often it got new addresses (renew)
	fresh   *hlsMedia // the playlist of the last time
	queue   []hlsSegment
	lastSeq int64
	last    *hlsMedia     // the last playlist taken (a media sequence that went back is checked against it)
	older   bool          // the last reload was an older copy of it (sameWindow)
	begun   int64         // the last segment that went to the producer
	halted  bool          // no segment goes to it any more (halt)
	gap     bool          // segments were skipped: the next one queued is a joint
	ended   bool          // EXT-X-ENDLIST: nothing more will come
	target  time.Duration // of the newest playlist
	wake    chan struct{}

	// the producer's own
	al        *counting // for segments that are MPEG-TS
	remux     *hlsRemux // for segments that are not MPEG-TS
	initID    string    // the EXT-X-MAP initData is from
	initData  []byte
	renewAt   time.Time     // when it last asked for new addresses (renewMu)
	joints    int           // joints of this track so far
	missed    int           // DASH: segments in a row that were not there
	begins    hlsChunk      // DASH: the start of the segment being read, not handed on yet
	starts    *videoStarts  // with an audio rendition (both tracks)
	wantStart bool          // the video's next first picture goes to starts
	lead      time.Duration // how far after the video's first segment the audio's first one starts
}

func (s *hlsSession) track(u *url.URL, audio bool) *hlsTrack {
	return &hlsTrack{s: s, url: u, audio: audio, wake: make(chan struct{}, 1)}
}

// what names the track in errors.
func (t *hlsTrack) what() string {
	if t.s.dash != nil {
		return "the manifest"
	}
	if t.audio {
		return "the audio rendition's playlist"
	}
	return "the playlist"
}

// hlsOpened is a media playlist open reads: the video variant's (or the
// only one), and an audio rendition's.
type hlsOpened struct {
	media *hlsMedia
	url   *url.URL
	lang  string // the rendition's LANGUAGE
}

// runHLS reads an HLS source; first is the playlist when the TS reader
// already fetched it, from a session of the process before to go on with.
func (r *Reader) runHLS(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte), batchN int, first *hlsFetched, w *way, from *Handed) error {
	var jar http.CookieJar
	if first != nil {
		jar = first.jar
	} else {
		jar, _ = cookiejar.New(nil)
	}
	s, done, err := r.newHLSSession(ctx, spec, stall, batchN, jar, w)
	if err != nil {
		from.Close()
		return err
	}
	defer done()
	s.hand = handoffOf(ctx)
	if from != nil {
		return s.playOn(from, sink)
	}
	video, audio, err := s.open(first)
	if err != nil {
		return s.result(err)
	}
	return s.play(video, audio, sink, nil)
}

// newHLSSession is a session with its client; done ends it, unless it goes
// on in the background (gone). w: the way through the operator's proxies
// (nil: the source has none).
func (r *Reader) newHLSSession(parent context.Context, spec Spec, stall func() time.Duration, batchN int, jar http.CookieJar, w *way) (*hlsSession, func(), error) {
	var tr http.RoundTripper = w
	if w == nil {
		var err error
		if tr, err = r.hlsTransport(spec); err != nil {
			return nil, nil, &Error{Kind: KindDead, Err: err}
		}
	}
	// the session's own connections: they are closed when it ends, and not
	// up to 30 s later (a provider counts the ones that are open)
	own, _ := tr.(*http.Transport)
	if own != nil && spec.Proxy == "" {
		own = own.Clone()
		tr = own
	}
	// a session on its way to the next process outlives its caller
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(WithoutHandoff(parent)))
	release := context.AfterFunc(parent, func() { cancel(context.Cause(parent)) })
	s := &hlsSession{r: r, spec: spec, ctx: ctx, end: cancel, stall: stall, batchN: batchN, keys: map[string][]byte{},
		leave: make(chan struct{}), release: release}
	s.busy.Store(time.Now().UnixNano())
	s.client = &http.Client{Transport: tr, Jar: jar, CheckRedirect: s.checkRedirect}
	if w != nil {
		// the session's proxy carries all of it: playlists, segments, keys
		// and renewed addresses. When the proxy fails the session ends at
		// once, and its next start goes through another one.
		s.way = w
		w.keep.Store(true)
		w.Remake()
		w.OnFault = func(err error) { cancel(&Error{Kind: KindTransient, Err: err}) }
	}
	return s, func() {
		if s.gone {
			return
		}
		release()
		cancel(nil)
		if own != nil {
			own.CloseIdleConnections()
		}
	}, nil
}

// depth is how many batches a track's producer is ahead of the output.
func (s *hlsSession) depth() int { return max(4, hlsQueueBytes/(s.batchN*ts.PacketSize)) }

// play reads the opened tracks into sink until the session ends, or goes to
// the next process; on is what the process before left of it (nil: nothing).
func (s *hlsSession) play(video, audio *hlsOpened, sink func([]byte), on *hlsGoesOn) error {
	ctx, cancel, spec := s.ctx, s.end, s.spec
	if key := spec.URL + "\n" + video.url.String(); key != s.resume {
		if on != nil {
			<-on.played // it uses the key
		}
		s.resume = key
	}
	v := s.track(video.url, false)
	joint := on != nil && !(on.exact && v.startAfter(video.media, on.begun))
	var behind time.Duration
	if on == nil || joint {
		if on != nil {
			s.r.setResume(s.resume, on.begun)
		}
		behind = v.start(video.media)
	}
	var a *hlsTrack
	if audio != nil {
		a = s.track(audio.url, true)
		a.startAt(audio.media, behind)
		a.lead = audioLead(video.media, audio.media, behind, a.queue)
		v.starts = &videoStarts{ch: make(chan struct{})}
		a.starts, v.wantStart = v.starts, true
	}
	vch := make(chan hlsChunk, s.depth())
	chans := []chan hlsChunk{vch}
	var wg sync.WaitGroup
	var soft error // the session ended by itself (an ended playlist): after the output drained
	wg.Add(3)
	go func() { defer wg.Done(); s.watch() }()
	go func() { defer wg.Done(); v.refresh(video.media) }()
	go func() { defer wg.Done(); soft = v.produce(vch) }()
	out := vch
	if a != nil {
		ach, mch := make(chan hlsChunk, s.depth()), make(chan hlsChunk, 4)
		chans = append(chans, ach, mch)
		wg.Add(3)
		go func() { defer wg.Done(); a.refresh(audio.media) }()
		go func() { defer wg.Done(); a.produce(ach) }() // an audio rendition that ends leaves the video alone
		go func() {
			defer wg.Done()
			s.mux(vch, ach, mch, func() time.Duration { v.mu.Lock(); defer v.mu.Unlock(); return v.target }, audio.lang)
		}()
		out = mch
	}
	// finish ends the session's goroutines and frees what they left.
	finish := func() {
		cancel(nil)
		wg.Wait()
		for _, ch := range chans {
			for c := range ch {
				if c.b != nil {
					PutBatch(c.b)
				}
			}
		}
	}
	play := &hlsPlay{}
	if on != nil {
		if <-on.played; joint || on.cut {
			sink(GetBatch(1))
		} else {
			play = on.play
		}
	}
	s.hand.offer(func() bool {
		v.halt()
		if a != nil {
			a.halt()
		}
		close(s.leave)
		return true
	})
	left := s.deliver(out, sink, play)
	s.hand.offer(nil)
	if s.leaving() && ctx.Err() == nil {
		next, pipe, err := s.handOver(v, a != nil || s.remuxed.Load(), *play)
		if err == nil && s.release() {
			s.gone = true
			done := make(chan struct{})
			next.Tail, next.Stop = done, func() { cancel(nil) }
			go func() {
				defer close(done)
				defer pipe.Close()
				clean := s.passOn(pipe, left, out, play)
				finish()
				s.client.CloseIdleConnections()
				if clean {
					_ = writeFrame(pipe, frameEnd, nil)
				}
			}()
			s.hand.give(next)
			return &Error{Kind: KindStopped, Err: ErrHanded}
		}
		if err == nil {
			next.Close()
			pipe.Close()
		}
	}
	if left != nil {
		PutBatch(left)
	}
	finish()
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return s.result(cause)
	}
	if soft != nil {
		return s.result(soft)
	}
	return s.result(ctx.Err())
}

// result turns how the session ended into an *Error.
func (s *hlsSession) result(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindStopped, Err: context.Canceled}
	}
	return &Error{Kind: KindTransient, Err: err}
}

// fail ends the session at once (the first reason wins).
func (s *hlsSession) fail(e *Error) { s.end(e) }

// ErrNeedsWorker ends an HLS session over plain HTTP in a reader with
// HLSTLSInWorker set when it needs an HTTPS request (a variant, rendition,
// key or segment, or a redirect to one): the caller runs the source in a
// worker process instead (worker.Runner), like any other TLS source.
var ErrNeedsWorker = errors.New("the HTTP playlist leads to HTTPS: read in a worker")

// toWorker tells whether a request to u must move the session to a worker.
func (s *hlsSession) toWorker(u *url.URL) bool {
	if !s.r.HLSTLSInWorker || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	su, err := url.Parse(s.spec.URL)
	return err == nil && !strings.EqualFold(su.Scheme, "https")
}

// needWorker ends the session with ErrNeedsWorker and remembers that the
// source needs a worker.
func (s *hlsSession) needWorker() error {
	s.r.markNeedsWorker(s.spec.URL)
	e := &Error{Kind: KindTransient, Err: ErrNeedsWorker}
	s.fail(e)
	return e
}

func (s *hlsSession) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if s.toWorker(req.URL) {
		return s.needWorker()
	}
	if s.dash != nil && len(via) > 0 && s.dash.own(via[len(via)-1].URL) {
		s.dash.trust(req.URL) // reached by a redirect from one of the channel's hosts
	}
	return nil
}

// get requests u with the source's headers; rng is a Range header or "".
// A 404 or 410 is dead, another status transient.
func (s *hlsSession) get(ctx context.Context, u *url.URL, rng string) (*http.Response, error) {
	return s.do(ctx, http.MethodGet, u, rng)
}

func (s *hlsSession) do(ctx context.Context, method string, u *url.URL, rng string) (*http.Response, error) {
	if s.toWorker(u) {
		return nil, s.needWorker()
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, &Error{Kind: KindDead, Err: err}
	}
	setHeaders(req, s.spec)
	if s.dash != nil && !s.dash.own(u) {
		// a host the manifest names, not the channel's: nothing of the
		// operator's but what says who asks
		ua, ref := req.Header.Get("User-Agent"), req.Header.Get("Referer")
		req.Header = http.Header{"User-Agent": {ua}}
		if ref != "" {
			req.Header.Set("Referer", ref)
		}
	}
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	s.busy.Store(time.Now().UnixNano())
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrNeedsWorker) {
			return nil, &Error{Kind: KindTransient, Err: ErrNeedsWorker}
		}
		if s.ctx.Err() != nil {
			return nil, s.ctx.Err()
		}
		if ue := new(url.Error); s.dash != nil && errors.As(err, &ue) {
			err = ue.Err // the reason without the whole address the manifest made
		}
		return nil, &Error{Kind: KindTransient, Err: err}
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		if s.dash != nil && resp.ContentLength >= 0 && resp.ContentLength <= 4<<10 {
			_, _ = io.Copy(io.Discard, resp.Body) // asked for again in a moment: on the same connection
		}
		resp.Body.Close()
		return nil, &Error{Kind: KindDead, Status: resp.StatusCode, Err: fmt.Errorf("%s: status %d", redact(u), resp.StatusCode)}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		resp.Body.Close()
		return nil, &Error{Kind: KindTransient, Status: resp.StatusCode, Err: fmt.Errorf("%s: status %d", redact(u), resp.StatusCode)}
	}
	return resp, nil
}

// redact is a URL without its query and user info, for error messages
// (provider credentials often sit there; the path stays, the status page
// shows only the error's kind and status).
func redact(u *url.URL) string { return path.Base(u.Path) }

// smallTimeout bounds a playlist or key request as a whole (a body that
// stops after its headers must not hang the stall rule).
func smallTimeout(target time.Duration) time.Duration { return max(target, hlsMinIdle) + 5*time.Second }

// reload is how long to wait after a changed playlist: the target duration
// (RFC 8216 6.3.4), but with a target far above the real segments no longer
// than the window lasts, else segments leave it unread.
func (m *hlsMedia) reload() time.Duration {
	if len(m.segs) < 2 {
		return m.target
	}
	var window time.Duration
	for _, seg := range m.segs {
		window += seg.dur
	}
	last := m.segs[len(m.segs)-1].dur
	return min(m.target, max(last, window-2*last))
}

// reloadNow is reload of the last playlist.
func (t *hlsTrack) reloadNow() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		return t.target
	}
	return t.last.reload()
}

func (t *hlsTrack) targetNow() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.target
}

// load fetches and parses a playlist.
func (s *hlsSession) load(u *url.URL, target time.Duration) ([]hlsVariant, *hlsMedia, error) {
	ctx, cancel := context.WithTimeout(s.ctx, smallTimeout(target))
	defer cancel()
	resp, err := s.get(ctx, u, "")
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylist+1))
	if err != nil {
		if s.ctx.Err() != nil {
			return nil, nil, s.ctx.Err()
		}
		return nil, nil, &Error{Kind: KindTransient, Err: err}
	}
	if len(body) > maxPlaylist {
		return nil, nil, &Error{Kind: KindDead, Err: errors.New("playlist larger than 4 MB")}
	}
	vs, m, err := parsePlaylist(body, resp.Request.URL)
	if err != nil {
		return nil, nil, &Error{Kind: KindTransient, Err: err}
	}
	return vs, m, nil
}

// open reads the first playlist, the chosen variant's and its audio
// rendition's (nil when the audio is in the variant's segments).
func (s *hlsSession) open(first *hlsFetched) (video, audio *hlsOpened, err error) {
	reload, err := url.Parse(s.spec.URL)
	if err != nil {
		return nil, nil, &Error{Kind: KindDead, Err: err}
	}
	if first != nil && s.toWorker(first.url) { // the TS reader was redirected to HTTPS
		return nil, nil, s.needWorker()
	}
	var vs []hlsVariant
	var m *hlsMedia
	if first != nil {
		vs, m, err = parsePlaylist(first.body, first.url)
		if err != nil {
			err = &Error{Kind: KindTransient, Err: err}
		}
	} else {
		vs, m, err = s.load(reload, 0)
	}
	if err != nil {
		return nil, nil, err
	}
	var rendition *hlsRendition
	if vs != nil {
		v := chooseVariant(vs, s.spec.HLSMaxBandwidth)
		s.variant = v
		reload, rendition = v.uri, v.audio
		var again []hlsVariant
		if again, m, err = s.load(reload, 0); err != nil {
			return nil, nil, err
		}
		if again != nil {
			return nil, nil, &Error{Kind: KindDead, Err: errors.New("the variant playlist is a master playlist")}
		}
	}
	if m.refuse != "" {
		return nil, nil, &Error{Kind: KindDead, Err: errors.New(m.refuse)}
	}
	video = &hlsOpened{media: m, url: reload}
	if rendition == nil || rendition.uri == nil {
		return video, nil, nil
	}
	again, am, err := s.load(rendition.uri, m.target)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Kind == KindDead && e.Err != nil {
			e.Err = fmt.Errorf("audio rendition: %w", e.Err)
		}
		return nil, nil, err
	}
	if again != nil {
		return nil, nil, &Error{Kind: KindDead, Err: errors.New("the audio rendition's playlist is a master playlist")}
	}
	if am.refuse != "" {
		return nil, nil, &Error{Kind: KindDead, Err: errors.New("audio rendition: " + am.refuse)}
	}
	return video, &hlsOpened{media: am, url: rendition.uri, lang: rendition.language}, nil
}

// start queues the first segments: hlsLiveSegments before the live edge,
// every one of an ended playlist; a retry continues after what was played
// (the session's resume key). It returns how much is queued (the audio
// track starts as far behind the edge).
func (t *hlsTrack) start(m *hlsMedia) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.target, t.ended, t.lastSeq, t.last = m.target, m.ended, m.seq-1, m
	from := 0
	if !m.ended {
		from = max(0, len(m.segs)-t.s.firstSegments(m))
	}
	d := t.s.dash
	var seq int64
	var resumed bool
	if d != nil {
		seq, resumed = d.after, d.after != 0
	} else {
		seq, resumed = t.s.r.resumeAt(t.s.resume, hlsResumeFor*m.target)
	}
	if resumed && len(m.segs) > 0 && seq >= m.segs[0].seq-1 && seq <= m.segs[len(m.segs)-1].seq {
		from = max(from, int(seq+1-m.segs[0].seq)) // a retry: after what was played already
	}
	held := resumed && d != nil && !m.ended && len(m.segs) > 0 && seq > m.segs[len(m.segs)-1].seq
	if held {
		from = len(m.segs) // DASH: all of the list was played before (its clock fell back): on when it has passed that point
	}
	t.queue = append(t.queue, m.segs[from:]...)
	if len(m.segs) > 0 {
		t.lastSeq = m.segs[len(m.segs)-1].seq
	}
	t.begun = t.lastSeq - int64(len(t.queue))
	if held {
		t.lastSeq = seq
	}
	var queued time.Duration
	for _, seg := range m.segs[from:] {
		queued += seg.dur
	}
	return queued
}

// startAt queues an audio rendition's first segments: from the segment
// that covers the point behind before its live edge, and one more before
// it (the merger drops the audio from before the video's start).
func (t *hlsTrack) startAt(m *hlsMedia, behind time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.target, t.ended, t.lastSeq, t.last = m.target, m.ended, m.seq-1, m
	from := len(m.segs)
	var d time.Duration
	for from > 0 && d < behind {
		from--
		d += m.segs[from].dur
	}
	from = max(0, from-1)
	if m.ended {
		from = 0
	}
	t.queue = append(t.queue, m.segs[from:]...)
	if len(m.segs) > 0 {
		t.lastSeq = m.segs[len(m.segs)-1].seq
	}
}

// audioLead is how far after the video's first queued segment the audio's
// starts, by the playlists: from their starts when both are ended or begin
// at the same media sequence number, else from their live edges. behind is
// how much video is queued.
func audioLead(video, audio *hlsMedia, behind time.Duration, queue []hlsSegment) time.Duration {
	length := func(segs []hlsSegment) (d time.Duration) {
		for _, s := range segs {
			d += s.dur
		}
		return d
	}
	lead := behind - length(queue)
	if video.ended && audio.ended || video.seq == audio.seq {
		lead += length(audio.segs) - length(video.segs)
	}
	return lead
}

// sameWindow tells whether a playlist whose media sequence went back is an
// older copy of the last one (a cache or a second server that lags): the
// segments both have are the same (URI and duration). Then it is not
// taken, once; otherwise, or twice in a row (a restarted packager that
// names and cuts its segments as before), the packager restarted.
func sameWindow(prev, m *hlsMedia) bool {
	overlap := false
	for _, seg := range m.segs {
		i := seg.seq - prev.seq
		if i < 0 || i >= int64(len(prev.segs)) {
			continue
		}
		p := prev.segs[i]
		if p.uri.String() != seg.uri.String() || p.dur != seg.dur {
			return false
		}
		overlap = true
	}
	return overlap
}

// add queues the segments of a reloaded playlist that are new and returns
// how many there were.
func (t *hlsTrack) add(m *hlsMedia) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.target = m.target
	if m.ended {
		t.ended = true
		t.signal() // whatever this list adds: the reader of the queue must learn that no more comes
	}
	if len(m.segs) == 0 {
		return 0
	}
	first, last := m.segs[0].seq, m.segs[len(m.segs)-1].seq
	// DASH: the packager began again (dashNumbers)
	again := t.s.dash != nil && last < t.lastSeq-dashAgain/2
	if m.ended && t.s.dash != nil {
		if again {
			return 0 // the recording of another presentation
		}
		// a presentation that ended: what the clock had counted beyond its
		// real end was never written
		for len(t.queue) > 0 && t.queue[len(t.queue)-1].seq > last {
			t.queue = t.queue[:len(t.queue)-1]
		}
		t.lastSeq = min(t.lastSeq, last)
	}
	prev := t.last
	// went back: it starts before the last one, or ends before it
	back := prev != nil && len(prev.segs) > 0 && (first < prev.seq || last < prev.segs[len(prev.segs)-1].seq)
	if t.s.dash != nil {
		// numbers go with what names the segments (dashNumbers): a list that
		// ends before the last one is an older copy, or its clock was put
		// back, and nothing of it is played again
		if back && !again && last <= prev.segs[len(prev.segs)-1].seq {
			return 0
		}
		back = false
	}
	if back && sameWindow(prev, m) && last > prev.segs[len(prev.segs)-1].seq {
		back = false // a longer window that also moved on (another edge with more DVR): new segments only
	} else if back && !t.older && sameWindow(prev, m) {
		t.older = true
		return 0 // an older copy of the playlist: nothing new
	}
	t.last, t.older = m, false
	if back || again || t.s.dash == nil && last < t.lastSeq-int64(len(m.segs))-hlsLiveSegments {
		// the media sequence went back: a restarted packager. Start again
		// before its live edge, as a joint.
		from := max(0, len(m.segs)-hlsLiveSegments)
		t.queue = append(t.queue[:0], m.segs[from:]...)
		t.queue[0].disc = true
		t.lastSeq, t.gap = last, false
		t.signal()
		return len(m.segs) - from
	}
	// queued segments that left the playlist are skipped (the server may
	// have deleted them): the next one is a joint
	drop := 0
	for drop < len(t.queue) && t.queue[drop].seq < first {
		drop++
	}
	if drop > 0 {
		t.queue = t.queue[drop:]
		if len(t.queue) > 0 {
			t.queue[0].disc = true
		} else {
			t.gap = true
		}
	}
	segs := m.segs
	if first > t.lastSeq+1 && len(segs) > hlsLiveSegments {
		// the whole window is past what was seen (a long reload gap, a
		// packager that jumped ahead): start before its live edge again
		segs = segs[len(segs)-hlsLiveSegments:]
	}
	added := 0
	for _, seg := range segs {
		if seg.seq <= t.lastSeq {
			continue
		}
		if seg.seq != t.lastSeq+1 || t.gap { // segments were missed
			seg.disc, t.gap = true, false
		}
		t.queue = append(t.queue, seg)
		t.lastSeq = seg.seq
		added++
	}
	if added > 0 || m.ended {
		t.signal()
	}
	return added
}

func (t *hlsTrack) signal() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// addr is where the track's playlist is reloaded now, and how often the
// track got new addresses so far.
func (t *hlsTrack) addr() (*url.URL, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.url, t.renewed
}

// ranOut tells whether a request was refused the way an address that ran
// out is.
func ranOut(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	}
	return false
}

// renew asks the source's address again for the track's playlist, whose
// addresses ran out (seen: how often the track had new ones when the
// refused request was made), and returns the playlist it got; false: it may
// not ask now, or got none. The master playlist (or whatever the source's
// address answers with) is read again like at the start, with the session's
// client: its redirects, cookies, proxy and worker rule.
func (t *hlsTrack) renew(seen int) (*hlsMedia, bool) {
	s := t.s
	s.renewMu.Lock()
	defer s.renewMu.Unlock()
	t.mu.Lock()
	renewed, fresh, target := t.renewed, t.fresh, t.target
	t.mu.Unlock()
	if renewed != seen {
		return fresh, true // the track's other half asked meanwhile
	}
	if !t.renewAt.IsZero() && time.Since(t.renewAt) < max(hlsRenewGap, 3*target) {
		return nil, false // it asked a moment ago and is refused again: the source means it
	}
	t.renewAt = time.Now()
	u, m, ok := t.asked(target)
	if !ok {
		return nil, false
	}
	t.mu.Lock()
	t.url, t.fresh = u, m
	t.renewed++
	if len(m.segs) > 0 && m.segs[len(m.segs)-1].seq >= t.lastSeq { // the numbering goes on: the queued segments by their new addresses
		for i, q := range t.queue {
			if n, ok := m.find(q.seq); ok {
				n.disc = q.disc
				t.queue[i] = n
			}
		}
	}
	t.mu.Unlock()
	return m, true
}

// asked is renew's request: the track's playlist from the source's address,
// and where it is reloaded from now on.
func (t *hlsTrack) asked(target time.Duration) (*url.URL, *hlsMedia, bool) {
	s := t.s
	if s.dash != nil {
		u, _ := t.addr()
		m, err := s.dash.media(t.audio, true)
		return u, m, err == nil && m.refuse == ""
	}
	u, err := url.Parse(s.spec.URL)
	if err != nil {
		return nil, nil, false
	}
	vs, m, err := s.load(u, target)
	if err == nil && vs != nil {
		v := s.sameVariant(vs)
		s.variant = v
		u = v.uri
		if t.audio {
			if v.audio == nil || v.audio.uri == nil {
				return nil, nil, false
			}
			u = v.audio.uri
		}
		if vs, m, err = s.load(u, target); err == nil && vs != nil {
			return nil, nil, false
		}
	} else if err == nil && t.audio {
		return nil, nil, false // no master playlist: nothing names the rendition
	}
	return u, m, err == nil && m.refuse == ""
}

// sameVariant finds the variant that plays in a master playlist that was
// read again: the one at the same place apart from the query (where a token
// sits), else the one with the same bandwidth; only when it is gone the
// choice is made anew. A picture of another size in the middle of a session
// is a joint that nobody asked for.
func (s *hlsSession) sameVariant(vs []hlsVariant) hlsVariant {
	was := s.variant
	if was.uri != nil {
		for _, v := range vs {
			if v.uri != nil && v.uri.Host == was.uri.Host && v.uri.Path == was.uri.Path && v.bandwidth == was.bandwidth {
				return v
			}
		}
		for _, v := range vs {
			if v.bandwidth == was.bandwidth {
				return v
			}
		}
	}
	return chooseVariant(vs, s.spec.HLSMaxBandwidth)
}

// sameAddresses tells whether two segments are read from the same places.
func (seg hlsSegment) sameAddresses(o hlsSegment) bool {
	addr := func(u *url.URL) string {
		if u == nil {
			return ""
		}
		return u.String()
	}
	key := func(k *hlsKey) *url.URL {
		if k == nil {
			return nil
		}
		return k.uri
	}
	if addr(seg.uri) != addr(o.uri) || addr(key(seg.key)) != addr(key(o.key)) || (seg.init == nil) != (o.init == nil) {
		return false
	}
	return seg.init == nil || addr(seg.init.uri) == addr(o.init.uri) && addr(key(seg.init.key)) == addr(key(o.init.key))
}

// find returns the segment with a media sequence number.
func (m *hlsMedia) find(seq int64) (hlsSegment, bool) {
	if len(m.segs) == 0 || seq < m.segs[0].seq || seq > m.segs[len(m.segs)-1].seq {
		return hlsSegment{}, false
	}
	return m.segs[seq-m.segs[0].seq], true
}

// refresh reloads the media playlist and applies the stall rule.
func (t *hlsTrack) refresh(m *hlsMedia) {
	s := t.s
	if m.ended {
		return
	}
	wait := m.reload()
	changed := time.Now()
	unchanged := 0
	var lastErr *Error
	for {
		tm := time.NewTimer(min(max(wait, 100*time.Millisecond), hlsMaxReload))
		select {
		case <-s.ctx.Done():
			tm.Stop()
			return
		case <-s.leave:
			tm.Stop()
			return
		case <-tm.C:
		}
		u, seen := t.addr()
		vs, m, err := t.reloaded(u)
		if s.leaving() {
			return
		}
		if err != nil && s.ctx.Err() == nil && KindOf(err) == KindDead && ranOut(err) {
			// the session would end here: its addresses may have run out
			if again, ok := t.renew(seen); ok {
				vs, m, err = nil, again, nil
			}
		}
		switch {
		case err != nil:
			if s.ctx.Err() != nil {
				return
			}
			var e *Error
			if !errors.As(err, &e) {
				e = &Error{Kind: KindTransient, Err: err}
			}
			if e.Kind == KindDead {
				s.fail(e)
				return
			}
			lastErr = e
		case vs != nil:
			s.fail(&Error{Kind: KindDead, Err: errors.New(t.what() + " became a master playlist")})
			return
		case m.refuse != "":
			s.fail(&Error{Kind: KindDead, Err: errors.New(m.refuse)})
			return
		}
		added := 0
		if err == nil {
			lastErr = nil
			added = t.add(m)
			if m.ended {
				return
			}
		}
		target := t.targetNow()
		if added > 0 {
			unchanged, wait, changed = 0, m.reload(), time.Now()
			continue
		}
		if err == nil && m.clock { // (it says nothing about the source)
			wait = t.reloadNow()
			continue
		}
		unchanged++
		poll := t.reloadNow()
		if unchanged >= 2 && (poll == target || time.Since(changed) >= target*3/2) {
			if lastErr != nil {
				// refused twice. Not after the first time: a reload that
				// fails once goes on by itself, and a provider with one
				// connection may take a request more amiss than a late one
				if ranOut(lastErr) {
					if again, ok := t.renew(seen); ok {
						lastErr = nil
						if t.add(again) > 0 {
							unchanged, wait, changed = 0, again.reload(), time.Now()
						}
						if again.ended {
							return
						}
						continue
					}
				}
				s.fail(lastErr)
			} else {
				s.fail(&Error{Kind: KindStall, Err: errors.New(t.what() + " did not advance in two reloads")})
			}
			return
		}
		wait = poll
		if s.stall() < hlsHotStall {
			wait = poll / 2
		}
	}
}

// reloaded reads the track's playlist again: from u, or for a DASH source
// from its manifest.
func (t *hlsTrack) reloaded(u *url.URL) ([]hlsVariant, *hlsMedia, error) {
	if t.s.dash != nil {
		m, err := t.s.dash.media(t.audio, false)
		return nil, m, err
	}
	return t.s.load(u, t.targetNow())
}

// next waits for the next segment; false: no more (an ended playlist that
// was read through, or the session ends or leaves this process).
func (t *hlsTrack) next() (hlsSegment, bool) {
	for {
		t.mu.Lock()
		if t.halted {
			t.mu.Unlock()
			return hlsSegment{}, false
		}
		if len(t.queue) > 0 {
			seg := t.queue[0]
			t.queue = t.queue[1:]
			t.begun = seg.seq
			t.mu.Unlock()
			return seg, true
		}
		ended := t.ended
		t.mu.Unlock()
		if ended {
			return hlsSegment{}, false
		}
		select {
		case <-t.s.ctx.Done():
			return hlsSegment{}, false
		case <-t.wake:
		}
	}
}

// hlsChunk is what produce hands to deliver (through the merger with an
// audio rendition): a batch, a joint, or the start of segment seq (its
// batches follow; the video track only).
type hlsChunk struct {
	b     []byte
	joint bool
	start bool
	seq   int64
	name  dashID // of the segment that starts (DASH)
}

// produce downloads the queued segments into out (packet-aligned batches;
// an empty one is a joint) and closes it. It returns why the source ended by
// itself; failures end the session at once (fail).
func (t *hlsTrack) produce(out chan<- hlsChunk) error {
	s := t.s
	defer close(out)
	sent := s.begin != nil
	if sent { // one segment at a time, also across two processes
		select {
		case <-s.begin:
		case <-s.ctx.Done():
			return nil
		}
	}
	for {
		seg, ok := t.next()
		if !ok {
			if s.ctx.Err() != nil || s.leaving() {
				return nil
			}
			if s.dash != nil {
				return s.dash.ended()
			}
			return &Error{Kind: KindTransient, Err: errors.New("the playlist ended (EXT-X-ENDLIST)")}
		}
		if seg.disc {
			t.initID, t.initData = "", nil // a restarted packager may write another one there
			if t.remux != nil {
				t.remux.reset()
			}
		}
		if seg.disc && sent {
			if !s.send(out, hlsChunk{joint: true}) {
				return nil
			}
			t.joints++
			t.wantStart = t.starts != nil && !t.audio
		}
		begins := hlsChunk{start: true, seq: seg.seq, name: seg.name}
		switch {
		case t.audio:
		case s.dash != nil: // with its first packets: one that is not there has not played (batch)
			t.begins = begins
		case !s.send(out, begins):
			return nil
		}
		_, seen := t.addr()
		started, err := t.segment(seg, out)
		absent := s.dash != nil && notThere(err) // (a DASH segment that is not there was waited for already)
		if err != nil && !started && s.ctx.Err() == nil && KindOf(err) == KindTransient && !errors.Is(err, ErrNeedsWorker) && !absent {
			started, err = t.segment(seg, out) // once more, at once
		}
		if err != nil && !started && s.ctx.Err() == nil && ranOut(err) {
			// refused twice: its address ran out. With the source's new
			// addresses the same segment is read, so nothing is missing
			if m, ok := t.renew(seen); ok {
				again, ok := m.find(seg.seq)
				switch {
				case !ok: // the new playlist no longer has it: the next one is a joint
					t.skipped()
					continue
				case !again.sameAddresses(seg): // (the same ones were refused just now)
					started, err = t.segment(again, out)
				}
			}
		}
		if absent && err != nil && !started && notThere(err) && s.ctx.Err() == nil {
			t.missed++
			if (t.missed >= dashMisses || !sent && !t.audio) && s.dash.seek() {
				s.fail(&Error{Kind: KindStall, Err: errors.New("the DASH stream's segments are not there when its manifest's clock says: starting again")})
				return nil
			}
			if t.missed < dashMisses { // left out: the next one is a joint
				t.skipped()
				continue
			}
		}
		if err != nil {
			if s.ctx.Err() != nil {
				return nil
			}
			what := "segment"
			if t.audio {
				what = "audio segment"
			}
			e := &Error{Kind: KindStall, Err: fmt.Errorf("%s %d could not be downloaded: %w", what, seg.seq, err)}
			var se *Error
			if errors.As(err, &se) {
				e.Status = se.Status
				if se.Kind == KindDead { // a refused format, a missing key
					e.Kind, e.Err = KindDead, fmt.Errorf("%s %d: %w", what, seg.seq, err)
				}
			}
			s.fail(e)
			return nil
		}
		sent = sent || started
		t.missed = 0
	}
}

// notThere: answered 404 or 410.
func notThere(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Status == http.StatusGone)
}

// skipped notes that a segment was left out: the next one is a joint.
func (t *hlsTrack) skipped() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.queue) > 0 {
		t.queue[0].disc = true
	} else {
		t.gap = true
	}
}

func (s *hlsSession) send(out chan<- hlsChunk, c hlsChunk) bool {
	select {
	case out <- c:
		return true
	case <-s.ctx.Done():
		if c.b != nil {
			PutBatch(c.b)
		}
		return false
	}
}

// key returns the AES-128 key of a segment (cached per key URI).
func (s *hlsSession) key(k *hlsKey, target time.Duration) ([]byte, error) {
	ks := k.uri.String()
	s.keysMu.Lock()
	b, ok := s.keys[ks]
	s.keysMu.Unlock()
	if ok {
		return b, nil
	}
	ctx, cancel := context.WithTimeout(s.ctx, smallTimeout(target))
	defer cancel()
	resp, err := s.get(ctx, k.uri, "")
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Kind == KindDead {
			e.Err = fmt.Errorf("key %w", e.Err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	b, err = io.ReadAll(io.LimitReader(resp.Body, 17))
	if err != nil {
		return nil, &Error{Kind: KindTransient, Err: err}
	}
	if len(b) != 16 {
		return nil, &Error{Kind: KindDead, Err: fmt.Errorf("the AES-128 key is %d bytes, not 16", len(b))}
	}
	s.keysMu.Lock()
	if len(s.keys) > 64 {
		clear(s.keys)
	}
	s.keys[ks] = b
	s.keysMu.Unlock()
	return b, nil
}

// hlsBody is the body of a segment or initialization section, decrypted.
type hlsBody struct {
	*bufio.Reader
	timedOut chan struct{} // closed: the network was silent too long
	idle     time.Duration
	close    func()
}

// failed turns a read error into the reason the body could not be read.
func (b *hlsBody) failed(err error) error {
	select {
	case <-b.timedOut:
		return &Error{Kind: KindTransient, Err: fmt.Errorf("no data for %v", b.idle)}
	default:
		return err
	}
}

// fetch requests a resource or a byte range of it (size -1: all of it).
func (t *hlsTrack) fetch(u *url.URL, off, size int64, key *hlsKey, seq int64) (*hlsBody, error) {
	s := t.s
	if s.dash != nil && s.dash.going.Load() {
		return t.dashFetch(u, off, size)
	}
	target := t.targetNow()
	var block cipher.Block
	if key != nil {
		k, err := s.key(key, target)
		if err != nil {
			return nil, err
		}
		block, _ = aes.NewCipher(k)
	}
	rng := ""
	if size >= 0 {
		rng = fmt.Sprintf("bytes=%d-%d", off, off+size-1)
	}
	resp, err := s.get(s.ctx, u, rng)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Kind == KindDead { // a missing segment is a stall, not a dead source
			e.Kind = KindTransient
		}
		return nil, err
	}
	idle := max(target, hlsMinIdle)
	hb := &hlsBody{timedOut: make(chan struct{}), idle: idle}
	var once sync.Once
	watch := time.AfterFunc(idle, func() { once.Do(func() { close(hb.timedOut) }); resp.Body.Close() })
	hb.close = func() { watch.Stop(); resp.Body.Close() }
	var body io.Reader = &idleReader{r: resp.Body, t: watch, idle: idle, busy: &s.busy}
	if size >= 0 {
		if resp.StatusCode != http.StatusPartialContent && off > 0 {
			if _, err := io.CopyN(io.Discard, body, off); err != nil {
				hb.close()
				return nil, &Error{Kind: KindTransient, Err: err}
			}
		}
		body = io.LimitReader(body, size)
	}
	if block != nil {
		iv := key.iv
		if iv == nil {
			iv = make([]byte, 16)
			binary.BigEndian.PutUint64(iv[8:], uint64(seq))
		}
		body = &cbcReader{r: body, mode: cipher.NewCBCDecrypter(block, iv)}
	}
	hb.Reader = bufio.NewReaderSize(body, 32*1024)
	return hb, nil
}

// initSection returns the bytes of a segment's EXT-X-MAP (kept until
// another one comes, or a joint).
func (t *hlsTrack) initSection(seg hlsSegment) ([]byte, error) {
	id := seg.init.id()
	if t.initID == id {
		return t.initData, nil
	}
	read := func(key *hlsKey) ([]byte, error) {
		b, err := t.fetch(seg.init.uri, seg.init.off, seg.init.size, key, seg.seq)
		if err != nil {
			return nil, err
		}
		defer b.close()
		data, err := io.ReadAll(io.LimitReader(b, remuxMaxMoov+1))
		if err != nil {
			return nil, segErr(b.failed(err))
		}
		if len(data) > remuxMaxMoov {
			return nil, &Error{Kind: KindTransient, Err: errors.New("an EXT-X-MAP section over 4 MB")}
		}
		return data, nil
	}
	data, err := read(nil)
	if err != nil {
		return nil, err
	}
	// the key in force at the tag covers the section too (RFC 8216 4.3.2.5),
	// but packagers leave it in the clear: only what is neither MP4 nor
	// MPEG-TS is decrypted
	clearTS := len(data) >= ts.PacketSize && data[0] == ts.SyncByte && (len(data) == ts.PacketSize || data[ts.PacketSize] == ts.SyncByte)
	if seg.init.key != nil && !clearTS && sniffSegment(data, false) != segMP4 {
		if data, err = read(seg.init.key); err != nil {
			return nil, err
		}
	}
	t.initID, t.initData = id, data
	return data, nil
}

// segment downloads one segment into out; started: packets of it were sent.
func (t *hlsTrack) segment(seg hlsSegment, out chan<- hlsChunk) (started bool, err error) {
	s := t.s
	var initData []byte
	if seg.init != nil {
		if initData, err = t.initSection(seg); err != nil {
			return false, err
		}
	}
	body, err := t.fetch(seg.uri, seg.off, seg.size, seg.key, seg.seq)
	if err != nil {
		return false, err
	}
	defer body.close()
	head, _ := body.Peek(16) // (an error comes again with the next read)
	if format := sniffSegment(head, seg.init != nil && sniffSegment(initData, false) == segMP4); format != segTS {
		s.remuxed.Store(true)
		m := t.remuxer(out)
		if format == segMP4 && seg.init != nil && m.initKey != seg.init.id() {
			err = m.setInit(seg.init.id(), initData)
		}
		if err == nil {
			m.shift = seg.shift
			err = m.segment(format, body.Reader, max(seg.off, 0))
			started = m.sent
		}
		if err != nil {
			if s.ctx.Err() != nil {
				return started, s.ctx.Err()
			}
			err = segErr(body.failed(err))
			var e *Error
			if t.audio && errors.As(err, &e) && e.Kind == KindDead {
				e.Err = fmt.Errorf("audio rendition: %w", e.Err)
			}
		}
		return started, err
	}

	r := io.Reader(body)
	if len(initData) > 0 && initData[0] == ts.SyncByte { // MPEG-TS with its PAT and PMT in EXT-X-MAP
		r = io.MultiReader(bytes.NewReader(initData), body)
	}
	buf := make([]byte, 64*1024)
	have := 0
	al := t.aligner()
	send := func(data []byte) bool {
		al.tell()
		for len(data) > 0 {
			k := min(len(data)/ts.PacketSize, s.batchN)
			if !t.batch(out, append(GetBatch(s.batchN), data[:k*ts.PacketSize]...)) {
				return false
			}
			started = true
			data = data[k*ts.PacketSize:]
		}
		return true
	}
	for {
		n, rerr := r.Read(buf[have:])
		have += n
		data, used := al.Align(buf[:have])
		if !send(data) {
			return started, s.ctx.Err()
		}
		have = copy(buf, buf[used:have])
		if rerr == io.EOF && !send(al.End(buf[:have])) {
			return started, s.ctx.Err()
		}
		if rerr != nil {
			if rerr == io.EOF {
				select {
				case <-body.timedOut:
				default:
					if !started {
						return false, &Error{Kind: KindTransient, Err: errors.New("the segment has no MPEG-TS packets")}
					}
					return started, nil
				}
			}
			if s.ctx.Err() != nil {
				return started, s.ctx.Err()
			}
			return started, segErr(body.failed(rerr))
		}
	}
}

// aligner is the track's aligner, ready for a new segment: every segment is
// found and counted on its own (packagers that start the continuity counters
// again with each segment lose nothing; a segment that is missing is a joint).
func (t *hlsTrack) aligner() *counting {
	if t.al == nil {
		t.al = newCounting(t.s.ctx)
	}
	t.al.Reset()
	return t.al
}

// remuxer is the track's converter for segments that are not MPEG-TS.
func (t *hlsTrack) remuxer(out chan<- hlsChunk) *hlsRemux {
	if t.remux == nil {
		t.remux = newHLSRemux(t.s.ctx, t.s.batchN, func(b []byte) bool { return t.batch(out, b) })
		if t.audio {
			t.remux.guess = t.guessStart
		}
	}
	return t.remux
}

// batch hands packets on. The video track of a session with an audio
// rendition notes when its first picture is shown (videoStarts).
func (t *hlsTrack) batch(out chan<- hlsChunk, b []byte) bool {
	if t.starts != nil && t.wantStart {
		for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
			p := b[i : i+ts.PacketSize]
			if !ts.PUSI(p) {
				continue
			}
			pts, _, ok := ts.PESTimes(p)
			if pay := ts.Payload(p); ok && pay[3]&0xF0 == 0xE0 {
				t.starts.add(pts)
				t.wantStart = false
				break
			}
		}
	}
	if t.begins.start {
		if !t.s.send(out, t.begins) {
			PutBatch(b)
			return false
		}
		t.begins = hlsChunk{}
	}
	return t.s.send(out, hlsChunk{b: b})
}

// videoStarts is when the video track's first picture is shown, at the
// start of the session and after each of its joints: where packed audio
// without a timestamp is put.
type videoStarts struct {
	mu  sync.Mutex
	pts []int64
	ch  chan struct{} // closed and replaced with every start
}

func (v *videoStarts) add(pts int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.pts = append(v.pts, pts)
	close(v.ch)
	v.ch = make(chan struct{})
}

// wait returns the n-th start, waiting for it at most d.
func (v *videoStarts) wait(ctx context.Context, n int, d time.Duration) (int64, bool) {
	tm := time.NewTimer(d)
	defer tm.Stop()
	for {
		v.mu.Lock()
		if n < len(v.pts) {
			defer v.mu.Unlock()
			return v.pts[n], true
		}
		ch := v.ch
		v.mu.Unlock()
		select {
		case <-ch:
		case <-tm.C:
			return 0, false
		case <-ctx.Done():
			return 0, false
		}
	}
}

// guessStart is the time of an audio rendition's first frame when its
// packed segments have no timestamp (RFC 8216 demands one): the video's
// first picture, moved by how far the playlists put the two first segments
// apart. It is as good as the playlists' alignment.
func (t *hlsTrack) guessStart() (int64, bool) {
	at, ok := t.starts.wait(t.s.ctx, t.joints, smallTimeout(t.targetNow()))
	if t.joints == 0 {
		at += int64(t.lead / time.Millisecond * 90)
	}
	return at, ok
}

// idleReader re-arms the watchdog t (which closes the body) around every
// read, so only a silent network fails, not a paced consumer.
type idleReader struct {
	r    io.Reader
	t    *time.Timer
	idle time.Duration
	busy *atomic.Int64 // hlsSession.busy
}

func (r *idleReader) Read(p []byte) (int, error) {
	r.t.Reset(r.idle)
	n, err := r.r.Read(p)
	r.t.Stop()
	r.busy.Store(time.Now().UnixNano())
	return n, err
}

// cbcReader decrypts AES-128-CBC with PKCS#7 padding as the data comes in;
// the last block is held until the end, where the padding is removed.
type cbcReader struct {
	r    io.Reader
	mode cipher.BlockMode
	in   []byte // undecrypted bytes
	out  []byte // decrypted, not returned yet
	held []byte // the last decrypted block (may carry padding)
	eof  bool
}

func (c *cbcReader) Read(p []byte) (int, error) {
	for len(c.out) == 0 {
		if c.eof {
			return 0, io.EOF
		}
		buf := make([]byte, 32*1024)
		n, err := c.r.Read(buf)
		c.in = append(c.in, buf[:n]...)
		if whole := len(c.in) / aes.BlockSize * aes.BlockSize; whole > 0 {
			dec := make([]byte, whole)
			c.mode.CryptBlocks(dec, c.in[:whole])
			c.in = c.in[whole:]
			c.out = append(c.out, c.held...)
			c.out = append(c.out, dec[:whole-aes.BlockSize]...)
			c.held = append(c.held[:0], dec[whole-aes.BlockSize:]...)
		}
		if err == io.EOF {
			if len(c.in) != 0 || len(c.held) != aes.BlockSize {
				return 0, &Error{Kind: KindTransient, Err: errors.New("encrypted segment is not a whole number of AES blocks")}
			}
			pad := int(c.held[aes.BlockSize-1])
			if pad < 1 || pad > aes.BlockSize {
				return 0, &Error{Kind: KindTransient, Err: errors.New("bad AES-128 padding (wrong key?)")}
			}
			c.out = append(c.out, c.held[:aes.BlockSize-pad]...)
			c.held, c.eof = nil, true
		} else if err != nil {
			return 0, err
		}
	}
	n := copy(p, c.out)
	c.out = c.out[n:]
	return n, nil
}

// hlsPlay is where the output of a session stands.
type hlsPlay struct {
	p hlsPacer
	// fMP4 timelines often start at 0, which puts the first PCR and DTS just
	// before the 33-bit wrap: then the whole session goes out 10 s later
	shift   int64
	decided bool
}

// move puts a batch at its place in the session's time.
func (y *hlsPlay) move(b []byte, remuxed bool) {
	if y.decided && y.shift == 0 {
		return
	}
	for i := 0; i < len(b); i += ts.PacketSize {
		pkt := b[i : i+ts.PacketSize]
		if !y.decided {
			pcr, ok := ts.PCR(pkt)
			if !ok {
				continue
			}
			y.decided = true
			if remuxed && pcr > ts.TimeMask-rtspPTSBase {
				y.shift = rtspPTSBase
			}
		}
		if y.shift != 0 {
			ts.ShiftPCR(pkt, y.shift)
			if ts.PUSI(pkt) {
				ts.ShiftPES(pkt, y.shift)
			}
		}
	}
}

// deliver hands the batches to sink in real time by their PCR, until in is
// closed or the session ends or leaves this process: then it returns what is
// left of the batch it was at.
func (s *hlsSession) deliver(in <-chan hlsChunk, sink func([]byte), y *hlsPlay) (left []byte) {
	t := time.NewTimer(time.Hour)
	t.Stop()
	defer t.Stop()
	for {
		var c hlsChunk
		var ok bool
		select {
		case c, ok = <-in:
		case <-s.ctx.Done():
			return nil
		case <-s.leave:
			return nil
		}
		if !ok {
			return nil
		}
		s.busy.Store(time.Now().UnixNano())
		switch {
		case c.start: // segment c.seq starts playing: a retry continues after it
			if s.dash != nil {
				s.dash.played(c.name)
			} else {
				s.r.setResume(s.resume, c.seq)
			}
			continue
		case c.joint:
			*y = hlsPlay{}
			sink(GetBatch(1))
			continue
		}
		b := c.b
		y.move(b, s.remuxed.Load())
		from := 0
		for i := 0; i < len(b); i += ts.PacketSize {
			pcr, ok := ts.PCR(b[i : i+ts.PacketSize])
			if !ok {
				continue
			}
			w := y.p.wait(ts.PID(b[i:i+ts.PacketSize]), pcr, time.Now())
			if w < 2*time.Millisecond {
				continue
			}
			if i > from {
				sink(append(GetBatch(s.batchN), b[from:i]...))
				from = i
			}
			t.Reset(w)
			select {
			case <-t.C:
			case <-s.leave:
				return b[:copy(b, b[from:])]
			case <-s.ctx.Done():
				PutBatch(b)
				return nil
			}
			s.busy.Store(time.Now().UnixNano())
		}
		if from == 0 {
			sink(b)
		} else {
			sink(append(GetBatch(s.batchN), b[from:]...))
			PutBatch(b)
		}
	}
}

// hlsPacer times packets by the PCR of one PID against the wall clock.
type hlsPacer struct {
	ok   bool
	pid  uint16
	base int64 // the PCR at wall
	wall time.Time
	last int64
}

// wait returns how long to hold a packet with this PCR. A PCR that jumps
// (more than 5 s ahead or half a second back) and a stream that fell more
// than a second behind start the timing again from this packet.
func (p *hlsPacer) wait(pid uint16, pcr int64, now time.Time) time.Duration {
	if !p.ok {
		*p = hlsPacer{ok: true, pid: pid, base: pcr, wall: now, last: pcr}
		return 0
	}
	if pid != p.pid {
		return 0
	}
	if d := ts.Diff(pcr, p.last); d > 5*ts.ClockHz || d < -ts.ClockHz/2 {
		p.base, p.wall, p.last = pcr, now, pcr
		return 0
	}
	p.last = pcr
	due := p.wall.Add(time.Duration(ts.Diff(pcr, p.base)) * time.Second / ts.ClockHz)
	if ts.Diff(pcr, p.base) > 600*ts.ClockHz { // move the base along: Diff wraps after 13 h
		p.base, p.wall = pcr, due
	}
	w := due.Sub(now) - hlsLead
	if w < -time.Second {
		p.base, p.wall = pcr, now
		return 0
	}
	return max(w, 0)
}
