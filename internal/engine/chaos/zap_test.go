package chaos

import (
	"bufio"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// burst is a provider that begins every answer with its newest keyframe, as
// most do.
type burst struct {
	srv   *httptest.Server
	conns atomic.Int32

	mu   sync.Mutex
	gop  int
	n    int
	cur  [][]byte
	subs map[chan []byte]bool
}

func newBurst(t *testing.T, gop int) *burst {
	s := newBurstHandler(gop, t)
	s.srv = httptest.NewServer(s)
	t.Cleanup(s.srv.Close)
	return s
}

// newTLSBurst is a burst that a worker reads; ca is its certificate's file.
func newTLSBurst(t *testing.T, gop int) (s *burst, ca string) {
	s = newBurstHandler(gop, t)
	s.srv = httptest.NewTLSServer(s)
	t.Cleanup(s.srv.Close)
	ca = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return s, ca
}

func newBurstHandler(gop int, t *testing.T) *burst {
	s := &burst{gop: gop, subs: map[chan []byte]bool{}}
	g := &tstest.Gen{FPS: 25, GOP: gop, KeySize: 40000, FrameSize: 5000, ADTS: true}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		tick := time.NewTicker(40 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			s.mu.Lock()
			if s.n%gop == 0 {
				s.cur = nil
			}
			s.n++
			b := g.Next()
			s.cur = append(s.cur, b)
			for c := range s.subs {
				select {
				case c <- b:
				default:
				}
			}
			s.mu.Unlock()
		}
	}()
	return s
}

func (s *burst) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.conns.Add(1)
	w.Header().Set("Content-Type", "video/mp2t")
	c := make(chan []byte, 1000)
	s.mu.Lock()
	had := append([][]byte(nil), s.cur...)
	s.subs[c] = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.subs, c); s.mu.Unlock() }()
	for _, b := range had {
		_, _ = w.Write(b)
	}
	rc := http.NewResponseController(w)
	_ = rc.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-c:
			if _, err := w.Write(b); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

