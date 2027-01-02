package agent

import (
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

func watch(t *testing.T, url string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	buf := make([]byte, 200*ts.PacketSize)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		t.Fatal(err)
	}
	return buf
}

// TestHTTPSThroughWorkerSurvivesAgentRestart runs an HTTPS channel through a
// real worker process, restarts the agent and checks that the new agent
// resumes the channel on the same source connection.
func TestHTTPSThroughWorkerSurvivesAgentRestart(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "iptv-worker")
	build := exec.Command("go", "build", "-o", bin, "github.com/IPTVOS/iptvos/cmd/iptv-worker")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v\n%s", err, out)
	}
	var conns atomic.Int32
	src := httptest.NewUnstartedServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	src.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	src.StartTLS()
	defer src.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: src.Certificate().Raw}), 0o600)
	rt, err := os.MkdirTemp("", "iw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(rt)

	cfg := Config{BufferBudgetMB: 512,
		Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.URL + "/ch/1.ts"}}}},
		Workers:  worker.Config{Binary: bin, RuntimeDir: rt, CAFile: ca}}
	a1 := New(cfg, channel.Timing{}, nil)
	if err := a1.CheckWorkers(); err != nil {
		t.Fatal(err)
	}
	s1 := httptest.NewServer(a1.Handler())
	out := watch(t, s1.URL+"/live/demo.ts")
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	ws := a1.Workers()
	if len(ws) != 1 || ws[0].PID == os.Getpid() {
		t.Fatalf("workers %+v", ws)
	}
	s1.Close()
	a1.Close() // an agent upgrade: the worker stays

	a2 := New(cfg, channel.Timing{}, nil)
	defer a2.StopWorkers()
	defer a2.Close()
	a2.Resume()
	if st := a2.Status(); len(st.Channels) != 1 || !st.Channels[0].Running || len(st.Workers) != 1 || st.Workers[0].PID != ws[0].PID {
		t.Fatalf("channel not resumed on the same worker: %+v", st)
	}
	s2 := httptest.NewServer(a2.Handler())
	defer s2.Close()
	out = watch(t, s2.URL+"/live/demo.ts")
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1", n)
	}
}

// TestRenewWorkers: a channel that plays on without an end leaves the worker
// of the program before: at once when nobody watches it, else after a day, and
// its viewer's connection stays.
func TestRenewWorkers(t *testing.T) {
	after, every := renewAfter, renewEvery
	t.Cleanup(func() { renewAfter, renewEvery = after, every })
	renewEvery = 200 * time.Millisecond
	for name, day := range map[string]time.Duration{"watched, before a day": time.Hour, "watched, after a day": 2 * time.Second, "nobody watches": time.Hour} {
		renewAfter = day
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(buildWorker(t))
			if err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(t.TempDir(), "iptv-worker")
			if err := os.WriteFile(bin, b, 0o755); err != nil {
				t.Fatal(err)
			}
			src := newHTTPSSource(t)
			rt, err := os.MkdirTemp("", "iw")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(rt)
			a := New(Config{BufferBudgetMB: 512, Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.srv.URL + "/ch/1.ts"}}}},
				Workers: worker.Config{Binary: bin, RuntimeDir: rt, CAFile: src.ca}}, channel.Timing{}, nil)
			defer a.StopWorkers()
			defer a.Close()
			s := httptest.NewServer(a.Handler())
			defer s.Close()
			v := watchURL(t, s.URL+"/live/demo.ts")
			defer v.stop() // before the server closes
			eventually(t, "viewer data", 5*time.Second, func() bool { return v.videoFrames() > 50 })
			view := func() WorkerView {
				for _, w := range a.Status().Workers {
					if w.Sessions > 0 {
						return w
					}
				}
				return WorkerView{}
			}
			was := view()
			build := exec.Command("go", "build", "-ldflags", "-X main.version=another", "-o", bin+".new", "github.com/IPTVOS/iptvos/cmd/iptv-worker")
			build.Env = append(os.Environ(), "CGO_ENABLED=0")
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if err := os.Rename(bin+".new", bin); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the worker to be one of before", 5*time.Second, func() bool { w := view(); return w.Outdated || w.PID != was.PID })
			moved := func() bool { w := view(); return w.PID != 0 && w.PID != was.PID && !w.Outdated }
			switch name {
			case "nobody watches":
				v.stop()
				eventually(t, "the channel to move", 5*time.Second, moved)
			case "watched, after a day":
				eventually(t, "the channel to move", 10*time.Second, moved)
				n := v.videoFrames()
				eventually(t, "viewer data from the new worker", 5*time.Second, func() bool { return v.videoFrames() > n+100 })
				if err := v.ended(); err != nil {
					t.Errorf("the viewer: %v", err)
				}
				if n := src.conns.Load(); n != 2 {
					t.Errorf("%d connections to the source", n)
				}
			default:
				time.Sleep(time.Second)
				if w := view(); w.PID != was.PID || src.conns.Load() != 1 {
					t.Errorf("moved to %+v with %d connections", w, src.conns.Load())
				}
			}
		})
	}
}
