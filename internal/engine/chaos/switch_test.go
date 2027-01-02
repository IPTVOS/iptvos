package chaos

import (
	"os/exec"
	"testing"
	"time"
)

func osExec(name string, args ...string) (string, error) {
	b, err := exec.Command(name, args...).Output()
	return string(b), err
}

// TestChaosSwitchNumbers measures what an update costs a viewer over plain
// HTTP, one over TLS and one over HLS of a channel read over plain HTTP, and
// the provider (docs/stream-engine.md, Phase 4).
func TestChaosSwitchNumbers(t *testing.T) {
	for _, raw := range []bool{false, true} {
		name := map[bool]string{false: "chunked", true: "until close"}[raw]
		t.Run(name, func(t *testing.T) {
			src := newPlainSource(t, raw)
			hsrc, hurl := newHLSSource(t)
			m := newFakeMain(t)
			r := newLBRig(t, m, nil, src.srv.URL+"/ch.ts", hurl)
			plain, over := r.watchTS(t, false, 1, 101), r.watchTS(t, true, 2, 101)
			hp, ht := r.watchTS(t, false, 3, 102), r.watchTS(t, true, 4, 102)
			time.Sleep(6 * time.Second)
			all := map[string]*player{"plain": plain, "TLS": over, "HLS source, plain": hp, "HLS source, TLS": ht}
			for _, p := range all {
				p.resetGap()
			}
			old := r.cmd.Process.Pid
			before := rssMB(old)
			pid, took := r.upgrade(t)
			time.Sleep(6 * time.Second)
			t.Logf("upgrade call %s; source connections %d, refused %d; HLS segments read twice %v", took.Round(time.Millisecond), src.conns.Load(), src.refused.Load(), fetchedTwice(hsrc))
			t.Logf("memory: %.0f MB before; old %.0f MB + new %.0f MB after", before, rssMB(old), rssMB(pid))
			for name, p := range all {
				_, conns, gap, gone := p.state()
				t.Logf("%-18s longest wait %s, connections %d %s", name, gap.Round(time.Millisecond), conns, gone)
			}
		})
	}
}
