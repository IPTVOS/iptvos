package streamlink

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// movedLB is a load balancer over the fake SSH server whose saved panel
// address (bundle.json's main_url, which lbinstall.sh install reports) the
// test sets: "" is a server that reports none.
type movedLB struct {
	mu      sync.Mutex
	r       *rig
	main    string   // what the server's identity names as the panel
	enrolls []string // the enrollment URLs the panel sent
	lb      *testLB
	hold    chan struct{} // closed: the check phase goes on
}

func (m *movedLB) run(cmd, _ string) (string, string, int) {
	ph, args := phase(cmd)
	if ph == "check" && m.hold != nil {
		<-m.hold
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch ph {
	case "":
		return "", "", 0 // the upload
	case "check":
		return "amd64 ubuntu 26.04 lb-moved\n", "", 0
	case "download":
		return "1.2.3\n", "", 0
	case "install":
		switch {
		case m.lb == nil:
			return "installed enrolled=0\n", "", 0
		case m.main == "":
			return "current enrolled=1\n", "", 0
		}
		return "current enrolled=1 main=" + m.main + "\n", "", 0
	case "enroll":
		state := m.r.t.TempDir()
		id, err := uplink.Enroll(m.r.ctx, args[0], args[1], state)
		if err != nil {
			return "", "enroll: " + err.Error(), 30
		}
		m.enrolls = append(m.enrolls, args[0])
		if m.lb != nil {
			m.lb.kill() // the agent restarts with its new identity
		}
		m.lb = &testLB{r: m.r, id: id.LB, state: state}
		m.lb.start(listen(m.r.t, "127.0.0.1:0"), listen(m.r.t, "127.0.0.1:0"), listen(m.r.t, "127.0.0.1:0"))
		m.main = strings.TrimSuffix(args[0], "/lb/v1/enroll")
		return "enrolled\n", "", 0
	case "start":
		return "running\n", "", 0
	}
	return "", "unknown", 2
}

func (m *movedLB) set(main string) {
	m.mu.Lock()
	m.main = main
	m.mu.Unlock()
}

func (m *movedLB) sent() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.enrolls...)
}

// TestUpdateAgentEnrollsAnewAfterMainMoved: a load balancer that was enrolled
// to another address of this panel (the panel's address changed: `iptvos
// engine on <other address>`, a domain) is enrolled anew by "Update agent" –
// the host command and the README send the operator there. Before, the
// enrollment was skipped for every enrolled server, its agent kept dialing
// the old address and the job ended "not connected". The host key is checked
// as in every update, and a server at the panel's address of now is left
// with its identity.
func TestUpdateAgentEnrollsAnewAfterMainMoved(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Version = "1.2.3" })
	if _, err := r.e.o.Pool.Exec(r.ctx, `DELETE FROM engine_servers`); err != nil {
		t.Fatal(err)
	}
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-m"
	m := &movedLB{r: r}
	f := newFakeSSH(t, pw, m.run)
	var out struct {
		Job    InstallJob `json:"job"`
		Server Server     `json:"server"`
	}
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw, "host_fingerprint": f.fingerprint()}, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	if j := waitJob(t, r, out.Job.ID); j.Status != JobDone {
		t.Fatalf("add: %+v", j)
	}
	want := r.e.LinkURL() + "/lb/v1/enroll"
	if s := m.sent(); len(s) != 1 || s[0] != want {
		t.Fatalf("enrolled: %v", s)
	}
	first, err := r.e.d.server(r.ctx, out.Server.ID)
	if err != nil || first.CertFP == "" {
		t.Fatalf("server: %+v %v", first, err)
	}
	update := func() InstallJob {
		t.Helper()
		var up struct {
			Job InstallJob `json:"job"`
		}
		if c := r.call("POST", fmt.Sprintf("/api/admin/engine/servers/%d/install", first.ID), map[string]any{"password": pw}, &up); c != http.StatusAccepted {
			t.Fatalf("update: %d", c)
		}
		return waitJob(t, r, up.Job.ID)
	}
	step := func(j InstallJob) string {
		for _, s := range j.Steps {
			if s.Key == "enroll" {
				return s.Status
			}
		}
		return ""
	}

	// enrolled to the address of now: nothing new
	if j := update(); j.Status != JobDone || step(j) != "skipped" || len(m.sent()) != 1 {
		t.Fatalf("same address: %+v, enrolled %d times", j, len(m.sent()))
	}
	// a server that reports no address (an identity it cannot read): as before
	m.set("")
	if j := update(); j.Status != JobDone || step(j) != "skipped" || len(m.sent()) != 1 {
		t.Fatalf("no address reported: %+v", j)
	}

	// enrolled to the panel's old address (TEST-NET-2): enrolled anew, to the address of now
	m.set("https://198.51.100.7:8444")
	j := update()
	if j.Status != JobDone || step(j) != "done" {
		t.Fatalf("after the panel moved: %+v", j)
	}
	if s := m.sent(); len(s) != 2 || s[1] != want {
		t.Fatalf("after the panel moved, enrolled: %v (want a second one to %s)", s, want)
	}
	second, err := r.e.d.server(r.ctx, first.ID)
	if err != nil || second.CertFP == "" || second.CertFP == first.CertFP {
		t.Fatalf("no new certificate on record: %q then %q (%v)", first.CertFP, second.CertFP, err)
	}
	if second.SSHHostKey != first.SSHHostKey {
		t.Fatal("the saved host key changed")
	}
	if !r.servers()[first.ID].Connected {
		t.Fatal("not connected after the new enrollment")
	}
	// and settled: the next update skips it again
	if j := update(); j.Status != JobDone || step(j) != "skipped" || len(m.sent()) != 2 {
		t.Fatalf("after the new enrollment: %+v", j)
	}

	// what the server says is its address is only compared: a made-up value
	// leads to a new enrollment at the panel's address, nowhere else
	m.set("https://203.0.113.9:1;x")
	if j := update(); j.Status != JobDone || step(j) != "done" {
		t.Fatalf("a made-up address: %+v", j)
	}
	for _, u := range m.sent() {
		if u != want {
			t.Fatalf("an enrollment went to %s", u)
		}
	}

	// a wrong password after the move: nothing sent, nothing enrolled
	m.set("https://198.51.100.7:8444")
	var up struct {
		Job InstallJob `json:"job"`
	}
	n := len(m.sent())
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/servers/%d/install", first.ID), map[string]any{"password": pw + "x"}, &up); c != http.StatusAccepted {
		t.Fatalf("update: %d", c)
	}
	if j := waitJob(t, r, up.Job.ID); j.Status != JobFailed || j.Error != "wrong_password" || len(m.sent()) != n {
		t.Fatalf("wrong password: %+v", j)
	}
}

