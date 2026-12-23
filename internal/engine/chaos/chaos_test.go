package chaos

import (
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// Acceptance numbers (2.0 plan, #32) checked here.
const (
	maxUpgradeGap   = 3 * time.Second // a TS viewer's longest wait for data across an upgrade
	maxRecovery     = 5 * time.Second // data again after a worker crash or an agent restart
	maxSourceReturn = 3 * time.Second // data again after the source comes back
)

func playing(t *testing.T, r *rig, src *source) *viewer {
	t.Helper()
	v := watch(t, r.url("/live/demo.ts"))
	eventually(t, "viewer data", 10*time.Second, func() bool { return v.frames() > 50 })
	return v
}

// TestChaosAgentUpgrade upgrades the agent (a new binary at its path,
// `iptv-agent upgrade`) while a TS viewer and an HLS session play.
func TestChaosAgentUpgrade(t *testing.T) {
	src := newSource(t)
	r := newRig(t, src)
	r.start()
	oldPID := r.cmd.Process.Pid
	v := playing(t, r, src)
	h := openHLS(t, "http://"+r.addr)
	eventually(t, "two HLS segments", 15*time.Second, func() bool { _, _, s := h.playlist(); return len(s) >= 2 })
	_, seqBefore, segsBefore := h.playlist()
	workers := r.workerPIDs()

	copyFile(t, binDirAgent(), r.exe) // the "new version" on disk
	v.resetGap()
	start := time.Now()
	out, err := r.run("upgrade", "-config", r.cfg)
	took := time.Since(start)
	if err != nil {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}
	m := regexp.MustCompile(`pid (\d+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("upgrade output: %s", out)
	}
	newPID, _ := strconv.Atoi(m[1])
	r.adopt(newPID)
	if newPID == oldPID {
		t.Fatal("same process")
	}
	select {
	case <-r.done:
	case <-time.After(70 * time.Second): // it lingers at most 60 s for requests in flight
		t.Fatal("the old agent did not exit")
	}
	if err := syscall.Kill(newPID, 0); err != nil {
		t.Fatalf("new agent: %v", err)
	}
	off := v.bytesLen()
	eventually(t, "viewer data from the new agent", 10*time.Second, func() bool {
		d, _, _ := v.snapshot()
		return videoAfter(d, off, 50)
	})
	data, gap, verr := v.snapshot()
	if verr != nil {
		t.Fatalf("TS viewer's connection ended: %v", verr)
	}
	rep, err := tstest.Check(data, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatalf("TS stream across the upgrade: %v", err)
	}
	if gap > maxUpgradeGap {
		t.Fatalf("TS viewer waited %s for data (max %s)", gap, maxUpgradeGap)
	}
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1 (no reconnect)", n)
	}
	if w := r.workerPIDs(); len(w) != 1 || len(workers) != 1 || w[0] != workers[0] {
		t.Fatalf("workers %v → %v", workers, w)
	}
	code, seqAfter, segsAfter := h.playlist()
	if code != 200 || seqAfter < seqBefore || len(segsAfter) == 0 {
		t.Fatalf("HLS playlist after the upgrade: %d seq %d → %d", code, seqBefore, seqAfter)
	}
	if c, b := h.segment(segsBefore[len(segsBefore)-1]); c != 200 || len(b) == 0 || b[0] != 0x47 {
		t.Fatalf("a segment from before the upgrade: %d", c)
	}
	last := segsAfter[len(segsAfter)-1]
	eventually(t, "a new HLS segment", 15*time.Second, func() bool {
		_, _, s := h.playlist()
		return len(s) > 0 && s[len(s)-1] != last
	})
	t.Logf("upgrade: %s; TS viewer's longest gap %s, %d keyframes, 1 source connection; HLS seq %d → %d", took.Round(time.Millisecond), gap.Round(time.Millisecond), rep.Keyframes, seqBefore, seqAfter)
}

func binDirAgent() string { return binDir + "/iptv-agent" }

// TestChaosUpgradeToBrokenBinary: the new program does not start; the old
// agent goes on as if nothing happened.
func TestChaosUpgradeToBrokenBinary(t *testing.T) {
	src := newSource(t)
	r := newRig(t, src)
	r.start()
	v := playing(t, r, src)
	broken := r.exe + ".broken"
	if err := os.WriteFile(broken, []byte("#!/bin/sh\necho broken >&2\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(broken, r.exe); err != nil {
		t.Fatal(err)
	}
	v.resetGap()
	out, err := r.run("upgrade", "-config", r.cfg)
	if err == nil {
		t.Fatalf("upgrade to a broken program succeeded: %s", out)
	}
	select {
	case <-r.done:
		t.Fatal("the old agent exited")
	default:
	}
	off := v.bytesLen()
	eventually(t, "viewer data", 5*time.Second, func() bool { d, _, _ := v.snapshot(); return videoAfter(d, off, 50) })
	data, gap, verr := v.snapshot()
	if verr != nil || gap > time.Second {
		t.Fatalf("viewer: err %v gap %s", verr, gap)
	}
	if _, err := tstest.Check(data, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d", n)
	}
	t.Logf("broken upgrade refused (%s); viewer's longest gap %s", firstLine(out), gap.Round(time.Millisecond))
}

func firstLine(s string) string {
	for i, c := range s {
		if c == '\n' {
			return s[:i]
		}
	}
	return s
}

// TestChaosAgentKill kills the agent (SIGKILL) during playback and starts
// it again: the worker keeps the source; the viewer reconnects.
func TestChaosAgentKill(t *testing.T) {
	src := newSource(t)
	r := newRig(t, src)
	r.start()
	playing(t, r, src)
	workers := r.workerPIDs()
	_ = r.cmd.Process.Kill()
	<-r.done
	start := time.Now()
	r.start()
	v := watch(t, r.url("/live/demo.ts"))
	eventually(t, "viewer data after the restart", maxRecovery, func() bool { return v.frames() > 10 })
	took := time.Since(start)
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1", n)
	}
	if w := r.workerPIDs(); len(w) != 1 || w[0] != workers[0] {
		t.Fatalf("workers %v → %v", workers, w)
	}
	t.Logf("agent killed and started again: viewer data %s after the start, 1 source connection", took.Round(time.Millisecond))
}

// TestChaosWorkerCrash kills the worker process: the agent starts another,
// the source reconnects and the viewer's connection stays.
func TestChaosWorkerCrash(t *testing.T) {
	src := newSource(t)
	r := newRig(t, src)
	r.start()
	v := playing(t, r, src)
	w := r.workerPIDs()
	if len(w) != 1 {
		t.Fatalf("workers %v", w)
	}
	_ = syscall.Kill(w[0], syscall.SIGKILL)
	start := time.Now()
	off := v.bytesLen()
	eventually(t, "viewer data after the crash", maxRecovery, func() bool { d, _, _ := v.snapshot(); return videoAfter(d, off, 25) })
	took := time.Since(start)
	if _, _, err := v.snapshot(); err != nil {
		t.Fatalf("viewer's connection ended: %v", err)
	}
	if n := src.conns.Load(); n != 2 {
		t.Fatalf("source connections %d, want 2 (one reconnect)", n)
	}
	if w2 := r.workerPIDs(); len(w2) != 1 || w2[0] == w[0] {
		t.Fatalf("workers %v → %v", w, w2)
	}
	t.Logf("worker killed: viewer data again after %s on the same connection", took.Round(time.Millisecond))
}

// TestChaosSourceLoss: the source goes silent for 5 s and comes back; the
// TS viewer stays connected and the HLS playlist keeps moving (slate).
func TestChaosSourceLoss(t *testing.T) {
	src := newSource(t)
	r := newRig(t, src)
	r.start()
	v := playing(t, r, src)
	h := openHLS(t, "http://"+r.addr)
	eventually(t, "HLS ready", 15*time.Second, func() bool { _, _, s := h.playlist(); return len(s) >= 1 })
	_, seq0, segs0 := h.playlist()
	src.paused.Store(true)
	time.Sleep(5 * time.Second)
	_, seqPaused, segsPaused := h.playlist()
	src.paused.Store(false)
	back := time.Now()
	off := v.bytesLen()
	eventually(t, "viewer data after the source is back", maxSourceReturn, func() bool { d, _, _ := v.snapshot(); return videoAfter(d, off, 10) })
	took := time.Since(back)
	if _, _, err := v.snapshot(); err != nil {
		t.Fatalf("viewer's connection ended: %v", err)
	}
	if len(segs0) == 0 || len(segsPaused) == 0 || seqPaused < seq0 || segsPaused[len(segsPaused)-1] == segs0[len(segs0)-1] {
		t.Fatalf("HLS stood still during the gap: %d %v → %d %v", seq0, segs0, seqPaused, segsPaused)
	}
	t.Logf("source silent 5 s: TS viewer connected throughout, data %s after the source came back; HLS moved on during the gap", took.Round(time.Millisecond))
}

// TestChaosUpgradeFailsAfterHandoff: the new process takes the handoff but
// cannot start (its config names a status address that is taken), so the
// old one takes everything back: it serves again on the same worker
// session (one source connection). The handed viewer reconnects.
func TestChaosUpgradeFailsAfterHandoff(t *testing.T) {
	src := newSource(t)
	r := newRig(t, src)
	r.start()
	v := playing(t, r, src)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	b, _ := os.ReadFile(r.cfg)
	if err := os.WriteFile(r.cfg, []byte(strings.Replace(string(b), r.addr, taken.Addr().String(), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := r.run("upgrade", "-config", r.cfg)
	if err == nil || !strings.Contains(out, "rolled back") {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}
	select {
	case <-r.done:
		t.Fatal("the old agent exited")
	default:
	}
	// the handed viewer's connection is gone with the new process
	eventually(t, "handed viewer ended", 5*time.Second, func() bool { _, _, e := v.snapshot(); return e != nil })
	start := time.Now()
	v2 := watch(t, r.url("/live/demo.ts"))
	eventually(t, "viewer data after the rollback", maxRecovery, func() bool { return v2.frames() > 25 })
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1", n)
	}
	t.Logf("upgrade failed after the handoff: old agent serves again, a new viewer had data after %s, 1 source connection", time.Since(start).Round(time.Millisecond))
}
