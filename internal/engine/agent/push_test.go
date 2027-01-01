package agent

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestPush sends a channel over RTMP to an FFmpeg that listens: the picture
// and the sound arrive, a receiver that comes back gets it again, another
// address in Main's list replaces the push, one left out ends it, and the
// stream key is in no error.
func TestPush(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "60", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-b:v", "300k", "-c:a", "mp2", "-f", "mpegts", dir+"/src.ts").CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	ts, err := os.ReadFile(dir + "/src.ts")
	if err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := len(ts) / 600 / 188 * 188
		for i := 0; i < len(ts) && r.Context().Err() == nil; i += step {
			w.Write(ts[i:min(i+step, len(ts))])
			http.NewResponseController(w).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	defer src.Close()
	port := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
	}
	first, second := "rtmp://127.0.0.1:"+port()+"/live/secret-key", "rtmp://127.0.0.1:"+port()+"/live/other-key"
	listen := func(url, file string) *exec.Cmd {
		c := exec.Command("ffmpeg", "-y", "-v", "error", "-listen", "1", "-i", url, "-c", "copy", "-f", "mpegts", filepath.Join(dir, file))
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill(); c.Wait() })
		return c
	}
	config := func(urls ...string) []channel.Config {
		c := channel.Config{ID: "c1", Num: 1, Sources: []source.Spec{{URL: src.URL}}}
		for i, u := range urls {
			c.Push = append(c.Push, channel.PushTarget{ID: int64(i + 1), URL: u})
		}
		return []channel.Config{c}
	}
	a := New(Config{BufferBudgetMB: 64, Channels: config(first)}, channel.Timing{}, nil)
	defer a.Close()
	a.StartPushes()
	a.pushP.Load().min = 300 * time.Millisecond
	state := func() uplink.PushState {
		if r := a.pushReport(); len(r) == 1 {
			return r[0]
		}
		return uplink.PushState{}
	}
	wait := func(what string, d time.Duration, f func() bool) {
		t.Helper()
		for end := time.Now().Add(d); !f(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, state())
			}
		}
	}
	size := func(file string) int64 {
		st, err := os.Stat(filepath.Join(dir, file))
		if err != nil {
			return 0
		}
		return st.Size()
	}
	wait("nobody listens", 20*time.Second, func() bool { s := state(); return s.State == uplink.PushFailed && s.Error != "" })
	if e := state().Error; strings.Contains(e, "secret") || !strings.Contains(e, "127.0.0.1") && !strings.Contains(e, "refused") {
		t.Errorf("error %q", e)
	}
	got := listen(first, "one.ts")
	wait("sending", 30*time.Second, func() bool {
		s := state()
		return s.State == uplink.PushSending && s.Bytes > 50_000 && size("one.ts") > 50_000
	})
	sent := state().Bytes
	got.Process.Kill()
	got.Wait()
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name,channels,width", "-of", "compact=p=0", filepath.Join(dir, "one.ts")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "h264") || !strings.Contains(string(out), "aac|channels=2") {
		t.Errorf("received: %v %s", err, out)
	}
	wait("the receiver is gone", 20*time.Second, func() bool { return state().State == uplink.PushFailed })
	listen(first, "two.ts")
	wait("sending again", 30*time.Second, func() bool {
		s := state()
		return s.State == uplink.PushSending && s.Bytes > sent && size("two.ts") > 20_000
	})

	listen(second, "three.ts")
	started := a.runningChannels()
	a.ApplyChannels(config(second))
	wait("the new address", 30*time.Second, func() bool { return state().State == uplink.PushSending && size("three.ts") > 20_000 })
	if now := a.runningChannels(); len(now) != 1 || len(started) != 1 || now[0] != started[0] {
		t.Error("another address restarted the channel")
	}
	a.ApplyChannels(config())
	wait("none left", 10*time.Second, func() bool { return len(a.pushReport()) == 0 && a.ff.Procs() == 0 })
}
