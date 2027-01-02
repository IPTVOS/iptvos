package tstest

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// DASH serves small live MPEG-DASH streams made of synthetic fMP4 (the
// pictures and the sound are not decodable; every sample carries the time
// it is shown at, DASHMark). Video and audio count on timelines of their
// own (presentationTimeOffset), so a reader that ignores them is out of sync.
//
// Routes (Register), n any number, each stream with two video qualities
// (v1 800 kbit/s, v2 2.4 Mbit/s) and two audio AdaptationSets (a2 first,
// a1 the main one):
//
//	/dash/number/<n>/manifest.mpd   SegmentTemplate with $Number$ and a duration: counted by the clock (UTCTiming http-iso: /dash/now)
//	/dash/time/<n>/manifest.mpd     SegmentTimeline with $Time$, a window of eight segments
//	/dash/periods/<n>/manifest.mpd  a new Period every five segments, each with other time offsets
//	/dash/edge/<n>/manifest.mpd     as number without UTCTiming, its start time Ahead too early: 404 at the live edge
//	/dash/token/<n>/manifest.mpd    redirects to an address with a token that is good for TokenTTL (403 after it)
//	/dash/drm/<n>/manifest.mpd      as time, with ContentProtection
//	/dash/static/<n>/manifest.mpd   an ended presentation of five segments
type DASH struct {
	SegDur   time.Duration // default 2 s
	Ahead    time.Duration // the edge route's clock error (default 1.5 s)
	TokenTTL time.Duration // default 20 s
	Skew     time.Duration // the server's clock against the real one
	Frame    int           // bytes of a v1 picture (default 400)
	// OneTimeline: picture and sound count on the same timeline (as the
	// renditions of an HLS stream must).
	OneTimeline bool

	start  atomic.Pointer[time.Time]
	epoch  atomic.Int64
	frozen atomic.Int64 // the edge it stopped at, plus one (0: it goes on)
	over   atomic.Bool  // End
	// Hits counts the requests per kind: manifest, init, segment.
	Hits [3]atomic.Int64
}

const (
	dashVScale, dashVTick = 12800, 512  // 25 pictures a second
	dashAScale, dashATick = 48000, 1024 // AAC frames
	dashPeriod            = 5           // segments of a period (periods route)
	dashShown             = 8           // segments in a timeline
)

// DASHMark is what a sample carries: the time it is shown at since the
// stream began, in 90 kHz (35 bits, no zero byte).
func DASHMark(at uint64) []byte {
	b := []byte{0xF1, 0xF2}
	for i := 4; i >= 0; i-- {
		b = append(b, 0x80|byte(at>>(7*i))&0x7F)
	}
	return b
}

// ReadDASHMark finds a sample's mark in the bytes of its PES packet.
func ReadDASHMark(b []byte) (at uint64, ok bool) {
	i := bytes.Index(b, []byte{0xF1, 0xF2})
	if i < 0 || i+7 > len(b) {
		return 0, false
	}
	for _, c := range b[i+2 : i+7] {
		if c&0x80 == 0 {
			return 0, false
		}
		at = at<<7 | uint64(c&0x7F)
	}
	return at, true
}

func (d *DASH) seg() time.Duration {
	if d.SegDur > 0 {
		return d.SegDur
	}
	return 2 * time.Second
}

func (d *DASH) now() time.Time { return time.Now().Add(d.Skew) }

// began is the stream's availabilityStartTime: ten minutes before the first
// request, on a whole second.
func (d *DASH) began() time.Time {
	if t := d.start.Load(); t != nil {
		return *t
	}
	t := d.now().Add(-10 * time.Minute).Truncate(time.Second)
	d.start.CompareAndSwap(nil, &t)
	return *d.start.Load()
}

// edge is how many segments are whole.
func (d *DASH) edge() int64 {
	if at := d.frozen.Load(); at > 0 {
		return at - 1
	}
	return int64(d.now().Sub(d.began()) / d.seg())
}

// Freeze stops the stream: no new segment is written or listed.
func (d *DASH) Freeze() { d.frozen.Store(d.edge() + 1) }

