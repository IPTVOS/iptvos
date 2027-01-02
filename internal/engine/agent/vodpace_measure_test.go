package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
)

// TestVODPaceMeasure prints what pacing costs and saves on this machine
// (IPTV_VODPACE_MEASURE=1; raise the open files limit first, ulimit -n 8192;
// a thousand viewers in one process need a machine with a longer listen
// queue than a Mac's 128, or their connections are refused):
// the throughput and the CPU time of 1, 200 and 1,000 viewers that read a
// film as fast as they can, with and without a pace, and how long a start
// and a seek take. The viewers run in this process, so the CPU time is the
// server's and theirs together.
func TestVODPaceMeasure(t *testing.T) {
	if os.Getenv("IPTV_VODPACE_MEASURE") == "" {
		t.Skip("IPTV_VODPACE_MEASURE is not set")
	}
	const mib = 1 << 20
	thin := make([]byte, 64*mib) // 2 Mbit/s: 256 s, 45 MiB at once
	wide := make([]byte, 96*mib) // 1 Mbit/s: 768 s, 32 MiB at once
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := thin
		if strings.HasSuffix(r.URL.Path, "wide") {
			data = wide
		}
		cache.Serve(w, r, bytes.NewReader(data), cache.Meta{ETag: `"e"`, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	defer home.Close()
	m := newTestMain(t)
	state := t.TempDir()
	id, err := uplink.Enroll(context.Background(), m.enrollS.URL, m.enroll.NewCode(21), state)
	if err != nil {
		t.Fatal(err)
	}
	a := New(Config{}, channel.Timing{}, nil)
	if err := a.EnableVOD(vod.Config{Node: true, Cache: &cache.Config{Hot: cache.TierConfig{Dir: t.TempDir(), MaxMB: 1024}}}); err != nil {
		t.Fatal(err)
	}
	lb, err := a.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", Policy: uplink.Policy{},
		ReportEvery: time.Second, Tick: 100 * time.Millisecond, Version: "test-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { cancel(); srv.Close(); a.Close() })
	go lb.Run(ctx)
	r := &lbRig{m: m, a: a, lb: lb, srv: srv, id: 21}
	waitUntil(t, "connected", 5*time.Second, connected(r))
	a.VOD().SetCatalog([]vod.File{
		{ID: "thin", Num: 5, Size: int64(len(thin)), ETag: `"e"`, DurationMS: 256_000, Origins: []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}},
		{ID: "wide", Num: 6, Size: int64(len(wide)), ETag: `"e"`, DurationMS: 768_000, Origins: []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}},
	}, nil, true)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{}).DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	tryOpen := func(client *http.Client, line, num uint64) (string, error) {
		resp, err := client.Get(srv.URL + fmt.Sprintf("/vod/%d.mp4?t=", num) + m.token(21, line, uplink.VODChannel(num), "127.0.0.1"))
		if err != nil {
			return "", err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			return "", fmt.Errorf("line %d: %d", line, resp.StatusCode)
		}
		return srv.URL + fmt.Sprintf("/vod/%d.mp4?s=", num) + strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1], nil
	}
	open := func(line, num uint64) string {
		u, err := tryOpen(client, line, num)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	// both files into the cache: every run reads from disk
	for _, n := range []uint64{5, 6} {
		resp, err := client.Get(open(1_000_000, n))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	waitUntil(t, "cache filled", 30*time.Second, func() bool {
		c := a.VOD().View().Cache
		return c != nil && c.Tiers[0].Files == 2
	})
	setPace := func(n int) {
		lb.onMessage(uplink.Message{Type: uplink.MsgPolicy, VODPace: &uplink.VODPace{Multiple: n}})
	}
	cpu := func() time.Duration {
		var ru syscall.Rusage
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
		return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
	}

	// ---- many viewers that read as fast as they can ----
	line := uint64(0)
	t.Logf("%-8s %-8s %12s %14s %12s %14s", "viewers", "pace", "MiB/s", "MiB/s/viewer", "CPU cores", "CPU-s per GiB")
	counts := []int{1, 200, 1000}
	if v := os.Getenv("IPTV_VODPACE_MEASURE"); v != "1" { // "200,1000": these only; "0": none, the start and the skips only
		counts = nil
		for _, f := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(f); err == nil && n > 0 {
				counts = append(counts, n)
			}
		}
	}
	for _, conns := range counts {
		for _, paceN := range []int{0, 5} {
			setPace(paceN)
			var total atomic.Int64
			var past atomic.Int32 // viewers past the fast start
			var failed atomic.Int32
			stop := make(chan struct{})
			var wg sync.WaitGroup
			for i := 0; i < conns; i++ {
				line++
				mine := line
				wg.Add(1)
				// not a thousand connects at the same instant: this machine's listen queue holds 128
				time.Sleep(10 * time.Millisecond)
				go func() {
					defer wg.Done()
					// a connection of its own, kept for the next request
					own := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1},
						CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
					defer own.CloseIdleConnections()
					buf := make([]byte, 256<<10)
					var read int64
					counted := false
					u := ""
					// again: a request that failed (this machine refuses connections
					// when a thousand come at once) starts over with a new session.
					again := func(err error) bool {
						if failed.Add(1) == 1 {
							t.Logf("the first request that failed: %v", err)
						}
						u = ""
						select {
						case <-stop:
							return false
						case <-time.After(time.Second + time.Duration(mine%1000)*time.Millisecond):
							return true
						}
					}
					for {
						if u == "" {
							var err error
							if u, err = tryOpen(own, mine, 5); err != nil {
								if !again(err) {
									return
								}
								continue
							}
						}
						req, _ := http.NewRequest("GET", u, nil)
						resp, err := own.Do(req)
						if err == nil && resp.StatusCode != http.StatusOK {
							resp.Body.Close()
							err = fmt.Errorf("status %d", resp.StatusCode)
						}
						if err != nil {
							if !again(err) {
								return
							}
							continue
						}
						for {
							n, err := resp.Body.Read(buf)
							total.Add(int64(n))
							if read += int64(n); !counted && read > 47*mib {
								counted = true
								past.Add(1)
							}
							select {
							case <-stop:
								resp.Body.Close()
								return
							default:
							}
							if err != nil {
								break
							}
						}
						resp.Body.Close()
					}
				}()
			}
			deadline := time.Now().Add(3 * time.Minute)
			for int(past.Load()) < conns && time.Now().Before(deadline) {
				time.Sleep(50 * time.Millisecond)
			}
			const window = 10 * time.Second
			b0, c0, t0 := total.Load(), cpu(), time.Now()
			time.Sleep(window)
			b1, c1, dt := total.Load(), cpu(), time.Since(t0)
			close(stop)
			a.vodDropAll()
			wg.Wait()
			if n := failed.Load(); n > 0 || int(past.Load()) < conns {
				t.Logf("%d viewers, pace %d: %d requests failed and were made again, %d viewers past the fast start", conns, paceN, n, past.Load())
			}
			mibs := float64(b1-b0) / mib / dt.Seconds()
			name := "off"
			if paceN > 0 {
				name = fmt.Sprintf("%d x", paceN)
			}
			t.Logf("%-8d %-8s %12.1f %14.2f %12.2f %14.3f", conns, name, mibs, mibs/float64(conns),
				(c1-c0).Seconds()/dt.Seconds(), (c1-c0).Seconds()/(float64(b1-b0)/(1<<30)))
			time.Sleep(time.Second)
		}
	}

	// ---- one viewer of a 1 Mbit/s film: the start and a skip ----
	// until: the time from the request until n bytes came from offset.
	until := func(u string, offset int64, n int) (first, all time.Duration) {
		req, _ := http.NewRequest("GET", u, nil)
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 64<<10)
		got := 0
		for got < n {
			k, err := resp.Body.Read(buf)
			if got == 0 && k > 0 {
				first = time.Since(start)
			}
			if got += k; err != nil {
				break
			}
		}
		return first, time.Since(start)
	}
	median := func(f func() time.Duration) time.Duration {
		var v []time.Duration
		for i := 0; i < 9; i++ {
			v = append(v, f())
		}
		for i := range v {
			for j := i + 1; j < len(v); j++ {
				if v[j] < v[i] {
					v[i], v[j] = v[j], v[i]
				}
			}
		}
		return v[len(v)/2]
	}
	t.Logf("%-46s %-6s %12s %12s", "one viewer, a film of 1 Mbit/s (median of 9)", "pace", "first byte", "done")
	for _, paceN := range []int{0, 5} {
		setPace(paceN)
		name := "off"
		if paceN > 0 {
			name = fmt.Sprintf("%d x", paceN)
		}
		row := func(what string, f func() (time.Duration, time.Duration)) {
			var firsts []time.Duration
			all := median(func() time.Duration {
				a, b := f()
				firsts = append(firsts, a)
				return b
			})
			t.Logf("%-46s %-6s %12s %12s", what, name, firsts[len(firsts)/2].Round(10*time.Microsecond), all.Round(10*time.Microsecond))
		}
		row("start: the first 1 MiB (8 s of film)", func() (time.Duration, time.Duration) {
			line++
			return until(open(line, 6), 0, mib)
		})
		row("skip while playing: 1 MiB from the middle", func() (time.Duration, time.Duration) {
			line++
			u := open(line, 6)
			until(u, 0, 10*mib) // the player's buffer
			return until(u, 48*mib, mib)
		})
		row("skip of a viewer that read all it could", func() (time.Duration, time.Duration) {
			line++
			u := open(line, 6)
			until(u, 0, 34*mib) // past the fast start
			return until(u, 80*mib, mib)
		})
		row("its fifth skip in a row", func() (time.Duration, time.Duration) {
			line++
			u := open(line, 6)
			until(u, 0, 34*mib)
			for i := int64(0); i < 4; i++ {
				until(u, (40+i*10)*mib, 2*mib)
			}
			return until(u, 90*mib, mib)
		})
	}
}
