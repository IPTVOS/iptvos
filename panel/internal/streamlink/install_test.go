package streamlink

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func TestReleaseKeyMatchesDeploy(t *testing.T) {
	b, err := os.ReadFile("../../deploy/release-signing.pub")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != ReleaseSigningKey {
		t.Fatal("ReleaseSigningKey differs from deploy/release-signing.pub")
	}
	e := &Engine{}
	s, err := e.script()
	if err != nil || !strings.Contains(s, ReleaseSigningKey) || strings.Contains(s, "@@RELEASE_KEY@@") {
		t.Fatalf("script: %v", err)
	}
}

func TestInstallScriptSyntax(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	f := filepath.Join(t.TempDir(), "lbinstall.sh")
	if err := os.WriteFile(f, []byte(lbInstallScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-n", f).CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v %s", err, out)
	}
}

func TestCleanHost(t *testing.T) {
	for in, want := range map[string]string{"203.0.113.5": "203.0.113.5", " LB1.Example.com ": "lb1.example.com", "[2001:db8::1]": "2001:db8::1"} {
		if got, ok := cleanHost(in); !ok || got != want {
			t.Errorf("cleanHost(%q) = %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "a b", "x;rm -rf /", "$(id)", "a'b", "-oProxyCommand=x", "host/path", "fe80::1%eth0"} {
		if got, ok := cleanHost(in); ok {
			t.Errorf("cleanHost(%q) accepted: %q", in, got)
		}
	}
	if q := shellQuote(`a'b; $(id)`); q != `'a'\''b; $(id)'` {
		t.Errorf("shellQuote: %s", q)
	}
}

func TestSSHDial(t *testing.T) {
	ctx := context.Background()
	f := newFakeSSH(t, "right horse", func(string, string) (string, string, int) { return "hi", "", 0 })
	byFP := hostIdentity{fingerprint: f.fingerprint()}
	if _, _, err := sshDial(ctx, "127.0.0.1", f.port(), "wrong", byFP, 5*time.Second); !errors.Is(err, errWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	c, seen, err := sshDial(ctx, "127.0.0.1", f.port(), "right horse", byFP, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := c.run(ctx, "echo hi", nil); err != nil || out != "hi" {
		t.Fatalf("run: %q %v", out, err)
	}
	c.Close()
	if seen != f.line() {
		t.Fatalf("host key seen %q", seen)
	}
	// saved: the same key passes
	if c, _, err := sshDial(ctx, "127.0.0.1", f.port(), "right horse", hostIdentity{pinned: seen}, 5*time.Second); err != nil {
		t.Fatal(err)
	} else {
		c.Close()
	}
	// a closed port
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close()
	var port int
	fmt.Sscan(p, &port)
	if _, _, err := sshDial(ctx, "127.0.0.1", port, "x", byFP, 2*time.Second); !errors.Is(err, errUnreachable) {
		t.Fatalf("closed port: %v", err)
	}
	code, _ := classify(ctx, &remoteError{code: 10, out: "Debian 12"})
	if code != "unsupported_os" {
		t.Fatal(code)
	}
}

// TestInstallAPIProtected: every new route goes through protect.
func TestInstallAPIProtected(t *testing.T) {
	mux := http.NewServeMux()
	deny := func(http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }
	}
	(&Engine{}).Register(mux, deny, deny, nil)
	for _, r := range [][2]string{{"POST", "/api/admin/engine/install"}, {"POST", "/api/admin/engine/servers/3/install"},
		{"GET", "/api/admin/engine/install/abc"}, {"DELETE", "/api/admin/engine/install/abc"}, {"PUT", "/api/admin/engine/servers/3/name"},
		{"DELETE", "/api/admin/engine/servers/3/ssh-key"}} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(r[0], r[1], strings.NewReader(`{"password":"x"}`)))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d", r[0], r[1], w.Code)
		}
	}
}

