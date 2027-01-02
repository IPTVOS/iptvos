package store

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// lineOf makes titles of "a10 b20 n5@20:15": a key, its minutes, a fixed time.
func lineOf(s string) (out []PlayingTitle) {
	for i, w := range strings.Fields(s) {
		var t PlayingTitle
		w, t.At, _ = strings.Cut(w, "@")
		t.Key = w[:1]
		var m int64
		fmt.Sscan(w[1:], &m)
		t.MS, t.Row, t.Pos = m*60000, int64(w[0]), i
		out = append(out, t)
	}
	return out
}

func shows(l PlayoutLine, from time.Time, n int) string {
	out := ""
	for _, a := range l.Airings(from, from.Add(1000*time.Hour), n) {
		out += fmt.Sprintf("%s %s-%s, ", a.Key, a.Start.Format("15:04"), a.Stop.Format("15:04"))
	}
	return strings.TrimSuffix(out, ", ")
}

// TestChangedListGoesOn: when the list changes, what is on air stays where it
// is, and the rest follows it: in the guide as on the server.
func TestChangedListGoesOn(t *testing.T) {
	noon := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	at := noon.Add(77 * time.Minute) // the second round: b since 13:10, until 13:30
	for name, c := range map[string]struct {
		was, now string
		other    bool // another server takes over
		old      bool // an agent that starts again with a new list
		want     string
	}{
		"added in front":                   {"a10 b20 c30", "x45 a10 b20 c30", false, false, "b 13:10-13:30, c 13:30-14:00, x 14:00-14:45"},
		"added behind it":                  {"a10 b20 c30", "a10 b20 x5 c30", false, false, "b 13:10-13:30, x 13:30-13:35, c 13:35-14:05"},
		"the one before is gone":           {"a10 b20 c30", "b20 c30", false, false, "b 13:10-13:30, c 13:30-14:00, b 14:00-14:20"},
		"it is gone itself":                {"a10 b20 c30", "a10 c30", false, false, "b 13:10-13:30, c 13:30-14:00, a 14:00-14:10"},
		"it is gone, and the next one too": {"a10 b20 c30 d5", "a10 d5", false, false, "a 13:15-13:25, d 13:25-13:30, a 13:30-13:40"},
		"another order":                    {"a10 b20 c30", "c30 b20 a10", false, false, "b 13:10-13:30, a 13:30-13:40, c 13:40-14:10"},
		"another file, shorter":            {"a10 b20 c30", "a10 b5 c30", false, false, "b 13:10-13:30, c 13:30-14:00, a 14:00-14:10"},
		"all others":                       {"a10 b20 c30", "x10 y10", false, false, "b 13:10-13:30, x 13:30-13:40, y 13:40-13:50"},
		"gone, an agent that starts again": {"a10 b20 c30", "a10 c30", false, true, "c 13:17-13:47, a 13:47-13:57, c 13:57-14:27"},
		"gone on another server":           {"a10 b20 c30", "a10 c30", true, false, "c 13:10-13:40, a 13:40-13:50, c 13:50-14:20"},
		"there on another server":          {"a10 b20 c30", "a10 b21 c30", true, false, "b 13:10-13:31, c 13:31-14:01, a 14:01-14:11"},
		"a fixed time comes":               {"a10 b20 c30", "a10 b20 c30 n5@13:25", false, false, "b 13:10-13:25, n 13:25-13:30, b 13:30-13:50"},
		"one comes after it":               {"a10 b20 c30", "a10 b20 c30 n5@14:10", false, false, "b 13:10-13:30, c 13:30-14:00, a 14:00-14:10"},
		"one that is over today":           {"a10 b20 c30", "a10 b20 c30 n5@13:15", false, false, "b 13:10-13:30, c 13:30-14:00, a 14:00-14:10"},
		"gone and a fixed time":            {"a10 b20 c30", "a10 c30 n5@13:25", false, false, "b 13:10-13:25, n 13:25-13:30, c 13:30-14:00"},
		"a fixed time on another server":   {"a10 b20 c30", "a10 b20 c30 n5@13:25", true, false, "b 13:10-13:25, n 13:25-13:30, b 13:30-13:50"},
	} {
		was := PlayoutLine{Epoch: noon, Zone: "UTC", List: lineOf(c.was)}
		if name == "it is gone, and the next one too" { // 13:17 is the second round of 65 minutes
			c.want = "b 13:15-13:35, d 13:35-13:40, a 13:40-13:50"
		}
		now := was.then(lineOf(c.now), "UTC", !c.other, !c.old, at)
		if got := shows(now, at, 3); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
		// what aired before stays in the guide, and nothing is missing or there twice
		end := noon
		for _, a := range now.Airings(noon, at.Add(5*time.Hour), 1000) {
			if !a.Start.Equal(end) {
				t.Errorf("%s: %s begins at %v, the one before ended at %v", name, a.Key, a.Start, end)
			}
			end = a.Stop
		}
	}

	// taken away again: the film goes on to its end
	was := PlayoutLine{Epoch: noon, Zone: "UTC", List: lineOf("a10 b20 c30")}
	timed := was.then(lineOf("a10 b20 c30 n5@13:25"), "UTC", true, true, at)
	plain := timed.then(lineOf("a10 b20 c30"), "UTC", true, true, at.Add(3*time.Minute))
	if got := shows(plain, at, 3); got != "b 13:10-13:30, c 13:30-14:00, a 14:00-14:10" || plain.Lead != nil || !plain.Epoch.Equal(noon.Add(time.Hour)) {
		t.Errorf("without the fixed time: %s", got)
	}
	// titles that share a fixed time take turns over a change
	was = PlayoutLine{Epoch: noon, Zone: "UTC", List: lineOf("a60 m5@12:30 n5@12:30")}
	day2 := noon.Add(25 * time.Hour) // m was on today and n is tomorrow's: day two's was n
	now := was.then(lineOf("x7 a60 m5@12:30 n5@12:30"), "UTC", true, true, noon.Add(time.Hour))
	got := now.Airings(day2.Add(-time.Hour), day2, 100)
	if !slices.ContainsFunc(got, func(a Airing) bool { return a.Key == "n" && a.Start.Equal(noon.Add(24*time.Hour+30*time.Minute)) }) {
		t.Errorf("the second day at 12:30: %+v", got)
	}
	// nothing is known: nothing is moved
	if l := was.then(nil, "", true, true, noon); !l.Epoch.Equal(noon) || l.Lead != nil {
		t.Errorf("an empty list: %+v", l)
	}
	if l := (&PlayoutLine{Epoch: noon, List: lineOf("a0 b5")}).then(lineOf("b5"), "", true, true, at); !l.Epoch.Equal(noon) || l.Lead != nil {
		t.Errorf("a length that is not known: %+v", l)
	}
}

