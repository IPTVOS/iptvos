package agent

import (
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

var (
	workerOnce sync.Once
	workerBin  string
	workerErr  error
)

// buildWorker builds iptv-worker once per test binary.
func buildWorker(t *testing.T) string {
	t.Helper()
	workerOnce.Do(func() {
		dir, err := os.MkdirTemp("", "iptv-worker-bin")
		if err != nil {
			workerErr = err
			return
		}
		workerBin = filepath.Join(dir, "iptv-worker")
		cmd := exec.Command("go", "build", "-o", workerBin, "github.com/IPTVOS/iptvos/cmd/iptv-worker")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			workerErr = err
			t.Logf("%s", out)
		}
	})
	if workerErr != nil {
		t.Fatal(workerErr)
	}
	return workerBin
}

// httpsSource is a test pattern over HTTPS that counts its connections.
type httpsSource struct {
	srv   *httptest.Server
	conns atomic.Int32
	ca    string
}

func newHTTPSSource(t *testing.T) *httpsSource {
	s := &httpsSource{}
	s.srv = httptest.NewUnstartedServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	s.srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			s.conns.Add(1)
		}
	}
	s.srv.StartTLS()
	t.Cleanup(s.srv.Close)
	s.ca = filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(s.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.srv.Certificate().Raw}), 0o600)
	return s
}

func watchURL(t *testing.T, u string) *tsViewer {
	t.Helper()
	return watchWith(t, http.DefaultClient, u)
}

