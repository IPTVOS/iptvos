package chaos

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
)

// release is a build of the programs with a version of its own, laid out like
// a release's folder.
func release(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	for _, p := range []string{"iptv-agent", "iptv-worker"} {
		cmd := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", filepath.Join(dir, "bin", p), "github.com/IPTVOS/iptvos/cmd/"+p)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", p, err, out)
		}
	}
	return dir
}

// The update steps of the host command (Main) and of the load balancers'
// script, as they are, with the rig's paths.
var updateSteps = map[string]string{
	"main": `
IPTVOS_LIB_ONLY=1 . "$REPO/panel/deploy/panel/iptvos"
for f in put_bin same_file exe_of runs_other install_agent_bins workers_follow keep_old agent_bins_sync; do
  eval "$(sed -n "/^$f() {/,/^}/p; /^$f() {.*}\$/p" "$REPO/panel/deploy/panel/iptvos" | awk '!seen[$0]++ || !/\(\) \{/')"
done
BIN="$DIR" CUR="$REL" AGENT_CONF="$CFG" WORKERS_NEW="$DIR/workers.new"
agent_bins_sync`,
	"load balancer": `
eval "$(sed '/^case "${1:-}" in$/,$d' "$REPO/panel/internal/streamlink/lbinstall.sh")"
BIN="$DIR" CONF="$CFG" WORK="$DIR/work"
mkdir -p "$WORK/new"; cp "$REL"/bin/* "$WORK/new/"
update_programs 0`,
}