// logBuf is a log handler's output, safe for the engine's goroutines.
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *logBuf) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// fakeLB answers lbinstall.sh's phases like a fresh Ubuntu server; download
// fetches the release from Main as lbinstall.sh does (the link CA and the
// download token the panel uploaded); enroll enrolls for real and starts an
// agent in LB mode in process.
func fakeLB(r *rig, enrolled *bool) func(cmd, stdin string) (string, string, int) {
	var once sync.Once
	var ca, header string
	return func(cmd, stdin string) (string, string, int) {
		ph, args := phase(cmd)
		switch ph {
		case "":
			switch { // the uploads
			case strings.Contains(cmd, "main-ca.pem"):
				ca = stdin
			case strings.Contains(cmd, "main.header"):
				header = stdin
			}
			return "", "", 0
		case "check":
			return "amd64 ubuntu 24.04 lb-fra-1\n", "", 0
		case "download":
			if err := fetchFromMain(args[0], args[1], ca, header); err != nil {
				return "", err.Error(), 20
			}
			return args[1] + "\n", "", 0
		case "install":
			if *enrolled {
				return "current enrolled=1\n", "", 0
			}
			return "installed enrolled=0\n", "", 0
		case "enroll":
			state := r.t.TempDir()
			id, err := uplink.Enroll(r.ctx, args[0], args[1], state)
			if err != nil {
				return "", "enroll: " + err.Error(), 30
			}
			*enrolled = true
			once.Do(func() {
				l := &testLB{r: r, id: id.LB, state: state}
				l.start(listen(r.t, "127.0.0.1:0"), listen(r.t, "127.0.0.1:0"), listen(r.t, "127.0.0.1:0"))
			})
			return "enrolled\n", "", 0
		case "start":
			return "running\n", "", 0
		}
		return "", "unknown", 2
	}
}

// fetchFromMain downloads the amd64 release of version from Main as
// lbinstall.sh does: Main's certificate checked against the uploaded link CA,
// the uploaded header with the download token.
func fetchFromMain(main, version, ca, header string) error {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(ca)) {
		return errors.New("no link CA uploaded")
	}
	name, value, ok := strings.Cut(strings.TrimSpace(header), ": ")
	if !ok || name != "Authorization" {
		return errors.New("no download token uploaded")
	}
	hc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}}}
	for _, f := range []string{"SHA256SUMS", "SHA256SUMS.sig", "iptvos-panel-" + version + "-linux-amd64.tar.gz"} {
		req, _ := http.NewRequest(http.MethodGet, main+"/lb/v1/release/"+version+"/"+f, nil)
		req.Header.Set(name, value)
		resp, err := hc.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", f, resp.Status)
		}
	}
	return nil
}

func waitJob(t *testing.T, r *rig, id string) InstallJob {
	t.Helper()
	var j InstallJob
	waitUntil(t, "install job "+id, 30*time.Second, func() bool {
		if c := r.call("GET", "/api/admin/engine/install/"+id, nil, &j); c != http.StatusOK {
			t.Fatalf("job: %d", c)
		}
		return j.Status != JobRunning
	})
	return j
}

