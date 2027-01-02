package source

// MPEG-DASH sources (an http(s) URL ending in .mpd, or a manifest served as
// application/dash+xml) without encryption. The manifest (dash_mpd.go) is
// turned into what the HLS reader works with: per track (the picture, and
// the sound when it has segments of its own) a list of numbered segments
// with an initialization section. Everything after that is the HLS
// reader's: queue, reloads and the stall rule, the conversion of fMP4 to
// MPEG-TS, the merge of picture and sound, pacing, joints, the retry key and
// the worker rule (hls.go, hls_remux.go, hls_mux.go).
//
// What is DASH's own:
//   - one representation per track, chosen at the start and kept: the video
//     with the highest bandwidth, or the highest at or below
//     Spec.HLSMaxBandwidth; the audio of the first main AdaptationSet.
//     Subtitles, pictures for fast forward and further audio are not read
//   - the segments of a live manifest are the ones its SegmentTimeline or
//     SegmentList names, or, for a SegmentTemplate with a duration only,
//     the ones whose end has passed by the source's clock (UTCTiming, else
//     the Date of the manifest's answer when it is more than 2 s from ours)
//   - a segment keeps its number across two manifests by what names it (its
//     period and its time or index), so a queued segment is found again
//     when the addresses ran out
//   - the start is hlsLiveSegments segments before the newest one, or
//     suggestedPresentationDelay when that is further back (at most
//     dashMaxDelay)
//   - each representation's presentationTimeOffset and its period's start
//     are applied to the times of its samples, so picture and sound meet
//     whatever timeline each one counts on
//   - a new period is a joint; one with other kinds of tracks than the
//     session started with ends the session (the next one reads what is
//     there now)
//   - a live segment is read whole before any of it goes on. No byte for
//     half its duration (1 to 4 s): the request is replaced, twice at most.
//     404 or 410: it is not written yet, asked again for a segment's
//     duration; then it is left out (a joint), and the third one in a row
//     ends the session as a stall. Where the clock counts the segments, what
//     the wait took becomes the clock's distance (at most dashMaxLate), so a
//     source whose clock is behind is waited for once; the distance shrinks
//     again by a hundredth of a segment's duration with every segment that
//     was there at once, so one late segment does not cost reserve for good.
//     Such a manifest is not held to the rule of two reloads without a new
//     segment: its list is the clock's, and a source that stopped shows in
//     its segments
//   - ContentProtection (any scheme) is refused as dead with the reason; no
//     key is ever asked for

import (
	"bufio"
	"bytes"
	"context"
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
)

const (
	dashMaxDelay = 30 * time.Second // the most a suggestedPresentationDelay moves the start back
	dashMaxLate  = 30 * time.Second // the most the clock's distance grows by waiting
	dashMisses   = 3                // segments in a row that are not there: a stall
)

// IsDASH reports whether a source URL names a DASH manifest: http(s) with a
// path ending in .mpd.
func IsDASH(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	s := strings.ToLower(u.Scheme)
	return (s == "http" || s == "https") && strings.EqualFold(path.Ext(u.Path), ".mpd")
}

// isManifestType tells whether a Content-Type is a DASH manifest's.
func isManifestType(ct string) bool { return strings.Contains(strings.ToLower(ct), "dash+xml") }

// dashState is the DASH side of a session.
type dashState struct {
	s *hlsSession

	mu     sync.Mutex
	view   *dashView
	base   *url.URL      // the address the manifest came from
	at     time.Time     // when
	offset time.Duration // the source's clock minus ours
	target time.Duration // of the main track's last list
	sound  bool          // the main track is sound: there is no picture
	split  bool          // the sound has segments of its own
	tracks [2]dashTrack  // the main track, the sound beside it

	// read without mu, which is held while a manifest is asked for: nothing
	// that plays may wait for that
	clock atomic.Bool                      // the main track's segments are counted by the clock
	late  atomic.Int64                     // how much later than the clock says they were there
	going atomic.Bool                      // the manifest is a live one
	ids   atomic.Pointer[map[int64]dashID] // the main track's last list: number → what names the segment
}

type dashTrack struct {
	choice dashChoice
	nums   dashNumbers
}