// TestShuffledListGoesOn: a shuffled list names a title several times: the
// place nearest to where it played goes on.
func TestShuffledListGoesOn(t *testing.T) {
	noon := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	was := PlayoutLine{Epoch: noon, List: lineOf("a1 b1 c1 b1 a1 c1")}
	now := was.then(lineOf("x1 a1 b1 c1 b1 a1 c1"), "", true, true, noon.Add(3*time.Minute+30*time.Second))
	if got, want := shows(now, noon.Add(3*time.Minute+30*time.Second), 3), "b 12:03-12:04, a 12:04-12:05, c 12:05-12:06"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// TestManyChanges: whatever a list is changed to, and however often, what is
// on air is not cut (but by a fixed time), the guide has no gap, and what was
// noted comes back from the database as it was.
func TestManyChanges(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	for seed := range uint64(300) {
		rnd := rand.New(rand.NewPCG(seed, 1))
		random := func() string {
			var w []string
			for _, k := range rnd.Perm(12)[:1+rnd.IntN(10)] {
				x := fmt.Sprintf("%c%d", 'a'+k, 7+k*9)
				if rnd.IntN(5) == 0 {
					x += fmt.Sprintf("@%02d:%02d", rnd.IntN(24), rnd.IntN(4)*15)
				}
				w = append(w, x)
			}
			return strings.Join(w, " ")
		}
		begin := time.Date(2027, 3, 27, 18, 0, 0, 0, berlin) // the night the clocks go forward
		l := PlayoutLine{Epoch: begin, Zone: "Europe/Berlin", List: lineOf(random())}
		at := begin
		for range 12 {
			at = at.Add(time.Duration(rnd.IntN(200*60)) * time.Second)
			before := l.Airings(at, at.Add(time.Millisecond), 1)
			old := l
			s := random()
			l = l.then(lineOf(s), "Europe/Berlin", true, true, at)
			b, _ := json.Marshal(l)
			back := PlayoutLine{Epoch: l.Epoch}
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatal(err)
			}
			l = back
			after := l.Airings(at, at.Add(12*time.Hour), 1000)
			if len(before) != 1 || len(after) == 0 || after[0].Key != before[0].Key || !after[0].Start.Equal(before[0].Start) {
				t.Fatalf("seed %d at %v, %q: %+v was on air, now %+v", seed, at, s, before, after[:min(1, len(after))])
			}
			for i, a := range after {
				if i > 0 && !a.Start.Equal(after[i-1].Stop) {
					t.Fatalf("seed %d at %v, %q: a gap before %+v", seed, at, s, a)
				}
			}
			was, is := old.Airings(begin, before[0].Start, 1000), l.Airings(begin, before[0].Start, 1000)
			if !slices.EqualFunc(was, is, func(a, b Airing) bool { return a.Key == b.Key && a.Start.Equal(b.Start) && a.Stop.Equal(b.Stop) }) {
				t.Fatalf("seed %d at %v, %q: another past:\n%+v\n%+v", seed, at, s, was, is)
			}
		}
	}
}

