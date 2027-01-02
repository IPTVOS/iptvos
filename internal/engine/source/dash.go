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
//     A source that is further away than that is looked for (seek).
//     Such a manifest is not held to the rule of two reloads without a new
//     segment: its list is the clock's, and a source that stopped shows in
//     its segments
//   - ContentProtection (any scheme) is refused as dead with the reason; no
//     key is ever asked for

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

	dashResumeFor = 10 * time.Minute // how long a retry goes on after the segment that played last, when the manifest still names it
	dashLateFor   = 30 * time.Minute // how long the next session starts with the clock's distance this one learned
	dashEndedFor  = 12 * time.Hour   // how long after it was last asked for the recording of a live presentation that ended here is not played
	dashMaxSync   = 3 * time.Second  // all of a session's UTCTiming requests
	dashMaxWait   = 12 * time.Second // the most a session waits at its start for a stream that has just begun
	dashMaxSeek   = 5 * time.Second  // all requests of a look for the segments that are there
	dashSameEra   = 2 * time.Second  // two manifests whose availabilityStartTime is this close are of the same presentation
	dashAgain     = 1 << 20          // a packager that began again: its segments' numbers are so far below the ones before
)

// dashMemory is what the sessions of a DASH source leave for the next one.
// An agent hands it from one worker process to the next (Memory).
type dashMemory struct {
	Late   time.Duration // the clock's distance (dashState.late)
	LateAt time.Time
	Ended  time.Time // a live presentation ended, and was asked for since (zero: none did)
	Era    time.Time // the availabilityStartTime of the last session's manifest
	// the segment that began to play last: its representation, its period
	// and what names it there
	Rep, Period string
	ID          int64
	Played      time.Time // and when, or when it was asked for since
}

func (m dashMemory) stale() bool {
	return time.Since(m.LateAt) > dashLateFor && time.Since(m.Played) > dashResumeFor && time.Since(m.Ended) > dashEndedFor
}

func (r *Reader) dashRecall(url string) dashMemory {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	return r.dashMem[url]
}

func (r *Reader) dashNote(url string, change func(*dashMemory)) {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	if r.dashMem == nil {
		r.dashMem = map[string]dashMemory{}
	}
	m, known := r.dashMem[url]
	change(&m)
	if !known && len(r.dashMem) >= 4096 {
		for k, v := range r.dashMem { // full: the ones that say nothing any more go
			if v.stale() {
				delete(r.dashMem, k)
			}
		}
		if len(r.dashMem) >= 4096 {
			return
		}
	}
	r.dashMem[url] = m
}

// Memory is what this reader remembers of a source for its next session
// (nil: nothing): which segment played last, that a live presentation ended.
// Another reader goes on with it (Remember): a worker process that stops
// takes its own with it.
func (r *Reader) Memory(url string) []byte {
	m := r.dashRecall(url)
	if m.stale() {
		return nil
	}
	b, _ := json.Marshal(m)
	return b
}

// Remember takes another reader's Memory of a source, unless this one
// knows something newer.
func (r *Reader) Remember(url string, b []byte) {
	var in dashMemory
	if len(b) == 0 || json.Unmarshal(b, &in) != nil {
		return
	}
	r.dashNote(url, func(m *dashMemory) {
		if in.Played.After(m.Played) || in.Ended.After(m.Ended) || in.LateAt.After(m.LateAt) {
			*m = in
		}
	})
}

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
	size   int           // bytes of the manifest
	reads  int           // how often it was read
	// anchors: the start a period with an id was first seen with. A
	// packager that moves the start of its one period along with the
	// window (and counts its samples' times on) must not move the times
	anchors map[string]time.Duration

	hmu   sync.Mutex
	hosts []string          // the channel's own hosts: its address's, and what redirects from there lead to
	reps  map[string]string // the main track's representation per period of its last list

	after int64 // the number of the segment an earlier session played last (0: none that counts): this one starts behind it

	live    atomic.Bool // the session began with a live manifest, or with what is left of one
	missing atomic.Bool // a segment the clock counted was not there: the manifest is read again

	// read without mu, which is held while a manifest is asked for: nothing
	// that plays may wait for that
	clock atomic.Bool  // the main track's segments are counted by the clock
	late  atomic.Int64 // how much later than the clock says they were there
	going atomic.Bool  // the manifest is a live one
}

type dashTrack struct {
	choice dashChoice
	nums   dashNumbers
	saw    int // dashState.reads at its last list
}