func (l *lbRig) status(t *testing.T) (st agent.StatusView) {
	t.Helper()
	out, err := exec.Command(l.exe, "status", "-config", l.cfg, "-json").Output()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if err := json.Unmarshal(out, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

var servesRe = regexp.MustCompile(`the new agent serves[^\n]*"?pid"?[:=](\d+)`)

// install runs the update steps which to the release in dir and returns the
// pid of the agent that serves then.
func (l *lbRig) install(t *testing.T, which, rel string, main int) int {
	t.Helper()
	repo, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `runuser() { shift 3; "$@"; }
systemctl() { case "$*" in *MainPID*) echo "$MAIN" ;; esac; }
`+updateSteps[which])
	cmd.Env = append(os.Environ(), "REPO="+repo, "DIR="+filepath.Dir(l.exe), "REL="+rel, "CFG="+l.cfg, "MAIN="+strconv.Itoa(main))
	out, err := cmd.CombinedOutput()
	t.Logf("%s: %s", which, strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	done := servesRe.FindAllStringSubmatch(l.log.String(), -1) // (the load balancers' script says nothing)
	if len(done) == 0 {
		t.Fatal("no handover")
	}
	pid, _ := strconv.Atoi(done[len(done)-1][1])
	l.adopt(pid)
	return pid
}

// TestChaosRelease: an update to another release, with the steps the servers
// run: both programs are new, and it is one handover. No viewer notices it, no
// source is read again, the next source is read by the new worker program, and
// the old workers end with what they read. Then back to the release of before.
func TestChaosRelease(t *testing.T) {
	first, second := release(t, "9.0.1"), release(t, "9.0.2")
	for which := range updateSteps {
		t.Run(which, func(t *testing.T) {
			src := newPlainSource(t, false)
			over, ca := newTLSBurst(t, 50)
			m := newFakeMain(t)
			r := newLBRig(t, m, map[string]any{"ca_file": ca}, src.srv.URL+"/ch.ts", over.srv.URL+"/a.ts", over.srv.URL+"/b.ts", over.srv.URL+"/c.ts")
			pid := r.install(t, which, first, r.cmd.Process.Pid)
			handed := func() int { return strings.Count(r.log.String(), "upgrade: handing over") }
			was := handed()
			all := map[string]*player{"plain": r.watchTS(t, false, 1, 101), "TLS": r.watchTS(t, true, 2, 101),
				"worker, plain": r.watchTS(t, false, 3, 102), "worker, TLS": r.watchTS(t, true, 4, 102)}
			workers := func() (now, before []int) {
				for _, w := range r.status(t).Workers {
					if w.Outdated {
						before = append(before, w.PID)
					} else {
						now = append(now, w.PID)
					}
				}
				return now, before
			}
			old, outdated := workers()
			if len(old) != 1 || len(outdated) != 0 {
				t.Fatalf("workers %v, of before %v", old, outdated)
			}
			conns := over.conns.Load()
			for _, p := range all {
				p.resetGap()
			}
			pid2 := r.install(t, which, second, pid)
			for name, p := range all {
				p.plays(t, name)
				_, n, gap, gone := p.state()
				t.Logf("%-14s longest wait %s", name, gap.Round(time.Millisecond))
				if n != 1 || gone != "" || gap > maxSwitchGap {
					t.Errorf("%s: %d connections, longest wait %s %s", name, n, gap, gone)
				}
			}
			if n := handed() - was; n != 1 || strings.Contains(r.log.String(), "draining") {
				t.Errorf("%d handovers; %s", n, r.log)
			}
			if got := r.status(t); got.Link.Version != "9.0.2" || got.Previous == nil || got.Previous.PID != pid {
				t.Errorf("status: %+v, before %+v", got.Link, got.Previous)
			}
			if c, n := src.conns.Load(), src.refused.Load(); c != 1 || n != 0 || over.conns.Load() != conns {
				t.Errorf("connections to the sources: %d (%d refused), and %d over TLS after %d", c, n, over.conns.Load(), conns)
			}
			if now, before := workers(); len(now) != 0 || len(before) != 1 || before[0] != old[0] {
				t.Errorf("workers %v, of before %v", now, before)
			}
			fresh := r.watchTS(t, true, 5, 103)
			if now, before := workers(); len(now) != 1 || len(before) != 1 {
				t.Errorf("with another channel: workers %v, of before %v", now, before)
			}
			all["worker, plain"].leave()
			all["worker, TLS"].leave()
			eventually(t, "the old worker to end", 60*time.Second, func() bool { _, before := workers(); return len(before) == 0 && !alive(old[0]) })
			fresh.plays(t, "the viewer on the new worker")

			r.install(t, which, first, pid2) // and back
			all["plain"].plays(t, "the plain viewer after the way back")
			if _, n, _, gone := all["plain"].state(); n != 1 || gone != "" {
				t.Errorf("the plain viewer needed %d connections %s", n, gone)
			}
			if got := r.status(t); got.Link.Version != "9.0.1" {
				t.Errorf("version %s", got.Link.Version)
			}
		})
	}
}

// TestChaosReleaseOld: the same steps from an older release's programs
// (IPTVOS_OLD_AGENT, see TestChaosSwitchOldVersion) to these, and back. To
// these it is one handover: a viewer over plain HTTP stays, one over HTTPS
// reconnects once. Back to the old release its agent is drained.
func TestChaosReleaseOld(t *testing.T) {
	prev := os.Getenv("IPTVOS_OLD_AGENT")
	if prev == "" {
		t.Skip("IPTVOS_OLD_AGENT is not set")
	}
	old, next := t.TempDir(), release(t, "9.0.2")
	if err := os.Mkdir(filepath.Join(old, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"iptv-agent", "iptv-worker"} {
		copyFile(t, filepath.Join(filepath.Dir(prev), p), filepath.Join(old, "bin", p))
	}
	for which := range updateSteps {
		t.Run(which, func(t *testing.T) {
			src := newPlainSource(t, false)
			over, ca := newTLSBurst(t, 50)
			m := newFakeMain(t)
			r := newLBRig(t, m, map[string]any{"ca_file": ca}, src.srv.URL+"/ch.ts", over.srv.URL+"/a.ts")
			drains := func() int { return strings.Count(r.log.String(), "draining") }
			pid := r.install(t, which, old, r.cmd.Process.Pid)
			if drains() == 0 {
				t.Error("the old agent was not drained for its workers")
			}
			was := drains()
			plain, tls := r.watchTS(t, false, 1, 102), r.watchTS(t, true, 2, 101)
			pid = r.install(t, which, next, pid)
			plain.plays(t, "the plain viewer")
			tls.plays(t, "the viewer over TLS")
			if _, n, gap, gone := plain.state(); n != 1 || gone != "" {
				t.Errorf("the plain viewer: %d connections, longest wait %s %s", n, gap, gone)
			}
			if _, n, gap, gone := tls.state(); n != 2 || gone != "" {
				t.Errorf("the viewer over TLS: %d connections, longest wait %s %s", n, gap, gone)
			}
			if drains() != was {
				t.Error("the new agent was drained")
			}
			if c, n := src.conns.Load(), src.refused.Load(); n != 0 {
				t.Errorf("connections to the source: %d (%d refused)", c, n)
			}
			plain.leave()
			tls.leave()
			r.install(t, which, old, pid)
			if drains() == was {
				t.Error("back: the old agent was not drained for its workers")
			}
			r.watchTS(t, true, 3, 102).plays(t, "a viewer on the old release")
		})
	}
}