type dashID struct {
	period string
	id     int64
}

// dashNumbers gives segments their media sequence numbers: the one a segment
// had in the last list, else on from it.
type dashNumbers struct {
	known           map[dashID]int64
	have, older     bool
	first, last     int64
	lastAt, lastDur time.Duration
}

// number sets the segments' numbers; fresh is where a first list starts.
// A list that comes after the last one without sharing a segment goes on
// behind it (past one number when time is missing between them, which the
// reader joins); one that lies before it gets numbers below, which the
// reader takes for a packager that started again. A list that ends before
// the last one but shares segments with it is an older copy: the state stays
// as it is, once, as the reader leaves such a list out once.
func (n *dashNumbers) number(segs []dashSeg, fresh int64) {
	if len(segs) == 0 {
		return
	}
	start, found := fresh, false
	for i, s := range segs {
		if seq, ok := n.known[dashID{s.period, s.id}]; ok {
			start, found = seq-int64(i), true
			break
		}
	}
	switch {
	case found || !n.have:
	case segs[0].at > n.lastAt:
		start = n.last + 2
		if gap := segs[0].at - n.lastAt - n.lastDur; gap < n.lastDur/2 && gap > -n.lastDur/2 {
			start = n.last + 1
		}
	default:
		start = n.first - int64(len(segs)) - 1
	}
	for i := range segs {
		segs[i].seq = start + int64(i)
	}
	end := start + int64(len(segs)) - 1
	if found && n.have && end <= n.last && (start < n.first || end < n.last) && !n.older {
		n.older, n.first = true, min(n.first, start)
		return
	}
	n.known = make(map[dashID]int64, len(segs))
	for _, s := range segs {
		n.known[dashID{s.period, s.id}] = s.seq
	}
	tail := segs[len(segs)-1]
	n.have, n.older, n.first, n.last, n.lastAt, n.lastDur = true, false, start, end, tail.at, tail.dur
}

// runDASH reads a DASH source; first is the manifest when the TS reader
// already fetched it.
func (r *Reader) runDASH(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte), batchN int, first *hlsFetched) error {
	var jar http.CookieJar
	if first != nil {
		jar = first.jar
	} else {
		jar, _ = cookiejar.New(nil)
	}
	s, done, err := r.newHLSSession(ctx, spec, stall, batchN, jar)
	if err != nil {
		return err
	}
	defer done()
	s.dash = &dashState{s: s}
	video, audio, err := s.dash.open(first)
	if err != nil {
		return s.result(err)
	}
	return s.play(video, audio, sink)
}

// now is the time by the source's clock, less what segments came late.
func (d *dashState) now() time.Time {
	return time.Now().Add(d.offset - time.Duration(d.late.Load()))
}

// waited notes that a segment asked for at the distance was had to be
// waited for w.
func (d *dashState) waited(was, w time.Duration) {
	for d.clock.Load() {
		now := d.late.Load()
		if want := int64(min(was+w, dashMaxLate)); want <= now || d.late.CompareAndSwap(now, want) {
			return
		}
	}
}

// onTime notes that a segment was there when it was asked for.
func (d *dashState) onTime(target time.Duration) {
	if now := d.late.Load(); now > 0 {
		d.late.CompareAndSwap(now, max(0, now-int64(target/100)))
	}
}

// fetch reads the manifest: from where the last one asked to be read again
// (Location), else, and always with again, from the source's own address.
func (d *dashState) fetch(again bool, first *hlsFetched) error {
	s := d.s
	var body []byte
	var from *url.URL
	date := ""
	if first != nil {
		if s.toWorker(first.url) { // the TS reader was redirected to HTTPS
			return s.needWorker()
		}
		body, from = first.body, first.url
	} else {
		u, err := url.Parse(s.spec.URL)
		if err != nil {
			return deadErr(err)
		}
		if !again && d.view != nil && d.view.location != nil {
			u = d.view.location
		}
		ctx, cancel := context.WithTimeout(s.ctx, smallTimeout(d.target))
		defer cancel()
		resp, err := s.get(ctx, u, "")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if body, err = io.ReadAll(io.LimitReader(resp.Body, mpdMaxBytes+1)); err != nil {
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			return transientErr(err)
		}
		if len(body) == 0 {
			return &Error{Kind: KindTransient, Status: resp.StatusCode, Err: errEmpty}
		}
		from, date = resp.Request.URL, resp.Header.Get("Date")
	}
	if len(body) > mpdMaxBytes {
		return deadErr(errors.New("manifest larger than 8 MB"))
	}
	v, err := parseMPD(body, from)
	if err != nil {
		return transientErr(err)
	}
	if len(v.periods) == 0 {
		return transientErr(errors.New("the DASH manifest names no period"))
	}
	if d.view == nil && !v.static {
		d.offset = d.sync(v, from, date)
	}
	d.view, d.base, d.at = v, from, time.Now()
	d.going.Store(!v.static)
	return nil
}

