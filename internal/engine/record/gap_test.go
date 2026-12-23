package record

import (
	"bufio"
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// pause lets d pass without data, the writer idling as its read loop does.
func (f *feeder) pause(d time.Duration) {
	for end := f.r.clk.Now().Add(d); f.r.clk.Now().Before(end) && f.err == nil; {
		f.r.clk.Add(500 * time.Millisecond)
		f.err = f.w.idle(f.r.clk.Now().UnixMilli())
	}
}

// entry is one playlist entry.
type entry struct {
	seq      uint64
	dur      float64
	gap      bool
	disc     bool
	uri      string
	pdt      string
	position int
}

// parsePL reads a media playlist; it checks that each URI's number is the
// entry's media sequence number.
func parsePL(t *testing.T, pl []byte) (target int, ents []entry) {
	t.Helper()
	var msn uint64
	var cur entry
	sc := bufio.NewScanner(bytes.NewReader(pl))
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "#EXT-X-TARGETDURATION:"):
			target, _ = strconv.Atoi(strings.TrimPrefix(l, "#EXT-X-TARGETDURATION:"))
		case strings.HasPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"):
			msn, _ = strconv.ParseUint(strings.TrimPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"), 10, 64)
		case l == "#EXT-X-GAP":
			cur.gap = true
		case l == "#EXT-X-DISCONTINUITY":
			cur.disc = true
		case strings.HasPrefix(l, "#EXT-X-PROGRAM-DATE-TIME:"):
			cur.pdt = strings.TrimPrefix(l, "#EXT-X-PROGRAM-DATE-TIME:")
		case strings.HasPrefix(l, "#EXTINF:"):
			cur.dur, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimPrefix(l, "#EXTINF:"), ","), 64)
		case l != "" && !strings.HasPrefix(l, "#"):
			cur.uri, cur.position = l, len(ents)
			cur.seq = msn + uint64(len(ents))
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(l, "s"), ".ts"), 10, 64)
			if err != nil || n != cur.seq {
				t.Fatalf("entry %d: URI %s, media sequence number %d\n%s", len(ents), l, cur.seq, pl)
			}
			if math.Ceil(cur.dur-0.001) > float64(target) {
				t.Fatalf("entry %s: EXTINF %.3f above the target %d", l, cur.dur, target)
			}
			ents = append(ents, cur)
			cur = entry{}
		}
	}
	return target, ents
}

func seqURI(s Seg) string { return "s" + strconv.FormatUint(s.Seq, 10) + ".ts" }

func TestCatchupGapEntries(t *testing.T) {
	r := newRig(t)
	t0 := r.clk.Now()
	f := r.feeder("ch")
	f.seconds(12)
	f.pause(20 * time.Second) // the source is away
	f.seconds(12)
	f.close()
	a := r.s.Lookup("ch")
	pl, kind, ok, err := a.CatchupPlaylist(ms(t0), ms(r.clk.Now()), seqURI)
	if err != nil || !ok || kind != VOD {
		t.Fatalf("%v %v %s", ok, err, kind)
	}
	target, ents := parsePL(t, pl)
	if target != 8 {
		t.Fatalf("target %d", target)
	}
	var gaps []entry
	var total float64
	for _, e := range ents {
		total += e.dur
		if e.gap {
			gaps = append(gaps, e)
		}
	}
	// the hole: from the last data (11.96 s) to the keyframe at 32.5 s
	// (the pause ends on a half second, the next GOP starts with the frame
	// after it): 20.54 s → 6 + 6 + 6 + 2.54
	if len(gaps) != 4 || gaps[0].dur != 6 || gaps[3].dur < 2 || gaps[3].dur > 3 {
		t.Fatalf("gap entries %+v\n%s", gaps, pl)
	}
	after := ents[gaps[3].position+1]
	if !after.disc || after.pdt == "" || after.gap || ents[gaps[0].position-1].gap {
		t.Fatalf("the segment after the hole needs a discontinuity and its date\n%s", pl)
	}
	// the playlist's timeline is the wall clock's
	if span := r.clk.Now().Sub(t0).Seconds(); math.Abs(total-span) > 1.1 {
		t.Fatalf("playlist lasts %.2f s, the span %.2f s\n%s", total, span, pl)
	}
	// a gap entry has no segment: its URI answers 404
	if _, _, err := a.Segment(gaps[0].seq); !os.IsNotExist(err) {
		t.Fatalf("gap entry served: %v", err)
	}
	// the entries stay the same in a playlist that starts later
	pl2, _, _, _ := a.CatchupPlaylist(ms(t0.Add(9*time.Second)), ms(r.clk.Now()), seqURI)
	_, ents2 := parsePL(t, pl2)
	for _, e := range ents2 {
		for _, x := range ents {
			if x.seq == e.seq && (x.dur != e.dur || x.gap != e.gap) {
				t.Fatalf("entry %d changed: %+v → %+v", e.seq, x, e)
			}
		}
	}
	// after a restart the numbering and the gap entries are the same
	r.reopen()
	pl3, _, _, _ := r.s.Lookup("ch").CatchupPlaylist(ms(t0), ms(r.clk.Now()), seqURI)
	if !bytes.Equal(pl, pl3) {
		t.Fatalf("after reopening:\n%s\nbefore:\n%s", pl3, pl)
	}
}

