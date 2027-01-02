package ffsrc

import (
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// fakeFiles makes files of secs seconds that a fake FFmpeg passes on: the
// names it was started with, and its other arguments, go to the log.
func fakeFiles(t *testing.T, secs int, g tstest.Gen, names map[string]mediaInfo) (r *Runner, log string) {
	t.Helper()
	r = testRunner(t)
	r.Root = t.TempDir()
	log = filepath.Join(t.TempDir(), "played")
	r.FFmpeg = fakeFFmpeg(t, `ss=0; while [ $# -gt 0 ]; do [ "$1" = -ss ] && ss=$2; [ "$1" = -i ] && { echo "${2##*/}@$ss" >> "`+log+`"; exec cat "${2#file:}"; }; shift; done`)
	for n, m := range names {
		x := g
		if err := os.WriteFile(filepath.Join(r.Root, n), x.Frames(25*secs), 0o644); err != nil {
			t.Fatal(err)
		}
		known(t, r, n, m, time.Duration(secs)*time.Second)
	}
	return r, log
}

// known is what the probe of a fake file says.
func known(t *testing.T, r *Runner, name string, m mediaInfo, d time.Duration) {
	t.Helper()
	real, err := r.resolve(source.PlayoutFile{Path: name})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(real)
	m.size, m.mod, m.duration = st.Size(), st.ModTime(), d
	r.media[real] = m
}

var h264aac = mediaInfo{video: "h264", audio: []string{"aac"}}

func played(t *testing.T, log string) string {
	t.Helper()
	b, _ := os.ReadFile(log)
	return strings.Join(strings.Fields(string(b)), " ")
}

func listOf(epoch time.Time, d time.Duration, names ...string) *source.Playout {
	pl := &source.Playout{Epoch: epoch, Key: "ch"}
	for _, n := range names {
		pl.Files = append(pl.Files, source.PlayoutFile{Path: n, DurationMS: d.Milliseconds()})
	}
	return pl
}

// TestSecondAudioTrackReachesViewers: a file that plays with two audio tracks
// has both at the viewer, though the channel's "all streams" is off.
func TestSecondAudioTrackReachesViewers(t *testing.T) {
	two := mediaInfo{video: "h264", audio: []string{"aac", "aac"}}
	r, _ := fakeFiles(t, 2, tstest.Gen{Audio2PID: 0x0103}, map[string]mediaInfo{"a": two, "b": two})
	pl := &source.Playout{Files: []source.PlayoutFile{{Path: "a", Audio: []int{0, 1}}, {Path: "b", Audio: []int{0, 1}}}}
	c := channel.Start(context.Background(), channel.Config{ID: "two", Sources: []source.Spec{{URL: "playout:", Playout: pl}}}, channel.Timing{}, r, nil)
	defer c.Stop()
	rd, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := record(t, rd, 5*time.Second)
	var sec ts.Section
	langs, units := "", map[uint16]int{}
	for p := out; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
		k := p[:ts.PacketSize]
		if ts.PUSI(k) {
			units[ts.PID(k)]++
		}
		if ts.PID(k) != 0x1000 || langs != "" {
			continue
		}
		if b, ok := sec.Write(k); ok {
			m, _ := ts.ParsePMT(b)
			for _, s := range m.Streams {
				if len(s.Info) >= 5 {
					langs += string(s.Info[2:5]) + " "
				}
			}
		}
	}
	if langs != "eng deu " || units[0x0102] < 50 || units[0x0102] != units[0x0101] {
		t.Fatalf("the viewer has %q, units by PID %v", langs, units)
	}
	if st := c.Status(); st.PMTVersion != 0 || st.Joints == 0 {
		t.Fatalf("PMT version %d after %d joints", st.PMTVersion, st.Joints)
	}
}

