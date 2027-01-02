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
	m.Set([]Spec{a})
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
	m.wake()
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
	m.wake()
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
	args, err := Args("/lib/a/vod.mp4", "/lib/a/.part", Spec{Video: "h264", Audio: "aac", Tracks: []int{1, 0}}, p)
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
	if _, err := Args("a", "b", Spec{Video: "h264", Audio: "aac", Tracks: []int{5}}, p); err == nil {
		t.Error("a track the file does not have")
	}
	if _, err := Args("a", "b", Spec{Video: "hevc", Audio: "mp3", Tracks: []int{0}}, p); err == nil {
		t.Error("a copy nothing here can make")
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