// sync is the source's clock minus ours: by the first UTCTiming that can be
// read here (direct, http-head, http-iso and http-xsdate), else by the Date
// of the manifest's answer when that is more than 2 s away (it counts in
// whole seconds), else 0.
func (d *dashState) sync(v *dashView, base *url.URL, date string) time.Duration {
	s := d.s
	for _, t := range v.timing {
		scheme, value := strings.ToLower(t.URI), strings.TrimSpace(t.Value)
		if value, _, _ = strings.Cut(value, " "); value == "" {
			continue
		}
		if strings.Contains(scheme, ":utc:direct:") {
			if at, ok := xsTime(value); ok {
				return time.Until(at)
			}
			continue
		}
		head := strings.Contains(scheme, ":utc:http-head:")
		if !head && !strings.Contains(scheme, ":utc:http-iso:") && !strings.Contains(scheme, ":utc:http-xsdate:") {
			continue
		}
		u, err := base.Parse(value)
		if err != nil {
			continue
		}
		method := http.MethodGet
		if head {
			method = http.MethodHead
		}
		ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
		asked := time.Now()
		resp, err := s.do(ctx, method, u, "")
		if err != nil {
			cancel()
			if errors.Is(err, ErrNeedsWorker) || s.ctx.Err() != nil {
				return 0
			}
			continue
		}
		var at time.Time
		var ok bool
		if head {
			at, err = http.ParseTime(resp.Header.Get("Date"))
			ok = err == nil
		} else {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
			at, ok = xsTime(string(b))
		}
		resp.Body.Close()
		cancel()
		if ok {
			return at.Sub(asked.Add(time.Since(asked) / 2))
		}
	}
	if at, err := http.ParseTime(date); err == nil {
		if off := time.Until(at); off > 2*time.Second || off < -2*time.Second {
			return off
		}
	}
	return 0
}

const dashNothing = "the DASH manifest has no video or audio"

// layout is what a period gives the session's tracks: the main one (the
// video, or the sound when there is no picture) and the sound beside it
// (nil: none, or in the video's segments). refuse: it cannot be read.
func (d *dashState) layout(p *dashPeriod) (main, audio *dashRep, refuse string) {
	picture, sound := d.tracks[0].choice, d.tracks[1].choice
	if d.sound {
		picture, sound = dashChoice{}, picture
	}
	video, noVideo := p.pick(false, d.s.spec.HLSMaxBandwidth, picture)
	audio, noAudio := p.pick(true, 0, sound)
	switch {
	case video == nil && noVideo != "":
		return nil, nil, noVideo
	case video == nil && audio == nil:
		return nil, nil, first(noAudio, dashNothing)
	case video == nil:
		return audio, nil, ""
	case video.muxed:
		return video, nil, ""
	case audio == nil && noAudio != "": // a channel never goes silent without a word
		return nil, nil, noAudio
	}
	return video, audio, ""
}