// TestDelayThroughALongHole: a delayed HLS viewer reaches a ten minute hole
// (while it lasts and after it ended): the playlist is always there, lists
// the hole as gap entries with stable numbers and goes on after it.
func TestDelayThroughALongHole(t *testing.T) {
	r := newRig(t)
	const delay = 2 * time.Minute
	f := r.feeder("ch")
	f.seconds(150)
	a := r.s.Lookup("ch")
	seen := map[uint64]entry{}
	targets := map[int]bool{}
	check := func(when string, wantGap bool) {
		t.Helper()
		pl, ok, err := a.DelayPlaylist(delay, 6, seqURI)
		if err != nil || !ok {
			t.Fatalf("%s: no playlist (%v)", when, err)
		}
		target, ents := parsePL(t, pl)
		targets[target] = true
		if len(ents) != 6 {
			t.Fatalf("%s: %d entries\n%s", when, len(ents), pl)
		}
		gaps := 0
		for i, e := range ents {
			if e.gap {
				gaps++
			}
			if x, ok := seen[e.seq]; ok && (x.gap != e.gap || (x.dur != e.dur && i < len(ents)-1)) {
				t.Fatalf("%s: entry %d changed: %+v → %+v\n%s", when, e.seq, x, e, pl)
			}
			seen[e.seq] = e
		}
		if (gaps > 0) != wantGap {
			t.Fatalf("%s: %d gap entries\n%s", when, gaps, pl)
		}
	}
	check("before the hole", false)
	f.pause(10 * time.Minute) // the source is away for ten minutes
	for i := 0; i < 20; i++ { // now − delay walks into the hole while it lasts
		r.clk.Add(5 * time.Second)
		f.w.idle(r.clk.Now().UnixMilli())
		check(fmt.Sprintf("in the running hole +%ds", 5*(i+1)), true)
	}
	f.seconds(200) // the source is back
	r.clk.Add(-200 * time.Second)
	for i := 0; i < 160; i++ { // replay the same clock: now − delay goes through the rest of the hole
		r.clk.Add(time.Second)
		pl, ok, _ := a.DelayPlaylist(delay, 6, seqURI)
		if !ok {
			t.Fatalf("no playlist at +%ds", i)
		}
		_, ents := parsePL(t, pl)
		if len(ents) != 6 {
			t.Fatalf("%d entries at +%ds", len(ents), i)
		}
		for j, e := range ents {
			lastOfHole := e.gap && (j == len(ents)-1 || !ents[j+1].gap) // its length is known once the hole ended
			if x, ok := seen[e.seq]; ok && (x.gap != e.gap || (x.dur != e.dur && !lastOfHole)) {
				t.Fatalf("entry %d changed after the hole ended: %+v → %+v", e.seq, x, e)
			}
			if !e.gap || j < len(ents)-1 {
				seen[e.seq] = e
			}
		}
	}
	r.clk.Add(3 * time.Minute)
	check("after the hole", false)
	if len(targets) != 1 {
		t.Fatalf("the target changed: %v", targets)
	}
	f.close()
	// no recorder any more (stopped, disk full): no endless gap entries
	r.clk.Add(10 * time.Minute)
	pl, ok, _ := a.DelayPlaylist(delay, 6, seqURI)
	if _, ents := parsePL(t, pl); !ok || ents[len(ents)-1].gap {
		t.Fatalf("gap entries without a recorder:\n%s", pl)
	}
}