func watchWith(t *testing.T, c *http.Client, u string) *tsViewer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	v := &tsViewer{done: make(chan struct{}), stop: cancel}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := c.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		cancel()
		t.Fatalf("viewer: HTTP %d", resp.StatusCode)
	}
	go func() {
		defer close(v.done)
		defer resp.Body.Close()
		buf := make([]byte, 64*1024)
		for {
			n, err := resp.Body.Read(buf)
			v.mu.Lock()
			v.data = append(v.data, buf[:n]...)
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

func (v *tsViewer) ended() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}

// TestHandoverKeepsSourceAndViewers freezes one agent and resumes a second
// from its handoff, as an upgrade does (here in one process): the HTTPS
// source keeps its one connection (the worker is re-attached), the TS
// viewer's connection goes on with continuous counters and timestamps
// (the chunked framing decoded by Go's client), and the HLS session's
// playlist keeps its segments and numbering.
func TestHandoverKeepsSourceAndViewers(t *testing.T) {
	t.Run("the worker is attached anew", func(t *testing.T) { handoverKeeps(t, Freezing{Sources: true}) })
	t.Run("the worker's session is handed over", func(t *testing.T) { handoverKeeps(t, Freezing{Sources: true, Workers: true}) })
}

func handoverKeeps(t *testing.T, f Freezing) {
	bin := buildWorker(t)
	src := newHTTPSSource(t)
	rt, err := os.MkdirTemp("", "iw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(rt)
	hlsDir := t.TempDir()
	cfg := Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: hlsDir},
		Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.srv.URL + "/ch/1.ts"}}}},
		Workers:  worker.Config{Binary: bin, RuntimeDir: rt, CAFile: src.ca}}
	a1 := New(cfg, channel.Timing{}, nil)
	a1.HLSOptions.MinSegment = 250 * time.Millisecond
	s1 := httptest.NewServer(a1.Handler())
	v := watchURL(t, s1.URL+"/live/demo.ts")
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	_, body := get(t, c, s1.URL+"/live/demo.m3u8")
	variants, _, _ := uris(body)
	if len(variants) != 1 {
		t.Fatalf("master:\n%s", body)
	}
	media := resolve(t, s1.URL+"/live/demo.m3u8", variants[0])
	eventually(t, "three segments", 10*time.Second, func() bool {
		_, b := get(t, c, media)
		l, _, _ := uris(b)
		return len(l) >= 3
	})
	_, before := get(t, c, media)
	oldSegs, oldSeq, _ := uris(before)
	eventually(t, "viewer data", 5*time.Second, func() bool { return v.videoFrames() > 100 })

	// the upgrade: no new connections, freeze, hand over
	s1.Listener.Close()
	res, err := a1.Freeze(f)
	if err != nil {
		t.Fatal(err)
	}
	want := 1 // the viewer's
	if f.Workers {
		want++ // and the worker's session
	}
	if len(res.Conns) != want || res.TLSLeft != 0 {
		t.Fatalf("handed %d connections, %d over TLS", len(res.Conns), res.TLSLeft)
	}
	framesAtHandover := v.videoFrames()
	a2 := New(cfg, channel.Timing{}, nil)
	a2.HLSOptions.MinSegment = 250 * time.Millisecond
	defer a2.StopWorkers()
	defer a2.Close()
	if err := a2.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	s2 := httptest.NewServer(a2.Handler())
	defer s2.Close()
	s1.Close()
	a1.Close()

	eventually(t, "viewer data from the new agent", 10*time.Second, func() bool { return v.videoFrames() > framesAtHandover+100 })
	if err := v.ended(); err != nil {
		t.Fatalf("viewer connection ended: %v", err)
	}
	rep, err := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatalf("viewer stream across the handover: %v", err)
	}
	if rep.Keyframes < 2 {
		t.Fatalf("keyframes %d", rep.Keyframes)
	}
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1", n)
	}
	// HLS: the same session id, the old segments still served, numbering goes on
	media2 := strings.Replace(media, s1.URL, s2.URL, 1)
	resp, after := get(t, c, media2)
	if resp.StatusCode != 200 {
		t.Fatalf("playlist after the handover: %d", resp.StatusCode)
	}
	newSegs, newSeq, _ := uris(after)
	if newSeq < oldSeq || len(newSegs) == 0 {
		t.Fatalf("playlist went back: %d → %d\n%s", oldSeq, newSeq, after)
	}
	last := oldSegs[len(oldSegs)-1]
	r, seg := get(t, c, resolve(t, media2, last))
	if r.StatusCode != 200 || len(seg) == 0 || seg[0] != 0x47 {
		t.Fatalf("old segment %s after the handover: %d", last, r.StatusCode)
	}
	eventually(t, "a new segment", 10*time.Second, func() bool {
		_, b := get(t, c, media2)
		l, _, _ := uris(b)
		return len(l) > 0 && l[len(l)-1] != newSegs[len(newSegs)-1]
	})
	if st := a2.Status(); len(st.Channels) != 1 || st.Channels[0].Viewers != 2 {
		t.Fatalf("viewers after the handover: %+v", st.Channels)
	} else if j := st.Channels[0].Joints; f.Workers && j != 0 {
		t.Fatalf("%d joints: the session did not go on", j)
	}
	entries, _ := os.ReadDir(hlsDir)
	if len(entries) != 1 {
		t.Fatalf("HLS directories %v", entries)
	}
}

// TestFreezeThenThaw: when the new process fails, the old one serves again
// on the same worker session.
func TestFreezeThenThaw(t *testing.T) {
	bin := buildWorker(t)
	src := newHTTPSSource(t)
	rt, err := os.MkdirTemp("", "iw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(rt)
	cfg := Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()},
		Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.srv.URL + "/ch/1.ts"}}}},
		Workers:  worker.Config{Binary: bin, RuntimeDir: rt, CAFile: src.ca}}
	a := New(cfg, channel.Timing{}, nil)
	defer a.StopWorkers()
	defer a.Close()
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	watch(t, s.URL+"/live/demo.ts")
	res, err := a.Freeze(Freezing{Sources: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Conns {
		c.File.Close()
	}
	if r, _ := http.Get(s.URL + "/live/demo.ts"); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("frozen agent served: %d", r.StatusCode)
	}
	a.Thaw()
	out := watch(t, s.URL+"/live/demo.ts")
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1", n)
	}
}

