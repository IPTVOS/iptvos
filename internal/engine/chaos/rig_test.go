package chaos

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

var binDir string

// TestMain builds the agent and the worker once.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "iptv-chaos-bin")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binDir = dir
	for _, p := range []string{"iptv-agent", "iptv-worker"} {
		cmd := exec.Command("go", "build", "-o", filepath.Join(dir, p), "github.com/IPTVOS/iptvos/cmd/"+p)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build %s: %v\n%s", p, err, out)
			os.Exit(1)
		}
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// source is a synthetic channel over HTTPS (so a worker reads it) that
// counts its connections and can go silent.
type source struct {
	srv    *httptest.Server
	conns  atomic.Int32
	paused atomic.Bool
	ca     string
}

func newSource(t *testing.T) *source {
	t.Helper()
	s := &source{}
	g := &tstest.Gen{FPS: 50, ADTS: true}
	var mu sync.Mutex
	s.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		rc := http.NewResponseController(w)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
			}
			mu.Lock()
			b := g.Next() // the clock goes on while paused: the gap is real
			mu.Unlock()
			if s.paused.Load() {
				continue
			}
			if _, err := w.Write(b); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}))
	s.srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			s.conns.Add(1)
		}
	}
	s.srv.StartTLS()
	t.Cleanup(s.srv.Close)
	s.ca = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(s.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

// rig is one agent installation: its program (a copy, so a test can
// replace it), config, worker runtime directory and the processes started.
type rig struct {
	t      *testing.T
	exe    string
	cfg    string
	addr   string
	rt     string
	hlsDir string
	log    *logFile

	mu   sync.Mutex
	pids []int
	cmd  *exec.Cmd
	done chan struct{}
}

// logFile is the agents' shared stderr: a file, so the old agent's exit is
// not tied to the new one (an exec pipe would stay open in the child).
type logFile struct{ f *os.File }

func (l *logFile) String() string {
	b, _ := os.ReadFile(l.f.Name())
	return string(b)
}

// freePort is an address the agent can listen on a moment later. Its port is
// below those the system hands out by itself (from 32768 on), or a connection
// of a test running beside this one could take it first.
func freePort(t *testing.T) string {
	t.Helper()
	for range 100 {
		addr := "127.0.0.1:" + strconv.Itoa(20000+rand.N(12000))
		if _, used := givenPorts.LoadOrStore(addr, true); used {
			continue
		}
		if ln, err := net.Listen("tcp", addr); err == nil {
			ln.Close()
			return addr
		}
	}
	t.Fatal("no free port")
	return ""
}

var givenPorts sync.Map

func copyFile(t *testing.T, from, to string) {
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	tmp := to + ".new"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, to); err != nil { // like a package manager: a new file, the running one keeps its inode
		t.Fatal(err)
	}
}

