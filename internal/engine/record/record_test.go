package record

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// clock is a manual clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fakeDisk is a disk of total bytes whose use is the recording directory
// plus other (VOD, system).
type fakeDisk struct {
	mu    sync.Mutex
	total uint64
	other uint64
	fail  bool
}

func (f *fakeDisk) usage(dir string) (Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return Usage{}, os.ErrPermission
	}
	var used uint64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			used += uint64(info.Size())
		}
		return nil
	})
	used += f.other
	return Usage{Total: f.total, Free: f.total - min(used, f.total)}, nil
}

func (f *fakeDisk) set(other uint64) {
	f.mu.Lock()
	f.other = other
	f.mu.Unlock()
}

// rig is a store with a manual clock and a fake disk.
type rig struct {
	t    *testing.T
	dir  string
	clk  *clock
	disk *fakeDisk
	s    *Store
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, dir: t.TempDir(), clk: newClock(), disk: &fakeDisk{total: 1 << 40}}
	r.reopen()
	return r
}

func (r *rig) opts() Options {
	return Options{Now: r.clk.Now, ChunkSpan: 10 * time.Second, HoleMin: 3 * time.Second, MinSegment: 4 * time.Second,
		Disk: DiskOptions{Usage: r.disk.usage, FloorBytes: 1}}
}

func (r *rig) reopen() {
	s, err := Open(r.dir, r.opts())
	if err != nil {
		r.t.Fatal(err)
	}
	r.s = s
}

// feeder writes a synthetic channel (25 fps, 1 s GOPs) into an archive
// through the normalizer, one frame per 40 ms of the manual clock.
type feeder struct {
	t     *testing.T
	r     *rig
	w     *writer
	g     *tstest.Gen
	n     *norm.Normalizer
	joint bool
	err   error
}

func (r *rig) feeder(id string) *feeder {
	a, err := r.s.Archive(id)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := a.attach(); err != nil {
		r.t.Fatal(err)
	}
	f := &feeder{t: r.t, r: r, w: newWriter(a, r.s.Writable), g: &tstest.Gen{}}
	f.n = norm.New(norm.Options{}, func(p []byte, start bool) {
		if f.err != nil {
			return
		}
		m := buffer.Mark{Start: start, Joint: start && f.joint}
		if start {
			f.joint = false
		}
		f.err = f.w.write(p, m, 0, r.clk.Now().UnixMilli())
	})
	return f
}

// frames feeds n frames, 40 ms apart.
func (f *feeder) frames(n int) {
	for i := 0; i < n && f.err == nil; i++ {
		f.n.Write(f.g.Next())
		f.r.clk.Add(40 * time.Millisecond)
	}
}

// seconds feeds whole seconds and returns the write error.
func (f *feeder) seconds(s int) error { f.frames(25 * s); return f.err }

