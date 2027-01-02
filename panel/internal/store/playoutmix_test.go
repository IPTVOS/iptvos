package store

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func mixFile(row int64, video string, tracks ...string) []playoutCopy {
	c := playoutCopy{PlayoutFile: PlayoutFile{Row: row, FileID: fmt.Sprint("f", row), DurationMS: 3600000, Server: 1}, video: video, known: true, size: 1 << 30, height: 1080}
	for _, t := range tracks { // "aac:de"
		codec, lang := t, ""
		if i := len(t) - 3; i > 0 && t[i] == ':' {
			codec, lang = t[:i], t[i+1:]
		}
		c.tracks = append(c.tracks, playoutTrack{codec, lang})
	}
	return []playoutCopy{c}
}

func mixPlan(opts PlayoutOptions, states map[copyID]copyState, old bool, files ...[]playoutCopy) *PlayoutPlan {
	copies := map[int][]playoutCopy{}
	var order []int
	for i, f := range files {
		copies[i] = f
		order = append(order, i)
	}
	if states == nil {
		states = map[copyID]copyState{}
	}
	return planPlayout(copies, order, []int{1}, 0, true, playoutMix{opts: opts, states: states, can: map[int]bool{1: !old}})
}

func reasons(p *PlayoutPlan) string {
	out := ""
	for i := range p.Order {
		f := p.Files[i]
		why := f.Reason
		if why == "" {
			why = "plays"
			if f.Copy != "" {
				why = "copy " + f.Copy
			}
		}
		out += fmt.Sprintf("%s%v%v ", why, f.Audio, f.Notes)
	}
	return out
}

// TestPlayoutWithoutAFormat: a channel without a format plays as before: the
// first title's codecs count, the others are left out, nothing is sent about
// tracks and no copy is wanted.
func TestPlayoutWithoutAFormat(t *testing.T) {
	p := mixPlan(PlayoutOptions{}, nil, false, mixFile(1, "h264", "aac:de", "aac:en"), mixFile(2, "hevc", "aac"), mixFile(3, "h264", "ac3"), mixFile(4, "h264", "aac"))
	if got, want := reasons(p), "plays[][] codec[][] codec[][] plays[][] "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if len(p.Wants()) != 0 || p.Format != "" {
		t.Errorf("copies wanted %v, format %q", p.Wants(), p.Format)
	}
}

// TestPlayoutFormat: with a format a title that differs waits for its copy,
// plays as the copy once that is ready, and says so when it failed; what no
// copy can be made of is left out.
func TestPlayoutFormat(t *testing.T) {
	files := [][]playoutCopy{mixFile(1, "h264", "aac"), mixFile(2, "hevc", "aac"), mixFile(3, "h264", "ac3"), mixFile(4, "h264", "aac"), mixFile(5, "h264", "dts")}
	states := map[copyID]copyState{}
	p := mixPlan(PlayoutOptions{Format: FormatAuto}, states, false, files...)
	if got, want := reasons(p), "plays[][] preparing[][] preparing[][] plays[][] preparing[][] "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if p.Format != "h264/aac" {
		t.Errorf("format %q", p.Format)
	}
	w := p.Wants()
	if len(w) != 3 || w[0].Key != "h264-aac-0" || w[0].Video != "h264" || w[0].Audio != "aac" {
		t.Fatalf("wants %+v", w)
	}
	states[copyID{2, "h264-aac-0"}] = copyState{state: "ready", ms: 3599000, size: 5 << 20}
	states[copyID{3, "h264-aac-0"}] = copyState{state: "failed"}
	states[copyID{5, "h264-aac-0"}] = copyState{state: "building", percent: 40}
	p = mixPlan(PlayoutOptions{Format: "h264/aac"}, states, false, files...)
	if got, want := reasons(p), "plays[][] copy h264-aac-0[][] copy_failed[][] plays[][] preparing[][] "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if f := p.Files[1]; f.DurationMS != 3599000 || p.Files[4].Percent != 40 {
		t.Errorf("the copy's length %d, percent %d", f.DurationMS, p.Files[4].Percent)
	}
	m := p.Mix()
	if m.Copies != 3 || m.Preparing != 1 || m.Failed != 1 || m.Common != "h264/aac" || !m.CanCopy {
		t.Errorf("mix %+v", m)
	}
	if len(m.Choices) != 4 || m.Choices[0].Format != "h264/aac" || m.Choices[0].Copies != 3 || m.Choices[0].Titles != 2 {
		t.Errorf("choices %+v", m.Choices)
	}
	// a format no copy can be made for: the others are left out, as without one
	p = mixPlan(PlayoutOptions{Format: "hevc/aac"}, nil, false, files...)
	if got, want := reasons(p), "no_copy[][] plays[][] no_copy[][] no_copy[][] no_copy[][] "; got != want {
		t.Errorf("hevc: got %q, want %q", got, want)
	}
	// an older agent makes no copies: what most have plays, the others are left out
	p = mixPlan(PlayoutOptions{Format: "h264/aac", Lang: "de"}, states, true, files...)
	if got, want := reasons(p), "plays[][] old_server[][] old_server[][] plays[][] old_server[][] "; got != want {
		t.Errorf("older agent: got %q, want %q", got, want)
	}
	if len(p.Wants()) != 0 {
		t.Errorf("older agent: copies wanted %v", p.Wants())
	}
}