// End ends the presentation: Freeze, and the number and time routes'
// manifests become static ones that name what was written.
func (d *DASH) End() {
	d.Freeze()
	d.over.Store(true)
}

// Revoke ends every token issued so far.
func (d *DASH) Revoke() { d.epoch.Add(1) }

// offsets are a representation's presentationTimeOffset in period k, in
// seconds: other ones for picture and sound, and for every period.
func (d *DASH) offsets(audio bool, k int64) uint64 {
	if audio && !d.OneTimeline {
		return uint64(7 + 5*k)
	}
	return uint64(100 + 3*k)
}

// piece is segment g (counted from the stream's start) of a representation
// whose period began at segment from and is number k.
func (d *DASH) piece(rep string, g, from, k int64) []byte {
	segTicks := uint64(d.seg()) * 90000 / uint64(time.Second) // of a segment, 90 kHz
	begin := uint64(g-from) * segTicks                        // since the period's start
	shown := uint64(from) * segTicks                          // the period's start since the stream's
	var run MP4Run
	if strings.HasPrefix(rep, "a") {
		first := (begin*dashAScale/90000 + dashATick - 1) / dashATick
		end := ((begin+segTicks)*dashAScale/90000 + dashATick - 1) / dashATick
		run = MP4Run{ID: 1, DTS: d.offsets(true, k)*dashAScale + first*dashATick}
		for f := first; f < end; f++ {
			data := append(append([]byte{0x21}, DASHMark(shown+f*dashATick*90000/dashAScale)...), bytes.Repeat([]byte{0x5A}, 56)...)
			run.Samples = append(run.Samples, MP4Sample{Dur: dashATick, Data: data})
		}
	} else {
		size := d.Frame
		if size <= 0 {
			size = 400
		}
		if rep == "v2" {
			size *= 3
		}
		first := begin * dashVScale / 90000 / dashVTick
		n := segTicks * dashVScale / 90000 / dashVTick
		run = MP4Run{ID: 1, DTS: d.offsets(false, k)*dashVScale + first*dashVTick}
		for f := first; f < first+n; f++ {
			typ, fill := byte(0x41), size
			if f == first {
				typ, fill = 0x65, size*3
			}
			nal := append(append([]byte{typ, 0x88}, DASHMark(shown+f*dashVTick*90000/dashVScale)...), bytes.Repeat([]byte{0xA5}, fill)...)
			run.Samples = append(run.Samples, MP4Sample{Dur: dashVTick, Data: NAL(nal...)})
		}
	}
	return append(Box("styp", []byte("msdh\x00\x00\x00\x00msdh")), FragmentMP4(run)...)
}

func dashInit(rep string) []byte {
	if strings.HasPrefix(rep, "a") {
		return InitMP4(MP4Track{ID: 1, Scale: dashAScale, Entry: MP4A()})
	}
	return InitMP4(MP4Track{ID: 1, Video: true, Scale: dashVScale, Entry: AVC1()})
}

// Register adds the routes to mux.
func (d *DASH) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /dash/now", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(d.now().UTC().Format("2006-01-02T15:04:05.000Z")))
	})
	mux.HandleFunc("HEAD /dash/now", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Date", d.now().UTC().Format(http.TimeFormat))
	})
	mux.HandleFunc("GET /dash/{mode}/{n}/{file...}", d.serve)
}

func (d *DASH) ttl() time.Duration {
	if d.TokenTTL > 0 {
		return d.TokenTTL
	}
	return 20 * time.Second
}

