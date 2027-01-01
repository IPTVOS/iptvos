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
//   - fMP4/CMAF segments, SAMPLE-AES and packed audio are refused (dead)
//     with the reason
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
//   - User-Agent, cookie and headers of the source go with every request
//     (playlists, keys, segments); cookies the server sets are kept for the
//     session; redirects are followed and relative URIs resolve against
//     the address that answered

import (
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
}

type hlsSession struct {
	r      *Reader
	spec   Spec
	client *http.Client
	ctx    context.Context
	end    context.CancelCauseFunc // ends the session at once with an *Error
	stall  func() time.Duration
	batchN int
	resume string // the key of Reader.hlsLast

	keysMu sync.Mutex
	keys   map[string][]byte // AES-128 keys by URI (both tracks)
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

// hlsTrack is one media playlist of a session: the video variant (or the
// only playlist), or an alternate audio rendition.
type hlsTrack struct {
	s     *hlsSession
	audio bool
	url   *url.URL // reloads go here

	mu      sync.Mutex
	queue   []hlsSegment
	lastSeq int64
	last    *hlsMedia     // the last playlist taken (a media sequence that went back is checked against it)
	older   bool          // the last reload was an older copy of it (sameWindow)
	gap     bool          // segments were skipped: the next one queued is a joint
	ended   bool          // EXT-X-ENDLIST: nothing more will come
	target  time.Duration // of the newest playlist
	wake    chan struct{}
}

func (s *hlsSession) track(u *url.URL, audio bool) *hlsTrack {
	return &hlsTrack{s: s, url: u, audio: audio, wake: make(chan struct{}, 1)}
}

// what names the track in errors.
func (t *hlsTrack) what() string {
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
// already fetched it.
func (r *Reader) runHLS(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte), batchN int, first *hlsFetched) error {
	jar, _ := cookiejar.New(nil)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	s := &hlsSession{r: r, spec: spec, ctx: ctx, end: cancel, stall: stall, batchN: batchN, keys: map[string][]byte{}}
	tr, err := r.hlsTransport(spec)
	if err != nil {
		return &Error{Kind: KindDead, Err: err}
	}
	if spec.Proxy != "" {
		defer tr.(*http.Transport).CloseIdleConnections() // a transport of this session
	}
	s.client = &http.Client{Transport: tr, Jar: jar, CheckRedirect: s.checkRedirect}
	video, audio, err := s.open(first)
	if err != nil {
		return s.result(err)
	}
	s.resume = spec.URL + "\n" + video.url.String()
	v := s.track(video.url, false)
	behind := v.start(video.media)
	var a *hlsTrack
	if audio != nil {
		a = s.track(audio.url, true)
		a.startAt(audio.media, behind)
	}
	depth := max(4, hlsQueueBytes/(batchN*ts.PacketSize))
	vch := make(chan hlsChunk, depth)
	chans := []chan hlsChunk{vch}
	var wg sync.WaitGroup
	var soft error // the session ended by itself (an ended playlist): after the output drained
	wg.Add(2)
	go func() { defer wg.Done(); v.refresh(video.media) }()
	go func() { defer wg.Done(); soft = v.produce(vch) }()
	out := vch
	if a != nil {
		ach, mch := make(chan hlsChunk, depth), make(chan hlsChunk, 4)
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
	s.deliver(out, sink)
	cancel(nil)
	wg.Wait()
	for _, ch := range chans {
		for c := range ch {
			if c.b != nil {
				PutBatch(c.b)
			}
		}
	}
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
	return nil
}

// get requests u with the source's headers; rng is a Range header or "".
// A 404 or 410 is dead, another status transient.
func (s *hlsSession) get(ctx context.Context, u *url.URL, rng string) (*http.Response, error) {
	if s.toWorker(u) {
		return nil, s.needWorker()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, &Error{Kind: KindDead, Err: err}
	}
	setHeaders(req, s.spec)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrNeedsWorker) {
			return nil, &Error{Kind: KindTransient, Err: ErrNeedsWorker}
		}
		if s.ctx.Err() != nil {
			return nil, s.ctx.Err()
		}
		return nil, &Error{Kind: KindTransient, Err: err}
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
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
		from = max(0, len(m.segs)-t.s.liveSegments())
	}
	if seq, ok := t.s.r.resumeAt(t.s.resume, hlsResumeFor*m.target); ok && len(m.segs) > 0 && seq >= m.segs[0].seq-1 && seq <= m.segs[len(m.segs)-1].seq {
		from = max(from, int(seq+1-m.segs[0].seq)) // a retry: after what was played already
	}
	t.queue = append(t.queue, m.segs[from:]...)
	if len(m.segs) > 0 {
		t.lastSeq = m.segs[len(m.segs)-1].seq
	}
	var d time.Duration
	for _, seg := range m.segs[from:] {
		d += seg.dur
	}
	return d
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
	}
	if len(m.segs) == 0 {
		return 0
	}
	first, last := m.segs[0].seq, m.segs[len(m.segs)-1].seq
	prev := t.last
	// went back: it starts before the last one, or ends before it
	back := prev != nil && len(prev.segs) > 0 && (first < prev.seq || last < prev.segs[len(prev.segs)-1].seq)
	if back && sameWindow(prev, m) && last > prev.segs[len(prev.segs)-1].seq {
		back = false // a longer window that also moved on (another edge with more DVR): new segments only
	} else if back && !t.older && sameWindow(prev, m) {
		t.older = true
		return 0 // an older copy of the playlist: nothing new
	}
	t.last, t.older = m, false
	if back || last < t.lastSeq-int64(len(m.segs))-hlsLiveSegments {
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
		case <-tm.C:
		}
		vs, m, err := s.load(t.url, t.targetNow())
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
		unchanged++
		poll := t.reloadNow()
		if unchanged >= 2 && (poll == target || time.Since(changed) >= target*3/2) {
			if lastErr != nil {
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

// next waits for the next segment; false: no more (an ended playlist that
// was read through, or the session ends).
func (t *hlsTrack) next() (hlsSegment, bool) {
	for {
		t.mu.Lock()
		if len(t.queue) > 0 {
			seg := t.queue[0]
			t.queue = t.queue[1:]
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
}

// produce downloads the queued segments into out (packet-aligned batches;
// an empty one is a joint) and closes it. It returns why the source ended by
// itself; failures end the session at once (fail).
func (t *hlsTrack) produce(out chan<- hlsChunk) error {
	s := t.s
	defer close(out)
	sent := false
	for {
		seg, ok := t.next()
		if !ok {
			if s.ctx.Err() != nil {
				return nil
			}
			return &Error{Kind: KindTransient, Err: errors.New("the playlist ended (EXT-X-ENDLIST)")}
		}
		if seg.disc && sent && !s.send(out, hlsChunk{joint: true}) {
			return nil
		}
		if !t.audio && !s.send(out, hlsChunk{start: true, seq: seg.seq}) {
			return nil
		}
		started, err := t.segment(seg, out)
		if err != nil && !started && s.ctx.Err() == nil && KindOf(err) == KindTransient && !errors.Is(err, ErrNeedsWorker) {
			started, err = t.segment(seg, out) // once more, at once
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
					e.Kind = KindDead
				}
			}
			s.fail(e)
			return nil
		}
		sent = sent || started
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

// segment downloads one segment into out; started: packets of it were sent.
func (t *hlsTrack) segment(seg hlsSegment, out chan<- hlsChunk) (started bool, err error) {
	s := t.s
	target := t.targetNow()
	var block cipher.Block
	if seg.key != nil {
		k, err := s.key(seg.key, target)
		if err != nil {
			return false, err
		}
		block, _ = aes.NewCipher(k)
	}
	rng := ""
	if seg.size >= 0 {
		rng = fmt.Sprintf("bytes=%d-%d", seg.off, seg.off+seg.size-1)
	}
	resp, err := s.get(s.ctx, seg.uri, rng)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Kind == KindDead { // a missing segment is a stall, not a dead source
			e.Kind = KindTransient
		}
		return false, err
	}
	defer resp.Body.Close()
	idle := max(target, hlsMinIdle)
	timedOut := make(chan struct{})
	var once sync.Once
	watch := time.AfterFunc(idle, func() { once.Do(func() { close(timedOut) }); resp.Body.Close() })
	defer watch.Stop()
	var body io.Reader = &idleReader{r: resp.Body, t: watch, idle: idle}
	if seg.size >= 0 {
		if resp.StatusCode != http.StatusPartialContent && seg.off > 0 {
			if _, err := io.CopyN(io.Discard, body, seg.off); err != nil {
				return false, &Error{Kind: KindTransient, Err: err}
			}
		}
		body = io.LimitReader(body, seg.size)
	}
	if block != nil {
		iv := seg.key.iv
		if iv == nil {
			iv = make([]byte, 16)
			binary.BigEndian.PutUint64(iv[8:], uint64(seg.seq))
		}
		body = &cbcReader{r: body, mode: cipher.NewCBCDecrypter(block, iv)}
	}

	buf := make([]byte, 64*1024)
	have, checked := 0, false
	for {
		n, rerr := body.Read(buf[have:])
		have += n
		if !checked && (have >= 12 || rerr != nil) {
			checked = true
			if why := notTS(buf[:have]); why != "" {
				if t.audio {
					why = "audio rendition: " + why
				}
				return false, &Error{Kind: KindDead, Err: errors.New(why)}
			}
		}
		start := 0
		for start < have && !(buf[start] == ts.SyncByte && (start+ts.PacketSize >= have || buf[start+ts.PacketSize] == ts.SyncByte)) {
			start++
		}
		whole := (have - start) / ts.PacketSize
		data := buf[start : start+whole*ts.PacketSize]
		for len(data) > 0 {
			k := min(len(data)/ts.PacketSize, s.batchN)
			if !s.send(out, hlsChunk{b: append(GetBatch(s.batchN), data[:k*ts.PacketSize]...)}) {
				return started, s.ctx.Err()
			}
			started = true
			data = data[k*ts.PacketSize:]
		}
		have = copy(buf, buf[start+whole*ts.PacketSize:have])
		if rerr != nil {
			select {
			case <-timedOut:
				return started, &Error{Kind: KindTransient, Err: fmt.Errorf("no data for %v", idle)}
			default:
			}
			if rerr == io.EOF {
				if !started {
					return false, &Error{Kind: KindTransient, Err: errors.New("the segment has no MPEG-TS packets")}
				}
				return started, nil
			}
			if s.ctx.Err() != nil {
				return started, s.ctx.Err()
			}
			var e *Error
			if errors.As(rerr, &e) {
				return started, e
			}
			return started, &Error{Kind: KindTransient, Err: rerr}
		}
	}
}

// notTS names a segment format that is not MPEG-TS, from its first bytes.
func notTS(b []byte) string {
	if len(b) > 0 && b[0] == ts.SyncByte {
		return ""
	}
	if bytes.HasPrefix(b, []byte("ID3")) {
		return "packed audio segments (raw AAC/MP3 with ID3) are not supported; only MPEG-TS segments"
	}
	if len(b) >= 8 {
		switch string(b[4:8]) {
		case "ftyp", "styp", "moof", "sidx", "moov":
			return "fMP4/CMAF segments are not supported yet; only MPEG-TS segments"
		}
	}
	return ""
}

// idleReader re-arms the watchdog t (which closes the body) around every
// read, so only a silent network fails, not a paced consumer.
type idleReader struct {
	r    io.Reader
	t    *time.Timer
	idle time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	r.t.Reset(r.idle)
	n, err := r.r.Read(p)
	r.t.Stop()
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

// deliver hands the batches to sink in real time by their PCR, until in is
// closed or the session ends.
func (s *hlsSession) deliver(in <-chan hlsChunk, sink func([]byte)) {
	var p hlsPacer
	t := time.NewTimer(time.Hour)
	t.Stop()
	defer t.Stop()
	for {
		var c hlsChunk
		var ok bool
		select {
		case c, ok = <-in:
		case <-s.ctx.Done():
			return
		}
		if !ok {
			return
		}
		switch {
		case c.start: // segment c.seq starts playing: a retry continues after it
			s.r.setResume(s.resume, c.seq)
			continue
		case c.joint:
			p = hlsPacer{}
			sink(GetBatch(1))
			continue
		}
		b := c.b
		from := 0
		for i := 0; i < len(b); i += ts.PacketSize {
			pcr, ok := ts.PCR(b[i : i+ts.PacketSize])
			if !ok {
				continue
			}
			w := p.wait(ts.PID(b[i:i+ts.PacketSize]), pcr, time.Now())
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
			case <-s.ctx.Done():
				PutBatch(b)
				return
			}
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