// TestPlayoutLanguage: the track in the channel's language plays, else the
// first one with a remark; the second language is carried only when every
// title has it.
func TestPlayoutLanguage(t *testing.T) {
	files := [][]playoutCopy{mixFile(1, "h264", "aac:en", "aac:de"), mixFile(2, "h264", "aac:de", "aac:en"), mixFile(3, "h264", "aac:fr")}
	p := mixPlan(PlayoutOptions{Lang: "de"}, nil, false, files...)
	if got, want := reasons(p), "plays[1][] plays[][] plays[][lang] "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	p = mixPlan(PlayoutOptions{Lang: "de", Lang2: "en"}, nil, false, files...)
	if p.Second || p.SecondMissing != 1 {
		t.Errorf("second %v, missing %d", p.Second, p.SecondMissing)
	}
	if got, want := reasons(p), "plays[1][] plays[][] plays[][lang] "; got != want {
		t.Errorf("second left out: got %q, want %q", got, want)
	}
	p = mixPlan(PlayoutOptions{Lang: "de", Lang2: "en"}, nil, false, files[:2]...)
	if !p.Second || p.SecondMissing != 0 {
		t.Errorf("second %v, missing %d", p.Second, p.SecondMissing)
	}
	if got, want := reasons(p), "plays[1 0][] plays[0 1][] "; got != want {
		t.Errorf("second carried: got %q, want %q", got, want)
	}
	// with a format the track in the language decides what a title is, and its copy has that track
	files = [][]playoutCopy{mixFile(1, "h264", "aac:en", "ac3:de"), mixFile(2, "h264", "aac:de")}
	p = mixPlan(PlayoutOptions{Format: "h264/aac", Lang: "de"}, nil, false, files...)
	if w := p.Wants(); len(w) != 1 || w[0].Key != "h264-aac-1" || !slices.Equal(w[0].Tracks, []int{1}) {
		t.Errorf("wants %+v", w)
	}
	m := p.Mix()
	if len(m.Languages) != 2 || m.Languages[0] != (PlayoutLang{"de", 2}) {
		t.Errorf("languages %+v", m.Languages)
	}
}

// TestCopyBytes: a copy whose picture is copied is about as large as the
// file; an encoded one follows its length and size.
func TestCopyBytes(t *testing.T) {
	c := mixFile(1, "h264", "ac3")[0]
	if got := copyBytes(&c, "h264", 1); got != 1<<30 {
		t.Errorf("picture copied: %d", got)
	}
	c.video = "hevc"
	if got, want := copyBytes(&c, "h264", 1), int64(3600*(5000+192)*1000/8); got != want {
		t.Errorf("encoded: %d, want %d", got, want)
	}
}

// TestShuffled: every round has every title once, no title plays twice in a
// row where rounds meet or where the list starts over, the order is the same
// every time, and titles with a fixed time stay out of it.
func TestShuffled(t *testing.T) {
	for _, n := range []int{3, 4, 7, 50, 700, 4999} {
		order, keys := make([]int, n), map[int]string{}
		for i := range order {
			order[i], keys[i] = i, fmt.Sprint("m", i)
		}
		out := shuffled(order, keys, nil, 42)
		rounds := len(out) / n
		if len(out)%n != 0 || rounds < 1 || len(out) > 5000 || n <= 500 && rounds != shuffleRounds {
			t.Fatalf("%d titles: %d places", n, len(out))
		}
		for r := 0; r < rounds; r++ {
			seen := map[int]bool{}
			for _, pos := range out[r*n : (r+1)*n] {
				seen[pos] = true
			}
			if len(seen) != n {
				t.Fatalf("%d titles: round %d has %d of them", n, r, len(seen))
			}
		}
		for i := range out {
			if out[i] == out[(i+1)%len(out)] {
				t.Fatalf("%d titles: %d twice in a row at %d", n, out[i], i)
			}
		}
		if !slices.Equal(out, shuffled(order, keys, nil, 42)) {
			t.Fatalf("%d titles: another order the second time", n)
		}
		if n > 4 && rounds > 1 && slices.Equal(out[:n], out[n:2*n]) {
			t.Fatalf("%d titles: the second round is the first", n)
		}
		if n > 4 && slices.Equal(out, shuffled(order, keys, nil, 43)) {
			t.Fatalf("%d titles: the same order with another seed", n)
		}
	}
	// a title that joins leaves the others in their order
	order, keys := []int{0, 1, 2, 3, 4, 5}, map[int]string{0: "a", 1: "b", 2: "c", 3: "d", 4: "e", 5: "f"}
	before := shuffled(order[:5], keys, nil, 7)[:5]
	after := slices.DeleteFunc(shuffled(order, keys, nil, 7)[:6], func(p int) bool { return p == 5 })
	if !slices.Equal(before, after) {
		t.Errorf("first round before %v, after without the new one %v", before, after)
	}
	// fixed times are listed once, in front
	out := shuffled(order, keys, map[int]PlayoutTime{2: {At: "20:15"}}, 7)
	if out[0] != 2 || len(out) != 1+5*shuffleRounds || slices.Contains(out[1:], 2) {
		t.Errorf("with a fixed time: %v", out[:8])
	}
	// two titles cannot be shuffled without a repeat
	if out := shuffled(order[:2], keys, nil, 7); !slices.Equal(out, order[:2]) {
		t.Errorf("two titles: %v", out)
	}
}

