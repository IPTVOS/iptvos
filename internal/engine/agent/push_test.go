package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	a := New(Config{BufferBudgetMB: 64, Channels: []channel.Config{{ID: "c1", Num: 1, Sources: []source.Spec{{URL: src.URL}}}}}, channel.Timing{}, nil)
	defer a.Close()
	a.pushMin = 300 * time.Millisecond
	a.SetPushes([]uplink.PushTarget{{ID: 1, Channel: "c1", URL: first}}) // before they may start: kept
	a.StartPushes()
	state := func() uplink.PushState {
		if r := a.Pushes(); len(r) == 1 {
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
	a.SetPushes([]uplink.PushTarget{{ID: 1, Channel: "c1", URL: second}})
	wait("the new address", 30*time.Second, func() bool { return state().State == uplink.PushSending && size("three.ts") > 20_000 })
	if now := a.runningChannels(); len(now) != 1 || len(started) != 1 || now[0] != started[0] {
		t.Error("another address restarted the channel")
	}
	a.SetPushes(nil)
	wait("none left", 10*time.Second, func() bool { return len(a.Pushes()) == 0 && a.ff.Procs() == 0 })
}

// TestPushFollowsCodecs: a source with another audio codec takes over and the
// sound goes on.
func TestPushFollowsCodecs(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	serve := func(codec string, secs int) string {
		file := filepath.Join(dir, codec+".ts")
		if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
			"-t", fmt.Sprint(secs), "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-b:v", "300k", "-c:a", codec, "-f", "mpegts", file).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v\n%s", err, out)
		}
		ts, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var once atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if codec == "mp2" && once.Swap(true) { // the first source works once
				w.WriteHeader(http.StatusNotFound)
				return
			}
			step := len(ts) / (10 * secs) / 188 * 188
			for i := 0; i < len(ts) && r.Context().Err() == nil; i += step {
				w.Write(ts[i:min(i+step, len(ts))])
				http.NewResponseController(w).Flush()
				time.Sleep(100 * time.Millisecond)
			}
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	a := New(Config{BufferBudgetMB: 64, Channels: []channel.Config{{ID: "c1", Num: 1, Sources: []source.Spec{{URL: serve("mp2", 8)}, {URL: serve("ac3", 60)}}}}}, channel.Timing{}, nil)
	defer a.Close()
	a.pushMin = 300 * time.Millisecond
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("rtmp://%s/live/key", l.Addr())
	l.Close()
	ctx, stop := context.WithCancel(t.Context())
	received := make(chan struct{})
	n := 0
	go func() { // one file per connection
		defer close(received)
		for ; ctx.Err() == nil; n++ {
			exec.CommandContext(ctx, "ffmpeg", "-y", "-v", "error", "-listen", "1", "-i", url, "-c", "copy", "-f", "mpegts", filepath.Join(dir, fmt.Sprintf("got%d.ts", n))).Run()
		}
	}()
	a.SetPushes([]uplink.PushTarget{{ID: 1, Channel: "c1", URL: url}})
	a.StartPushes()
	time.Sleep(35 * time.Second)
	s := a.Pushes()
	a.SetPushes(nil)
	time.Sleep(time.Second)
	stop()
	<-received
	if len(s) != 1 || s[0].State != uplink.PushSending {
		t.Errorf("state %+v", s)
	}
	var audio []string
	for i := range n {
		out, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "a", "-count_packets", "-show_entries", "stream=nb_read_packets", "-of", "csv=p=0", filepath.Join(dir, fmt.Sprintf("got%d.ts", i))).Output()
		audio = append(audio, strings.Fields(string(out) + " 0")[0])
	}
	t.Log("audio packets per connection", audio)
	good := 0
	for _, x := range audio {
		if len(x) >= 3 { // 100 packets are two seconds
			good++
		}
	}
	if good < 2 {
		t.Errorf("no sound after the change: %v", audio)
	}
}

// TestPushWithoutMain: pushes end when Main is not heard of.
func TestPushWithoutMain(t *testing.T) {
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	defer a.Close()
	a.StartPushes()
	a.SetPushes([]uplink.PushTarget{{ID: 1, Channel: "gone", URL: "rtmp://127.0.0.1:1/live/key"}})
	if len(a.Pushes()) != 1 {
		t.Fatal("no push")
	}
	p := a.pushP.Load()
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		p.watch(func() time.Time { return time.Now().Add(-uplink.PushLinkless / 2) })
	}()
	time.Sleep(1500 * time.Millisecond)
	if len(a.Pushes()) != 1 {
		t.Fatal("ended too early")
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		p.watch(func() time.Time { return time.Now().Add(-uplink.PushLinkless - time.Second) })
	}()
	for end := time.Now().Add(5 * time.Second); len(a.Pushes()) > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("goes on without Main")
		}
	}
}