func TestTargetDurationOnlyRises(t *testing.T) {
	r := newRig(t)
	t0 := r.clk.Now()
	f := r.feeder("ch")
	f.seconds(20)
	a := r.s.Lookup("ch")
	if a.Target() != 8 {
		t.Fatalf("target %d", a.Target())
	}
	f.g.GOP = 25 * 11 // an 11 s GOP: one segment of 11 s
	f.seconds(30)
	f.g.GOP = 25
	f.seconds(20)
	f.close()
	if a.Target() != 11 {
		t.Fatalf("target %d after an 11 s segment", a.Target())
	}
	// a later span without the long segment keeps the target
	pl, _, _, _ := a.CatchupPlaylist(ms(r.clk.Now().Add(-10*time.Second)), ms(r.clk.Now()), seqURI)
	if tg, _ := parsePL(t, pl); tg != 11 {
		t.Fatalf("target %d\n%s", tg, pl)
	}
	// and it is the same after a restart (from the records on disk)
	r.reopen()
	if tg := r.s.Lookup("ch").Target(); tg != 11 {
		t.Fatalf("target %d after reopening", tg)
	}
	_ = t0
}

// TestPowerLossZeroedData: after a power loss the newest data of a chunk
// that was not closed can be zeros (or torn) although its index records
// are whole; the data checksum cuts it.
func TestPowerLossZeroedData(t *testing.T) {
	for _, c := range []struct {
		name string
		hurt func(path string, recs []Rec)
		keep int // records kept of the last chunk's
	}{
		{"zeroed tail", func(p string, recs []Rec) { zero(t, p, recs[len(recs)-2].Off, -1) }, -2},
		{"zeroed page in the middle", func(p string, recs []Rec) { zero(t, p, recs[2].Off+recs[2].Size/2, 4096) }, 2},
		{"file shorter", func(p string, recs []Rec) { os.Truncate(p, recs[len(recs)-1].Off+10) }, -1},
		{"one bit", func(p string, recs []Rec) { flip(t, p, recs[4].Off+500) }, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			f := r.feeder("ch")
			f.seconds(16) // two chunks: the first closed, the second open
			a := r.s.Lookup("ch")
			// the crash: the writer is gone without closing the chunk
			last := a.chunks[len(a.chunks)-1]
			recs := append([]Rec(nil), last.recs...)
			before, _, _ := a.seqs()
			first := a.chunks[0].n
			c.hurt(a.path(last.id, ".ts"), recs)
			r.reopen()
			a2 := r.s.Lookup("ch")
			want := c.keep
			if want < 0 {
				want += len(recs)
			}
			got := mustRange(t, a2, 0, math.MaxInt64)
			if len(got) != first+want {
				t.Fatalf("%d records after the power loss, want %d + %d", len(got), first, want)
			}
			var b bytes.Buffer
			if _, err := a2.Copy(&b, got); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(b.Bytes(), make([]byte, 188)) {
				t.Fatal("zeroed data still served")
			}
			if st, _ := os.Stat(a2.path(last.id, ".ts")); want > 0 && st.Size() != recs[want-1].Off+recs[want-1].Size {
				t.Fatalf("TS file %d bytes", st.Size())
			}
			if n, _, _ := a2.seqs(); n < before {
				t.Fatal("segment numbers do not skip after the cut")
			}
			// checked once: the chunk is sealed, the next start reads nothing
			_, st, _ := readIndex(a2.path(last.id, ".idx"), last.id, -1)
			if want > 0 && !st.sealed {
				t.Fatal("the checked chunk is not sealed")
			}
			r.reopen()
			if again := mustRange(t, r.s.Lookup("ch"), 0, math.MaxInt64); len(again) != len(got) {
				t.Fatalf("second start: %d records", len(again))
			}
		})
	}
	// a sealed chunk (closed and synced) is not read again at the start
	r := newRig(t)
	f := r.feeder("ch")
	f.seconds(8)
	f.close()
	a := r.s.Lookup("ch")
	recs := mustRange(t, a, 0, math.MaxInt64)
	zero(t, a.path(recs[0].Chunk, ".ts"), recs[3].Off, 188)
	r.reopen()
	if got := mustRange(t, r.s.Lookup("ch"), 0, math.MaxInt64); len(got) != len(recs) {
		t.Fatalf("a sealed chunk was checked: %d of %d records", len(got), len(recs))
	}
}

func zero(t *testing.T, path string, off, n int64) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	end := int64(len(b))
	if n >= 0 {
		end = min(end, off+n)
	}
	clear(b[off:end])
	if err := os.WriteFile(path, b, 0o640); err != nil {
		t.Fatal(err)
	}
}

func flip(t *testing.T, path string, off int64) {
	t.Helper()
	b, _ := os.ReadFile(path)
	b[off] ^= 1
	os.WriteFile(path, b, 0o640)
}