// TestLeadSchedule: the title that was on air when the list changed plays to
// its end, then the list begins where it was told to.
func TestLeadSchedule(t *testing.T) {
	m := time.Minute
	r := testRunner(t)
	at := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	file := func(n string, mins int64) source.PlayoutFile {
		return source.PlayoutFile{Path: n, DurationMS: mins * 60000}
	}
	// b (an hour, since 11:40) left the list [a c d]: d comes after it
	pl := &source.Playout{Epoch: at.Add(40*m - 50*m), Files: []source.PlayoutFile{file("a", 20), file("c", 30), file("d", 40)},
		Lead: &source.PlayoutLead{PlayoutFile: file("b", 60), Start: at.Add(-20 * m), Until: at.Add(40 * m)}}
	s := r.scheduleOf(t.Context(), pl)
	check := func(s *schedule, when time.Duration, i int, off, limit time.Duration) {
		t.Helper()
		j, o, l, _ := s.next(at.Add(when), 0)
		if j != i || o != off || l != limit {
			t.Errorf("at %v: file %d at %v for %v, want %d at %v for %v", when, j, o, l, i, off, limit)
		}
	}
	check(s, 0, 3, 20*m, 0)
	check(s, 40*m, 2, 0, 0)
	check(s, 41*m, 2, m, 0)
	check(s, 80*m, 0, 0, 0)
	s.airing = s.leadEnd
	if i, off, limit, _ := s.follow(at.Add(40*m-4*time.Second), 3); i != 2 || off != 0 || limit != 0 {
		t.Errorf("after it: file %d at %v for %v", i, off, limit)
	}
	s.airing = s.leadEnd
	if i, off, limit, back := s.follow(at.Add(30*m), 3); i != 2 || off != 0 || limit != 10*m || back { // ten minutes short: the next one fills them
		t.Errorf("when it ended early: file %d at %v for %v, %v", i, off, limit, back)
	}
	if i, _, _, _ := s.follow(at.Add(80*m), 2); i != 0 {
		t.Errorf("the loop goes on with %d", i)
	}
	if last := placeIn(pl, source.PlayoutFile{Path: "b"}, 1); last != 3 {
		t.Errorf("the title on air is number %d", last)
	}

	// the same with news at 12:15: b ends there, c is next after the news
	timed := *pl
	timed.Zone, timed.Epoch, timed.From = "UTC", at.Add(15*m), 1
	timed.Files = append(timed.Files[:3:3], file("old news", 5), file("news", 10))
	for i := 3; i < 5; i++ {
		timed.Files[i].At = "12:15"
	}
	timed.Files[4].Next = true
	timed.Lead = &source.PlayoutLead{PlayoutFile: file("b", 60), Start: at.Add(-20 * m), Until: at.Add(15 * m)}
	s = r.scheduleOf(t.Context(), &timed)
	check(s, 0, 5, 20*m, 15*m)
	check(s, 15*m, 4, 0, 0)
	check(s, 25*m, 1, 0, 0)
	check(s, 55*m, 2, 0, 0)
	check(s, 24*time.Hour+16*m, 3, m, 0)
}

