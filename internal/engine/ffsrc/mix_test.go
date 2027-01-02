package ffsrc

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/prepared"
)

func TestCodecsOfAFile(t *testing.T) {
	m := mediaInfo{video: "h264", audio: []string{"ac3", "aac", "aac"}}
	for _, c := range []struct {
		tracks []int
		want   string
	}{{nil, "h264/ac3"}, {[]int{1}, "h264/aac"}, {[]int{2, 1}, "h264/aac+aac"}, {[]int{0, 1}, "h264/ac3+aac"}} {
		if got, err := m.codecs(source.PlayoutFile{Audio: c.tracks}); err != nil || got != c.want {
			t.Errorf("tracks %v: %q, %v; want %q", c.tracks, got, err, c.want)
		}
	}
	if _, err := m.codecs(source.PlayoutFile{Audio: []int{3}}); err == nil {
		t.Error("a track the file does not have")
	}
	if got, _ := (mediaInfo{video: "hevc"}).codecs(source.PlayoutFile{}); got != "hevc/no audio" {
		t.Errorf("no audio: %q", got)
	}
}

func TestPlaceInANewList(t *testing.T) {
	f := func(ids ...string) *source.Playout {
		pl := &source.Playout{}
		for _, id := range ids {
			pl.Files = append(pl.Files, source.PlayoutFile{VOD: id})
		}
		return pl
	}
	if at := placeIn(f("a", "b", "c", "b"), source.PlayoutFile{VOD: "b"}, 2); at != 1 && at != 3 {
		t.Errorf("nearest of two: %d", at)
	}
	if at := placeIn(f("x", "a", "b", "c", "b"), source.PlayoutFile{VOD: "b"}, 4); at != 4 {
		t.Errorf("the same place: %d", at)
	}
	if at := placeIn(f("a", "c"), source.PlayoutFile{VOD: "b"}, 1); at != -1 {
		t.Errorf("gone: %d", at)
	}
	if at := placeIn(f("a", "b"), source.PlayoutFile{VOD: "b", Copy: "h264-aac-0"}, 1); at != -1 {
		t.Errorf("the file is not its copy: %d", at)
	}
}

// A list that changes while it plays: the file that plays goes on to its
// end, the next one is the new list's, in the same session.
func TestPlayoutFollowsANewList(t *testing.T) {
	r := testRunner(t)
	r.Root = t.TempDir()
	log := filepath.Join(t.TempDir(), "played")
	r.FFmpeg = fakeFFmpeg(t, `while [ $# -gt 0 ]; do [ "$1" = -i ] && { echo "${2##*/}" >> "`+log+`"; exec cat "${2#file:}"; }; shift; done`)
	for _, n := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(r.Root, n), (&tstest.Gen{}).Frames(75), 0o644); err != nil {
			t.Fatal(err)
		}
		real, err := r.resolve(source.PlayoutFile{Path: n})
		if err != nil {
			t.Fatal(err)
		}
		st, _ := os.Stat(real)
		r.media[real] = mediaInfo{size: st.Size(), mod: st.ModTime(), video: "h264", audio: []string{"aac"}, duration: 3 * time.Second}
	}
	epoch := time.Now()
	list := func(names ...string) *source.Playout {
		pl := &source.Playout{Epoch: epoch, Key: "ch"}
		for _, n := range names {
			pl.Files = append(pl.Files, source.PlayoutFile{Path: n, DurationMS: 3000})
		}
		return pl
	}
	first := list("a", "b")
	r.SetPlayouts(map[string]*source.Playout{"ch": first})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	time.AfterFunc(time.Second, func() { // while a plays: b leaves, c comes
		r.SetPlayouts(map[string]*source.Playout{"ch": list("a", "c")})
	})
	joints := 0
	err := r.runPlayout(ctx, first, func() time.Duration { return 5 * time.Second }, func(b []byte) {
		if len(b) == 0 {
			joints++
		}
	})
	if source.KindOf(err) != source.KindStopped || joints < 2 {
		t.Fatalf("the session ended: %v, %d joints", err, joints)
	}
	played, _ := os.ReadFile(log)
	if got := strings.Join(strings.Fields(string(played)), ""); !strings.HasPrefix(got, "aca") || strings.Contains(got, "b") {
		t.Fatalf("played %s, want a, c, a …", got)
	}
	// without a key a list is what it was started with
	plain := &source.Playout{Files: first.Files}
	if r.listNow(plain) != plain {
		t.Error("a list without a key follows another")
	}
}