// open reads the manifest, chooses the tracks and makes their first lists.
func (d *dashState) open(first *hlsFetched) (video, audio *hlsOpened, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.fetch(true, first); err != nil {
		return nil, nil, err
	}
	v, now := d.view, d.now()
	// where the session starts: the last period that began, or the first
	// one of an ended presentation that can be read
	var main, sound *dashRep
	refuse := ""
	for _, p := range v.periods {
		if !v.static && !v.start.IsZero() && now.Sub(v.start) < p.start && main != nil {
			break
		}
		m, a, why := d.layout(p)
		if v.static && (main != nil || why != "" && refuse != "") {
			continue
		}
		main, sound, refuse = m, a, why
	}
	if main == nil {
		return nil, nil, deadErr(errors.New(refuse))
	}
	d.sound, d.split = main.audio, sound != nil
	d.tracks[0].choice = dashChoice{set: true, id: main.id, lang: main.lang, bandwidth: main.bandwidth}
	at := *d.base
	at.Fragment = main.id
	key := d.s.spec.URL + "\n" + at.String()
	if seq, id, ok := d.s.r.resumeID(key, hlsResumeFor*dashMaxTarget); ok && id != (dashID{}) {
		d.tracks[0].nums.known = map[dashID]int64{id: seq} // a retry: the numbers of the session before
	}
	m, err := d.build(0, now)
	if err == nil && len(m.segs) == 0 {
		err = transientErr(errors.New("the DASH manifest has no segment yet"))
	}
	if err != nil {
		return nil, nil, err
	}
	video = &hlsOpened{media: m, url: &at}
	if sound == nil {
		return video, nil, nil
	}
	d.tracks[1].choice = dashChoice{set: true, id: sound.id, lang: sound.lang, bandwidth: sound.bandwidth}
	am, err := d.build(1, now)
	if err != nil {
		return nil, nil, err
	}
	return video, &hlsOpened{media: am, url: d.base, lang: sound.lang}, nil
}

// build lists a track's segments at now (d.mu held).
func (d *dashState) build(track int, now time.Time) (*hlsMedia, error) {
	v := d.view
	var segs []dashSeg
	clock := false
	for i, p := range v.periods {
		last := i == len(v.periods)-1
		if !v.static && !v.start.IsZero() && now.Sub(v.start) < p.start {
			continue // it has not begun
		}
		main, audio, refuse := d.layout(p)
		var err error
		switch {
		case refuse != "":
			err = deadErr(errors.New(refuse))
		case main.audio != d.sound || (audio != nil) != d.split:
			err = transientErr(errors.New("the DASH stream's new period has other tracks: starting again"))
		}
		var list []dashSeg
		if err == nil {
			rep := main
			if track == 1 {
				rep = audio
			}
			list, clock, err = rep.segments(v, now, dashWindow)
		}
		if err != nil {
			if last && !v.static {
				return nil, err
			}
			continue // a period that is over, or one of an ended presentation: left out
		}
		if len(list) > 0 && len(segs) > 0 {
			list[0].disc = true // a new period is a joint
		}
		segs = append(segs, list...)
	}
	if !v.static && len(segs) > dashWindow {
		segs = segs[len(segs)-dashWindow:]
	}
	d.tracks[track].nums.number(segs, time.Now().UnixMilli())
	m := &hlsMedia{ended: v.static}
	for _, s := range segs {
		m.segs = append(m.segs, s.hlsSegment)
		m.target = max(m.target, s.dur)
	}
	if len(segs) > 0 {
		m.seq = segs[0].seq
	} else {
		m.target = 2 * time.Second
	}
	m.target = min(max(m.target, time.Second), dashMaxTarget)
	if delay := min(v.delay, dashMaxDelay); !v.static && delay > 0 {
		var behind time.Duration
		for i := len(segs) - 1; i >= 0 && behind < delay; i-- {
			behind += segs[i].dur
			m.back++
		}
	}
	if track == 0 {
		d.target = m.target
		d.clock.Store(clock)
		ids := make(map[int64]dashID, len(segs))
		for _, s := range segs {
			ids[s.seq] = dashID{s.period, s.id}
		}
		d.ids.Store(&ids)
	}
	m.clock = clock
	return m, nil
}