// own tells whether u is on one of the channel's own hosts (or a subdomain
// of one): only they get the operator's cookie and headers.
func (d *dashState) own(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	d.hmu.Lock()
	defer d.hmu.Unlock()
	for _, h := range d.hosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

func (d *dashState) trust(u *url.URL) {
	if u == nil || d.own(u) {
		return
	}
	d.hmu.Lock()
	defer d.hmu.Unlock()
	if len(d.hosts) < 16 {
		d.hosts = append(d.hosts, strings.ToLower(u.Hostname()))
	}
}

// ended is how a session ends whose presentation is over.
func (d *dashState) ended() *Error {
	if d.live.Load() {
		d.s.r.dashNote(d.s.spec.URL, func(m *dashMemory) { m.Ended = time.Now() })
	}
	return &Error{Kind: KindEnded, Err: errors.New("the presentation ended (a static manifest)")}
}

type dashID struct {
	period string
	id     int64
}

// dashNumbers gives segments their media sequence numbers: the one a segment
// had in the last list, else counted from that list's last one.
type dashNumbers struct {
	known           map[dashID]int64
	have            bool
	first, last     int64
	tail            dashID // the segment with the number last
	lastAt, lastDur time.Duration
}

// from starts the numbers at the segment an earlier session played last.
func (n *dashNumbers) from(id dashID, seq int64) {
	*n = dashNumbers{known: map[dashID]int64{id: seq}, first: seq, last: seq, tail: id}
}

// again: the packager began again. What names its segments now may have
// named others before.
func (n *dashNumbers) again() {
	n.known, n.tail, n.lastAt = nil, dashID{}, 1<<62
}

// number sets the segments' numbers; fresh is where a first list starts.
// The segments of a list that lies a little before the last one of the same
// period (an older copy of the manifest, a clock that was put back) get the
// numbers they had or would have had, and the state stays as it is. A list
// that goes on behind the last one without sharing a segment gets the next
// numbers (past one when time is missing between them, which the reader
// joins). Any other one is a packager that began again: numbers far below
// (dashAgain).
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
	tail := segs[len(segs)-1]
	apart := int64(0) // how many segments the list ends before the last one (same period only)
	if !found && len(n.known) > 0 && tail.period == n.tail.period && tail.id < n.tail.id {
		step := int64(1)
		if len(segs) > 1 && segs[len(segs)-2].period == tail.period {
			step = max(1, tail.id-segs[len(segs)-2].id)
		}
		apart = max(1, (n.tail.id-tail.id+step/2)/step)
	}
	switch {
	case found:
	case apart > 0 && apart <= dashWindow:
		start = n.last - apart - int64(len(segs)-1)
	case !n.have:
		if len(n.known) > 0 && segs[0].period == n.tail.period && segs[0].id > n.tail.id {
			start = n.last + 2
		}
	case apart == 0 && segs[0].at > n.lastAt:
		start = n.last + 2
		if gap := segs[0].at - n.lastAt - n.lastDur; gap < n.lastDur/2 && gap > -n.lastDur/2 {
			start = n.last + 1
		}
	default:
		start = n.first - int64(len(segs)) - dashAgain
	}
	for i := range segs {
		segs[i].seq = start + int64(i)
	}
	end := start + int64(len(segs)) - 1
	if n.have && end <= n.last && end > n.last-dashAgain/2 && (end < n.last || start < n.first) {
		return
	}
	n.known = make(map[dashID]int64, len(segs))
	for i := range segs {
		n.known[dashID{segs[i].period, segs[i].id}] = segs[i].seq
	}
	n.have, n.first, n.last = true, start, end
	n.tail, n.lastAt, n.lastDur = dashID{tail.period, tail.id}, tail.at, tail.dur
}