// until waits for picture at of a GOP.
func (s *burst) until(at int) {
	for {
		s.mu.Lock()
		now := s.n % s.gop
		s.mu.Unlock()
		if now == at%s.gop {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// zap is how long a new viewer waits for the first data of a channel, and
// how much it has a quarter of a second later.
func (l *lbRig) zap(t *testing.T, overTLS bool, line, num uint64) (time.Duration, int) {
	t.Helper()
	began := time.Now()
	resp := l.get(t, overTLS, fmt.Sprintf("/live/%d.ts?t=%s", num, l.m.token(line, num)))
	defer resp.Body.Close()
	b := make([]byte, 64*1024)
	n, err := io.ReadAtLeast(resp.Body, b, 188)
	took := time.Since(began)
	if err != nil {
		t.Fatalf("a new viewer of %d: %v after %s", num, err, took)
	}
	stop := time.AfterFunc(250*time.Millisecond, func() { resp.Body.Close() })
	defer stop.Stop()
	for {
		m, err := resp.Body.Read(b)
		if n += m; err != nil {
			return took, n
		}
	}
}

func (l *lbRig) get(t *testing.T, overTLS bool, path string) *http.Response {
	t.Helper()
	base := "http://" + l.web
	if overTLS {
		base = "https://" + l.play
	}
	if strings.HasPrefix(path, "http") {
		base = ""
	}
	c := insecure()
	c.Timeout = 30 * time.Second
	resp, err := c.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("%s: %s %s", path, resp.Status, b)
	}
	return resp
}

// zapHLS is how long a new HLS viewer waits for its first whole segment.
func (l *lbRig) zapHLS(t *testing.T, overTLS bool, line, num uint64) time.Duration {
	t.Helper()
	began := time.Now()
	at := fmt.Sprintf("/live/%d.m3u8?t=%s", num, l.m.token(line, num))
	for time.Since(began) < 30*time.Second {
		resp := l.get(t, overTLS, at)
		next := ""
		media := false
		for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
			line := sc.Text()
			media = media || strings.HasPrefix(line, "#EXTINF")
			if line != "" && line[0] != '#' {
				next = line
			}
		}
		resp.Body.Close()
		if next == "" {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		u, err := resp.Request.URL.Parse(next)
		if err != nil {
			t.Fatal(err)
		}
		at = (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawQuery: u.RawQuery}).String()
		if media {
			resp := l.get(t, overTLS, at)
			n, _ := io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if n == 0 {
				t.Fatalf("empty segment %s", at)
			}
			return time.Since(began)
		}
	}
	t.Fatalf("no HLS segment of %d", num)
	return 0
}

// maxZap is how much longer a change to a running channel may take after an
// update. The aim is 50 ms; a busy test machine needs more.
const maxZap = 250 * time.Millisecond

// TestChaosZap: a change to a running channel is as fast in the seconds after
// an update as it was before, however rare the keyframes are.
func TestChaosZap(t *testing.T) {
	for _, secs := range []int{2, 4, 10, 12} {
		t.Run(strconv.Itoa(secs), func(t *testing.T) {
			t.Parallel()
			src := newBurst(t, 25*secs)
			m := newFakeMain(t)
			u := src.srv.URL + "/ch.ts"
			r := newLBRig(t, m, nil, u+"?1", u+"?2", u+"?3")
			for i := range uint64(3) {
				r.watchTS(t, i == 1, 1+i, 101+i)
			}
			time.Sleep(time.Duration(secs) * time.Second)
			line := uint64(10)
			ts := func(overTLS bool) (time.Duration, int) { line++; return r.zap(t, overTLS, line, 101) }
			hls := func(overTLS bool, num uint64) time.Duration { line++; return r.zapHLS(t, overTLS, line, num) }
			phase := 25 * secs * 3 / 4
			src.until(phase)
			was, had := ts(false)
			wasTLS, hadTLS := ts(true)
			src.until(phase)
			wasHLS := hls(false, 102) // the channel had no HLS viewer before
			again := hls(true, 102)
			check := func(what string, before, now time.Duration) {
				t.Helper()
				t.Logf("keyframe every %2d s, %-24s before the update %4d ms, after %4d ms", secs, what, before.Milliseconds(), now.Milliseconds())
				if now > before+maxZap {
					t.Errorf("%s: %s, before the update %s", what, now, before)
				}
			}
			src.until(phase - 10)
			r.upgrade(t)
			after := time.Now()
			now, has := ts(false)
			nowTLS, hasTLS := ts(true)
			check("MPEG-TS", was, now)
			check("MPEG-TS over TLS", wasTLS, nowTLS)
			if has < had*3/4 || hasTLS < hadTLS*3/4 {
				t.Errorf("a new viewer has %d and %d KB after a quarter of a second, before the update %d and %d", has>>10, hasTLS>>10, had>>10, hadTLS>>10)
			}
			check("HLS, others watch it", again, hls(true, 102))
			src.until(phase)
			check("HLS, the first viewer", wasHLS, hls(false, 103))
			for time.Since(after) < 10*time.Second {
				time.Sleep(900 * time.Millisecond)
				d, _ := ts(line%2 == 0)
				check(fmt.Sprintf("MPEG-TS %.0f s later", time.Since(after).Seconds()), max(was, wasTLS), d)
			}
			if c := src.conns.Load(); c != 3 {
				t.Errorf("%d connections to the source", c)
			}
		})
	}
}

// TestChaosZapWorker: the same when a worker reads the source, and after an
// update that failed.
func TestChaosZapWorker(t *testing.T) {
	src, ca := newTLSBurst(t, 250)
	m := newFakeMain(t)
	r := newLBRig(t, m, map[string]any{"ca_file": ca}, src.srv.URL+"/ch.ts")
	r.watchTS(t, false, 1, 101)
	time.Sleep(time.Second)
	src.until(100)
	was, _ := r.zap(t, true, 2, 101)
	line := uint64(3)
	change := func(what string) {
		t.Helper()
		for range 2 {
			d, _ := r.zap(t, true, line, 101)
			t.Logf("before %d ms, %s %d ms", was.Milliseconds(), what, d.Milliseconds())
			if line++; d > was+maxZap {
				t.Errorf("%s: %s, before %s", what, d, was)
			}
		}
	}
	r.broken(t)
	change("after an update that failed")
	src.until(100)
	r.upgrade(t)
	change("after the update")
}

// broken is an update that fails after the new process got everything: one of
// its ports is taken.
func (l *lbRig) broken(t *testing.T) {
	t.Helper()
	good, err := os.ReadFile(l.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.cfg, []byte(strings.Replace(string(good), l.web, "192.0.2.1:1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := l.run("upgrade", "-config", l.cfg); err == nil || !strings.Contains(out, "rolled back") {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}
	if err := os.WriteFile(l.cfg, good, 0o600); err != nil {
		t.Fatal(err)
	}
}
