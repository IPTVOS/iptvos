package worker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestWorkerRSS measures one worker process reading 50 HTTPS channels. It
// runs only with IPTV_WORKER_RSS=1 (IPTV_WORKER_RSS_KBIT sets the bitrate of
// a channel, default 8000; IPTV_WORKER_RSS_N the number of channels;
// IPTV_WORKER_RSS_SRC=rtsp reads RTSP sessions of synthetic H.264 and AAC
// instead):
//
//	IPTV_WORKER_RSS=1 go test -run WorkerRSS -v ./internal/engine/worker/
func TestWorkerRSS(t *testing.T) {
	if os.Getenv("IPTV_WORKER_RSS") != "1" {
		t.Skip("set IPTV_WORKER_RSS=1 to measure")
	}
	kbit := 8000
	if v, err := strconv.Atoi(os.Getenv("IPTV_WORKER_RSS_KBIT")); err == nil && v > 0 {
		kbit = v
	}
	n := 50
	if v, err := strconv.Atoi(os.Getenv("IPTV_WORKER_RSS_N")); err == nil && v > 0 && v <= 50 {
		n = v
	}
	const fps = 25
	frame := kbit * 1000 / 8 / fps
	src := newTLSSource(t, tstest.Serve(&tstest.Gen{KeySize: frame, FrameSize: frame}, -1, time.Second/fps))
	p := testPool(t, Config{CAFile: src.caFile})
	kind := "HTTPS"
	url := func(i int) string { return fmt.Sprintf("%s/ch/%d.ts", src.URL, i) }
	conns := func() int { return int(src.conns.Load()) }
	if os.Getenv("IPTV_WORKER_RSS_SRC") == "rtsp" {
		rs := rtspSource(t, tstest.RTSPOptions{FPS: fps, FrameSize: frame})
		kind = "RTSP"
		url = func(i int) string { return rs.URL("", fmt.Sprintf("ch/%d", i)) }
		conns = rs.Describes
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs := make([]*collector, n)
	for i := range cs {
		cs[i] = &collector{}
		go p.Run(ctx, fmt.Sprintf("ch%d", i), source.Spec{URL: url(i)}, stallOf(3*time.Second), func(b []byte) {
			cs[i].mu.Lock()
			cs[i].got = append(cs[i].got[:0], b[:1]...) // count only
			cs[i].mu.Unlock()
			source.PutBatch(b)
		})
	}
	waitFor(t, 10*time.Second, "all sessions", func() bool {
		ws := p.Workers()
		return len(ws) == 1 && ws[0].Sessions == n && conns() == n
	})
	pid := p.Workers()[0].PID
	var peak, anon, file int
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		rss, a, f := rssKB(t, pid)
		if rss > peak {
			peak, anon, file = rss, a, f
		}
	}
	t.Logf("worker RSS with %d %s channels at %d kbit/s: peak %.1f MB (anonymous %.1f MB, file-backed %.1f MB)",
		n, kind, kbit, float64(peak)/1024, float64(anon)/1024, float64(file)/1024)
}

// rssKB reads a process's resident set in KB: /proc on Linux (with its
// anonymous and file-backed parts), ps elsewhere (total only).
func rssKB(t *testing.T, pid int) (rss, anon, file int) {
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) >= 2 {
				v, _ := strconv.Atoi(f[1])
				switch f[0] {
				case "VmRSS:":
					rss = v
				case "RssAnon:":
					anon = v
				case "RssFile:":
					file = v
				}
			}
		}
		return rss, anon, file
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		t.Fatal(err)
	}
	rss, _ = strconv.Atoi(strings.TrimSpace(string(out)))
	return rss, 0, 0
}