// TestRemovedTitlePlaysOut: the title on air leaves the list: it goes on to
// its end, and the list begins with what the schedule (and the guide) has
// then, from its start.
func TestRemovedTitlePlaysOut(t *testing.T) {
	r, log := fakeFiles(t, 4, tstest.Gen{}, map[string]mediaInfo{"a": h264aac, "b": h264aac, "c": h264aac})
	now := time.Now()
	first := listOf(now, 4*time.Second, "a", "b", "c")
	r.SetPlayouts(map[string]*source.Playout{"ch": first})
	after := listOf(now.Add(4*time.Second), 4*time.Second, "b", "c")
	after.Lead = &source.PlayoutLead{PlayoutFile: first.Files[0], Start: now, Until: now.Add(4 * time.Second)}
	time.AfterFunc(time.Second, func() { r.SetPlayouts(map[string]*source.Playout{"ch": after}) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = r.runPlayout(ctx, first, func() time.Duration { return 5 * time.Second }, func([]byte) {})
	if got := played(t, log); !strings.HasPrefix(got, "a@0 b@0 c@0") {
		t.Fatalf("played %s", got)
	}
	// a start in between finds the title there, at its place
	r.SetPlayouts(nil)
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = os.Remove(log)
	late := *after
	late.Lead = &source.PlayoutLead{PlayoutFile: first.Files[0], Start: time.Now().Add(-10 * time.Minute), Until: time.Now().Add(time.Hour)}
	_ = r.runPlayout(ctx, &late, func() time.Duration { return 5 * time.Second }, func([]byte) {})
	if got := played(t, log); !strings.HasPrefix(got, "a@600.") {
		t.Fatalf("played %s, want a from its tenth minute", got)
	}
}

// TestLeadInAnotherFormat: a list that changed its format begins after the
// title on air, which is still in the old one.
func TestLeadInAnotherFormat(t *testing.T) {
	r, log := fakeFiles(t, 2, tstest.Gen{}, map[string]mediaInfo{"old": {video: "hevc", audio: []string{"ac3"}}, "a": h264aac, "b": h264aac})
	now := time.Now()
	pl := listOf(now.Add(2*time.Second), 2*time.Second, "a", "b")
	pl.Lead = &source.PlayoutLead{PlayoutFile: source.PlayoutFile{Path: "old", DurationMS: 2000}, Start: now, Until: now.Add(2 * time.Second)}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = r.runPlayout(ctx, pl, func() time.Duration { return 5 * time.Second }, func([]byte) {})
	if got := played(t, log); !strings.HasPrefix(got, "old@0 a@0 b@0") {
		t.Fatalf("played %s", got)
	}
}

// TestPacerEndsAtAPicture: a file that ends before its end is cut where a
// picture begins.
func TestPacerEndsAtAPicture(t *testing.T) {
	b := (&tstest.Gen{PMTPID: 0x1000, VideoPID: firstPID}).Frames(30)
	p := &pacer{lead: time.Hour, sleep: sleepCtx}
	over := time.Now().Add(-time.Minute)
	p.until = func() time.Time { return over }
	got, ok := p.ends(b)
	if !ok || len(got) == 0 || len(got) == len(b) || ts.PID(b[len(got):]) != firstPID || !ts.PUSI(b[len(got):]) {
		t.Fatalf("cut at %d of %d: %v", len(got), len(b), ok)
	}
	over = time.Now().Add(time.Minute)
	if got, ok := p.ends(b); ok || len(got) != len(b) {
		t.Error("cut before its time")
	}
	over = time.Time{}
	if _, ok := p.ends(b); ok {
		t.Error("cut without a time")
	}
}

// TestFixedTimeJoinsWhileAFilePlays: a fixed time that is added while a film
// is on air begins on the minute, and one that is taken away again lets the
// film play on.
func TestFixedTimeJoinsWhileAFilePlays(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a full minute")
	}
	r, log := fakeFiles(t, 100, tstest.Gen{PMTPID: 0x1000, VideoPID: firstPID}, map[string]mediaInfo{"film": h264aac, "next": h264aac, "news": h264aac})
	now := time.Now().UTC()
	at := now.Truncate(time.Minute).Add(time.Minute)
	if at.Sub(now) < 8*time.Second {
		at = at.Add(time.Minute)
	}
	d := 100 * time.Second
	first := listOf(now, d, "film", "next")
	r.SetPlayouts(map[string]*source.Playout{"ch": first})
	timed := listOf(at, d, "film", "next", "news")
	timed.Files[2].At, timed.Zone = at.Format("15:04"), "UTC"
	timed.Lead = &source.PlayoutLead{PlayoutFile: first.Files[0], Start: now, Until: at}
	time.AfterFunc(2*time.Second, func() { r.SetPlayouts(map[string]*source.Playout{"ch": timed}) })
	ctx, cancel := context.WithDeadline(context.Background(), at.Add(3*time.Second))
	defer cancel()
	var joint time.Time
	_ = r.runPlayout(ctx, first, func() time.Duration { return 5 * time.Second }, func(b []byte) {
		if len(b) == 0 {
			joint = time.Now()
		}
	})
	if got := played(t, log); got != "film@0 news@0" {
		t.Fatalf("played %s", got)
	}
	if off := joint.Sub(at); off < -1500*time.Millisecond || off > time.Second { // the pacer runs a second ahead
		t.Fatalf("the news began %v from its time", off)
	}
}

// TestLimitGoesWithTheFixedTime: a film that was to end at a fixed time goes
// on where it is when the time is taken out of the list.
func TestLimitGoesWithTheFixedTime(t *testing.T) {
	r, log := fakeFiles(t, 3, tstest.Gen{}, map[string]mediaInfo{"film": h264aac, "news": h264aac})
	now := time.Now()
	hour := time.Hour
	timed := listOf(now.Add(3*time.Second), hour, "film", "news")
	timed.Zone, timed.Files[1].At = "UTC", now.UTC().Add(6*time.Hour).Format("15:04")
	// what plays ends in three seconds (the fake FFmpeg's file is that long)
	timed.Lead = &source.PlayoutLead{PlayoutFile: timed.Files[0], Start: now, Until: now.Add(3 * time.Second)}
	r.SetPlayouts(map[string]*source.Playout{"ch": timed})
	plain := listOf(now, hour, "film", "news")
	time.AfterFunc(time.Second, func() { r.SetPlayouts(map[string]*source.Playout{"ch": plain}) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.runPlayout(ctx, timed, func() time.Duration { return 5 * time.Second }, func([]byte) {})
	got := strings.Fields(played(t, log))
	if len(got) < 2 || !strings.HasPrefix(got[1], "film@") {
		t.Fatalf("played %v, want the film again from where it was", got)
	}
	if off, _ := strconv.ParseFloat(strings.TrimPrefix(got[1], "film@"), 64); off < 2 || off > 4 {
		t.Fatalf("the film goes on at %v s", off)
	}
}

// TestDaysOfPlay runs lists for weeks with a clock of its own, over both
// changes of the clocks, with files that end a little off their length and
// joints that take a moment: every file the engine starts is the one the
// schedule, and with it the guide, has at that time.
func TestDaysOfPlay(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	rnd := rand.New(rand.NewPCG(7, 7))
	durs := make([]time.Duration, 40)
	titles := make([]timetable.Title, 40)
	var cycle time.Duration
	for i := range durs {
		durs[i] = time.Duration(20+rnd.IntN(180))*time.Minute + time.Duration(rnd.IntN(60000))*time.Millisecond
		titles[i].Dur = durs[i]
		cycle += durs[i]
	}
	titles[3].At, titles[17].At, titles[20].At = "20:15", "20:15", "02:30" // the hour that is missing, and comes twice
	titles[30].At, titles[30].Days = "06:00", 1<<5|1<<6
	for name, begin := range map[string]time.Time{"to summer time": time.Date(2027, 3, 20, 11, 7, 0, 0, berlin), "to winter time": time.Date(2027, 10, 23, 11, 7, 0, 0, berlin)} {
		for _, timed := range []bool{false, true} {
			s := &schedule{epoch: begin, durs: durs, cycle: cycle, bad: map[int]time.Time{}}
			if timed {
				s.table, s.fixed = timetable.New(begin, berlin, titles), make([]bool, len(titles))
				for i := range titles {
					s.fixed[i] = titles[i].At != ""
				}
			}
			guide := *s
			if timed {
				guide.table = timetable.New(begin, berlin, titles)
			}
			now := begin
			i, off, end, _ := s.at(now)
			s.airing = end
			limit := s.room(i, off, now, end)
			back := true
			starts, worst := 0, time.Duration(0)
			for now.Before(begin.AddDate(0, 0, 21)) {
				gi, goff, gend, _ := guide.at(now)
				if gi != i { // at a joint the engine may be a moment before the guide, or behind it
					if gend.Sub(now) > maxLag && goff > maxLag {
						t.Fatalf("%s, fixed times %v: at %v file %d plays, the guide has %d (%v in, until %v)", name, timed, now, i, gi, goff, gend)
					}
				} else {
					worst = max(worst, (goff - off).Abs())
				}
				plays := durs[i] - off
				if limit > 0 {
					plays = min(plays, limit)
				}
				now = now.Add(plays + time.Duration(rnd.IntN(500)-50)*time.Millisecond)
				if back {
					i, off, limit, back = s.follow(now, i)
				} else {
					i, off, limit, back = s.next(now, i)
				}
				starts++
			}
			if worst > maxLag+2*time.Second {
				t.Errorf("%s, fixed times %v: %v off the guide", name, timed, worst)
			}
			t.Logf("%s, fixed times %v: %d files in 21 days, at most %v off the guide", name, timed, starts, worst)
		}
	}
}