func (f *feeder) close() {
	f.w.stop()
	f.w.a.detach()
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func TestIndexRoundTripAndRecovery(t *testing.T) {
	r := newRig(t)
	start := r.clk.Now()
	f := r.feeder("one")
	if err := f.seconds(25); err != nil {
		t.Fatal(err)
	}
	f.close()
	a := r.s.Lookup("one")
	recs, err := a.Range(ms(start), ms(r.clk.Now()))
	if err != nil {
		t.Fatal(err)
	}
	// 25 one-second GOPs (the last ends at the last data, 40 ms short)
	if len(recs) != 25 {
		t.Fatalf("%d records, want 25", len(recs))
	}
	st := a.Status()
	if st.Chunks != 3 { // 10 s chunks
		t.Fatalf("%d chunks, want 3", st.Chunks)
	}
	for i, rec := range recs {
		if rec.Media != ts.ClockHz {
			t.Fatalf("record %d: media %d, want one second", i, rec.Media)
		}
		if i > 0 && rec.Disc() {
			t.Fatalf("record %d: discontinuity without a hole", i)
		}
		if i > 0 && recs[i-1].Chunk == rec.Chunk && rec.Off != recs[i-1].Off+recs[i-1].Size {
			t.Fatal("records not contiguous")
		}
	}
	if !recs[0].Disc() || recs[0].Flags&FlagSegStart == 0 {
		t.Fatal("the first record must start a segment with a discontinuity")
	}
	// every record's data starts at a start point: PAT, then PMT, then the keyframe
	for _, rec := range recs[:3] {
		var b bytes.Buffer
		if _, err := a.Copy(&b, []Rec{rec}); err != nil {
			t.Fatal(err)
		}
		if ts.PID(b.Bytes()) != ts.PIDPAT || int64(b.Len()) != rec.Size {
			t.Fatalf("record does not start with the PAT (pid %#x)", ts.PID(b.Bytes()))
		}
	}

	// reopen: the same records
	r.reopen()
	a = r.s.Lookup("one")
	again, _ := a.Range(ms(start), ms(r.clk.Now()))
	if len(again) != len(recs) || again[len(again)-1] != recs[len(recs)-1] {
		t.Fatalf("after reopening: %d records", len(again))
	}

	// a crash in the middle of the last chunk: a torn index record, the
	// record before it damaged, and TS data written after the last record
	last := recs[len(recs)-1]
	idx := a.path(last.Chunk, ".idx")
	tsPath := a.path(last.Chunk, ".ts")
	b, _ := os.ReadFile(idx)
	b = b[:len(b)-recSize] // the chunk was being written: no seal
	b[len(b)-3] ^= 0xFF    // checksum of the last record
	b = append(b, make([]byte, 20)...)
	if err := os.WriteFile(idx, b, 0o640); err != nil {
		t.Fatal(err)
	}
	tf, _ := os.OpenFile(tsPath, os.O_WRONLY|os.O_APPEND, 0)
	tf.Write(bytes.Repeat([]byte{0x47}, 1000))
	tf.Close()
	r.reopen()
	a = r.s.Lookup("one")
	after, _ := a.Range(ms(start), ms(r.clk.Now()))
	if len(after) != len(recs)-1 || after[len(after)-1] != recs[len(recs)-2] {
		t.Fatalf("after the crash: %d records, want %d", len(after), len(recs)-1)
	}
	if st, _ := os.Stat(tsPath); st.Size() != last.Off {
		t.Fatalf("TS file %d bytes, want it cut to %d", st.Size(), last.Off)
	}
	if st, _ := os.Stat(idx); (st.Size()-headerSize)%recSize != 0 {
		t.Fatal("index not cut to whole records")
	}

	// recording goes on after the restart: a new chunk, numbering continues,
	// the gap since the last record is a hole with a discontinuity
	r.clk.Add(10 * time.Second)
	f = r.feeder("one")
	if err := f.seconds(3); err != nil {
		t.Fatal(err)
	}
	f.close()
	all, _ := a.Range(ms(start), ms(r.clk.Now()))
	n := len(after)
	if len(all) != n+3 || !all[n].Disc() || all[n].Seq <= all[n-1].Seq || all[n].DiscSeq != all[n-1].DiscSeq+1 {
		t.Fatalf("after the restart: %d records; disc %v seq %d after %d", len(all), all[n].Disc(), all[n].Seq, all[n-1].Seq)
	}
	if st := a.Status(); len(st.Holes) != 1 || st.Holes[0].To != all[n].Start {
		t.Fatalf("holes %+v", st.Holes)
	}

	// a chunk whose TS file is gone is dropped; a stray index too
	os.Remove(a.path(all[0].Chunk, ".ts"))
	r.reopen()
	if st := r.s.Lookup("one").Status(); st.Chunks != a.Status().Chunks-1 {
		t.Fatalf("chunk without TS kept: %d chunks", st.Chunks)
	}
	if _, err := os.Stat(a.path(all[0].Chunk, ".idx")); !os.IsNotExist(err) {
		t.Fatal("index of a lost chunk kept")
	}
}

func TestSeekAndHoles(t *testing.T) {
	r := newRig(t)
	t0 := r.clk.Now()
	f := r.feeder("ch")
	f.seconds(12)
	r.clk.Add(20 * time.Second) // the source is away: nothing reaches the buffer
	f.joint = true
	f.seconds(8)
	f.close()
	a := r.s.Lookup("ch")

	// nearest keyframe at or before the start
	from := t0.Add(5500 * time.Millisecond)
	recs, _ := a.Range(ms(from), ms(from)+1)
	if len(recs) != 1 || recs[0].Start > ms(from) || recs[0].Start != ms(t0.Add(5*time.Second)) {
		t.Fatalf("seek to 5.5 s: %+v", recs)
	}

	// the hole: [12 s, 32 s)
	st := a.Status()
	if len(st.Holes) != 1 {
		t.Fatalf("holes: %+v", st.Holes)
	}
	h := st.Holes[0]
	if h.From > ms(t0.Add(12*time.Second)) || h.To != ms(t0.Add(32*time.Second)) {
		t.Fatalf("hole %v–%v", time.UnixMilli(h.From).Sub(t0), time.UnixMilli(h.To).Sub(t0))
	}
	// fully inside the hole: nothing
	if recs, _ := a.Range(ms(t0.Add(15*time.Second)), ms(t0.Add(25*time.Second))); len(recs) != 0 {
		t.Fatalf("inside the hole: %d records", len(recs))
	}
	// a span over the hole: the TS form skips it
	recs, _ = a.Range(ms(t0.Add(10*time.Second)), ms(t0.Add(35*time.Second)))
	if len(recs) != 5 || !recs[2].Disc() {
		t.Fatalf("over the hole: %d records, disc %v", len(recs), len(recs) > 2 && recs[2].Disc())
	}
	var out bytes.Buffer
	n, err := a.Stream(context.Background(), &out, ms(t0.Add(10*time.Second)), ms(t0.Add(35*time.Second)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var want int64
	for _, rec := range recs {
		want += rec.Size
	}
	if n != want || ts.PID(out.Bytes()) != ts.PIDPAT {
		t.Fatalf("stream: %d bytes, want %d", n, want)
	}
	if _, err := a.Stream(context.Background(), io.Discard, ms(t0.Add(15*time.Second)), ms(t0.Add(25*time.Second)), time.Second); err != ErrNotRecorded {
		t.Fatalf("stream inside the hole: %v", err)
	}
}

func TestPlaylists(t *testing.T) {
	r := newRig(t)
	t0 := r.clk.Now()
	f := r.feeder("ch")
	f.seconds(12)
	r.clk.Add(20 * time.Second)
	f.seconds(8)
	a := r.s.Lookup("ch")
	uri := func(s Seg) string { return "seg/" + string(rune('a'+s.Seq%26)) + ".ts" }

	// finished programme: VOD, ENDLIST, a discontinuity at the hole
	pl, kind, ok, err := a.CatchupPlaylist(ms(t0), ms(t0.Add(35*time.Second)), uri)
	if err != nil || !ok || kind != VOD {
		t.Fatalf("vod: %v %v %s", ok, err, kind)
	}
	s := string(pl)
	for _, want := range []string{"#EXT-X-PLAYLIST-TYPE:VOD", "#EXT-X-ENDLIST", "#EXT-X-DISCONTINUITY\n#EXT-X-PROGRAM-DATE-TIME:", "#EXTINF:4.000,", "#EXT-X-TARGETDURATION:8"} {
		if !strings.Contains(s, want) {
			t.Fatalf("vod playlist lacks %q:\n%s", want, s)
		}
	}
	if strings.Count(s, "#EXT-X-DISCONTINUITY\n") != 1 {
		t.Fatalf("one discontinuity expected:\n%s", s)
	}

	// running programme (ends in the future, still recording): EVENT, no
	// ENDLIST, the segment still growing is left out
	pl, kind, _, _ = a.CatchupPlaylist(ms(t0.Add(32*time.Second)), ms(r.clk.Now().Add(time.Hour)), uri)
	s = string(pl)
	if kind != Event || strings.Contains(s, "ENDLIST") || !strings.Contains(s, "#EXT-X-PLAYLIST-TYPE:EVENT") {
		t.Fatalf("event playlist:\n%s", s)
	}
	// 8 s after the hole: one complete 4 s segment, the second one is open
	if strings.Count(s, "#EXTINF") != 1 {
		t.Fatalf("event: one complete segment expected:\n%s", s)
	}
	// a programme that began a moment ago: no segment is complete yet, so
	// there is no playlist to hand out (an empty one cannot be played)
	if pl, _, ok, err := a.CatchupPlaylist(ms(t0.Add(37*time.Second)), ms(r.clk.Now().Add(time.Hour)), uri); ok || err != nil {
		t.Fatalf("a playlist without a segment (%v):\n%s", err, pl)
	}
	// a span that has ended while its last segment is still being written:
	// not VOD yet (the open segment would 404), EVENT without it
	pl, kind, _, _ = a.CatchupPlaylist(ms(t0.Add(32*time.Second)), ms(r.clk.Now().Add(-time.Second)), uri)
	if kind != Event || strings.Count(string(pl), "#EXTINF") != 1 || strings.Contains(string(pl), "ENDLIST") {
		t.Fatalf("ended span with an open segment:\n%s", pl)
	}
	f.close()
	pl, kind, _, _ = a.CatchupPlaylist(ms(t0.Add(32*time.Second)), ms(r.clk.Now().Add(-time.Second)), uri)
	if kind != VOD || strings.Count(string(pl), "#EXTINF") != 2 {
		t.Fatalf("after the recording stopped the programme is finished:\n%s", pl)
	}

	// segments have stable numbers and their records; the hole's gap
	// entries took the numbers between (a 20 s hole: four of 6 s at most)
	segs := Segments(mustRange(t, a, ms(t0), ms(r.clk.Now())))
	for i := 1; i < len(segs); i++ {
		want := segs[i-1].Seq + 1
		if segs[i].Disc {
			want += uint64(gapCount(segs[i].Start-segs[i-1].end(), 6000))
		}
		if segs[i].Seq != want {
			t.Fatalf("segment %d: number %d, want %d", i, segs[i].Seq, want)
		}
	}
	recs, complete, err := a.Segment(segs[1].Seq)
	if err != nil || !complete || len(recs) != 4 {
		t.Fatalf("segment %d: %d records, %v %v", segs[1].Seq, len(recs), complete, err)
	}
	// no recording at all in the span
	if _, _, ok, _ := a.CatchupPlaylist(ms(t0.Add(15*time.Second)), ms(t0.Add(25*time.Second)), uri); ok {
		t.Fatal("a playlist inside the hole")
	}
}

func mustRange(t *testing.T, a *Archive, from, to int64) []Rec {
	recs, err := a.Range(from, to)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func TestDiskThresholdsAndRetention(t *testing.T) {
	r := newRig(t)
	f := r.feeder("old")
	f.seconds(30)
	f.close()
	g := r.feeder("new")
	g.seconds(30)
	g.close()
	used := func() uint64 { u, _ := r.disk.usage(r.dir); return r.disk.total - u.Free }
	rec := used()

	// warn at 85 %
	r.disk.total = rec * 100 / 10 // recording is 10 %
	r.disk.set(r.disk.total * 76 / 100)
	if lvl := r.s.Check(); lvl != LevelWarn || !r.s.Writable() {
		t.Fatalf("at ~86 %%: %v", lvl)
	}
	if d := r.s.Disk(); d.Level != "warn" || d.UsedPct < 85 {
		t.Fatalf("disk status %+v", d)
	}
	// 92 %: the oldest chunks go, whatever channel, until below; VOD (other) untouched
	r.disk.set(r.disk.total * 85 / 100)
	before := r.s.Lookup("old").Status().Chunks + r.s.Lookup("new").Status().Chunks
	lvl := r.s.Check()
	u, _ := r.disk.usage(r.dir)
	if u.UsedPct() >= 92 || lvl != LevelWarn {
		t.Fatalf("after pruning: %.1f %% %v", u.UsedPct(), lvl)
	}
	after := r.s.Lookup("old").Status().Chunks + r.s.Lookup("new").Status().Chunks
	if after >= before || r.s.Disk().Pruned == 0 {
		t.Fatalf("nothing pruned: %d → %d chunks", before, after)
	}
	if st := r.s.Lookup("old").Status(); st.Pruned == 0 {
		t.Fatal("the oldest chunks are the first channel's")
	}
	if r.disk.other != r.disk.total*85/100 {
		t.Fatal("other data touched")
	}
	// 97 % with nothing left to delete: recording stops
	r.disk.set(r.disk.total * 98 / 100)
	if lvl := r.s.Check(); lvl != LevelStop || r.s.Writable() {
		t.Fatalf("at 98 %%: %v writable %v", lvl, r.s.Writable())
	}
	h := r.feeder("new")
	if err := h.seconds(2); err != ErrDiskFull {
		t.Fatalf("recording on a full disk: %v", err)
	}
	h.close()
	// the free floor: plenty of percent, but less than the floor free
	r.disk.set(r.disk.total / 2)
	r.s.opt.Disk.FloorBytes = r.disk.total * 6 / 10
	if lvl := r.s.Check(); lvl != LevelStop {
		t.Fatalf("below the floor: %v", lvl)
	}
	r.s.opt.Disk.FloorBytes = 1
	r.disk.set(0)
	if lvl := r.s.Check(); lvl != LevelOK || !r.s.Writable() {
		t.Fatalf("recovered: %v", lvl)
	}
	// a disk that cannot be measured is not written to
	r.disk.fail = true
	if lvl := r.s.Check(); lvl != LevelStop {
		t.Fatalf("unmeasured disk: %v", lvl)
	}
	r.disk.fail = false
	r.s.Check()

	// retention by days: chunks that ended before now − retention go
	k := r.feeder("new") // the floor test emptied the archives: record again
	if err := k.seconds(30); err != nil {
		t.Fatal(err)
	}
	k.close()
	a := r.s.Lookup("new")
	a.SetRetention((15 * time.Second).Milliseconds())
	first, last, _ := a.Span()
	r.clk.Add(10 * time.Second)
	r.s.Check()
	nf, nl, ok := a.Span()
	if !ok || nf <= first || nl != last {
		t.Fatalf("retention: span %d–%d → %d–%d", first, last, nf, nl)
	}
	if r.s.Disk().Expired == 0 {
		t.Fatal("no chunk expired")
	}
	r.clk.Add(5 * time.Minute) // more in one step would be a jump of the clock (clockWatch)
	r.s.Check()
	if _, _, ok := a.Span(); ok {
		t.Fatal("everything is past the retention")
	}
}

// syncBuf is a bytes.Buffer safe for one writer and one reader.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Len()
}

func TestMinuteDelay(t *testing.T) {
	r := newRig(t)
	t0 := r.clk.Now()
	f := r.feeder("ch")
	f.seconds(60) // recording, still attached
	a := r.s.Lookup("ch")
	const delay = 30 * time.Second
	if !a.DelayReady(delay) {
		t.Fatal("60 s recorded: a 30 s delay is ready")
	}
	if a.DelayReady(2 * time.Minute) {
		t.Fatal("a delay longer than the recording is not ready")
	}
	recs := mustRange(t, a, ms(t0), ms(r.clk.Now()))
	size := func(upTo time.Duration) int { // bytes of the GOPs from 30 s on that started by upTo
		n := 0
		for _, rec := range recs {
			if rec.Start >= ms(t0.Add(30*time.Second)) && rec.Start <= ms(t0.Add(upTo)) {
				n += int(rec.Size)
			}
		}
		return n
	}
	out := &syncBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := a.Delayed(ctx, out, delay, 0, 10*time.Second); done <- err }()
	waitFor(t, func() bool { return out.Len() == size(30*time.Second) })
	time.Sleep(50 * time.Millisecond)
	if out.Len() != size(30*time.Second) {
		t.Fatalf("delayed: %d bytes, only the GOP at now − 30 s (%d) is due", out.Len(), size(30*time.Second))
	}
	r.clk.Add(5 * time.Second) // five more GOPs become due, nothing newer
	waitFor(t, func() bool { return out.Len() == size(35*time.Second) })
	time.Sleep(50 * time.Millisecond)
	if out.Len() != size(35*time.Second) {
		t.Fatal("the delayed stream ran ahead of now − delay")
	}
	cancel()
	<-done
	f.close()

	// the recorder stopped: not ready any more (the agent falls back)
	r.clk.Add(time.Minute)
	if a.DelayReady(delay) {
		t.Fatal("ready without a recorder")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSettings(t *testing.T) {
	for _, c := range []struct {
		s  Settings
		ok bool
	}{
		{Settings{}, true},
		{Settings{Record: true, TimeshiftDays: 7}, true},
		{Settings{Record: true, TimeshiftDays: 7, MinuteDelay: 60, DelayFallback: "stop"}, true},
		{Settings{Record: true}, false},
		{Settings{TimeshiftDays: 3}, false},
		{Settings{MinuteDelay: 5}, false}, // delay needs recording
		{Settings{Record: true, TimeshiftDays: 1, MinuteDelay: 24 * 60}, false},
		{Settings{Record: true, TimeshiftDays: 1, DelayFallback: "x"}, false},
		{Settings{RecordNode: "2"}, false},
	} {
		if err := c.s.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.s, err)
		}
	}
	tm, err := ParseXtreamStart("2026-12-13:20-15", time.UTC)
	if err != nil || !tm.Equal(time.Date(2026, 12, 13, 20, 15, 0, 0, time.UTC)) {
		t.Fatal(tm, err)
	}
}

func TestClockStepBack(t *testing.T) {
	r := newRig(t)
	t0 := r.clk.Now()
	f := r.feeder("ch")
	f.seconds(5)
	r.clk.Add(-3 * time.Second) // NTP steps the clock back
	f.seconds(8)
	f.close()
	a := r.s.Lookup("ch")
	recs := mustRange(t, a, ms(t0), ms(t0.Add(time.Hour)))
	if len(recs) != 13 {
		t.Fatalf("%d records, want 13", len(recs))
	}
	for i := 1; i < len(recs); i++ {
		if recs[i].Start <= recs[i-1].Start {
			t.Fatal("start times went back")
		}
	}
	r.reopen() // nothing is cut at the next start
	if again := mustRange(t, r.s.Lookup("ch"), ms(t0), ms(t0.Add(time.Hour))); len(again) != 13 {
		t.Fatalf("after reopening: %d records", len(again))
	}
}

// TestSegmentNumbersAfterACrash: a process crash leaves only the GOP being
// written (no number yet): numbering goes on without a skip; a damaged
// index record (a machine crash) skips 1000.
func TestSegmentNumbersAfterACrash(t *testing.T) {
	r := newRig(t)
	f := r.feeder("ch")
	f.seconds(12)
	f.close()
	a := r.s.Lookup("ch")
	next, _, _ := a.seqs()
	tsf := a.path(a.chunks[len(a.chunks)-1].id, ".ts")
	b, _ := os.ReadFile(tsf)
	os.WriteFile(tsf, append(b, 0x47), 0o640) // a GOP being written when it crashed
	r.reopen()
	if n, _, _ := r.s.Lookup("ch").seqs(); n != next {
		t.Fatalf("next segment %d after a process crash, want %d", n, next)
	}
	idx := r.s.Lookup("ch").path(r.s.Lookup("ch").chunks[0].id, ".idx")
	ib, _ := os.ReadFile(idx)
	os.WriteFile(idx, append(ib, 1, 2, 3), 0o640) // a torn record
	r.reopen()
	if n, _, _ := r.s.Lookup("ch").seqs(); n < next+1000 {
		t.Fatalf("next segment %d after a torn index record, last handed out %d", n, next-1)
	}
}

func TestOpenSkipsStrayDirectoriesAndChecksThresholds(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "old.bak"), 0o750)
	if _, err := Open(dir, Options{Disk: DiskOptions{Usage: (&fakeDisk{total: 1 << 40}).usage}}); err != nil {
		t.Fatalf("a stray directory stops the store: %v", err)
	}
	if _, err := Open(dir, Options{Disk: DiskOptions{PrunePct: 98, StopPct: 95}}); err == nil {
		t.Fatal("stop below prune accepted")
	}
}

