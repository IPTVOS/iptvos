package source

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func mpd(t testing.TB, body string) *dashView {
	t.Helper()
	base, _ := url.Parse("http://source.example/live/a/manifest.mpd?tok=1")
	v, err := parseMPD([]byte(body), base)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func addresses(segs []dashSeg) (out []string) {
	for _, s := range segs {
		a := s.uri.String()
		if s.size >= 0 {
			a += fmt.Sprintf(" %d+%d", s.off, s.size)
		}
		out = append(out, a)
	}
	return out
}

// TestMPDAddressing: every way a manifest names its segments, with BaseURL
// at each level, inherited attributes and number formats.
func TestMPDAddressing(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC) // a minute after the start
	v := mpd(t, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S"
  timeShiftBufferDepth="PT20S" suggestedPresentationDelay="P0Y0M0DT0H0M6.000S">
 <BaseURL>http://cdn.example/root/</BaseURL>
 <Location>http://other.example/next.mpd</Location>
 <Period id="p1" start="PT10S">
  <BaseURL>p1/</BaseURL>
  <SegmentTemplate timescale="1000" startNumber="5"/>
  <AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.640028">
   <BaseURL>video/</BaseURL>
   <SegmentTemplate duration="4000" media="$RepresentationID$/$Number%05d$_$Bandwidth$.m4s?x=$$" initialization="$RepresentationID$/init.mp4"/>
   <Representation id="hd" bandwidth="3000000" width="1920" height="1080"><BaseURL>q/</BaseURL></Representation>
  </AdaptationSet>
  <AdaptationSet mimeType="audio/mp4" codecs="mp4a.40.2" lang="en">
   <SegmentTemplate media="a/$Time$.m4s" initialization="a/i.mp4" presentationTimeOffset="90000" timescale="48000">
    <SegmentTimeline><S t="90000" d="96000" r="2"/><S d="48000"/><S t="500000" d="96000" r="-1"/></SegmentTimeline>
   </SegmentTemplate>
   <Representation id="en" bandwidth="96000"/>
  </AdaptationSet>
 </Period>
</MPD>`)
	if v.static || v.update != 2*time.Second || v.depth != 20*time.Second || v.delay != 6*time.Second || v.location.String() != "http://other.example/next.mpd" || len(v.periods) != 1 {
		t.Fatalf("%+v", v)
	}
	p := v.periods[0]
	video, _ := p.pick(false, 0, dashChoice{})
	segs, clock, err := video.segments(v, at, 64)
	if err != nil || !clock || video.width != 1920 || video.height != 1080 {
		t.Fatal(err, clock, video)
	}
	// 50 s of the period passed: 12 whole segments of 4 s, of which the ones that lie wholly in the last 20 s
	// are there (the ninth to the twelfth; numbers from 5)
	want := []string{"http://cdn.example/root/p1/video/q/hd/00013_3000000.m4s?x=$", "http://cdn.example/root/p1/video/q/hd/00016_3000000.m4s?x=$"}
	if got := addresses(segs); len(got) != 4 || got[0] != want[0] || got[3] != want[1] {
		t.Fatalf("%q", got)
	}
	if s := segs[0]; s.init.uri.String() != "http://cdn.example/root/p1/video/q/hd/init.mp4" || s.dur != 4*time.Second || s.at != 42*time.Second || s.shift != 10*90000 || s.id != 8 {
		t.Fatalf("%+v", s)
	}
	audio, _ := p.pick(true, 0, dashChoice{})
	segs, clock, err = audio.segments(v, at, 64)
	if err != nil || clock {
		t.Fatal(err, clock)
	}
	// three of 2 s, one of 1 s, then after a hole as many of 2 s as fit until now: (50 s + 90000 - 500000) / 96000 = 20
	if n := len(segs); n != 24 || segs[3].dur != time.Second || segs[3].disc || !segs[4].disc || segs[5].disc {
		t.Fatalf("%d segments: %q", len(segs), addresses(segs))
	}
	if s := segs[4]; s.uri.String() != "http://cdn.example/root/p1/a/500000.m4s" || s.id != 500000 || s.shift != 10*90000-90000*90000/48000 || s.at != 10*time.Second+time.Duration(410000)*time.Second/48000 {
		t.Fatalf("%+v", s.hlsSegment)
	}
	if last, _, _ := audio.segments(v, at, 3); len(last) != 3 || last[2].uri.String() != segs[23].uri.String() {
		t.Fatalf("%q", addresses(last))
	}

	// a list with byte ranges, and a file of its own (static)
	v = mpd(t, `<MPD type="static" mediaPresentationDuration="PT1M"><Period>
  <AdaptationSet contentType="video"><Representation id="v" bandwidth="1" mimeType="video/mp4">
   <SegmentList duration="10"><Initialization sourceURL="v.mp4" range="0-99"/>
    <SegmentURL media="v.mp4" mediaRange="100-199"/><SegmentURL media="v.mp4" mediaRange="200-499"/></SegmentList></Representation></AdaptationSet>
  <AdaptationSet contentType="audio"><Representation id="a" bandwidth="1" mimeType="audio/mp4"><BaseURL>sound.mp4</BaseURL>
   <SegmentBase indexRange="100-200"><Initialization range="0-99"/></SegmentBase></Representation></AdaptationSet>
 </Period></MPD>`)
	p = v.periods[0]
	video, _ = p.pick(false, 0, dashChoice{})
	segs, _, err = video.segments(v, at, 64)
	if got := addresses(segs); err != nil || strings.Join(got, ",") != "http://source.example/live/a/v.mp4 100+100,http://source.example/live/a/v.mp4 200+300" || segs[0].init.id() != "http://source.example/live/a/v.mp4 0 100" {
		t.Fatal(err, got)
	}
	audio, _ = p.pick(true, 0, dashChoice{})
	segs, _, err = audio.segments(v, at, 64)
	if got := addresses(segs); err != nil || len(got) != 1 || got[0] != "http://source.example/live/a/sound.mp4" || segs[0].dur != time.Minute {
		t.Fatal(err, got)
	}
}

// TestMPDPick: which representation plays.
func TestMPDPick(t *testing.T) {
	v := mpd(t, `<MPD type="static"><Period>
 <AdaptationSet contentType="video" codecs="avc1.4d401f"><EssentialProperty schemeIdUri="http://dashif.org/guidelines/trickmode" value="1"/><Representation id="trick" bandwidth="9000000"/></AdaptationSet>
 <AdaptationSet contentType="video" codecs="hvc1.2.4.L150"><ContentProtection schemeIdUri="urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed"/><Representation id="uhd" bandwidth="8000000"/></AdaptationSet>
 <AdaptationSet contentType="video" codecs="av01.0.08M.08"><Representation id="av1" bandwidth="7000000"/></AdaptationSet>
 <AdaptationSet contentType="video" codecs="avc1.4d401f">
  <Representation id="low" bandwidth="500000"/><Representation id="high" bandwidth="4000000"/><Representation id="mid" bandwidth="1500000"/></AdaptationSet>
 <AdaptationSet contentType="audio" codecs="mp4a.40.2" lang="fr"><Role schemeIdUri="urn:mpeg:dash:role:2011" value="dub"/><Representation id="fr" bandwidth="128000"/></AdaptationSet>
 <AdaptationSet contentType="audio" codecs="ec-3" lang="en"><Representation id="en-dd" bandwidth="192000"/></AdaptationSet>
 <AdaptationSet contentType="audio" codecs="mp4a.40.2" lang="en"><Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>
  <Representation id="en-lo" bandwidth="64000"/><Representation id="en-hi" bandwidth="128000"/></AdaptationSet>
 <AdaptationSet contentType="text" mimeType="application/ttml+xml"><Representation id="sub" bandwidth="1000"/></AdaptationSet>
</Period></MPD>`)
	p := v.periods[0]
	for _, c := range []struct {
		audio bool
		limit int64
		was   dashChoice
		want  string
	}{
		{false, 0, dashChoice{}, "high"}, {false, 2_000_000, dashChoice{}, "mid"}, {false, 1000, dashChoice{}, "low"},
		{false, 0, dashChoice{set: true, id: "mid", bandwidth: 1500000}, "mid"}, {false, 0, dashChoice{set: true, id: "other", bandwidth: 500000}, "low"},
		{false, 0, dashChoice{set: true, id: "gone", bandwidth: 1}, "high"},
		{true, 0, dashChoice{}, "en-hi"}, {true, 0, dashChoice{set: true, id: "fr", lang: "fr", bandwidth: 128000}, "fr"},
	} {
		if r, why := p.pick(c.audio, c.limit, c.was); r == nil || r.id != c.want {
			t.Errorf("%+v: %v %q", c, r, why)
		}
	}
	// only what cannot be read: the reason, the encryption first
	v = mpd(t, `<MPD type="static"><Period>
 <AdaptationSet contentType="video" codecs="av01.0.08M.08"><Representation id="av1" bandwidth="7000000"/></AdaptationSet>
 <AdaptationSet contentType="video" codecs="avc1.4d401f"><Representation id="drm" bandwidth="1"><ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/></Representation></AdaptationSet>
</Period></MPD>`)
	if r, why := v.periods[0].pick(false, 0, dashChoice{}); r != nil || !strings.Contains(why, "encrypted") {
		t.Fatalf("%v %q", r, why)
	}
	if r, why := v.periods[0].pick(true, 0, dashChoice{}); r != nil || why != "" {
		t.Fatalf("%v %q", r, why)
	}
}

// TestMPDLimits: what a manifest may not be.
func TestMPDLimits(t *testing.T) {
	base, _ := url.Parse("http://source.example/a.mpd")
	for name, body := range map[string]string{
		"deep":     strings.Repeat("<a>", 40) + strings.Repeat("</a>", 40),
		"many":     "<MPD>" + strings.Repeat("<Period/>", mpdMaxElements) + "</MPD>",
		"doctype":  `<!DOCTYPE MPD [<!ENTITY a "b">]><MPD/>`,
		"entity":   `<MPD><BaseURL>&unknown;</BaseURL></MPD>`,
		"other":    `<smil/>`,
		"cut":      `<MPD><Period>`,
		"too long": "<MPD>" + strings.Repeat(" ", mpdMaxBytes) + "</MPD>",
	} {
		if _, err := parseMPD([]byte(body), base); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	// a timeline that names more segments than anyone lists
	v := mpd(t, `<MPD type="dynamic" availabilityStartTime="1970-01-01T00:00:00Z"><Period start="PT0S"><AdaptationSet contentType="video"><Representation id="v" bandwidth="1">
 <SegmentTemplate media="$Time$.m4s" timescale="10"><SegmentTimeline><S t="0" d="20" r="9999999"/><S d="20" r="-1"/></SegmentTimeline></SegmentTemplate></Representation></AdaptationSet></Period></MPD>`)
	began := time.Now()
	segs, _, err := v.periods[0].reps[0].segments(v, time.Now(), dashWindow)
	if err != nil || len(segs) != dashWindow || time.Since(began) > time.Second {
		t.Fatal(err, len(segs), time.Since(began))
	}
	v.static = true
	if _, _, err := v.periods[0].reps[0].segments(v, time.Now(), dashWindow); KindOf(err) != KindDead {
		t.Fatal(err)
	}
	for in, want := range map[string]time.Duration{"PT1H2M3.5S": time.Hour + 2*time.Minute + 3500*time.Millisecond, "P1DT1S": 24*time.Hour + time.Second, "PT0S": 0, "PT0.04S": 40 * time.Millisecond} {
		if got, ok := xsDuration(in); !ok || got != want {
			t.Errorf("%s: %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "P", "1S", "PT1X", "PT", "P1H", "PT1e9S", "-PT1S"} {
		if got, ok := xsDuration(in); ok {
			t.Errorf("%q read as %v", in, got)
		}
	}
}

// TestDASHNumbers: a segment keeps its number from one manifest to the next.
func TestDASHNumbers(t *testing.T) {
	list := func(period string, ids ...int64) (out []dashSeg) {
		for _, id := range ids {
			out = append(out, dashSeg{period: period, id: id, at: time.Duration(id) * time.Second, hlsSegment: hlsSegment{dur: 2 * time.Second}})
		}
		return out
	}
	numbers := func(segs []dashSeg) (out []int64) {
		for _, s := range segs {
			out = append(out, s.seq)
		}
		return out
	}
	var n dashNumbers
	for i, c := range []struct {
		segs []dashSeg
		want []int64
	}{
		{list("a", 10, 12, 14), []int64{100, 101, 102}},
		{list("a", 12, 14, 16), []int64{101, 102, 103}},                     // moved on
		{list("a", 10, 12, 14), []int64{100, 101, 102}},                     // an older copy: the numbers it had
		{list("a", 14, 16, 18), []int64{102, 103, 104}},                     // (the state stayed)
		{list("a", 20, 22), []int64{105, 106}},                              // no segment shared, none missing
		{list("a", 30, 32), []int64{108, 109}},                              // time is missing: one number left out
		{append(list("a", 32), list("b", 0, 2)...), []int64{109, 110, 111}}, // another period
		{list("b", 50, 52), []int64{113, 114}},
		{list("c", 4, 6, 8), []int64{110 - dashAgain, 111 - dashAgain, 112 - dashAgain}}, // before all of it: a packager that began again
	} {
		n.number(c.segs, 100)
		if got := numbers(c.segs); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Fatalf("list %d: %v, want %v", i, got, c.want)
		}
	}
}

// FuzzMPD: no manifest makes the reader panic, hang or list more segments
// than it reads.
func FuzzMPD(f *testing.F) {
	d := &tstest.DASH{}
	for _, mode := range []string{"number", "time", "periods", "drm", "static"} {
		f.Add([]byte(d.Manifest(mode)), int64(0))
	}
	f.Add([]byte(`<MPD type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z"><Period><SegmentList duration="1"><SegmentURL media="a" mediaRange="0-1"/></SegmentList><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1"><SegmentBase indexRange="0-1"/></Representation><Representation id="2" bandwidth="2"><SegmentTemplate media="$Number%09d$$Time$" duration="1" timescale="0"><SegmentTimeline><S t="18446744073709551615" d="1" r="-1"/></SegmentTimeline></SegmentTemplate></Representation></AdaptationSet></Period></MPD>`), int64(1))
	base, _ := url.Parse("http://source.example/a/b.mpd")
	f.Fuzz(func(t *testing.T, body []byte, limit int64) {
		v, err := parseMPD(body, base)
		if err != nil {
			return
		}
		now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
		for _, p := range v.periods {
			for _, audio := range []bool{false, true} {
				if r, _ := p.pick(audio, limit, dashChoice{}); r != nil && r.refuse != "" {
					t.Fatalf("a representation that cannot be read was chosen: %s", r.refuse)
				}
			}
			for _, r := range p.reps {
				segs, _, err := r.segments(v, now, dashWindow)
				if err == nil && !v.static && len(segs) > dashWindow || len(segs) > dashMaxStatic {
					t.Fatalf("%d segments", len(segs))
				}
				for _, s := range segs {
					if s.uri == nil || s.dur < 0 && !r.whole {
						t.Fatalf("segment %+v", s.hlsSegment)
					}
				}
			}
		}
		var n dashNumbers
		for _, p := range v.periods {
			for _, r := range p.reps {
				segs, _, _ := r.segments(v, now, dashWindow)
				n.number(segs, 1)
				for i := 1; i < len(segs); i++ {
					if segs[i].seq != segs[i-1].seq+1 {
						t.Fatal("numbers with a hole")
					}
				}
			}
		}
	})
}