// TestArchiveOfAChannelNoLongerRecorded: the rule for archives whose channel
// is not recorded here any more (moved, catch-up off, channel gone).
func TestArchiveOfAChannelNoLongerRecorded(t *testing.T) {
	r := newRig(t)
	ret := (30 * time.Second).Milliseconds()
	if _, err := r.s.Use("ch", ret, 42); err != nil {
		t.Fatal(err)
	}
	f := r.feeder("ch")
	f.seconds(25)
	f.close()
	r.s.Release("ch")
	// kept and found by number, also after a restart (retention and number on disk)
	r.reopen()
	a := r.s.ByNum(42)
	if a == nil || a.ID() != "ch" || a.Retention() != ret {
		t.Fatalf("after reopening: %+v", a)
	}
	first, _, _ := a.Span()
	// it expires by age like a recorded one: chunk by chunk
	r.clk.Add(15 * time.Second)
	r.s.Check()
	if f2, _, ok := a.Span(); !ok || f2 <= first {
		t.Fatal("nothing expired")
	}
	if r.s.Lookup("ch") == nil {
		t.Fatal("removed while it still has recordings")
	}
	// once nothing is left, the archive and its directory go
	r.clk.Add(time.Minute)
	r.s.Check()
	if r.s.Lookup("ch") != nil {
		t.Fatal("an empty archive of a channel no longer recorded is kept")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "ch")); !os.IsNotExist(err) {
		t.Fatalf("its directory is kept: %v", err)
	}
	// an archive in use is kept even when empty
	if _, err := r.s.Use("other", ret, 7); err != nil {
		t.Fatal(err)
	}
	r.clk.Add(time.Hour)
	r.s.Check()
	if r.s.Lookup("other") == nil {
		t.Fatal("the empty archive of a recorded channel was removed")
	}
	// an archive without its settings file keeps the longest retention
	g := r.feeder("legacy")
	g.seconds(3)
	g.close()
	os.Remove(filepath.Join(r.dir, "legacy", metaFile))
	r.reopen()
	if l := r.s.Lookup("legacy"); l == nil || l.Retention() != maxRetentionMs {
		t.Fatalf("legacy archive: %+v", l)
	}
}

func TestSegmentClosedByAHole(t *testing.T) {
	r := newRig(t)
	f := r.feeder("ch")
	f.seconds(2) // two GOPs: a segment of 2 s, open (it would take more)
	a := r.s.Lookup("ch")
	segs := Segments(mustRange(t, a, 0, math.MaxInt64))
	if _, complete, _ := a.Segment(segs[0].Seq); complete {
		t.Fatal("a short segment is complete while data comes")
	}
	f.pause(4 * time.Second)
	recs, complete, err := a.Segment(segs[0].Seq)
	if err != nil || !complete || len(recs) != 2 {
		t.Fatalf("after the source stopped: %d records, complete %v (%v)", len(recs), complete, err)
	}
	f.seconds(2)
	f.close()
	if got := Segments(mustRange(t, a, 0, math.MaxInt64)); len(got) != 2 || got[0].Recs != 2 || got[1].Seq != got[0].Seq+2 {
		t.Fatalf("segments %+v", got)
	}
}

// After a process crash (only the GOP being written is lost) the hole to
// the restart is listed as ceil(H / 6 s) gap entries, not as slivers.
func TestGapEntriesAfterAProcessCrash(t *testing.T) {
	r := newRig(t)
	t0 := r.clk.Now()
	f := r.feeder("ch")
	f.seconds(5)
	a := r.s.Lookup("ch")
	tsf := a.path(a.chunks[len(a.chunks)-1].id, ".ts")
	b, _ := os.ReadFile(tsf)
	os.WriteFile(tsf, append(b, make([]byte, 188*3)...), 0o640) // the GOP being written, no record
	r.reopen()
	r.clk.Add(10 * time.Second)
	g := r.feeder("ch")
	g.seconds(5)
	g.close()
	pl, _, ok, _ := r.s.Lookup("ch").CatchupPlaylist(ms(t0), ms(r.clk.Now()), seqURI)
	if !ok {
		t.Fatal("no playlist")
	}
	_, ents := parsePL(t, pl)
	gaps := 0
	for _, e := range ents {
		if e.gap {
			gaps++
			if e.dur < 1 {
				t.Fatalf("a sliver gap entry %+v\n%s", e, pl)
			}
		}
	}
	if gaps != 2 { // 10.04 s: 6 + 4.04
		t.Fatalf("%d gap entries\n%s", gaps, pl)
	}
}