// noSecret fails when s is anywhere in the logs or the database.
func noSecret(t *testing.T, r *rig, logs *logBuf, s string) {
	t.Helper()
	if strings.Contains(logs.String(), s) {
		t.Fatal("the password is in the log")
	}
	rows, err := r.e.o.Pool.Query(r.ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	for _, tb := range tables {
		var n int
		if err := r.e.o.Pool.QueryRow(r.ctx, fmt.Sprintf(`SELECT count(*) FROM %q t WHERE t::text LIKE '%%' || $1 || '%%'`, tb), s).Scan(&n); err != nil {
			t.Fatalf("%s: %v", tb, err)
		}
		if n > 0 {
			t.Fatalf("the password is in table %s", tb)
		}
	}
}

func TestInstallLBOverSSH(t *testing.T) {
	logs := &logBuf{}
	r := newRig(t, func(o *Options) {
		o.Log = slog.New(slog.NewTextHandler(io.MultiWriter(logs), &slog.HandlerOptions{Level: slog.LevelDebug}))
		o.Version = "1.2.3"
	})
	if _, err := r.e.o.Pool.Exec(r.ctx, `DELETE FROM engine_servers`); err != nil {
		t.Fatal(err)
	}
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-x"
	enrolled := false
	f := newFakeSSH(t, pw, fakeLB(r, &enrolled))

	// wrong password: plain words, no row left behind, nothing run; with a
	// play domain the new server's address is https (without one: http, below)
	if err := r.e.d.setSetting(r.ctx, settingPlayDomains, "play.example.com"); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Job    InstallJob `json:"job"`
		Server Server     `json:"server"`
	}
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw + "nope", "host_fingerprint": f.fingerprint()}, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	if j := waitJob(t, r, out.Job.ID); j.Status != JobFailed || j.Error != "wrong_password" || j.Steps[0].Status != "failed" {
		t.Fatalf("wrong password: %+v", j)
	}
	if out.Server.PlayURL != "https://127.0.0.1" {
		t.Fatalf("play address with a play domain: %q", out.Server.PlayURL)
	}
	if err := r.e.d.setSetting(r.ctx, settingPlayDomains, ""); err != nil {
		t.Fatal(err)
	}
	if len(f.commands()) != 0 {
		t.Fatal("commands ran without a login")
	}
	if _, err := r.e.d.server(r.ctx, out.Server.ID); !errors.Is(err, errNotFound) {
		t.Fatalf("a failed new server stays in the list: %v", err)
	}

	// the happy path up to the agent connecting
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw, "host_fingerprint": f.fingerprint()}, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	// one job per host
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw, "host_fingerprint": f.fingerprint()}, nil); c != http.StatusConflict {
		t.Fatalf("second add of the same host: %d", c)
	}
	j := waitJob(t, r, out.Job.ID)
	if j.Status != JobDone {
		t.Fatalf("install: %+v", j)
	}
	for _, s := range j.Steps {
		if s.Status != "done" {
			t.Fatalf("step %s: %s", s.Key, s.Status)
		}
	}
	if j.HostKey != f.fingerprint() {
		t.Fatalf("host key fingerprint: %q", j.HostKey)
	}
	s, err := r.e.d.server(r.ctx, out.Server.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "lb-fra-1" || s.Role != RoleLB || s.CertFP == "" || s.SSHHostKey == "" || s.PlayURL != "http://127.0.0.1" { // no play domain: plain HTTP
		t.Fatalf("server: %+v", s)
	}
	if !r.servers()[s.ID].Connected {
		t.Fatal("not connected")
	}
	var sawDownload bool
	var phases []string
	for _, c := range f.commands() {
		if ph, args := phase(c); ph == "install" {
			phases = append(phases, ph+" "+strings.Join(args, " "))
		}
		if strings.Contains(c, pw) {
			t.Fatal("the password went into a remote command")
		}
		if strings.Contains(c, "Bearer") {
			t.Fatal("the download token went into a remote command line")
		}
		if ph, args := phase(c); ph == "download" {
			sawDownload = len(args) == 2 && args[1] == "1.2.3" && args[0] == r.e.LinkURL()
		}
	}
	if !sawDownload {
		t.Fatal("no download of the panel's version")
	}
	if strings.Join(phases, ",") != "install " {
		t.Fatalf("the install phase: %v", phases)
	}
	for _, in := range f.stdins {
		if strings.Contains(in, pw) {
			t.Fatal("the password went to the server's stdin")
		}
	}

	// update: the same host key, already enrolled: no new enrollment
	var up struct {
		Job InstallJob `json:"job"`
	}
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/servers/%d/install", s.ID), map[string]any{"password": pw}, &up); c != http.StatusAccepted {
		t.Fatalf("update: %d", c)
	}
	if j := waitJob(t, r, up.Job.ID); j.Status != JobDone || j.Steps[4].Status != "skipped" {
		t.Fatalf("update: %+v", j)
	}

	noSecret(t, r, logs, pw)
}