// packets reads one stream's packets of a recording: each line's fields.
func packets(t *testing.T, ts []byte, stream, entries string, frames bool) [][]float64 {
	t.Helper()
	f := filepath.Join(t.TempDir(), "out.ts")
	if err := os.WriteFile(f, ts, 0o644); err != nil {
		t.Fatal(err)
	}
	what := "packet=" + entries
	if frames {
		what = "frame=" + entries
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", stream, "-show_entries", what, "-of", "csv=p=0", f).Output()
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]float64
	for _, l := range strings.Fields(string(out)) {
		var row []float64
		for _, x := range strings.Split(strings.Trim(l, ","), ",") {
			v, err := strconv.ParseFloat(x, 64)
			if err != nil {
				row = nil
				break
			}
			row = append(row, v)
		}
		if row != nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// runs are the stretches of rows with the same mark (column 1, rounded by
// round): where each begins (column 0).
func runs(rows [][]float64, round float64) (starts, marks []float64) {
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		m := math.Round(r[1]/round) * round
		if len(marks) == 0 || marks[len(marks)-1] != m {
			starts, marks = append(starts, r[0]), append(marks, m)
		}
	}
	return starts, marks
}

// TestPlayoutMixedFiftyJoints measures the joints of a list whose files
// differ in everything that may differ without a copy (picture size, frame
// rate, sample rate and channels) and of a prepared copy among them: over
// fifty joints the output decodes without an error, no timestamp goes back,
// and the sound of every file begins as far from its picture as in the
// first round.
func TestPlayoutMixedFiftyJoints(t *testing.T) {
	needFFmpeg(t)
	if testing.Short() {
		t.Skip("a minute of real time")
	}
	root := t.TempDir()
	mk := func(name, pattern, size, rate, srate, ch string) {
		out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", pattern+"=size="+size+":rate="+rate,
			"-f", "lavfi", "-i", "sine=frequency=440:sample_rate="+srate, "-t", "1", "-c:v", "libx264", "-preset", "ultrafast", "-bf", "2", "-g", "25",
			"-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "64k", "-ac", ch, "-movflags", "+faststart", filepath.Join(root, name)).CombinedOutput()
		if err != nil {
			t.Fatalf("make %s: %v: %s", name, err, out)
		}
	}
	mk("a.mp4", "testsrc2", "320x240", "25", "48000", "2")
	mk("b.mp4", "smptebars", "640x360", "30", "44100", "1")
	mk("c.mp4", "testsrc", "426x240", "24", "48000", "2")
	// the fourth is a prepared copy: MPEG-4 and AC-3 made H.264 and AAC the way the servers make it
	lib := t.TempDir()
	if err := os.MkdirAll(filepath.Join(lib, "f4"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(lib, "f4", "vod.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=480x270:rate=25", "-f", "lavfi", "-i", "sine=frequency=660:sample_rate=44100",
		"-t", "1", "-c:v", "mpeg4", "-c:a", "ac3", src).CombinedOutput(); err != nil {
		t.Fatalf("make the fourth: %v: %s", err, out)
	}
	fr := ffx.NewRunner(ffx.Config{}, nil)
	probe, err := fr.ProbeSource(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	copies := &prepared.Manager{Library: lib, R: fr, Source: func(string) (ffx.Probe, bool) { return probe, true }}
	defer copies.Close()
	copies.Set([]prepared.Spec{{File: "f4", Key: "h264-aac-0", Video: "h264", Audio: "aac", Tracks: []int{0}}})
	for end := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		if _, ok := copies.Path("f4", "h264-aac-0"); ok {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no prepared copy: %+v", copies.States(5))
		}
	}

	r := testRunner(t)
	r.Root = root
	r.Prepared = copies.Path
	r.Library = func(string) (string, bool) { return src, true }
	spec := source.Spec{URL: "playout:", Playout: &source.Playout{Files: []source.PlayoutFile{{Path: "a.mp4"}, {Path: "b.mp4"}, {Path: "c.mp4"},
		{VOD: "f4", Copy: "h264-aac-0", Audio: []int{0}}}}}
	c := channel.Start(context.Background(), channel.Config{ID: "mix", Sources: []source.Spec{spec}}, channel.Timing{}, r, nil)
	defer c.Stop()
	rd, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := record(t, rd, 56*time.Second)
	st := c.Status()
	if st.Failures != 0 {
		t.Errorf("failures: %d (%v)", st.Failures, st.SourceErrors)
	}
	if st.Joints < 50 {
		t.Fatalf("joints: %d, want at least 50", st.Joints)
	}
	if e := decodeErrors(t, out); e != "" {
		t.Fatalf("decode errors: %s", e)
	}
	dts := videoDTS(t, out)
	for i := 1; i < len(dts); i++ {
		if step := dts[i] - dts[i-1]; step <= 0 || step > 0.25 {
			t.Fatalf("video DTS step %.3f s at packet %d (%.3f → %.3f)", step, i, dts[i-1], dts[i])
		}
	}
	audio := packets(t, out, "a:0", "pts_time", false)
	for i := 1; i < len(audio); i++ {
		if step := audio[i][0] - audio[i-1][0]; step <= 0 || step > 0.25 {
			t.Fatalf("audio PTS step %.3f s at packet %d (%.3f → %.3f)", step, i, audio[i-1][0], audio[i][0])
		}
	}
	// where each file begins: the picture by its width, the sound by its
	// channels (two, one, two, one)
	vStart, widths := runs(packets(t, out, "v:0", "pts_time,width", true), 1)
	aStart, _ := runs(packets(t, out, "a:0", "pts_time,channels", true), 1)
	if len(vStart) < 50 || len(aStart) < 50 {
		t.Fatalf("%d pictures' and %d sounds' beginnings found, want 50 each", len(vStart), len(aStart))
	}
	// the recording begins inside a file: line the two up at the first
	// beginnings that are within a quarter of a second
	type file struct{ v, a float64 }
	var files []file
	for i, j := 1, 1; i < len(vStart)-1 && j < len(aStart)-1; {
		switch d := aStart[j] - vStart[i]; {
		case d < -0.25:
			j++
		case d > 0.25:
			i++
		default:
			files = append(files, file{vStart[i], aStart[j]})
			i, j = i+1, j+1
		}
	}
	if len(files) < 48 {
		t.Fatalf("only %d files' beginnings line up (%d pictures, %d sounds)", len(files), len(vStart), len(aStart))
	}
	for k := range files {
		d := files[k].a - files[k].v
		if math.Abs(d) > 0.1 {
			t.Fatalf("file %d: its sound begins %.3f s from its picture", k+1, d)
		}
		if k >= 4 { // the same file, a round before
			if was := files[k-4].a - files[k-4].v; math.Abs(d-was) > 0.005 {
				t.Fatalf("file %d: sound %.3f s from the picture, a round before %.3f s: they drift", k+1, d, was)
			}
		}
	}
	first, last := files[0], files[len(files)-1]
	t.Logf("%d joints, %d files lined up, 4 picture sizes (%v …); sound minus picture at the first file %.3f s, at the last %.3f s; no decode error",
		st.Joints, len(files), widths[:min(4, len(widths))], first.a-first.v, last.a-last.v)
}