// noted is the plan p after its line was noted, at a later time and with
// other settings.
func noted(p *PlayoutPlan, opts PlayoutOptions, after time.Duration) *PlayoutPlan {
	q := *p
	q.state, q.noted, q.at, q.mix.opts = p.now, p.sig, p.at.Add(after), opts
	q.state.PlayoutLine = p.Line
	return &q
}

// TestChangedFormatKeepsPlaying: a channel whose every title needs a copy in
// the new format goes on in the old one until as many are ready; the copies of
// both are kept meanwhile.
func TestChangedFormatKeepsPlaying(t *testing.T) {
	files := [][]playoutCopy{mixFile(1, "hevc", "aac"), mixFile(2, "hevc", "aac"), mixFile(3, "h264", "aac")}
	states := map[copyID]copyState{}
	p := mixPlan(PlayoutOptions{}, states, false, files...)
	if n := len(p.Line.List); n != 2 {
		t.Fatalf("%d titles play", n)
	}
	h264 := PlayoutOptions{Format: "h264/aac"}
	on := noted(p, h264, time.Minute).On(1)
	if got, want := reasons(on), "plays[][] plays[][] codec[][] "; got != want || !on.Waiting || on.Preparing != 2 || on.Moved() {
		t.Errorf("right after the change: %q, want %q (waits %v for %d, moved %v)", got, want, on.Waiting, on.Preparing, on.Moved())
	}
	if w := on.Wants(); len(w) != 2 || w[0].Key != "h264-aac-0" {
		t.Errorf("copies wanted: %+v", w)
	}
	if m := on.Mix(); m.Now != "first" || m.Format != "h264/aac" || m.Preparing != 2 {
		t.Errorf("the editor is told %+v", m)
	}
	// one copy is ready: as many titles as now can play, so it changes
	states[copyID{1, "h264-aac-0"}] = copyState{state: "ready", ms: 3600000}
	on = noted(p, h264, time.Minute).On(1)
	if got, want := reasons(on), "copy h264-aac-0[][] preparing[][] plays[][] "; got != want || on.Waiting || !on.Moved() {
		t.Errorf("with two titles ready: %q, want %q", got, want)
	}
	if l := on.Line.Lead; l == nil || l.Copy != "" || l.Key != "m0" { // the file on air plays to its end, then the list goes on
		t.Errorf("the title on air: %+v", l)
	}
	// the same with a language that only copies have
	files = [][]playoutCopy{mixFile(1, "h264", "aac:en", "ac3:de"), mixFile(2, "h264", "aac:en", "ac3:de")}
	p = mixPlan(PlayoutOptions{Format: "h264/aac"}, states, false, files...)
	on = noted(p, PlayoutOptions{Format: "h264/aac", Lang: "de"}, time.Minute).On(1)
	if got, want := reasons(on), "plays[][] plays[][] "; got != want || !on.Waiting {
		t.Errorf("another language: %q, want %q", got, want)
	}
	// nothing more comes: what there is plays
	states[copyID{1, "h264-aac-1"}] = copyState{state: "ready", ms: 3600000}
	states[copyID{2, "h264-aac-1"}] = copyState{state: "failed"}
	on = noted(p, PlayoutOptions{Format: "h264/aac", Lang: "de"}, time.Minute).On(1)
	if got, want := reasons(on), "copy h264-aac-1[][] copy_failed[][] "; got != want || on.Waiting {
		t.Errorf("one failed: %q, want %q", got, want)
	}
	// every copy is lost: the files play as they are
	p = on
	clear(states)
	q := noted(p, PlayoutOptions{Format: "h264/aac", Lang: "de"}, time.Minute).On(1)
	if got, want := reasons(q), "plays[1][] plays[1][] "; got != want || !q.Waiting {
		t.Errorf("the copies are gone: %q, want %q", got, want)
	}
	// a channel that never played waits for its first copy
	p = mixPlan(h264, nil, false, mixFile(1, "hevc", "aac"))
	if len(p.Line.List) != 0 || p.Waiting || len(p.Wants()) != 1 {
		t.Errorf("a new channel: %q", reasons(p))
	}
}

