package chaos

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The agent as a service, with the units the servers get. These tests need a
// machine of their own with systemd as its first process, and root
// (IPTVOS_SYSTEMD=1); TMPDIR has to be a directory every user can enter, not
// below /tmp.

func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	b, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Logf("%s %v: %v %s", name, args, err, b)
	}
	return strings.TrimSpace(string(b))
}

func unitProp(t *testing.T, p string) string {
	t.Helper()
	return sh(t, "systemctl", "show", "-p", p, "--value", "iptvos-agent")
}

var unitRe = regexp.MustCompile(`(?s)iptvos-agent\.service <<EOF\n(.*?)\nEOF|unit\.new" <<EOF\n(.*?)\nEOF`)

// asService stops the rig's agent and starts it as a service with the unit
// that script writes.
func (l *lbRig) asService(t *testing.T, script string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../..", script))
	if err != nil {
		t.Fatal(err)
	}
	m := unitRe.FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("%s writes no unit", script)
	}
	dir := filepath.Dir(l.exe)
	unit := strings.NewReplacer("$BIN/iptv-agent", l.exe, "$CONF", l.cfg, "$AGENT_CONF", l.cfg, "$rw", "/srv", "$AGENT_RW", "/srv",
		"$HARDEN", "NoNewPrivileges=yes\nProtectSystem=strict\nProtectHome=yes\nPrivateTmp=yes", `\$`, "$",
		"[Install]", "StandardError=append:"+l.log.f.Name()+"\n\n[Install]").Replace(m[1] + m[2] + "\n")
	_ = l.cmd.Process.Signal(syscall.SIGTERM)
	<-l.done
	sh(t, "chown", "-R", "iptvos:iptvos", "/srv", l.rt, dir)
	if err := os.WriteFile("/etc/systemd/system/iptvos-agent.service", []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	sh(t, "systemctl", "daemon-reload")
	sh(t, "systemctl", "start", "iptvos-agent")
	t.Cleanup(func() { sh(t, "systemctl", "stop", "iptvos-agent") })
	pid, _ := strconv.Atoi(unitProp(t, "MainPID"))
	if pid == 0 {
		t.Fatalf("not started: %s\n%s", sh(t, "systemctl", "status", "iptvos-agent"), l.log)
	}
	l.adopt(pid)
	l.waitUp(10 * time.Second)
}

// TestChaosService: the service follows its agent over updates, and a stop or
// a restart ends the one after an update like the one it started itself: what
// it serves ends, its files are gone, and systemctl waits for that.
func TestChaosService(t *testing.T) {
	if os.Getenv("IPTVOS_SYSTEMD") == "" {
		t.Skip("IPTVOS_SYSTEMD is not set")
	}
	for _, script := range []string{"panel/deploy/panel/iptvos", "panel/internal/streamlink/lbinstall.sh"} {
		for updates := range 3 {
			for _, how := range []string{"stop", "restart"} {
				t.Run(filepath.Base(script)+" "+how+" after "+strconv.Itoa(updates), func(t *testing.T) {
					src := newPlainSource(t, false)
					r := newLBRig(t, newFakeMain(t), nil, src.srv.URL+"/ch.ts")
					r.asService(t, script)
					pid, _ := strconv.Atoi(unitProp(t, "MainPID"))
					plain, tls := r.watchTS(t, false, 1, 101), r.watchTS(t, true, 2, 101)
					r.zapHLS(t, false, 3, 101)
					for range updates {
						pid, _ = r.upgrade(t)
						plain.plays(t, "the plain viewer")
						tls.plays(t, "the viewer over TLS")
					}
					if got := unitProp(t, "MainPID"); got != strconv.Itoa(pid) || unitProp(t, "NRestarts") != "0" {
						t.Errorf("the service has process %s and %s restarts, not %d", got, unitProp(t, "NRestarts"), pid)
					}
					files := func() []string {
						l, _ := filepath.Glob(filepath.Join(r.hlsDir, "*.p"+strconv.Itoa(pid)+".*"))
						return l
					}
					if len(files()) == 0 {
						t.Fatal("no HLS files to begin with")
					}
					was := strings.Count(r.log.String(), `"msg":"stopping"`)
					began := time.Now()
					sh(t, "systemctl", how, "iptvos-agent")
					t.Logf("systemctl %s took %s", how, time.Since(began).Round(time.Millisecond))
					if alive(pid) || strings.Count(r.log.String(), `"msg":"stopping"`) != was+1 || len(files()) > 0 || unitProp(t, "Result") != "success" {
						t.Errorf("process %d runs: %v; result %s; files left: %v\n%s", pid, alive(pid), unitProp(t, "Result"), files(), r.log)
					}
					if how == "restart" {
						r.watchTS(t, true, 9, 101).plays(t, "a viewer after the restart")
					}
				})
			}
		}
	}
}