// runDASH reads a DASH source; first is the manifest when the TS reader
// already fetched it.
func (r *Reader) runDASH(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte), batchN int, first *hlsFetched, w *way) error {
	var jar http.CookieJar
	if first != nil {
		jar = first.jar
	} else {
		jar, _ = cookiejar.New(nil)
	}
	s, done, err := r.newHLSSession(ctx, spec, stall, batchN, jar, w)
	if err != nil {
		return err
	}
	defer done()
	d := &dashState{s: s, anchors: map[string]time.Duration{}}
	if u, err := url.Parse(spec.URL); err == nil {
		d.trust(u)
	}
	if first != nil {
		d.trust(first.url) // (the TS reader was redirected there)
	}
	mem := r.dashRecall(spec.URL)
	s.dash = d
	defer func() {
		if late := time.Duration(d.late.Load()); d.clock.Load() && (late > 0 || mem.Late > 0) {
			r.dashNote(spec.URL, func(m *dashMemory) { m.Late, m.LateAt = late, time.Now() })
		}
	}()
	video, audio, err := s.dash.open(first, mem)
	if err != nil {
		return s.result(err)
	}
	err = s.play(video, audio, sink, nil)
	if KindOf(err) == KindEnded {
		r.dashNote(spec.URL, func(m *dashMemory) { m.Played = time.Time{} }) // the next session starts at its beginning, not behind what played last
	}
	return err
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
		if want := int64(min(was+w, max(was, dashMaxLate))); want <= now || d.late.CompareAndSwap(now, want) {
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

// seek looks for the segments of a source whose clock counts some that are
// not there: it fell behind its clock for good (a packager that stood still),
// or it caught up and has deleted what the distance learned points at. Asked
// for are single segments back from the newest one the clock counts; the
// newest that is there sets the distance. false: nothing was learned, the
// segments are missing for another reason.
func (d *dashState) seek() bool {
	if !d.clock.Load() {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	v := *d.view
	v.depth = 0 // (what the manifest keeps is counted from the packager's own now)
	now := time.Now().Add(d.offset)
	var p *dashPeriod
	for _, next := range v.periods {
		if p == nil || now.Sub(v.start) >= next.start {
			p = next
		}
	}
	if p == nil || v.static {
		return false
	}
	main, _, _ := d.layout(p)
	if main == nil {
		return false
	}
	list, clock, err := main.listed(&v, now, dashWindow, dashMaxStatic, -1)
	if err != nil || !clock || len(list) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(d.s.ctx, dashMaxSeek)
	defer cancel()
	there := func(i int) bool {
		if i < 0 || i >= len(list) {
			return false
		}
		resp, err := d.s.get(ctx, list[i].uri, "")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return true
	}
	at := len(list) - 1
	for at >= 0 && !there(at) {
		if at -= 4; ctx.Err() != nil {
			return false
		}
	}
	if at < 0 {
		d.late.Store(0) // nothing at all: when it comes back, its clock is as good as any distance
		return false
	}
	if there(at + 2) {
		at += 2
	}
	if there(at + 1) {
		at++
	}
	found := list[at]
	late := max(0, now.Sub(v.start)-found.at-found.dur)
	if off := late - time.Duration(d.late.Load()); off < found.dur && off > -found.dur {
		return false // where it was looked for: this one segment is missing
	}
	d.late.Store(int64(late))
	return true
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
		d.offset = dateOffset(date)
		if v.needsClock() {
			if off, ok := d.sync(v, from); ok {
				d.offset = off
			}
		} else if len(v.timing) > 0 { // nothing waits for it: beside the first segments
			go func() {
				if off, ok := d.sync(v, from); ok {
					d.mu.Lock()
					d.offset = off
					d.mu.Unlock()
				}
			}()
		}
	}
	if d.view != nil && !v.static && !sameEra(v.start, d.view.start) { // the packager began again
		d.late.Store(0)
		clear(d.anchors)
		d.tracks[0].nums.again()
		d.tracks[1].nums.again()
	}
	d.view, d.base, d.at, d.size = v, from, time.Now(), len(body)
	d.reads++
	d.missing.Store(false)
	d.going.Store(!v.static)
	return nil
}

// tail tells whether a static manifest names only the end of a presentation,
// as a packager leaves it that kept a window of segments.
func (v *dashView) tail(r *dashRep) bool {
	list, _, err := r.segments(v, time.Time{}, dashWindow)
	return err == nil && len(list) > 0 && list[0].at > list[0].dur*3/2
}

// sameEra tells whether two availabilityStartTimes are of one presentation.
func sameEra(a, b time.Time) bool {
	apart := a.Sub(b)
	return a.Equal(b) || !a.IsZero() && !b.IsZero() && apart < dashSameEra && apart > -dashSameEra
}

// needsClock: which segments there are depends on the time (the ones a
// duration counts, a timeline that is open at its end, more than one period).
func (v *dashView) needsClock() bool {
	if len(v.periods) > 1 {
		return true
	}
	for _, p := range v.periods {
		for _, r := range p.reps {
			switch tl := r.addr.Timeline; {
			case r.whole || r.list:
			case tl == nil:
				return true
			case len(tl.S) > 0 && tl.S[len(tl.S)-1].R < 0:
				return true
			}
		}
	}
	return false
}

// dateOffset is the source's clock minus ours by the Date of an answer,
// when that is more than 2 s away (it counts in whole seconds), else 0.
func dateOffset(date string) time.Duration {
	if at, err := http.ParseTime(date); err == nil {
		if off := time.Until(at); off > 2*time.Second || off < -2*time.Second {
			return off
		}
	}
	return 0
}

// sync is the source's clock minus ours by the manifest's UTCTiming: the
// first of its first three entries that can be read here (direct, http-head,
// http-iso and http-xsdate), all within dashMaxSync. The requests go to
// addresses the manifest chose: they carry the user agent and nothing else of
// the source's (no cookie, no header of the operator's), and a time server
// over HTTPS is not asked from a reader that leaves TLS to a worker.
func (d *dashState) sync(v *dashView, base *url.URL) (time.Duration, bool) {
	s := d.s
	ctx, cancel := context.WithTimeout(s.ctx, dashMaxSync)
	defer cancel()
	tr := s.client.Transport
	if s.way != nil {
		tr = s.way.Optional() // the stream goes on without the time
	}
	client := &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || s.toWorker(req.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	for _, t := range v.timing[:min(len(v.timing), 3)] {
		scheme, value := strings.ToLower(t.URI), strings.TrimSpace(t.Value)
		if value, _, _ = strings.Cut(value, " "); value == "" || len(value) > mpdMaxAddress {
			continue
		}
		if strings.Contains(scheme, ":utc:direct:") {
			if at, ok := xsTime(value); ok {
				return time.Until(at), true
			}
			continue
		}
		head := strings.Contains(scheme, ":utc:http-head:")
		if !head && !strings.Contains(scheme, ":utc:http-iso:") && !strings.Contains(scheme, ":utc:http-xsdate:") {
			continue
		}
		u, err := base.Parse(value)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || s.toWorker(u) {
			continue
		}
		method := http.MethodGet
		if head {
			method = http.MethodHead
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			continue
		}
		setHeaders(req, s.spec)
		req.Header = http.Header{"User-Agent": {req.Header.Get("User-Agent")}}
		asked := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return 0, false
			}
			continue
		}
		var at time.Time
		ok := false
		if resp.StatusCode/100 != 2 {
		} else if head {
			at, err = http.ParseTime(resp.Header.Get("Date"))
			ok = err == nil
		} else {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
			at, ok = xsTime(string(b))
		}
		resp.Body.Close()
		if ok {
			return at.Sub(asked.Add(time.Since(asked) / 2)), true
		}
	}
	return 0, false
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
func (d *dashState) open(first *hlsFetched, mem dashMemory) (video, audio *hlsOpened, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.fetch(true, first); err != nil {
		return nil, nil, err
	}
	v, note := d.view, func(change func(*dashMemory)) { d.s.r.dashNote(d.s.spec.URL, change) }
	same := sameEra(mem.Era, v.start)
	if same && time.Since(mem.LateAt) < dashLateFor {
		d.late.Store(int64(mem.Late))
	}
	now := d.now()
	d.live.Store(!v.static)
	switch {
	case !v.static:
		note(func(m *dashMemory) { m.Ended, m.Era = time.Time{}, v.start })
	case time.Since(mem.Ended) < dashEndedFor:
		// what is there is the recording of the live presentation that
		// ended here: playing it would show the viewers old pictures
		note(func(m *dashMemory) { m.Ended = time.Now() })
		return nil, nil, &Error{Kind: KindEnded, Err: errors.New("the live presentation has ended")}
	}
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
	// a retry goes on after the segment that played last: of the same
	// presentation only (the segments of another one may be named alike)
	if same && !v.static && time.Since(mem.Played) < dashResumeFor && d.names(mem.Period, mem.Rep) {
		d.after = time.Now().UnixMilli()
		d.tracks[0].nums.from(dashID{mem.Period, mem.ID}, d.after)
		// kept for as long as sessions ask: a source that stands still for
		// longer is not played twice either when it goes on
		note(func(m *dashMemory) { m.Played = time.Now() })
	}
	m, err := d.build(0, now)
	if err == nil && len(m.segs) == 0 {
		err = transientErr(errors.New("the DASH manifest has no segment yet"))
	}
	if err != nil {
		return nil, nil, err
	}
	if v.static && v.tail(main) {
		// what is left of a live presentation that ended before this session
		// (the agent was started anew): played once, not again and again
		d.live.Store(true)
	}
	// A stream that has just begun has fewer segments than a session starts
	// behind the newest one. Playing them at once would leave it at the
	// edge for good, every segment late by what its download takes: it
	// waits until there are as many, or the window moves on without growing
	// (a short window), for at most dashMaxWait
	want, began, old := d.s.firstSegments(m), time.Now(), m.seq
	for limit := min(time.Duration(want)*m.target, dashMaxWait); !v.static && d.after == 0 && len(m.segs) < want && m.seq == old && time.Since(began) < limit; {
		if sleepCtx(d.s.ctx, min(max(m.target/4, 250*time.Millisecond), time.Second)); d.s.ctx.Err() != nil {
			return nil, nil, d.s.ctx.Err()
		}
		if d.due(false) && d.fetch(false, nil) != nil && d.s.ctx.Err() != nil {
			return nil, nil, d.s.ctx.Err()
		}
		if d.view.static {
			break
		}
		next, err := d.build(0, d.now())
		if err != nil || len(next.segs) == 0 {
			break
		}
		m, v, now = next, d.view, d.now()
	}
	video = &hlsOpened{media: m, url: d.base}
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

// anchor is the start of a period that the times of its samples are moved
// by: the one it was first seen with (d.anchors).
func (d *dashState) anchor(p *dashPeriod) time.Duration {
	if !p.named || d.anchors == nil {
		return p.start
	}
	if at, ok := d.anchors[p.key]; ok {
		return at
	}
	if len(d.anchors) >= 256 {
		clear(d.anchors)
	}
	d.anchors[p.key] = p.start
	return p.start
}

// build lists a track's segments at now (d.mu held): of a live manifest the
// last dashWindow ones, from its newest period back; of an ended one all,
// which may be dashMaxStatic over all its periods.
func (d *dashState) build(track int, now time.Time) (*hlsMedia, error) {
	v := d.view
	var parts [][]dashSeg
	clock, newest, total := false, true, 0
	reps := map[string]string{}
	for i := len(v.periods) - 1; i >= 0 && (v.static || total < dashWindow); i-- {
		p := v.periods[i]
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
			var counted bool
			reps[p.key] = rep.id
			list, counted, err = rep.listed(v, now, dashWindow, dashMaxStatic-total, d.anchor(p))
			if newest {
				clock, newest = counted, false
			}
		}
		if err != nil {
			if last && !v.static || errors.Is(err, errTooLong) || errors.Is(err, errAddresses) {
				return nil, err
			}
			continue // a period that is over, or one of an ended presentation: left out
		}
		total += len(list)
		parts = append(parts, list)
	}
	var segs []dashSeg
	for i := len(parts) - 1; i >= 0; i-- {
		list := parts[i]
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
		s.name = dashID{s.period, s.id}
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
		d.hmu.Lock()
		d.reps = reps
		d.hmu.Unlock()
	}
	// a list from a manifest the track saw already says nothing either
	m.clock = clock || !v.static && d.tracks[track].saw == d.reads
	d.tracks[track].saw = d.reads
	return m, nil
}

// due tells whether the manifest is to be read again now: a live one after
// its minimumUpdatePeriod, but not more often than the segments last (both
// tracks ask) or than its size allows (a second for every 512 KB); one
// without such a period only when it lists its segments, or when a segment
// the clock counted was not there (the presentation may have ended). again:
// the addresses ran out, it is read from the source's own address (unless
// the other track did that a moment ago).
func (d *dashState) due(again bool) bool {
	age := time.Since(d.at)
	floor := max(d.target*8/10, 500*time.Millisecond, time.Duration(d.size>>19)*time.Second)
	switch {
	case again:
		return age > time.Second
	case d.view.static:
		return false
	case d.clock.Load() && d.missing.Load():
		return age >= max(floor, time.Second)
	case d.view.update >= 0 || !d.clock.Load():
		return age >= max(d.view.update, floor)
	}
	return false
}

// media is a track's list now, from the manifest read again when that is
// due.
func (d *dashState) media(audio, again bool) (*hlsMedia, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.due(again) {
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

// played notes the main track's segment that begins to play, for the next
// session.
func (d *dashState) played(name dashID) {
	d.hmu.Lock()
	rep := d.reps[name.period]
	d.hmu.Unlock()
	d.s.r.dashNote(d.s.spec.URL, func(m *dashMemory) {
		m.Rep, m.Period, m.ID, m.Played = rep, name.period, name.id, time.Now()
	})
}

// names tells whether the manifest still has the period, and plays its
// representation rep there: only then the names of segments mean the same.
func (d *dashState) names(period, rep string) bool {
	for _, p := range d.view.periods {
		if p.key == period {
			main, _, _ := d.layout(p)
			return main != nil && main.id == rep
		}
	}
	return false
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
		s.busy.Store(time.Now().UnixNano())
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
			s.dash.missing.Store(true)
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