// TestAnchored: when the list changes, the title on air goes on where it is.
func TestAnchored(t *testing.T) {
	min := int64(60000)
	epoch := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	was := []PlayingTitle{{"a", 10 * min}, {"b", 20 * min}, {"c", 30 * min}}
	at := epoch.Add(60*time.Minute + 17*time.Minute) // the second round, 7 minutes into b
	playing := func(list []PlayingTitle, epoch time.Time) (string, time.Duration) {
		var cycle int64
		for _, x := range list {
			cycle += x.MS
		}
		off := at.Sub(epoch).Milliseconds() % cycle
		for _, x := range list {
			if off < x.MS {
				return x.Key, time.Duration(off) * time.Millisecond
			}
			off -= x.MS
		}
		return "", 0
	}
	for name, c := range map[string]struct {
		now  []PlayingTitle
		key  string
		into time.Duration
	}{
		"one added in front":     {[]PlayingTitle{{"x", 45 * min}, {"a", 10 * min}, {"b", 20 * min}, {"c", 30 * min}}, "b", 7 * time.Minute},
		"one added at the end":   {[]PlayingTitle{{"a", 10 * min}, {"b", 20 * min}, {"c", 30 * min}, {"x", 45 * min}}, "b", 7 * time.Minute},
		"the one before is gone": {[]PlayingTitle{{"b", 20 * min}, {"c", 30 * min}}, "b", 7 * time.Minute},
		"it is gone itself":      {[]PlayingTitle{{"a", 10 * min}, {"c", 30 * min}}, "c", 0},
		"another order":          {[]PlayingTitle{{"c", 30 * min}, {"b", 20 * min}, {"a", 10 * min}}, "b", 7 * time.Minute},
		"it is shorter now":      {[]PlayingTitle{{"a", 10 * min}, {"b", 5 * min}, {"c", 30 * min}}, "c", 0},
		"all others":             {[]PlayingTitle{{"x", 10 * min}, {"y", 10 * min}}, "x", 0},
	} {
		e, ok := anchored(was, c.now, epoch, at)
		if !ok || e.After(at) {
			t.Errorf("%s: %v %v", name, e, ok)
			continue
		}
		if key, into := playing(c.now, e); key != c.key || into != c.into {
			t.Errorf("%s: plays %s at %v, want %s at %v", name, key, into, c.key, c.into)
		}
	}
	// a shuffled list names a title several times: the place nearest to where it played
	was = []PlayingTitle{{"a", min}, {"b", min}, {"c", min}, {"b", min}, {"a", min}, {"c", min}}
	now := append([]PlayingTitle{{"x", min}}, was...)
	at = epoch.Add(3*time.Minute + 30*time.Second) // the second b
	e, _ := anchored(was, now, epoch, at)
	if got := at.Sub(e); got != 4*time.Minute+30*time.Second {
		t.Errorf("a title that is there twice: %v into the list", got)
	}
	if _, ok := anchored(was, nil, epoch, at); ok {
		t.Error("an empty list has nothing to keep")
	}
	if _, ok := anchored([]PlayingTitle{{"a", 0}}, was, epoch, at); ok {
		t.Error("a length that is not known has nothing to keep")
	}
}

func TestValidPlayoutFormat(t *testing.T) {
	for f, want := range map[string]bool{"h264/aac": true, "hevc/eac3": true, "h264/": true, "auto": true, "": false, "h264": false, "/aac": false, "H264/aac": false, "h264/a c": false, "h264/aac/x": false} {
		if ValidPlayoutFormat(f) != want {
			t.Errorf("%q: %v", f, !want)
		}
	}
}