func TestMainEnrollsItself(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, func(o *Options) { o.DataDir = dir })
	if err := r.e.EnsureMain(r.ctx); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, MainEnrollFile)
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("enroll file: %v %v", err, fi)
	}
	b, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "https://127.0.0.1:") || !strings.HasSuffix(lines[0], "/lb/v1/enroll") {
		t.Fatalf("enroll file: %q", b)
	}
	state := t.TempDir()
	id, err := uplink.Enroll(r.ctx, lines[0], lines[1], state)
	if err != nil {
		t.Fatal(err)
	}
	l := &testLB{r: r, id: id.LB, state: state}
	l.start(listen(t, "127.0.0.1:0"), listen(t, "127.0.0.1:0"), listen(t, "127.0.0.1:0"))
	waitUntil(t, "Main connected", 10*time.Second, func() bool { return r.servers()[id.LB].Connected })
	list, _ := r.e.Servers(r.ctx)
	if list[0].Role != RoleMain || list[0].ID != id.LB || list[0].Name != "Main" {
		t.Fatalf("Main is not first: %+v", list[0])
	}
	// an agent without the proxy listener (Caddy does not forward to it)
	// gets no play address (#69: main_e2e_test.go has the one that does)
	if r.servers()[id.LB].PlayAt != "" {
		t.Fatal("Main's agent without a proxy listener has a play address")
	}
	// enrolled: the file goes, a second start writes none; Main cannot be removed or cancelled
	if err := r.e.EnsureMain(r.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("enroll file left after the enrollment")
	}
	for _, c := range [][2]string{{"DELETE", fmt.Sprintf("/api/admin/engine/servers/%d", id.LB)}, {"POST", fmt.Sprintf("/api/admin/engine/servers/%d/cancel", id.LB)}} {
		if code := r.call(c[0], c[1], nil, nil); code < 400 {
			t.Fatalf("%s Main: %d", c[0], code)
		}
	}
	if code := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/name", id.LB), map[string]string{"name": "Main FRA"}, nil); code != http.StatusNoContent {
		t.Fatalf("rename: %d", code)
	}
	if r.servers()[id.LB].Name != "Main FRA" {
		t.Fatal("not renamed")
	}
}

// TestCommandServerPlayURL: a load balancer added by "run this command"
// (POST /api/admin/engine/servers with its host) gets the play address the
// SSH install gives: http without a play domain, https with one; a play
// address sent along is kept.
func TestCommandServerPlayURL(t *testing.T) {
	r := newRig(t)
	add := func(body map[string]any) string {
		t.Helper()
		var out struct {
			Server Server `json:"server"`
		}
		if c := r.call("POST", "/api/admin/engine/servers", body, &out); c != http.StatusCreated {
			t.Fatalf("add %v: %d", body, c)
		}
		return out.Server.PlayURL
	}
	if u := add(map[string]any{"name": "cmd-1", "host": "198.51.100.20"}); u != "http://198.51.100.20" {
		t.Fatalf("no play domain: %q", u)
	}
	if u := add(map[string]any{"name": "cmd-2", "host": "[2001:db8::5]"}); u != "http://[2001:db8::5]" {
		t.Fatalf("IPv6: %q", u)
	}
	if u := add(map[string]any{"name": "cmd-3", "host": "198.51.100.22", "play_url": "https://play.example.com"}); u != "https://play.example.com" {
		t.Fatalf("a given play address: %q", u)
	}
	if err := r.e.d.setSetting(r.ctx, settingPlayDomains, "play.example.com"); err != nil {
		t.Fatal(err)
	}
	if u := add(map[string]any{"name": "cmd-4", "host": "198.51.100.21"}); u != "https://198.51.100.21" {
		t.Fatalf("with a play domain: %q", u)
	}
	if c := r.call("POST", "/api/admin/engine/servers", map[string]any{"name": "cmd-5", "host": "198.51.100.23/x"}, nil); c != http.StatusBadRequest {
		t.Fatalf("a host with a path: %d", c)
	}
}
