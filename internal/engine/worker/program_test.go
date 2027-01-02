package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// TestProgramReplaced: a worker program that is replaced gets the next
// sessions, also when another agent takes over; what plays on the old one
// goes on with its connection, and an old worker ends with its last session.
func TestProgramReplaced(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "other")
	cmd := exec.Command("go", "build", "-ldflags", "-X main.version=another", "-o", other, "github.com/IPTVOS/iptvos/cmd/iptv-worker")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	bin := filepath.Join(dir, "iptv-worker")
	install := func(from string) {
		t.Helper()
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin+".new", b, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(bin+".new", bin); err != nil {
			t.Fatal(err)
		}
	}
	install(workerBin)
	src := patternSource(t)
	cfg := Config{CAFile: src.caFile, RuntimeDir: shortDir(t), Binary: bin}
	pool := func() *Pool { p := NewPool(cfg, nil); t.Cleanup(p.Shutdown); return p }
	play := func(p *Pool, ch string) (*collector, func()) {
		ctx, cancel := context.WithCancel(context.Background())
		c := &collector{}
		done := run(p, ctx, ch, source.Spec{URL: src.URL + "/" + ch + ".ts"}, c)
		waitFor(t, 10*time.Second, "data of "+ch, func() bool { return c.len() > 20_000 })
		return c, func() { cancel(); <-done }
	}
	outdated := func(p *Pool, ch string) bool {
		t.Helper()
		w, ok := workerOf(p, ch)
		if !ok {
			t.Fatalf("no worker for %s", ch)
		}
		_, listed := p.Outdated()[ch]
		if listed != w.Outdated {
			t.Fatalf("%s: listed %v, worker %+v", ch, listed, w)
		}
		return listed
	}

	p1 := pool()
	c1, _ := play(p1, "one")
	first, _ := workerOf(p1, "one")
	if outdated(p1, "one") {
		t.Fatal("outdated at once")
	}
	install(other)
	waitFor(t, 5*time.Second, "the pool to see it", func() bool { return outdated(p1, "one") })
	_, _ = play(p1, "two")
	if w, _ := workerOf(p1, "two"); w.PID == first.PID || w.Outdated {
		t.Fatalf("the next session went to %+v", w)
	}
	n := c1.len()
	waitFor(t, 5*time.Second, "the old one goes on", func() bool { return c1.len() > n+20_000 })
	since := p1.Outdated()["one"]

	install(workerBin) // taken back: the first one is the installed one again
	waitFor(t, 5*time.Second, "the old program again", func() bool { return !outdated(p1, "one") && outdated(p1, "two") })
	install(other)
	waitFor(t, 5*time.Second, "and the new one", func() bool { return outdated(p1, "one") && !outdated(p1, "two") })
	if again := p1.Outdated()["one"]; !again.After(since) {
		t.Errorf("outdated since %s, before it was the installed one again %s", again, since)
	} else {
		since = again
	}

	p1.Detach()
	p2 := pool()
	p2.Adopt(func(string, string) bool { return true })
	_, stop := play(p2, "one")
	if w, _ := workerOf(p2, "one"); w.PID != first.PID || !outdated(p2, "one") {
		t.Fatalf("the next agent has %+v", w)
	}
	if d := p2.Outdated()["one"].Sub(since).Abs(); d > time.Second {
		t.Errorf("the next agent counts from %s later", d)
	}
	if got := src.conns.Load(); got != 2 {
		t.Errorf("%d connections to the source", got)
	}
	stop()
	waitFor(t, 5*time.Second, "the old worker to end", func() bool { return !alive(first.PID) })
}
