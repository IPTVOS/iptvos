package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestQualityLiveWithFFmpeg is the evidence scenario of #131: channels whose
// sources are FFmpeg encoding in real time (-re), read by the agent like any
// HTTP source, and the quality the agent's reports carry, sampled every 5 s.
// Normal sources (a moving test pattern, a still image with grain, a still
// image with a small moving picture, MPEG-2 with MP2 audio) must never show a
// problem; a still image is frozen, a source without audio has no audio, AAC
// silence is silent and a clip looped without re-encoding loops. It needs
// ffmpeg on the PATH (Docker image iptvos-go-ffmpeg:68) and runs
// IPTV_QUALITY_SECS (default 360) seconds:
//
//	IPTV_FFMPEG_LOCAL=1 IPTV_EVIDENCE_DIR=/out go test -run QualityLiveWithFFmpeg -v -timeout 30m ./internal/engine/agent/
//
// With IPTV_EVIDENCE_DIR set the timeline of every channel (timeline.csv)
// and a summary (summary.txt) are written there.
func TestQualityLiveWithFFmpeg(t *testing.T) {
	if os.Getenv("IPTV_FFMPEG_LOCAL") != "1" {
		t.Skip("set IPTV_FFMPEG_LOCAL=1 (needs ffmpeg on the PATH)")
	}
	secs := 360
	if v, err := strconv.Atoi(os.Getenv("IPTV_QUALITY_SECS")); err == nil && v > 0 {
		secs = v
	}
	out := os.Getenv("IPTV_EVIDENCE_DIR")
	if out == "" {
		out = t.TempDir()
	}
	var sum strings.Builder
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		t.Log(line)
		sum.WriteString(line + "\n")
	}
	defer func() { _ = os.WriteFile(filepath.Join(out, "summary.txt"), []byte(sum.String()), 0o644) }()

	dir := t.TempDir()
	ff := func(args ...string) {
		if b, err := exec.Command("ffmpeg", append([]string{"-y", "-v", "error"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, b)
		}
	}
	still, clip := filepath.Join(dir, "still.png"), filepath.Join(dir, "clip.mp4")
	ff("-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-frames:v", "1", still)
	ff("-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "30",
		"-c:v", "libx264", "-preset", "veryfast", "-b:v", "1500k", "-g", "50", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "128k", clip)

	const (
		x264 = "-c:v libx264 -preset veryfast -b:v 1500k -g 50 -pix_fmt yuv420p"
		aac  = "-c:a aac -b:a 128k"
		pat  = "-f lavfi -i testsrc2=size=640x360:rate=25"
		sine = "-f lavfi -i sine=frequency=440:sample_rate=48000"
	)
	stillIn := "-loop 1 -framerate 25 -i " + still
	type src struct {
		id, args, expect string
		want             uplink.ChannelQuality
		loops            int
	}
	srcs := []src{
		{id: "normal-h264", args: pat + " " + sine + " " + x264 + " " + aac, expect: "nothing"},
		{id: "normal-grain", args: stillIn + " " + sine + " -vf noise=alls=4:allf=t " + x264 + " " + aac, expect: "nothing"},
		{id: "normal-lowmotion", args: stillIn + " -f lavfi -i testsrc2=size=96x54:rate=25 " + sine + " -filter_complex [0][1]overlay=24:24 -map 2:a " + x264 + " " + aac, expect: "nothing"},
		{id: "normal-mpeg2-mp2", args: pat + " " + sine + " -c:v mpeg2video -b:v 3000k -g 12 -c:a mp2 -b:a 192k", expect: "nothing"},
		{id: "frozen", args: stillIn + " " + sine + " " + x264 + " " + aac, expect: "frozen", want: uplink.ChannelQuality{Frozen: true}},
		{id: "no-audio", args: pat + " " + x264, expect: "no audio", want: uplink.ChannelQuality{NoAudio: true}},
		{id: "silent", args: pat + " -f lavfi -i anullsrc=r=48000:cl=stereo " + x264 + " " + aac, expect: "silent", want: uplink.ChannelQuality{Silent: true}},
		{id: "looping", args: "-stream_loop -1 -re -i " + clip + " -c copy", expect: "loops", loops: max(1, secs/30-2)},
	}
	var chans []channel.Config
	for _, s := range srcs {
		args := strings.Fields(s.args)
		if !strings.HasPrefix(s.args, "-stream_loop") {
			args = append([]string{"-re"}, args...)
		}
		args = append(append([]string{"-v", "error"}, args...), "-f", "mpegts", "pipe:1")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cmd := exec.CommandContext(r.Context(), "ffmpeg", args...)
			stdout, err := cmd.StdoutPipe()
			if err != nil || cmd.Start() != nil {
				http.Error(w, "ffmpeg", http.StatusBadGateway)
				return
			}
			defer func() { _ = cmd.Wait() }()
			w.Header().Set("Content-Type", "video/mp2t")
			rc := http.NewResponseController(w)
			buf := make([]byte, 188*64)
			for {
				n, err := stdout.Read(buf)
				if n > 0 {
					if _, err := w.Write(buf[:n]); err != nil {
						return
					}
					_ = rc.Flush()
				}
				if err == io.EOF || err != nil {
					return
				}
			}
		}))
		defer srv.Close()
		chans = append(chans, channel.Config{ID: s.id, Sources: []source.Spec{{URL: srv.URL}}})
		note("%s: ffmpeg %s (expected: %s)", s.id, strings.Join(args, " "), s.expect)
	}
	a := New(Config{BufferBudgetMB: 512, Channels: chans}, channel.Timing{IdleStop: time.Hour}, nil)
	defer a.Close()
	for _, c := range chans {
		if _, err := a.channel(c.ID); err != nil {
			t.Fatal(err)
		}
	}
	csv := []string{"t_s,channel,state,frozen,no_audio,silent,loops"}
	bad := map[string]string{}
	seen := map[string]uplink.ChannelQuality{}
	maxLoops := map[string]int{}
	start := time.Now()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(secs)*time.Second)
	defer cancel()
	for done := false; !done; {
		select {
		case <-ctx.Done():
			done = true
			continue
		case <-tick.C:
		}
		var rep uplink.Report
		now := time.Now()
		a.detailReport(&rep, now)
		el := int(now.Sub(start).Seconds())
		got := map[string]uplink.ChannelState{}
		for _, cs := range rep.ChannelStates {
			got[cs.ID] = cs
		}
		for _, s := range srcs {
			cs := got[s.id]
			q := uplink.ChannelQuality{}
			if cs.Quality != nil {
				q = *cs.Quality
			}
			csv = append(csv, fmt.Sprintf("%d,%s,%s,%t,%t,%t,%d", el, s.id, cs.State, q.Frozen, q.NoAudio, q.Silent, q.Loops))
			maxLoops[s.id] = max(maxLoops[s.id], q.Loops)
			if el < 40 { // two windows and the no-audio wait after the start
				continue
			}
			flags := q
			flags.Loops = 0
			if cs.State != uplink.ChannelRunning {
				bad[s.id] += fmt.Sprintf("%d s: %s; ", el, cs.State)
			} else if flags != s.want {
				bad[s.id] += fmt.Sprintf("%d s: %+v; ", el, q)
			}
			seen[s.id] = q
		}
	}
	_ = os.WriteFile(filepath.Join(out, "timeline.csv"), []byte(strings.Join(csv, "\n")+"\n"), 0o644)
	note("ran %d s, a report every 5 s, judged from 40 s on", secs)
	for _, s := range srcs {
		ok := bad[s.id] == ""
		if s.loops > 0 && maxLoops[s.id] < s.loops {
			ok = false
			bad[s.id] += fmt.Sprintf("loops up to %d, want at least %d; ", maxLoops[s.id], s.loops)
		}
		if s.loops == 0 && maxLoops[s.id] > 0 {
			ok = false
			bad[s.id] += fmt.Sprintf("loops up to %d, want none; ", maxLoops[s.id])
		}
		res := "PASS"
		if !ok {
			res = "FAIL: " + bad[s.id]
		}
		note("%-17s expected %-9s last %+v, loops up to %d: %s", s.id, s.expect, seen[s.id], maxLoops[s.id], res)
		if !ok {
			t.Errorf("%s: %s", s.id, bad[s.id])
		}
	}
}