func (d *DASH) serve(w http.ResponseWriter, r *http.Request) {
	mode, file := r.PathValue("mode"), r.PathValue("file")
	if n, err := strconv.Atoi(r.PathValue("n")); err != nil || n < 0 {
		http.NotFound(w, r)
		return
	}
	if mode == "token" {
		if file != "manifest.mpd" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/dash/tok-%d.%d/%s/manifest.mpd", d.epoch.Load(), time.Now().UnixMilli(), r.PathValue("n")), http.StatusFound)
		return
	}
	if tok, ok := strings.CutPrefix(mode, "tok-"); ok {
		e, at, _ := strings.Cut(tok, ".")
		epoch, err1 := strconv.ParseInt(e, 10, 64)
		ms, err2 := strconv.ParseInt(at, 10, 64)
		if err1 != nil || err2 != nil || epoch != d.epoch.Load() || time.Since(time.UnixMilli(ms)) >= d.ttl() {
			http.Error(w, "the token ran out", http.StatusForbidden)
			return
		}
		mode = "tok"
	}
	switch mode {
	case "number", "time", "periods", "edge", "tok", "drm", "static":
	default:
		http.NotFound(w, r)
		return
	}
	if file == "manifest.mpd" {
		d.Hits[0].Add(1)
		w.Header().Set("Content-Type", "application/dash+xml")
		if d.Skew != 0 {
			w.Header().Set("Date", d.now().UTC().Format(http.TimeFormat))
		}
		_, _ = w.Write([]byte(d.Manifest(mode)))
		return
	}
	// <rep>/init.mp4, <rep>/<number>.m4s, <rep>/t<time>.m4s, and with p<k>/ before the file on the periods route
	parts := strings.Split(file, "/")
	rep := parts[0]
	if rep != "v1" && rep != "v2" && rep != "a1" && rep != "a2" || len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	k, from := int64(0), int64(0)
	if mode == "periods" && len(parts) == 3 {
		n, err := strconv.ParseInt(strings.TrimPrefix(parts[1], "p"), 10, 64)
		if err != nil || n < 0 {
			http.NotFound(w, r)
			return
		}
		k, from, parts = n, n*dashPeriod, parts[1:]
	}
	if parts[1] == "init.mp4" {
		d.Hits[1].Add(1)
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(dashInit(rep))
		return
	}
	name, ok := strings.CutSuffix(parts[1], ".m4s")
	audio := strings.HasPrefix(rep, "a")
	var g int64
	if at, timed := strings.CutPrefix(name, "t"); timed {
		t, err := strconv.ParseUint(at, 10, 64)
		scale := uint64(dashVScale)
		if audio {
			scale = dashAScale
		}
		pto := d.offsets(audio, k) * scale
		if ok = ok && err == nil && t >= pto; ok {
			g = from + int64((t-pto)*uint64(time.Second)/scale/uint64(d.seg()))
		}
	} else {
		n, err := strconv.ParseInt(name, 10, 64)
		ok, g = ok && err == nil && n >= 1, n-1
	}
	last := d.edge()
	if mode == "static" {
		last = 5
	}
	if !ok || g < 0 || g >= last || mode == "periods" && g/dashPeriod != k {
		http.NotFound(w, r) // not written yet, or never
		return
	}
	d.Hits[2].Add(1)
	w.Header().Set("Content-Type", "video/mp4")
	_, _ = w.Write(d.piece(rep, g, from, k))
}

