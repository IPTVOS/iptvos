package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func TestFromUplinkPlayout(t *testing.T) {
	ep := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	cs := fromUplink([]uplink.Channel{{ID: "c1", Num: 1, Sources: []uplink.Source{{URL: "playout:",
		Playout: &uplink.Playout{Epoch: ep, Files: []uplink.PlayoutFile{{VOD: "f1", DurationMS: 60000}, {VOD: "f2"}}}}}}})
	p := cs[0].Sources[0].Playout
	if p == nil || !p.Epoch.Equal(ep) || len(p.Files) != 2 || p.Files[0].VOD != "f1" || p.Files[0].DurationMS != 60000 {
		t.Fatalf("%+v", p)
	}
	if err := checkChannel(cs[0]); err != nil {
		t.Fatal(err)
	}
	if a := sourceAddress("playout:"); a != "playout: (files)" { // the status page
		t.Fatalf("status shows %q", a)
	}
}

// TestPlayoutChannelServed: a config-file channel made of files under the
// playout root plays over /live/<id>.ts; the metrics count its FFmpeg.
func TestPlayoutChannelServed(t *testing.T) {
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("needs " + p)
		}
	}
	root := t.TempDir()
	for _, n := range []string{"a", "b"} {
		out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25", "-f", "lavfi",
			"-i", "sine=frequency=440:sample_rate=48000", "-t", "2", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25",
			"-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", filepath.Join(root, n+".mp4")).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	cfgPath := filepath.Join(t.TempDir(), "agent.json")
	cfg := `{"ffmpeg": {"playout_root": "` + root + `", "runtime_dir": "` + t.TempDir() + `"},
		"channels": [{"id": "p", "sources": [{"url": "playout:", "playout": {"files": [{"path": "a.mp4"}, {"path": "b.mp4"}]}}]}]}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	a := New(c, channel.Timing{}, nil)
	defer a.Close()
	if err := a.CheckFFmpeg(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/live/p.ts", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(b) < 50*188 {
		t.Fatalf("%d bytes", len(b))
	}
	counted := false // between two files no FFmpeg runs for a moment: look again
	for i := 0; i < 20 && !counted; i++ {
		m, err := http.Get(srv.URL + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		mb, _ := io.ReadAll(m.Body)
		m.Body.Close()
		counted = strings.Contains(string(mb), "iptv_agent_ffmpeg_processes 1\n")
		time.Sleep(50 * time.Millisecond)
	}
	if !counted {
		t.Fatal("metrics: no running FFmpeg counted")
	}

	// the same channel converted: its picture is the profile's, and stopping it
	// leaves no FFmpeg behind
	c2 := c
	c2.Channels = []channel.Config{c.Channels[0]}
	c2.Channels[0].Transcode = "480p"
	c2.FFmpeg.RuntimeDir = t.TempDir()
	a2 := New(c2, channel.Timing{}, nil)
	srv2 := httptest.NewServer(a2.Handler())
	defer srv2.Close()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	req, _ = http.NewRequestWithContext(ctx2, http.MethodGet, srv2.URL+"/live/p.ts", nil)
	if resp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if r := probe.Probe(b); r.Video == nil || r.Video.Codec != "h264" || r.Video.Profile != "High" || r.Video.Height != 240 || len(r.Audio) != 1 || r.Audio[0].Channels != 2 {
		t.Errorf("converted: %d bytes, %+v %+v", len(b), r.Video, r.Audio)
	}
	a2.Close()
	if n := a2.ff.Procs(); n != 0 {
		t.Errorf("%d FFmpeg left", n)
	}

	// FFmpeg missing: the agent refuses a config that needs it
	c.FFmpeg.FFmpeg = filepath.Join(root, "no-such-ffmpeg")
	b2 := New(c, channel.Timing{}, nil)
	defer b2.Close()
	if err := b2.CheckFFmpeg(); err == nil {
		t.Fatal("a missing FFmpeg passed the check")
	}
}