func TestDrain(t *testing.T) {
	a, srv, _ := hlsAgent(t, channel.Timing{})
	a.HLSSession = 1500 * time.Millisecond // before the first session starts the janitor
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	_, body := get(t, c, srv.URL+"/live/demo.m3u8")
	variants, _, _ := uris(body)
	media := resolve(t, srv.URL+"/live/demo.m3u8", variants[0])
	if r, _ := get(t, c, media); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	ac := adminServer(t, a)
	admin := func(method, path string, _ bool) (*http.Response, string) {
		req, _ := http.NewRequest(method, "http://agent"+path, nil)
		resp, err := ac.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}
	// the status listener has no admin calls (#129)
	tcp, _ := http.NewRequest("POST", srv.URL+"/admin/drain", nil)
	tcp.Header.Set(AdminHeader, "1")
	if r, err := c.Do(tcp); err != nil || r.StatusCode != http.StatusNotFound {
		t.Fatalf("admin on the status listener: %v %v", r, err)
	} else {
		r.Body.Close()
	}
	if r, b := admin("POST", "/admin/drain?then=none", true); r.StatusCode != 200 || !strings.Contains(b, `"draining":true`) {
		t.Fatalf("drain: %d %s", r.StatusCode, b)
	}
	for _, u := range []string{"/live/demo.ts", "/live/demo.m3u8", "/live/demo/index.m3u8", "/live/demo/index.m3u8?s=unknownsession", "/healthz"} {
		r, _ := get(t, c, srv.URL+u)
		if r.StatusCode != http.StatusServiceUnavailable || r.Header.Get("Retry-After") == "" {
			t.Fatalf("%s while draining: %d %q", u, r.StatusCode, r.Header.Get("Retry-After"))
		}
	}
	if r, _ := get(t, c, media); r.StatusCode != 200 { // a viewer already here goes on
		t.Fatalf("existing session while draining: %d", r.StatusCode)
	}
	if st := a.Status(); !st.Draining {
		t.Fatal("status does not show the drain")
	}
	if r, _ := get(t, c, srv.URL+"/metrics"); r.StatusCode != 200 {
		t.Fatal("metrics while draining")
	}
	if _, b := get(t, c, srv.URL+"/metrics"); !strings.Contains(string(b), "iptv_agent_draining 1") {
		t.Fatal("metric")
	}
	if r, b := admin("POST", "/admin/upgrade", true); r.StatusCode != http.StatusInternalServerError || !strings.Contains(b, "not available") {
		t.Fatalf("upgrade without a program: %d %s", r.StatusCode, b)
	}
	if r, b := admin("DELETE", "/admin/drain", true); r.StatusCode != 200 || !strings.Contains(b, `"draining":false`) {
		t.Fatalf("undrain: %d %s", r.StatusCode, b)
	}
	if r, _ := get(t, c, srv.URL+"/healthz"); r.StatusCode != 200 {
		t.Fatal("healthz after the drain")
	}
	// drain then restart: waits for the viewers (here: one HLS session, so
	// the wait runs out), then calls the upgrade
	var called atomic.Bool
	a.OnUpgrade(func(stop bool) (r upgrade.Result, err error) {
		called.Store(stop)
		return r, nil
	})
	start := time.Now()
	if r, b := admin("POST", "/admin/drain?then=restart&wait=6s", true); r.StatusCode != 200 || !strings.Contains(b, "restarted") {
		t.Fatalf("drain then restart: %d %s", r.StatusCode, b)
	}
	if !called.Load() || time.Since(start) > 4*time.Second {
		t.Fatalf("restart with stopped workers: %v after %s (the session ends after 1.5 s)", called.Load(), time.Since(start))
	}
}

// A viewer an agent update handed over goes on being counted: what the new
// process sends is in its report.
func TestHandedViewerReportsBytes(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	ip := netip.MustParseAddr("127.0.0.1")
	s := r.lb.sess.Open(access.Claims{Line: 5, Channel: testNum, IP: ip})
	r.lb.claim(s.ID, kindTS)
	conn, client := net.Pipe()
	go r.a.serveHanded(conn, viewerMeta{Channel: "demo", SID: s.ID, Num: testNum, IP: ip.String()})
	defer client.Close()
	go io.Copy(io.Discard, client)
	waitUntil(t, "the data reported", 5*time.Second, func() bool {
		rep, _ := m.lastReport(9)
		return len(rep.Sessions) == 1 && rep.Sessions[0].Bytes >= 100*1000
	})
}
