package ffsrc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// makeFilm makes a film with a picture that can begin every two seconds.
func makeFilm(t *testing.T, path, size string, secs string, tracks int) {
	t.Helper()
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=" + size + ":rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", secs, "-map", "0:v"}
	for range tracks {
		args = append(args, "-map", "1:a")
	}
	args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-g", "50", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "64k", "-movflags", "+faststart", path)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("make %s: %v: %s", path, err, out)
	}
}

// TestRealZapIntoAMixedChannel: the first picture of a channel with thousands
// of titles, prepared copies, two sound tracks and a title before its list is
// there as soon as the one of a channel with a single film.
func TestRealZapIntoAMixedChannel(t *testing.T) {
	needFFmpeg(t)
	root := t.TempDir()
	makeFilm(t, filepath.Join(root, "film.mp4"), "1280x720", "60", 1)
	makeFilm(t, filepath.Join(root, "two.mp4"), "1280x720", "60", 2)
	makeFilm(t, filepath.Join(root, "copy.mp4"), "640x360", "60", 2)
	r := testRunner(t)
	r.Root = root
	r.Prepared = func(string, string) (string, bool) { return filepath.Join(root, "copy.mp4"), true }
	r.Library = func(string) (string, bool) { return filepath.Join(root, "two.mp4"), true }
	film := source.PlayoutFile{Path: "film.mp4", DurationMS: 60000}
	two := source.PlayoutFile{VOD: "two", DurationMS: 60000, Audio: []int{0, 1}}
	made := source.PlayoutFile{VOD: "other", Copy: "h264-aac-0-1", DurationMS: 60000, Audio: []int{0, 1}}
	long := func(first source.PlayoutFile) (l []source.PlayoutFile) {
		for range 2000 {
			l = append(l, first, two)
		}
		return l
	}
	first := func(what string, pl func(now time.Time) *source.Playout) time.Duration {
		var took []time.Duration
		for i := range 5 {
			spec := source.Spec{URL: "playout:", Playout: pl(time.Now().Add(-time.Duration(13+7*i) * time.Second))}
			c := channel.Start(context.Background(), channel.Config{ID: "zap", Sources: []source.Spec{spec}}, channel.Timing{}, r, nil)
			_, release, err := c.Attach(context.Background(), 15*time.Second)
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			for end := time.Now().Add(15 * time.Second); c.Status().FirstPicture == 0 && time.Now().Before(end); {
				time.Sleep(5 * time.Millisecond)
			}
			took = append(took, c.Status().FirstPicture)
			release()
			c.Stop()
		}
		slices.Sort(took)
		t.Logf("%-32s first picture after %v (median %v)", what, took, took[2].Round(time.Millisecond))
		if took[0] == 0 {
			t.Fatalf("%s: no picture", what)
		}
		return took[2]
	}
	plain := first("one film", func(at time.Time) *source.Playout {
		return &source.Playout{Epoch: at, Files: []source.PlayoutFile{film}}
	})
	for what, pl := range map[string]func(time.Time) *source.Playout{
		"4000 titles, in a file": func(at time.Time) *source.Playout { return &source.Playout{Epoch: at, Files: long(two)} },
		"4000 titles, in a copy": func(at time.Time) *source.Playout { return &source.Playout{Epoch: at, Files: long(made)} },
		"4000 titles, in the one before": func(at time.Time) *source.Playout {
			return &source.Playout{Epoch: at.Add(time.Minute), Files: long(two), Lead: &source.PlayoutLead{PlayoutFile: made, Start: at, Until: at.Add(time.Minute)}}
		},
	} {
		if d := first(what, pl); d > plain+500*time.Millisecond {
			t.Errorf("%s: %v, a channel with one film %v", what, d, plain)
		}
	}
}

// TestRealFileReplacedOnAir: another file under the name of the one on air:
// the old one plays to its end, the new one the next time.
func TestRealFileReplacedOnAir(t *testing.T) {
	needFFmpeg(t)
	root := t.TempDir()
	makeFilm(t, filepath.Join(root, "a.mp4"), "320x240", "8", 1)
	makeFilm(t, filepath.Join(root, "new.mp4"), "640x360", "8", 1)
	r := testRunner(t)
	r.Root = root
	pl := &source.Playout{Epoch: time.Now(), Files: []source.PlayoutFile{{Path: "a.mp4", DurationMS: 8000}}}
	c := channel.Start(context.Background(), channel.Config{ID: "swap", Sources: []source.Spec{{URL: "playout:", Playout: pl}}}, channel.Timing{}, r, nil)
	defer c.Stop()
	rd, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	time.AfterFunc(time.Second, func() { _ = os.Rename(filepath.Join(root, "new.mp4"), filepath.Join(root, "a.mp4")) })
	out := record(t, rd, 13*time.Second)
	if st := c.Status(); st.Failures != 0 {
		t.Errorf("failures: %d (%v)", st.Failures, st.SourceErrors)
	}
	if e := decodeErrors(t, out); e != "" {
		t.Fatalf("decode errors: %s", e)
	}
	starts, widths := runs(packets(t, out, "v:0", "pts_time,width", true), 1)
	if len(widths) != 2 || widths[0] != 320 || widths[1] != 640 || starts[1]-starts[0] < 5 {
		t.Fatalf("pictures %v from %v: want the old film to its end, then the new one", widths, starts)
	}
	t.Logf("the old film played %.1f s more, then the new one", starts[1]-starts[0])
}
