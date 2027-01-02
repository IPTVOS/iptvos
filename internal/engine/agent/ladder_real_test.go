package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// realClip is secs seconds of a moving test picture with a tone.
func realClip(t *testing.T, codec string, secs int) []byte {
	t.Helper()
	video := map[string][]string{
		"h264": {"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-sc_threshold", "0", "-b:v", "4M", "-maxrate", "4M", "-bufsize", "4M"},
		"hevc": {"-c:v", "libx265", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-x265-params", "log-level=error:keyint=25:min-keyint=25:scenecut=0:open-gop=0", "-b:v", "3M"},
	}[codec]
	f := filepath.Join(t.TempDir(), codec+".ts")
	a := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", strconv.Itoa(secs), "-c:a", "aac"}, video...)
	if out, err := exec.Command("ffmpeg", append(a, "-f", "mpegts", f)...).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// realSource sends clip as fast as it plays, from its start for each reader.
func realSource(t *testing.T, clip []byte, secs int) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		step := len(clip) / (secs * 50) / 188 * 188
		began := time.Now()
		for i := 0; ; i++ {
			at := i * step % (len(clip) / step * step)
			if _, err := w.Write(clip[at:min(at+step, len(clip))]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			if d := time.Until(began.Add(time.Duration(i) * 20 * time.Millisecond)); d > 0 {
				select {
				case <-time.After(d):
				case <-r.Context().Done():
					return
				}
			}
		}
	}))
	t.Cleanup(s.Close)
	return s.URL
}

// starts are the times players needed for their first picture.
type starts []time.Duration

func (s starts) median() time.Duration {
	c := slices.Clone(s)
	slices.Sort(c)
	return c[len(c)/2]
}

func (s starts) String() string {
	return fmt.Sprintf("%d ms (%d to %d, %d starts)", s.median().Milliseconds(), slices.Min(s).Milliseconds(), slices.Max(s).Milliseconds(), len(s))
}

// firstPicture is how long FFmpeg as a player takes for a picture of the
// channel. It opens every quality of a list before it shows one. args: what
// it says of itself.
func firstPicture(t *testing.T, base string, args ...string) time.Duration {
	t.Helper()
	args = append([]string{"-v", "error"}, args...)
	began := time.Now()
	out, err := exec.Command("ffmpeg", append(args, "-i", base+"/live/c.m3u8", "-map", "0:v:0", "-frames:v", "1", "-f", "null", "-")...).CombinedOutput()
	if err != nil {
		t.Errorf("player: %v %s", err, strings.TrimSpace(string(out)))
	}
	return time.Since(began)
}

// A viewer of the channel itself never notices that it has lower qualities:
// his first picture comes as soon as without them, whatever the codec and
// whatever becomes of the conversions. IPTVOS_TEST_STARTS: so many starts of
// each kind.
func TestFirstPictureWithQualities(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " is not installed")
		}
	}
	n, _ := strconv.Atoi(os.Getenv("IPTVOS_TEST_STARTS"))
	n = max(n, 3)
	// FFmpeg's reader as it is, under another name, and as nobody can tell
	byName, renamed, hidden := []string{}, []string{"-user_agent", "SomeBox/1.0"}, []string{"-user_agent", "SomeBox/1.0", "-icy", "0"}
	hangs := filepath.Join(t.TempDir(), "hangs")
	dies := filepath.Join(t.TempDir(), "dies")
	_ = os.WriteFile(hangs, []byte("#!/bin/sh\nexec sleep 1000\n"), 0o755)
	_ = os.WriteFile(dies, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	const secs = 90
	// what a start with qualities may take longer: 50 ms is the aim, the rest
	// is a busy test machine
	const more = 300 * time.Millisecond
	for _, codec := range []string{"h264", "hevc"} {
		src := realSource(t, realClip(t, codec, secs), secs)
		agent := func(program string, on bool) (*Agent, string, func()) {
			o := channel.Options{}
			if on {
				o.Qualities = []string{"720p", "480p", "p7"}
			}
			run := t.TempDir()
			a := New(Config{BufferBudgetMB: 1024, HLS: HLSConfig{Dir: t.TempDir()}, FFmpeg: ffsrc.Config{FFmpeg: program, RuntimeDir: run, RlimitASMB: -1},
				Channels: []channel.Config{{ID: "c", Sources: []source.Spec{{URL: src}}, Options: o}}}, channel.Timing{}, nil)
			a.profiles.Store(&map[string]ffsrc.Profile{"p7": {Height: 240, MaxKbps: 600}})
			s := httptest.NewServer(a.Handler())
			return a, s.URL, func() { s.CloseClientConnections(); s.Close(); a.Close() }
		}
		compare := func(what string, off, on starts) {
			t.Logf("%s, %s: without %s, with %s", codec, what, off, on)
			if on.median() > off.median()+more {
				t.Errorf("%s, %s: the first picture comes %d ms later", codec, what, (on.median() - off.median()).Milliseconds())
			}
		}
		// the first viewer of the channel
		cold := func(program string, on, full bool, player []string) time.Duration {
			a, base, end := agent(program, on)
			defer end()
			if full {
				a.ff.SetLimits(ffsrc.Limits{Channels: 1})
				defer a.ff.Rung("other#480p", ffsrc.Profiles["480p"]).Leave()
			}
			return firstPicture(t, base, player...)
		}
		for _, c := range []struct {
			what, program string
			full          bool
			player        []string
		}{{"first viewer", "", false, hidden}, {"first viewer, conversions hang", hangs, false, hidden}, {"first viewer, conversions die", dies, false, hidden},
			{"first viewer, server full", "", true, hidden}, {"first viewer, FFmpeg renamed", "", false, renamed}, {"first viewer, FFmpeg by name", "", false, byName}} {
			var off, on starts
			for range n {
				off, on = append(off, cold(c.program, false, false, c.player)), append(on, cold(c.program, true, c.full, c.player))
			}
			compare(c.what, off, on)
		}
		// viewers of a channel that runs, with its qualities
		_, plain, endPlain := agent("", false)
		a, base, end := agent("", true)
		firstPicture(t, plain)
		waitUntil(t, "the qualities in the list", 30*time.Second, func() bool {
			_, b := get(t, http.DefaultClient, base+"/live/c.m3u8")
			get(t, http.DefaultClient, plain+"/live/c/index.m3u8")
			list, _, _ := uris(b)
			return len(list) >= 3 // 720p is not smaller than the channel
		})
		warm := func(what string, player []string) {
			var off, on starts
			for range 2 * n {
				off, on = append(off, firstPicture(t, plain, player...)), append(on, firstPicture(t, base, player...))
			}
			compare(what, off, on)
		}
		signal := func(s syscall.Signal) {
			ents, _ := os.ReadDir(a.ff.Dir)
			for _, e := range ents {
				if pid, err := strconv.Atoi(e.Name()); err == nil {
					_ = syscall.Kill(pid, s)
				}
			}
		}
		warm("channel runs", hidden)
		warm("channel runs, FFmpeg renamed", renamed)
		signal(syscall.SIGSTOP)
		warm("conversions frozen", hidden)
		signal(syscall.SIGKILL)
		warm("conversions killed", hidden)
		end()
		endPlain()
		if left := a.ff.Procs(); left != 0 {
			t.Errorf("%d FFmpeg are left", left)
		}
	}
}