// TestUnknownFileWaits: a file that is not known yet is left out of a channel
// with a format, and so never decides what the others are compared with.
func TestUnknownFileWaits(t *testing.T) {
	unknown := mixFile(1, "")
	unknown[0].known = false
	files := [][]playoutCopy{unknown, mixFile(2, "h264", "aac")}
	p := mixPlan(PlayoutOptions{Format: "h264/aac"}, nil, false, files...)
	if got, want := reasons(p), "checking[][] plays[][] "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	p = mixPlan(PlayoutOptions{}, nil, false, files...)
	if got, want := reasons(p), "plays[][] plays[][] "; got != want {
		t.Errorf("without a format: got %q, want %q", got, want)
	}
	p = mixPlan(PlayoutOptions{Format: FormatAuto}, nil, false, unknown)
	if got, want := reasons(p), "plays[][] "; got != want || p.Format != "" {
		t.Errorf("nothing known: got %q, want %q (%q)", got, want, p.Format)
	}
}

// TestWantsInPlayingOrder: the copies are wanted from the title on air on.
func TestWantsInPlayingOrder(t *testing.T) {
	var files [][]playoutCopy
	for i := range int64(4) {
		files = append(files, mixFile(i+1, "hevc", "aac"))
	}
	p := noted(mixPlan(PlayoutOptions{}, nil, false, files...), PlayoutOptions{Format: "h264/aac"}, 2*time.Hour+time.Minute).On(1)
	got := ""
	for _, w := range p.Wants() {
		got += fmt.Sprint(w.Row, "/", w.Rank, " ")
	}
	if want := "3/0 4/1 1/2 2/3 "; got != want {
		t.Errorf("wanted %s, want %s", got, want)
	}
}