// Once recordings are deleted for space, imports wait until there is clearly
// room again, or nothing is recorded that they could push out.
func TestCatchupFirst(t *testing.T) {
	r := newRig(t)
	f := r.feeder("news")
	f.seconds(60)
	f.close()
	u, _ := r.disk.usage(r.dir)
	rec := r.disk.total - u.Free
	r.disk.total = rec * 10 // recordings are 10 %
	at := func(pct uint64, want bool) {
		t.Helper()
		r.disk.set(r.disk.total * pct / 100)
		if r.s.Check(); r.s.CatchupFirst() != want {
			u, _ := r.disk.usage(r.dir)
			t.Fatalf("other %d %%: %v at %.1f %%", pct, !want, u.UsedPct())
		}
	}
	at(70, false)
	at(84, true) // 94 %: pruned to just below 92 %
	if !r.s.Writable() {
		t.Fatal("recording goes on")
	}
	r.s.Check()
	if !r.s.CatchupFirst() {
		t.Fatal("imports would push the next ones out")
	}
	at(70, false)
	for r.s.dropOldest() {
	}
	at(96, false) // nothing is left to lose: as before, up to the stop level
}

// Deleting that frees nothing does not go on chunk by chunk with every
// check; it goes on at once when the space comes late.
func TestPruneFreesNothing(t *testing.T) {
	r := newRig(t)
	f := r.feeder("news")
	f.seconds(300)
	f.close()
	chunks := func() int { return r.s.Lookup("news").Status().Chunks }
	all := chunks()
	if all < 20 {
		t.Fatalf("%d chunks", all)
	}
	free := uint64(40)
	r.s.opt.Disk.FloorBytes = 1
	r.s.opt.Disk.Usage = func(string) (Usage, error) { return Usage{Total: 1000, Free: free}, nil }
	for range 360 { // an hour of checks
		r.s.Check()
		r.clk.Add(10 * time.Second)
	}
	if left := chunks(); left < all-3 || left == all {
		t.Fatalf("%d chunks, %d left after an hour", all, left)
	}
	// the space of the last one shows up late: the next goes at once
	left := chunks()
	free = 50
	r.s.Check()
	if chunks() != left-1 {
		t.Fatalf("%d chunks, want %d", chunks(), left-1)
	}
}