// media is a track's list now. The manifest is read again when it is due:
// a live one after its minimumUpdatePeriod, but not more often than the
// track's segments last (both tracks ask); one without such a period only
// when it lists its segments. again: the addresses ran out, it is read from
// the source's own address (unless the other track did that a moment ago).
func (d *dashState) media(audio, again bool) (*hlsMedia, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	age := time.Since(d.at)
	due := again && age > time.Second
	if !again && !d.view.static && (d.view.update >= 0 || !d.clock.Load()) {
		due = age >= max(d.view.update, d.target*8/10, 500*time.Millisecond)
	}
	if due {
		if err := d.fetch(again, nil); err != nil {
			if again || !d.clock.Load() {
				return nil, err
			}
			d.at = time.Now() // counted by the clock: on with the manifest there is
		}
	}
	track := 0
	if audio {
		track = 1
	}
	return d.build(track, d.now())
}

// startID names the segment with a number of the main track (zero: not
// known any more), for the retry key.
func (d *dashState) startID(seq int64) dashID {
	if ids := d.ids.Load(); ids != nil {
		return (*ids)[seq]
	}
	return dashID{}
}

var errStuck = errors.New("the download stopped")

// download reads a resource or a byte range of it whole. A request that
// brings no byte for idle is given up (errStuck).
func (d *dashState) download(u *url.URL, off, size int64, idle time.Duration) ([]byte, error) {
	s := d.s
	ctx, cancel := context.WithCancelCause(s.ctx)
	defer cancel(nil)
	watch := time.AfterFunc(idle, func() { cancel(errStuck) })
	defer watch.Stop()
	fail := func(err error) ([]byte, error) {
		if errors.Is(context.Cause(ctx), errStuck) {
			return nil, &Error{Kind: KindTransient, Err: fmt.Errorf("%w: no data for %v", errStuck, idle)}
		}
		return nil, err
	}
	rng := ""
	if size >= 0 {
		rng = fmt.Sprintf("bytes=%d-%d", off, off+size-1)
	}
	resp, err := s.get(ctx, u, rng)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	skip := int64(0)
	if size >= 0 && resp.StatusCode != http.StatusPartialContent {
		skip = off // the server sent all of it
	}
	var buf bytes.Buffer
	chunk := make([]byte, 64<<10)
	for {
		watch.Reset(idle)
		n, err := resp.Body.Read(chunk)
		b := chunk[:n]
		if skip > 0 {
			k := min(skip, int64(len(b)))
			b, skip = b[k:], skip-k
		}
		if size >= 0 && int64(buf.Len()+len(b)) >= size {
			buf.Write(b[:size-int64(buf.Len())])
			return buf.Bytes(), nil
		}
		buf.Write(b)
		if buf.Len() > remuxMaxFragment {
			return nil, transientErr(fmt.Errorf("a segment over %d MB", remuxMaxFragment>>20))
		}
		if err == io.EOF {
			return buf.Bytes(), nil
		}
		if err != nil {
			if s.ctx.Err() != nil {
				return nil, s.ctx.Err()
			}
			return fail(transientErr(err))
		}
	}
}

// dashFetch reads a live segment (or its initialization section) whole:
// see the rules at the top.
func (t *hlsTrack) dashFetch(u *url.URL, off, size int64) (*hlsBody, error) {
	s := t.s
	patience := max(t.targetNow(), hlsMinIdle)
	idle := min(max(patience/2, time.Second), 4*time.Second)
	began, late := time.Now(), time.Duration(s.dash.late.Load())
	stuck, absent := 0, false
	for {
		data, err := s.dash.download(u, off, size, idle)
		if err == nil {
			if absent {
				s.dash.waited(late, time.Since(began))
			} else {
				s.dash.onTime(patience)
			}
			return &hlsBody{Reader: bufio.NewReaderSize(bytes.NewReader(data), 32*1024), timedOut: make(chan struct{}), idle: idle, close: func() {}}, nil
		}
		if s.ctx.Err() != nil {
			return nil, s.ctx.Err()
		}
		var e *Error
		gone := errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Status == http.StatusGone)
		switch {
		case gone && time.Since(began) < patience: // not written yet
			absent = true
			sleepCtx(s.ctx, min(patience/8, 500*time.Millisecond))
			continue
		case errors.Is(err, errStuck) && stuck < 2:
			stuck++
			continue
		}
		if gone {
			s.dash.waited(late, time.Since(began))
			e.Kind = KindTransient // a missing segment is no dead source
		}
		return nil, err
	}
}