func newRig(t *testing.T, src *source) *rig {
	t.Helper()
	dir := t.TempDir()
	rt, err := os.MkdirTemp("", "ic") // short: Unix socket paths have a limit
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, exe: filepath.Join(dir, "iptv-agent"), cfg: filepath.Join(dir, "agent.json"), addr: freePort(t),
		rt: rt, hlsDir: filepath.Join(dir, "hls")}
	lf, err := os.Create(filepath.Join(dir, "agent.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lf.Close() })
	r.log = &logFile{f: lf}
	copyFile(t, filepath.Join(binDir, "iptv-agent"), r.exe)
	cfg := map[string]any{"listen": r.addr, "buffer_budget_mb": 256, "hls": map[string]any{"dir": r.hlsDir},
		"channels": []any{map[string]any{"id": "demo", "sources": []any{map[string]any{"url": src.srv.URL + "/ch.ts"}}}},
		"workers":  map[string]any{"binary": filepath.Join(binDir, "iptv-worker"), "runtime_dir": rt, "ca_file": src.ca}}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(r.cfg, b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.cleanup)
	return r
}

// start runs the agent and waits until it answers.
func (r *rig) start() {
	r.t.Helper()
	cmd := exec.Command(r.exe, "-config", r.cfg)
	cmd.Stdout, cmd.Stderr = r.log.f, r.log.f
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	r.mu.Lock()
	r.cmd, r.done = cmd, done
	r.pids = append(r.pids, cmd.Process.Pid)
	r.mu.Unlock()
	r.waitUp(10 * time.Second)
}

func (r *rig) waitUp(d time.Duration) {
	r.t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if resp, err := http.Get("http://" + r.addr + "/healthz"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	r.t.Fatalf("agent not up\n%s", r.log)
}

func (r *rig) adopt(pid int) {
	r.mu.Lock()
	r.pids = append(r.pids, pid)
	r.mu.Unlock()
}

// workerPIDs reads the workers' pid files.
func (r *rig) workerPIDs() []int {
	var out []int
	files, _ := filepath.Glob(filepath.Join(r.rt, "*", "pid"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			out = append(out, pid)
		}
	}
	return out
}

func (r *rig) cleanup() {
	r.mu.Lock()
	pids := append([]int(nil), r.pids...)
	r.mu.Unlock()
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	time.Sleep(300 * time.Millisecond)
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	for _, pid := range r.workerPIDs() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	os.RemoveAll(r.rt)
	if r.t.Failed() {
		r.t.Logf("agent log:\n%s", r.log)
	}
}

func (r *rig) url(path string) string { return "http://" + r.addr + path }

// run runs the agent program with args (a CLI call).
func (r *rig) run(args ...string) (string, error) {
	out, err := exec.Command(r.exe, args...).CombinedOutput()
	return string(out), err
}

// viewer is an MPEG-TS client that records when its data came.
type viewer struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	data   []byte
	last   time.Time
	maxGap time.Duration
	err    error
}

func watch(t *testing.T, u string) *viewer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		cancel()
		t.Fatalf("viewer: HTTP %d", resp.StatusCode)
	}
	v := &viewer{cancel: cancel, done: make(chan struct{}), last: time.Now()}
	go func() {
		defer close(v.done)
		defer resp.Body.Close()
		buf := make([]byte, 32*1024)
		for {
			n, err := resp.Body.Read(buf)
			now := time.Now()
			v.mu.Lock()
			if n > 0 {
				if g := now.Sub(v.last); g > v.maxGap {
					v.maxGap = g
				}
				v.last = now
				v.data = append(v.data, buf[:n]...)
			}
			if err != nil {
				v.err = err
				v.mu.Unlock()
				return
			}
			v.mu.Unlock()
		}
	}()
	t.Cleanup(func() { cancel(); <-v.done })
	return v
}

func (v *viewer) snapshot() (data []byte, maxGap time.Duration, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return bytes.Clone(v.data), v.maxGap, v.err
}

// resetGap starts measuring the largest gap from now.
func (v *viewer) resetGap() {
	v.mu.Lock()
	v.maxGap = 0
	v.mu.Unlock()
}

func (v *viewer) frames() int {
	d, _, _ := v.snapshot()
	r, _ := tstest.Check(d, norm.OutFirstPID, 0x1B)
	return len(r.DTS)
}

// bytesLen is how much the viewer got so far.
func (v *viewer) bytesLen() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.data)
}

func eventually(t *testing.T, what string, d time.Duration, cond func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !cond() {
		if time.Since(start) > d {
			t.Fatalf("timed out after %s: %s", d, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return time.Since(start)
}

// videoAfter reports whether the stream holds at least n whole video
// frames after byte offset off.
func videoAfter(data []byte, off, n int) bool {
	off -= off % ts.PacketSize
	if off > len(data) {
		return false
	}
	frames := 0
	for i := off; i+ts.PacketSize <= len(data); i += ts.PacketSize {
		p := data[i : i+ts.PacketSize]
		if ts.PID(p) == norm.OutFirstPID && ts.PUSI(p) {
			frames++
		}
	}
	return frames >= n
}

// hlsClient follows one HLS session.
type hlsClient struct {
	t     *testing.T
	media string
	c     *http.Client
}

func openHLS(t *testing.T, base string) *hlsClient {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 30 * time.Second}
	resp, err := c.Get(base + "/live/demo.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var variant string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			variant = l
		}
	}
	if resp.StatusCode != 200 || variant == "" {
		t.Fatalf("master: %d\n%s", resp.StatusCode, b)
	}
	u, _ := url.Parse(base + "/live/demo.m3u8")
	ref, _ := url.Parse(variant)
	return &hlsClient{t: t, media: u.ResolveReference(ref).String(), c: c}
}

// playlist returns the status, media sequence and segment URIs.
func (h *hlsClient) playlist() (int, int, []string) {
	resp, err := h.c.Get(h.media)
	if err != nil {
		return 0, 0, nil
	}
	defer resp.Body.Close()
	seq := -1
	var segs []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		l := sc.Text()
		if s, ok := strings.CutPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"); ok {
			seq, _ = strconv.Atoi(s)
		} else if l != "" && !strings.HasPrefix(l, "#") {
			segs = append(segs, l)
		}
	}
	return resp.StatusCode, seq, segs
}

// segment fetches a segment URI of the playlist.
func (h *hlsClient) segment(ref string) (int, []byte) {
	u, _ := url.Parse(h.media)
	r, _ := url.Parse(ref)
	resp, err := h.c.Get(u.ResolveReference(r).String())
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}