// TestInstallLock: while a load balancer install runs the panel holds
// engine-installs.lock in its data dir shared, so the host command (`iptvos
// check --wait`, which may restart the panel to enroll Main anew) cannot take
// it and leaves the panel alone – a restart forgets the job and leaves a
// half-added server. While the host command holds it (it restarts the panel
// now) a new install is refused before its server row is written, so no
// install starts between the host command's check and its restart. The lock
// goes with the last job.
func TestInstallLock(t *testing.T) {
	var dir string
	r := newRig(t, func(o *Options) {
		o.Version = "1.2.3"
		dir = o.DataDir
	})
	lockPath := filepath.Join(dir, InstallLockFile)
	// tryExclusive is the host command's flock -n -x: true when it got the lock
	// (and let it go again)
	tryExclusive := func() bool {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return false
			}
			t.Fatal(err)
		}
		return true
	}
	if _, err := r.e.o.Pool.Exec(r.ctx, `DELETE FROM engine_servers`); err != nil {
		t.Fatal(err)
	}
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-b"
	m := &movedLB{r: r, hold: make(chan struct{})}
	f := newFakeSSH(t, pw, m.run)
	add := func(out any) int {
		return r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw, "host_fingerprint": f.fingerprint()}, out)
	}
	countServers := func() int {
		var n int
		if err := r.e.o.Pool.QueryRow(r.ctx, `SELECT count(*) FROM engine_servers`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// the host command holds the lock (it restarts the panel now): refused,
	// nothing written, nothing dialed
	host, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(host.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	var refused struct {
		Error string `json:"error"`
	}
	if c := add(&refused); c != http.StatusServiceUnavailable {
		t.Fatalf("add while the host command holds the lock: %d %+v", c, refused)
	}
	if n := countServers(); n != 0 || len(f.commands()) != 0 {
		t.Fatalf("a refused add left %d servers and %d commands", n, len(f.commands()))
	}
	_ = host.Close()

	var out struct {
		Job InstallJob `json:"job"`
	}
	if c := add(&out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	// the job is at its check step, held there
	waitUntil(t, "the install reaches the server", 10*time.Second, func() bool {
		for _, c := range f.commands() {
			if ph, _ := phase(c); ph == "check" {
				return true
			}
		}
		return false
	})
	if tryExclusive() {
		t.Fatal("the host command gets the lock while an install runs")
	}
	if st, err := os.Lstat(lockPath); err != nil || !st.Mode().IsRegular() || st.Size() != 0 {
		t.Fatalf("the lock file: %v %v", st, err)
	}
	close(m.hold)
	if j := waitJob(t, r, out.Job.ID); j.Status != JobDone {
		t.Fatalf("add: %+v", j)
	}
	waitUntil(t, "the lock goes with the last job", 5*time.Second, tryExclusive)
}