// Manifest is the manifest of a route now.
func (d *DASH) Manifest(mode string) string {
	seg := d.seg()
	began, edge := d.began(), d.edge()
	update := seg
	if mode == "number" {
		update = 15 * seg // nothing in it changes
	}
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	head := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" profiles="urn:mpeg:dash:profile:isoff-live:2011" minBufferTime="PT2S" `
	over := d.over.Load() && (mode == "number" || mode == "time")
	switch {
	case over:
		fmt.Fprintf(&sb, head+`type="static" mediaPresentationDuration="PT%.3fS">`+"\n", (time.Duration(edge) * seg).Seconds())
	case mode == "static":
		fmt.Fprintf(&sb, head+`type="static" mediaPresentationDuration="PT%.3fS">`+"\n", (5 * seg).Seconds())
	case mode == "edge":
		ahead := d.Ahead
		if ahead <= 0 {
			ahead = 1500 * time.Millisecond
		}
		began = began.Add(-ahead)
		fallthrough
	case mode == "tok":
		fmt.Fprintf(&sb, head+`type="dynamic" availabilityStartTime="%s" timeShiftBufferDepth="PT60S">`+"\n", began.UTC().Format("2006-01-02T15:04:05.000Z"))
	default:
		fmt.Fprintf(&sb, head+`type="dynamic" availabilityStartTime="%s" minimumUpdatePeriod="PT%.3fS" timeShiftBufferDepth="PT60S" suggestedPresentationDelay="PT%.3fS">`+"\n",
			began.UTC().Format("2006-01-02T15:04:05.000Z"), update.Seconds(), (3 * seg).Seconds())
	}
	if mode == "number" && !over {
		sb.WriteString(`  <UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-iso:2014" value="/dash/now"/>` + "\n")
	}
	// the representations of period k, which began at segment from and has the segments [lo, hi)
	period := func(k, from, lo, hi int64, attrs string) {
		fmt.Fprintf(&sb, "  <Period%s>\n", attrs)
		set := func(kind, more string, reps ...string) {
			audio := kind == "audio"
			scale, mime := uint64(dashVScale), "video/mp4"
			if audio {
				scale, mime = dashAScale, "audio/mp4"
			}
			pto := d.offsets(audio, k) * scale
			ticks := uint64(seg) * scale / uint64(time.Second)
			fmt.Fprintf(&sb, `    <AdaptationSet contentType="%s" mimeType="%s" segmentAlignment="true"%s>`+"\n", kind, mime, more)
			if mode == "drm" {
				sb.WriteString(`      <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/>` + "\n")
			}
			switch mode {
			case "number", "edge", "tok", "static":
				fmt.Fprintf(&sb, `      <SegmentTemplate timescale="%d" duration="%d" startNumber="1" presentationTimeOffset="%d" media="$RepresentationID$/$Number%%05d$.m4s" initialization="$RepresentationID$/init.mp4"/>`+"\n", scale, ticks, pto)
			default:
				dir := ""
				if mode == "periods" {
					dir = fmt.Sprintf("p%d/", k)
				}
				fmt.Fprintf(&sb, `      <SegmentTemplate timescale="%d" presentationTimeOffset="%d" media="$RepresentationID$/%st$Time$.m4s" initialization="$RepresentationID$/%sinit.mp4">`+"\n        <SegmentTimeline>\n", scale, pto, dir, dir)
				if !audio && hi > lo {
					fmt.Fprintf(&sb, `          <S t="%d" d="%d" r="%d"/>`+"\n", pto+uint64(lo-from)*ticks, ticks, hi-lo-1)
				}
				for g := lo; audio && g < hi; g++ { // whole frames: the segments differ in length
					first := (uint64(g-from)*ticks + dashATick - 1) / dashATick
					end := (uint64(g-from+1)*ticks + dashATick - 1) / dashATick
					fmt.Fprintf(&sb, `          <S t="%d" d="%d"/>`+"\n", pto+first*dashATick, (end-first)*dashATick)
				}
				sb.WriteString("        </SegmentTimeline>\n      </SegmentTemplate>\n")
			}
			for _, rep := range reps {
				sb.WriteString("      " + rep + "\n")
			}
			sb.WriteString("    </AdaptationSet>\n")
		}
		set("video", "",
			`<Representation id="v1" bandwidth="800000" codecs="avc1.42001e" width="640" height="360"/>`,
			`<Representation id="v2" bandwidth="2400000" codecs="avc1.42001e" width="1280" height="720"/>`)
		set("audio", ` lang="de"><Role schemeIdUri="urn:mpeg:dash:role:2011" value="alternate"/`,
			`<Representation id="a2" bandwidth="64000" codecs="mp4a.40.2" audioSamplingRate="48000"/>`)
		set("audio", ` lang="en"><Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/`,
			`<Representation id="a1" bandwidth="96000" codecs="mp4a.40.2" audioSamplingRate="48000"/>`)
		sb.WriteString("  </Period>\n")
	}
	switch mode {
	case "periods":
		for k := max(edge-dashShown, 0) / dashPeriod; k*dashPeriod < edge; k++ {
			from := k * dashPeriod
			period(k, from, max(from, edge-dashShown), min(from+dashPeriod, edge),
				fmt.Sprintf(` id="p%d" start="PT%.3fS"`, k, (time.Duration(from)*seg).Seconds()))
		}
	case "static":
		period(0, 0, 0, 5, ` id="p0" start="PT0S"`)
	default:
		period(0, 0, max(edge-dashShown, 0), edge, ` id="p0" start="PT0S"`)
	}
	sb.WriteString("</MPD>\n")
	return sb.String()
}
