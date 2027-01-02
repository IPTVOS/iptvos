package prepared

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// library makes a library directory with these files' vod.mp4.
func library(t *testing.T, ids ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, id := range ids {
		if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id, "vod.mp4"), []byte("film "+id), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// fake is a Manager whose copies are made by writing a file; made tells
// which, in order.
func fake(t *testing.T, lib string) (*Manager, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var made []string
	m := &Manager{Library: lib, Source: func(id string) (ffx.Probe, bool) {
		_, err := os.Stat(filepath.Join(lib, id, "vod.mp4"))
		return ffx.Probe{Duration: 60}, err == nil
	}}
	m.Make = func(ctx context.Context, src, dst string, s Spec, p ffx.Probe, percent func(int)) error {
		percent(50)
		mu.Lock()
		made = append(made, s.id())
		mu.Unlock()
		return os.WriteFile(dst, []byte("copy of "+s.id()), 0o644)
	}
	t.Cleanup(m.Close)
	return m, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(made) }
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not within 10 s: %s", what)
}

func stateOf(m *Manager, file, key string) string {
	for _, s := range m.States(1000) {
		if s.File == file && s.Key == key {
			return s.State
		}
	}
	return ""
}

func TestCopiesAreMadeSharedAndDeleted(t *testing.T) {
	lib := library(t, "a", "b")
	m, made := fake(t, lib)
	// before Main's list: nothing is there to report, and nothing happens
	if s := m.States(10); len(s) != 0 {
		t.Fatalf("states before a list: %+v", s)
	}
	a, b := Spec{File: "a", Key: "h264-aac-0", Video: "h264", Audio: "aac", Tracks: []int{0}}, Spec{File: "b", Key: "h264-aac-1+0", Video: "h264", Audio: "aac", Tracks: []int{1, 0}}
	m.Set([]Spec{a, b})
	until(t, "both copies ready", func() bool { return stateOf(m, "a", a.Key) == Ready && stateOf(m, "b", b.Key) == Ready })
	if got := made(); !slices.Equal(got, []string{"a/h264-aac-0", "b/h264-aac-1+0"}) {
		t.Fatalf("made %v, want the list's order", got)
	}
	p, ok := m.Path("a", a.Key)
	if !ok || filepath.Base(p) != "playout.h264-aac-0.mp4" {
		t.Fatalf("path of a ready copy: %q %v", p, ok)
	}
	// the same list again (another channel with the same format): nothing is made twice
	m.Set([]Spec{a, b})
	time.Sleep(100 * time.Millisecond)
	if len(made()) != 2 {
		t.Fatalf("made again: %v", made())
	}
	// Main has a as ready: it is no longer reported; b still is
	a.Have = true
	m.Set([]Spec{a, b})
	if st := m.States(10); len(st) != 1 || st[0].File != "b" || st[0].Size == 0 || st[0].DurationMS != 60000 {
		t.Fatalf("states: %+v", st)
	}
	// no channel needs b's copy any more: it is deleted, a's stays, the films stay
	m.Keep = 200 * time.Millisecond
	m.Set([]Spec{a})
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(lib, "b", "playout.h264-aac-1+0.mp4")); err != nil {
		t.Fatalf("b's copy is gone at once: %v", err)
	}
	time.Sleep(m.Keep)
	wake(m.look)
	until(t, "b's copy deleted", func() bool {
		_, err := os.Stat(filepath.Join(lib, "b", "playout.h264-aac-1+0.mp4"))
		return os.IsNotExist(err)
	})
	for _, f := range []string{"a/playout.h264-aac-0.mp4", "a/playout.h264-aac-0.json", "a/vod.mp4", "b/vod.mp4"} {
		if _, err := os.Stat(filepath.Join(lib, f)); err != nil {
			t.Errorf("%s is gone: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(lib, "b", "playout.h264-aac-1+0.json")); !os.IsNotExist(err) {
		t.Errorf("b's copy left its note behind: %v", err)
	}
	// a copy Main takes for ready is lost: it says so first, and makes it again
	os.Remove(filepath.Join(lib, "a", "playout.h264-aac-0.mp4"))
	if _, ok := m.Path("a", a.Key); ok {
		t.Fatal("a lost copy has a path")
	}
	wake(m.look)
	until(t, "the lost copy made again", func() bool { return len(made()) == 3 })
}

func TestCopyFailsAndIsTriedAgain(t *testing.T) {
	lib := library(t, "a")
	m, made := fake(t, lib)
	room := errors.New("no_space: 1 bytes free, 2 needed")
	var mu sync.Mutex
	full := true
	m.Room = func(int64) error {
		mu.Lock()
		defer mu.Unlock()
		if full {
			return room
		}
		return nil
	}
	m.RetryAfter = 50 * time.Millisecond
	changed := make(chan struct{}, 8)
	m.Changed = func() { changed <- struct{}{} }
	m.Set([]Spec{{File: "a", Key: "h264-ac3-0", Video: "h264", Audio: "ac3", Tracks: []int{0}}, {File: "gone", Key: "h264-ac3-0", Video: "h264", Audio: "ac3", Tracks: []int{0}}})
	until(t, "failed for the disk", func() bool { return stateOf(m, "a", "h264-ac3-0") == Failed })
	if len(made()) != 0 {
		t.Fatal("made without room")
	}
	var why string
	for _, s := range m.States(10) {
		if s.File == "a" {
			why = s.Error
		}
	}
	if !strings.Contains(why, "no_space") {
		t.Fatalf("the reason: %q", why)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("a failed copy was not told")
	}
	mu.Lock()
	full = false
	mu.Unlock()
	time.Sleep(2 * m.RetryAfter) // its next try is due
	wake(m.kick)
	until(t, "made once there is room", func() bool { return stateOf(m, "a", "h264-ac3-0") == Ready })
	// a file this server does not have fails with its reason and holds nothing up
	until(t, "the missing file failed", func() bool { return stateOf(m, "gone", "h264-ac3-0") == Failed })
}

func TestBadSpecsAreLeftOut(t *testing.T) {
	m, _ := fake(t, library(t, "a"))
	m.Set([]Spec{{File: "../a", Key: "h264-aac-0"}, {File: "a", Key: "../x"}, {File: "a", Key: "UP"}, {File: "a", Key: ""}})
	if s := m.States(10); len(s) != 0 {
		t.Fatalf("kept: %+v", s)
	}
	if _, ok := m.Path("a", "../vod"); ok {
		t.Fatal("a path outside the copies")
	}
}

func TestCan(t *testing.T) {
	for _, c := range []struct {
		v      string
		a      []string
		tv, ta string
		want   bool
	}{
		{"hevc", []string{"aac"}, "h264", "aac", true},           // the picture is encoded
		{"h264", []string{"ac3"}, "h264", "aac", true},           // only the sound
		{"h264", []string{"aac"}, "hevc", "aac", false},          // nothing here makes HEVC
		{"hevc", []string{"aac"}, "hevc", "eac3", true},          // HEVC copied
		{"h264", []string{"aac"}, "h264", "mp3", false},          // no MP3 encoder
		{"h264", []string{"mp3", "mp3"}, "h264", "mp3", true},    // nothing to encode
		{"h264", nil, "h264", "aac", false},                      // no sound to give
		{"h264", []string{"aac"}, "h264", "", true},              // a channel without sound
		{"", []string{"aac"}, "h264", "aac", false},              // no picture
		{"h264", []string{"aac", "dts"}, "h264", "ac3", true},    // both tracks encoded
		{"h264", []string{"aac", "opus"}, "h264", "opus", false}, // one would have to become Opus
	} {
		if got := Can(c.v, c.a, c.tv, c.ta); got != c.want {
			t.Errorf("Can(%s %v → %s/%s) = %v", c.v, c.a, c.tv, c.ta, got)
		}
	}
}

func TestArgs(t *testing.T) {
	p := ffx.Probe{Duration: 10, Streams: []ffx.Stream{{Index: 0, Type: "video", Codec: "hevc"}, {Index: 1, Type: "audio", Codec: "aac", Channels: 2},
		{Index: 2, Type: "audio", Codec: "dts", Channels: 8}, {Index: 3, Type: "subtitle", Codec: "subrip"}}}
	args, err := Args("/lib/a/vod.mp4", "/lib/a/.part", Spec{Video: "h264", Audio: "aac", Tracks: []int{1, 0}}, p, true)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(args, " ")
	for _, want := range []string{"-map 0:0 -map 0:2 -map 0:1", "-sn -dn", "-c:v:0 libx264", "-c:a:0 aac -b:a:0 192k -ac:a:0 6", "-c:a:1 copy", "-f mp4"} {
		if !strings.Contains(got, want) {
			t.Errorf("args lack %q: %s", want, got)
		}
	}
	if strings.Contains(got, "scale") || strings.Contains(got, "-r ") || strings.Contains(got, "-af") || strings.Contains(got, "loudnorm") {
		t.Errorf("the size, the frame rate or the sound's level is touched: %s", got)
	}
	// an HDR picture is made one for ordinary screens, where FFmpeg can
	p.Streams[0].Transfer, p.Streams[0].FieldOrder = "smpte2084", "progressive"
	for _, tone := range []bool{true, false} {
		args, _ := Args("a", "b", Spec{Video: "h264", Audio: "aac", Tracks: []int{0}}, p, tone)
		if got := strings.Join(args, " "); strings.Contains(got, "tonemap") != tone || strings.Contains(got, "bwdif") {
			t.Errorf("tone mapping %v: %s", tone, got)
		}
	}
	if _, err := Args("a", "b", Spec{Video: "h264", Audio: "aac", Tracks: []int{5}}, p, true); err == nil {
		t.Error("a track the file does not have")
	}
	if _, err := Args("a", "b", Spec{Video: "hevc", Audio: "mp3", Tracks: []int{0}}, p, true); err == nil {
		t.Error("a copy nothing here can make")
	}
}

// TestNothingIsSaidBeforeTheDiskWasLookedAt: after a restart the copies that
// are there are never told as waiting: Main would take the channel off the
// list they play in. One is being made meanwhile and holds nothing up.
func TestNothingIsSaidBeforeTheDiskWasLookedAt(t *testing.T) {
	lib := library(t, "a", "b", "c")
	first, _ := fake(t, lib)
	list := []Spec{{File: "a", Key: "h264-aac-0", Have: true}, {File: "b", Key: "h264-aac-0", Have: true}}
	first.Set(list)
	until(t, "made", func() bool {
		_, a := first.Path("a", "h264-aac-0")
		_, b := first.Path("b", "h264-aac-0")
		return a && b
	})
	first.Close()
	// a copy whose making the stop cut off
	part := filepath.Join(lib, "c", ".playout.h264-aac-0.part")
	if err := os.WriteFile(part, []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}

	again, _ := fake(t, lib)
	building := make(chan struct{})
	again.Make = func(ctx context.Context, src, dst string, s Spec, p ffx.Probe, percent func(int)) error {
		close(building)
		<-ctx.Done() // an hour-long film
		return ctx.Err()
	}
	stop, said := make(chan struct{}), make(chan State, 1)
	go func() {
		for {
			select {
			case <-stop:
				close(said)
				return
			default:
			}
			for _, s := range again.States(100) {
				if s.File != "c" {
					said <- s
					return
				}
			}
		}
	}()
	again.Set(append([]Spec{{File: "c", Key: "h264-aac-0"}}, list...))
	<-building
	// a changed list while the film is made: looked at all the same
	again.Set([]Spec{{File: "c", Key: "h264-aac-0"}, list[0], {File: "b", Key: "h264-aac-0"}})
	until(t, "b told as ready", func() bool { return stateOf(again, "b", "h264-aac-0") == Ready || len(said) > 0 })
	close(stop)
	if s, ok := <-said; ok && s.State != Ready {
		t.Fatalf("told of a copy that is there: %+v", s)
	}
	if st := stateOf(again, "c", "h264-aac-0"); st != Building && st != Queued {
		t.Fatalf("the one that was cut off: %q", st)
	}
}

// TestCopiesKeepToTheListsOrder: while the disk is still being looked at, a
// later title is not made before an earlier one that was not looked at yet.
func TestCopiesKeepToTheListsOrder(t *testing.T) {
	lib := library(t, "a", "b")
	m, made := fake(t, lib)
	m.init()
	first, second := Spec{File: "a", Key: "h264-aac-0"}, Spec{File: "b", Key: "h264-aac-0"}
	m.mu.Lock() // the look came as far as the second one's turn, not yet to the first (a list that changed meanwhile)
	m.want, m.looked[second.id()] = []Spec{first, second}, true
	m.mu.Unlock()
	wake(m.kick)
	time.Sleep(50 * time.Millisecond)
	if got := made(); len(got) != 0 {
		t.Fatalf("made before the disk was looked at: %v", got)
	}
	m.mu.Lock()
	m.looked[first.id()] = true
	m.mu.Unlock()
	wake(m.kick)
	until(t, "both made", func() bool { return len(made()) >= 2 })
	if got := made(); !slices.Equal(got, []string{first.id(), second.id()}) {
		t.Fatalf("made %v, want the list's order", got)
	}
}

// TestCopiesKeepToTheirRoom: the copies take no more than they may: they are
// made in the list's order, the rest waits for room, and what no channel needs
// goes first, the oldest before the others.
func TestCopiesKeepToTheirRoom(t *testing.T) {
	lib := library(t, "a", "b", "c", "d")
	m, made := fake(t, lib)
	m.Source = func(string) (ffx.Probe, bool) {
		return ffx.Probe{Duration: 60, Streams: []ffx.Stream{{Type: "video", Codec: "h264"}}}, true
	}
	for _, id := range []string{"a", "b", "c", "d"} { // the copy is taken to be as large as the file
		if err := os.WriteFile(filepath.Join(lib, id, "vod.mp4"), make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m.Make = func(make func(context.Context, string, string, Spec, ffx.Probe, func(int)) error) func(context.Context, string, string, Spec, ffx.Probe, func(int)) error {
		return func(ctx context.Context, src, dst string, s Spec, p ffx.Probe, pct func(int)) error {
			if err := make(ctx, src, dst, s, p, pct); err != nil {
				return err
			}
			b, _ := os.ReadFile(src)
			return os.WriteFile(dst, b, 0o644)
		}
	}(m.Make)
	m.Limit = func() int64 { return 2500 }
	spec := func(ids string) (out []Spec) {
		for _, id := range ids {
			out = append(out, Spec{File: string(id), Key: "h264-aac-0", Video: "h264", Audio: "aac", Tracks: []int{0}})
		}
		return out
	}
	m.Set(spec("cab"))
	until(t, "two made, the third without room", func() bool { return stateOf(m, "b", "h264-aac-0") == NoRoom })
	if got := made(); !slices.Equal(got, []string{"c/h264-aac-0", "a/h264-aac-0"}) {
		t.Fatalf("made %v", got)
	}
	if used, limit := m.Usage(); used != 2000 || limit != 2500 {
		t.Fatalf("takes %d of %d", used, limit)
	}
	// c is no longer needed, then a neither: b takes c's place, a stays
	m.Set(spec("a"))
	time.Sleep(20 * time.Millisecond)
	m.Set(nil)
	m.Set(spec("b"))
	until(t, "b made", func() bool { return stateOf(m, "b", "h264-aac-0") == Ready })
	if _, ok := m.Path("c", "h264-aac-0"); ok {
		t.Error("the oldest copy no channel needs is still there")
	}
	if _, ok := m.Path("a", "h264-aac-0"); !ok {
		t.Error("the other one went too")
	}
	// back to a: nothing is made again
	n := len(made())
	m.Set(spec("ab"))
	until(t, "a taken as it is", func() bool { return stateOf(m, "a", "h264-aac-0") == Ready })
	if len(made()) != n {
		t.Errorf("made again: %v", made())
	}
}

// TestDiskFillsUpMeanwhile: a copy is given up before it fills the disk.
func TestDiskFillsUpMeanwhile(t *testing.T) {
	lib := library(t, "a")
	m, _ := fake(t, lib)
	var full atomic.Bool
	m.Writable = func() bool { return !full.Load() }
	m.RetryAfter = 50 * time.Millisecond
	m.Make = func(ctx context.Context, src, dst string, s Spec, p ffx.Probe, percent func(int)) error {
		if err := os.WriteFile(dst, []byte("half"), 0o644); err != nil {
			return err
		}
		full.Store(true)
		<-ctx.Done()
		return ctx.Err()
	}
	m.Set([]Spec{{File: "a", Key: "h264-aac-0"}})
	until(t, "given up", func() bool { return stateOf(m, "a", "h264-aac-0") == Failed })
	if found, _ := filepath.Glob(filepath.Join(lib, "a", ".playout*")); len(found) > 0 {
		t.Errorf("left behind: %v", found)
	}
	if s := m.States(1); len(s) != 1 || !strings.Contains(s[0].Error, "no_space") {
		t.Errorf("told: %+v", s)
	}
}

func TestShortCopyIsNotReady(t *testing.T) {
	file := func(video, audio, all float64) ffx.Probe {
		return ffx.Probe{Duration: all, Streams: []ffx.Stream{{Type: "video", Duration: video}, {Type: "audio", Duration: audio}, {Type: "audio", Duration: all}}}
	}
	s := Spec{Audio: "aac", Tracks: []int{0}}
	for _, c := range []struct {
		src  ffx.Probe
		got  float64
		good bool
	}{
		{file(5400, 5398, 5400), 5400, true},
		{file(5400, 5398, 5400), 5320, true},
		{file(5400, 5398, 5400), 1800, false},
		{file(5400, 5398, 7200), 5400, true}, // a track that is not in the copy is longer
		{file(10, 10, 10), 3.3, false},
		{file(0, 0, 5400), 1800, false},
		{ffx.Probe{}, 1800, true},
	} {
		if err := whole(s, c.src, ffx.Probe{Duration: c.got}); (err == nil) != c.good {
			t.Errorf("%v of %v: %v", c.got, c.src, err)
		}
	}
	m := &Manager{RetryAfter: 10 * time.Minute}
	if a, b, c := m.wait(1), m.wait(3), m.wait(50); a != 10*time.Minute || b != 40*time.Minute || c != 24*time.Hour {
		t.Errorf("tries after %v, %v, %v", a, b, c)
	}
}

// TestRealCopy makes a copy with FFmpeg: the picture of another codec
// becomes H.264 of the same size and frame rate, the two tracks come in the
// order asked for, one encoded and one copied.
func TestRealCopy(t *testing.T) {
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("needs " + p)
		}
	}
	lib := t.TempDir()
	if err := os.MkdirAll(filepath.Join(lib, "f1"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(lib, "f1", "vod.mp4")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=426x240:rate=30", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000", "-t", "4", "-map", "0:v", "-map", "1:a", "-map", "2:a", "-c:v", "mpeg4", "-c:a:0", "ac3", "-c:a:1", "aac",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=ger", src).CombinedOutput()
	if err != nil {
		t.Fatalf("source: %v: %s", err, out)
	}
	r := ffx.NewRunner(ffx.Config{}, nil)
	probe, err := r.ProbeSource(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Library: lib, R: r, Source: func(string) (ffx.Probe, bool) { return probe, true }}
	defer m.Close()
	m.Set([]Spec{{File: "f1", Key: "h264-aac-1+0", Video: "h264", Audio: "aac", Tracks: []int{1, 0}}})
	for end := time.Now().Add(2 * time.Minute); stateOf(m, "f1", "h264-aac-1+0") != Ready; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no copy: %+v", m.States(10))
		}
	}
	path, ok := m.Path("f1", "h264-aac-1+0")
	if !ok {
		t.Fatal("no path")
	}
	got, err := r.ProbeSource(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := got.Video()
	a := got.Of("audio")
	if v.Codec != "h264" || v.Width != 426 || v.Height != 240 || v.FrameRate < 29.9 || v.FrameRate > 30.1 {
		t.Errorf("picture: %+v", v)
	}
	if len(a) != 2 || a[0].Codec != "aac" || a[1].Codec != "aac" || a[0].Language != "ger" || a[1].Language != "eng" {
		t.Errorf("sound: %+v", a)
	}
	st := m.States(10)
	if len(st) != 1 || st[0].DurationMS < 3800 || st[0].DurationMS > 4300 || st[0].Size == 0 {
		t.Errorf("state: %+v", st)
	}
}

// TestRealDifficultFiles: an HDR picture becomes one for ordinary screens and
// says so, also in 4K within the memory the library's FFmpeg may take, an
// interlaced one whole pictures, and a damaged file gets no copy.
func TestRealDifficultFiles(t *testing.T) {
	r := ffx.NewRunner(ffx.Config{}, nil)
	if r.Available() != nil || !r.Filters(t.Context(), "zscale", "tonemap") {
		t.Skip("needs FFmpeg with zscale and tonemap")
	}
	lib := t.TempDir()
	files := map[string]ffx.Probe{}
	mk := func(id string, args ...string) string {
		t.Helper()
		dir := filepath.Join(lib, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "vod.mp4")
		args = append(append([]string{"-nostdin", "-v", "error", "-y"}, args...), "-c:a", "ac3", p)
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", id, err, out)
		}
		q, err := r.ProbeSource(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for i := range q.Streams { // as an import noted it before it looked at this
			q.Streams[i].Transfer, q.Streams[i].FieldOrder = "", ""
		}
		files[id] = q
		return p
	}
	in := func(size, rate, secs string) []string {
		return []string{"-f", "lavfi", "-i", "testsrc2=size=" + size + ":rate=" + rate, "-f", "lavfi", "-i", "sine=sample_rate=48000", "-t", secs}
	}
	pq := "log-level=none:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:hdr10=1:max-cll=1000,400"
	hdr := []string{"-c:v", "libx265", "-preset", "ultrafast", "-pix_fmt", "yuv420p10le", "-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc", "-x265-params", pq}
	mk("hdr4k", append(in("3840x2160", "25", "2"), hdr...)...)
	mk("sdr4k", append(in("3840x2160", "25", "2"), "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=none", "-pix_fmt", "yuv420p")...)
	mk("fields", append(in("720x576", "50", "3"), "-vf", "interlace", "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=none:interlace=tff", "-pix_fmt", "yuv420p")...)
	cut := mk("cut", append(in("640x360", "25", "30"), "-c:v", "mpeg4", "-movflags", "+faststart")...)
	st, _ := os.Stat(cut)
	if err := os.Truncate(cut, st.Size()/3); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Library: lib, R: r, Source: func(id string) (ffx.Probe, bool) { p, ok := files[id]; return p, ok }}
	defer m.Close()
	var want []Spec
	for id := range files {
		want = append(want, Spec{File: id, Key: "h264-aac-0", Video: "h264", Audio: "aac", Tracks: []int{0}})
	}
	m.Set(want)
	for end := time.Now().Add(4 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
		left := 0
		for id := range files {
			if s := stateOf(m, id, "h264-aac-0"); s != Ready && s != Failed {
				left++
			}
		}
		if left == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("not done: %+v", m.States(10))
		}
	}
	for _, s := range m.States(10) {
		if s.File == "cut" {
			if s.State != Failed || !strings.Contains(s.Error, "damaged") {
				t.Errorf("a damaged file: %+v", s)
			}
			continue
		}
		if s.State != Ready {
			t.Errorf("%s: %+v", s.File, s)
			continue
		}
		p, _ := m.Path(s.File, s.Key)
		q, err := r.ProbeSource(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		v, _ := q.Video()
		if v.PixFmt != "yuv420p" || v.HDR() || s.File == "hdr4k" && v.Transfer != "bt709" {
			t.Errorf("%s: %+v", s.File, v)
		}
		if s.File == "fields" { // no frame of it is made of two fields
			out, _ := exec.Command("ffmpeg", "-nostdin", "-hide_banner", "-i", p, "-vf", "idet", "-an", "-f", "null", "-").CombinedOutput()
			for _, l := range strings.Split(string(out), "\n") {
				if _, n, ok := strings.Cut(l, "Multi frame detection:"); ok && !strings.Contains(n, "Undetermined:    75") {
					t.Log(n)
				}
			}
			if v.FieldOrder != "progressive" && v.FieldOrder != "" || v.FrameRate != 25 {
				t.Errorf("the interlaced film: %+v", v)
			}
		}
		t.Logf("%s: %d ms, %s %s %s", s.File, s.DurationMS, v.PixFmt, v.Transfer, v.FieldOrder)
	}
}
