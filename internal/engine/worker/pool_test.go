package worker

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// workerBin is cmd/iptv-worker, built once for the tests in this file.
var workerBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "iptv-worker-bin")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	workerBin = filepath.Join(dir, "iptv-worker")
	cmd := exec.Command("go", "build", "-o", workerBin, "github.com/IPTVOS/iptvos/cmd/iptv-worker")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0") // static, as shipped
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "building iptv-worker:", err)
		os.Exit(1)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func testPool(t *testing.T, cfg Config) *Pool {
	t.Helper()
	cfg.Binary = workerBin
	if cfg.RuntimeDir == "" {
		cfg.RuntimeDir = shortDir(t)
	}
	p := NewPool(cfg, nil)
	t.Cleanup(p.Shutdown)
	return p
}

func workerOf(p *Pool, ch string) (WorkerInfo, bool) {
	for _, w := range p.Workers() {
		if slices.Contains(w.Channels, ch) {
			return w, true
		}
	}
	return WorkerInfo{}, false
}

// TestAgentRestartKeepsSourceConnection: the agent side goes away without a
// word (as when its process dies), a new one re-attaches, and the source
// saw exactly one connection throughout.
func TestAgentRestartKeepsSourceConnection(t *testing.T) {
	src := patternSource(t)
	cfg := Config{CAFile: src.caFile, RuntimeDir: shortDir(t)}
	spec := source.Spec{URL: src.URL + "/ch/1.ts"}

	p1 := testPool(t, cfg)
	var c1 collector
	done1 := run(p1, context.Background(), "ch1", spec, &c1)
	waitFor(t, 10*time.Second, "data through the first agent", func() bool { return c1.len() > 50_000 })
	w, ok := workerOf(p1, "ch1")
	if !ok || w.PID == os.Getpid() || w.PID <= 0 {
		t.Fatalf("no worker process for the channel: %+v", p1.Workers())
	}
	if _, err := tstest.Check(c1.bytes(), 0x101, 0x1B); err != nil {
		t.Fatal(err)
	}

	p1.Detach() // the agent dies: its sockets close, nothing is said
	select {
	case err := <-done1:
		if source.KindOf(err) != source.KindStopped {
			t.Fatalf("first agent's session: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first agent's session did not end")
	}
	time.Sleep(300 * time.Millisecond) // the worker reads on alone, dropping

	p2 := testPool(t, cfg)
	resume := p2.Adopt(func(ch, hash string) bool { return ch == "ch1" && hash == SpecHash(spec) })
	if !slices.Equal(resume, []string{"ch1"}) {
		t.Fatalf("resume %v, want [ch1]", resume)
	}
	if w2 := p2.Workers(); len(w2) != 1 || w2[0].PID != w.PID || w2[0].Adopted != 1 {
		t.Fatalf("re-attached workers %+v, want the same pid %d with one session", w2, w.PID)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var c2 collector
	done2 := run(p2, ctx, "ch1", spec, &c2)
	waitFor(t, 10*time.Second, "data through the second agent", func() bool { return c2.len() > 50_000 })
	if _, err := tstest.Check(c2.bytes(), 0x101, 0x1B); err != nil {
		t.Fatal(err)
	}
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("the source saw %d connections, want 1", n)
	}
	cancel()
	if err := <-done2; source.KindOf(err) != source.KindStopped {
		t.Fatalf("second agent's session: %v", err)
	}
	p2.Shutdown()
	waitFor(t, 10*time.Second, "worker gone after shutdown", func() bool { return !alive(w.PID) })
	if entries, _ := os.ReadDir(cfg.RuntimeDir); len(entries) != 0 {
		t.Fatalf("runtime dir not cleaned: %v", entries)
	}
}

// TestSessionEndKinds: a 404 comes back dead with its status, a stopped
// session closes its source connection.
func TestSessionEndKinds(t *testing.T) {
	src := patternSource(t)
	p := testPool(t, Config{CAFile: src.caFile})
	dead := newTLSSource(t, nil)
	p2 := testPool(t, Config{CAFile: dead.caFile})
	var c collector
	err := p2.Run(context.Background(), "ch1", source.Spec{URL: dead.URL + "/none.ts"}, stallOf(time.Second), c.sink)
	var se *source.Error
	if source.KindOf(err) != source.KindDead || !asErr(err, &se) || se.Status != 404 {
		t.Fatalf("404: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := run(p, ctx, "ch1", source.Spec{URL: src.URL}, &c)
	waitFor(t, 10*time.Second, "data", func() bool { return c.len() > 10_000 })
	cancel()
	if err := <-done; source.KindOf(err) != source.KindStopped {
		t.Fatalf("stop: %v", err)
	}
	waitFor(t, 10*time.Second, "session closed in the worker", func() bool {
		ws := p.Workers()
		return len(ws) == 1 && ws[0].Sessions == 0
	})
}

func asErr(err error, target **source.Error) bool {
	e, ok := err.(*source.Error)
	if ok {
		*target = e
	}
	return ok
}

// TestQuarantineAfterThreeCrashes: a channel whose worker crashes three
// times within the window moves to a worker of its own.
func TestQuarantineAfterThreeCrashes(t *testing.T) {
	src := patternSource(t)
	p := testPool(t, Config{CAFile: src.caFile})
	spec := source.Spec{URL: src.URL + "/ch/1.ts"}
	for i := 0; i < CrashLimit; i++ {
		if p.Quarantined("ch1") {
			t.Fatalf("quarantined after %d crashes", i)
		}
		var c collector
		done := run(p, context.Background(), "ch1", spec, &c)
		waitFor(t, 10*time.Second, "data", func() bool { return c.len() > 10_000 })
		w, ok := workerOf(p, "ch1")
		if !ok || w.Dedicated != "" {
			t.Fatalf("crash %d: worker %+v", i, w)
		}
		if err := syscall.Kill(w.PID, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if source.KindOf(err) != source.KindTransient {
				t.Fatalf("a crash must end the session as transient: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("session did not notice the crash")
		}
		waitFor(t, 10*time.Second, "crashed worker collected", func() bool { return len(p.Workers()) == 0 })
	}
	if !p.Quarantined("ch1") {
		t.Fatal("not quarantined after three crashes")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var c1, c2 collector
	run(p, ctx, "ch1", spec, &c1)
	run(p, ctx, "ch2", source.Spec{URL: src.URL + "/ch/2.ts"}, &c2)
	waitFor(t, 10*time.Second, "data on both", func() bool { return c1.len() > 10_000 && c2.len() > 10_000 })
	w1, _ := workerOf(p, "ch1")
	w2, _ := workerOf(p, "ch2")
	if w1.Dedicated != "ch1" || !slices.Equal(w1.Channels, []string{"ch1"}) || w1.PID == w2.PID || w2.Dedicated != "" {
		t.Fatalf("quarantined channel shares a worker: %+v %+v", w1, w2)
	}
}

// TestCollectsOrphansAtStart: at agent start, sessions and workers that are
// not in the configuration are stopped, and a dead worker's leftovers go.
func TestCollectsOrphansAtStart(t *testing.T) {
	src := patternSource(t)
	cfg := Config{CAFile: src.caFile, RuntimeDir: shortDir(t), PerWorker: 1}
	keep := source.Spec{URL: src.URL + "/ch/1.ts"}
	old := source.Spec{URL: src.URL + "/ch/2.ts"}
	p1 := testPool(t, cfg)
	var c1, c2 collector
	run(p1, context.Background(), "keep", keep, &c1)
	run(p1, context.Background(), "old", old, &c2)
	waitFor(t, 10*time.Second, "data on both", func() bool { return c1.len() > 10_000 && c2.len() > 10_000 })
	wk, _ := workerOf(p1, "keep")
	wo, _ := workerOf(p1, "old")
	if wk.PID == wo.PID {
		t.Fatal("per_worker 1 put two sessions on one worker")
	}
	p1.Detach()
	stale := filepath.Join(cfg.RuntimeDir, "w0badbad0")
	os.MkdirAll(stale, 0o700)
	os.WriteFile(filepath.Join(stale, pidName), []byte("999999\n"), 0o600)

	p2 := testPool(t, cfg)
	resume := p2.Adopt(func(ch, hash string) bool { return ch == "keep" && hash == SpecHash(keep) })
	if !slices.Equal(resume, []string{"keep"}) {
		t.Fatalf("resume %v", resume)
	}
	waitFor(t, 10*time.Second, "the old worker stopped", func() bool { return !alive(wo.PID) })
	if !alive(wk.PID) {
		t.Fatal("the worker of a configured channel was stopped")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("dead worker directory left")
	}
	waitFor(t, 10*time.Second, "old worker directory removed", func() bool {
		entries, _ := os.ReadDir(cfg.RuntimeDir)
		return len(entries) == 1
	})
}

// TestWorkerExitsAfterOrphanTimeout: without an agent a worker ends itself.
func TestWorkerExitsAfterOrphanTimeout(t *testing.T) {
	src := patternSource(t)
	p := testPool(t, Config{CAFile: src.caFile, OrphanTimeout: Duration(time.Second)})
	var c collector
	run(p, context.Background(), "ch1", source.Spec{URL: src.URL}, &c)
	waitFor(t, 10*time.Second, "data", func() bool { return c.len() > 10_000 })
	w, _ := workerOf(p, "ch1")
	p.Detach()
	time.Sleep(300 * time.Millisecond)
	if !alive(w.PID) {
		t.Fatal("worker died with its agent")
	}
	waitFor(t, 10*time.Second, "worker exit after the orphan timeout", func() bool { return !alive(w.PID) })
}

// TestWorkerProcessGroupAndLimit: a worker leads its own process group (so
// a signal to the agent's group does not reach it) and, on Linux, runs
// with the address-space limit.
func TestWorkerProcessGroupAndLimit(t *testing.T) {
	src := patternSource(t)
	p := testPool(t, Config{CAFile: src.caFile, RlimitASMB: 1500})
	var c collector
	run(p, context.Background(), "ch1", source.Spec{URL: src.URL}, &c)
	waitFor(t, 10*time.Second, "data", func() bool { return c.len() > 10_000 })
	w, _ := workerOf(p, "ch1")
	if pg, err := syscall.Getpgid(w.PID); err != nil || pg != w.PID {
		t.Fatalf("worker pgid %d (%v), want its own %d", pg, err, w.PID)
	}
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", w.PID))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), strconv.Itoa(1500<<20)) {
			t.Fatalf("address-space limit not set:\n%s", b)
		}
	}
}

// TestCountsAndEmptyAnswerCrossTheWorker: what a worker's reader finds
// wrong with a source's packets reaches the session's counters in the agent
// (and never the stream), and an answer without data is told as one.
func TestCountsAndEmptyAnswerCrossTheWorker(t *testing.T) {
	mux := http.NewServeMux()
	(&tstest.Faults{Every: 10, Pace: 4 * time.Millisecond}).Register(mux)
	src := newTLSSource(t, mux)
	p := testPool(t, Config{CAFile: src.caFile})
	var in source.Counters
	var c collector
	ctx, cancel := context.WithCancel(source.WithCounters(context.Background(), &in))
	done := run(p, ctx, "ch1", source.Spec{URL: src.URL + "/flip/1.ts"}, &c)
	waitFor(t, 10*time.Second, "counts", func() bool { f := in.Load(); return f.Dropped >= 5 && f.Lost >= 5 })
	cancel()
	if err := <-done; source.KindOf(err) != source.KindStopped {
		t.Fatalf("stop: %v", err)
	}
	got := c.bytes()
	for i := 0; i+ts.PacketSize <= len(got); i += ts.PacketSize {
		if _, mark := source.IsInputMark(got[i:]); mark || got[i] != ts.SyncByte {
			t.Fatalf("packet %d of the stream is a counts packet or broken", i/ts.PacketSize)
		}
	}
	if f := in.Load(); f.Realigned != 0 || f.Flagged != 0 {
		t.Fatalf("counted %+v", f)
	}
	err := p.Run(context.Background(), "ch2", source.Spec{URL: src.URL + "/empty/1.ts"}, stallOf(time.Second), c.sink)
	if !source.Empty(err) {
		t.Fatalf("an empty answer through a worker: %v", err)
	}
}
