package streamlink

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// The host identity of a load balancer through the two admin routes
// (IPTVOS_TEST_DATABASE_URL: a throwaway database). The "server" is the
// in-process SSH server on 127.0.0.1 with keys and a password made here; no
// real server, no network. What is proven is the panel's behaviour against
// that stand-in, not the identity of any real machine.

// raw runs an admin API request and returns the status and the body as it is.
func (r *rig) raw(method, path string, in any) (int, string) {
	r.t.Helper()
	var body io.Reader
	switch v := in.(type) {
	case nil:
	case string:
		body = strings.NewReader(v)
	default:
		b, _ := json.Marshal(v)
		body = bytes.NewReader(b)
	}
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, httptest.NewRequest(method, path, body))
	return w.Code, w.Body.String()
}

// errCode is the code of an API error body.
func errCode(body string) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &e)
	return e.Error.Code
}

// serverRecord is what the operator set on a server and its identity: everything
// in its row that a refused login must leave alone (not what its agent reports).
func serverRecord(t *testing.T, r *rig, id uint32) string {
	t.Helper()
	var s string
	err := r.e.o.Pool.QueryRow(r.ctx, `SELECT jsonb_build_object('name', name, 'play_url', play_url, 'relay_addr', relay_addr,
		'capacity', capacity, 'status', status, 'cert_fp', cert_fp, 'hmac', hmac_key_enc, 'role', role, 'ssh_host', ssh_host,
		'ssh_port', ssh_port, 'ssh_host_key', ssh_host_key, 'max_mbps', max_mbps,
		'nic_mbps', nic_mbps, 'drain', drain, 'position', position)::text FROM engine_servers WHERE id = $1`, int32(id)).Scan(&s)
	if err != nil {
		t.Fatalf("record of server %d: %v", id, err)
	}
	return s
}

func serverRows(t *testing.T, r *rig) int {
	t.Helper()
	var n int
	if err := r.e.o.Pool.QueryRow(r.ctx, `SELECT count(*) FROM engine_servers`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// keyNowhere fails when a host key (its fingerprint or its base64) is in the
// log or in a text the API gave out.
func keyNowhere(t *testing.T, what string, k ssh.PublicKey, texts ...string) {
	t.Helper()
	for _, needle := range []string{ssh.FingerprintSHA256(k), strings.Fields(keyLine(k))[1]} {
		for _, text := range texts {
			if strings.Contains(text, needle) {
				t.Fatalf("%s: the key the server showed is given out: %s", what, needle)
			}
		}
	}
}

func hostIdentityRig(t *testing.T) (*rig, *logBuf) {
	logs := &logBuf{}
	r := newRig(t, func(o *Options) {
		o.Log = slog.New(slog.NewTextHandler(io.MultiWriter(logs), &slog.HandlerOptions{Level: slog.LevelDebug}))
		o.Version = "1.2.3"
	})
	if _, err := r.e.o.Pool.Exec(r.ctx, `DELETE FROM engine_servers`); err != nil {
		t.Fatal(err)
	}
	return r, logs
}

type addOut struct {
	Job    InstallJob `json:"job"`
	Server Server     `json:"server"`
}

// TestHostIdentityAdd: POST /api/admin/engine/install with a fingerprint. An
// incomplete one creates and dials nothing; a wrong one gives the server no
// login request and leaves no row; the right one installs and saves the key;
// and a retry cannot smuggle the first answer in. (Without a fingerprint:
// TestHostIdentityFirstUseE2E.)
func TestHostIdentityAdd(t *testing.T) {
	r, logs := hostIdentityRig(t)
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-x"
	enrolled := false
	f := newFakeSSH(t, pw, fakeLB(r, &enrolled))
	const path = "/api/admin/engine/install"
	body := func(fp any) map[string]any {
		m := map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw}
		if fp != nil {
			m["host_fingerprint"] = fp
		}
		return m
	}
	fp := f.fingerprint()

	// not a complete canonical fingerprint: refused at once
	const invalid = "error.engine_host_fingerprint_invalid"
	for _, c := range []struct {
		what string
		fp   any
		code string
	}{
		{"blank", "   ", invalid},
		{"cut short", fp[:len(fp)-3], invalid},
		{"digest only", strings.TrimPrefix(fp, "SHA256:"), invalid},
		{"lower-case prefix", "sha256:" + fp[7:], invalid},
		{"MD5", "MD5:1b:5c:7e:6e:1c:9a:58:0a:3f:7e:92:11:2f:0e:5d:aa", invalid},
		{"padded", fp + "=", invalid},
		{"trailing space", fp + " ", invalid},
		{"the whole ssh-keygen line", "256 " + fp + " root@lb (ED25519)", invalid},
		{"the public key", f.line(), invalid},
		{"a boolean", true, "error.bad_request"},
		{"a list", []string{fp}, "error.bad_request"},
	} {
		code, out := r.raw("POST", path, body(c.fp))
		if code != http.StatusBadRequest || errCode(out) != c.code {
			t.Fatalf("%s: %d %s", c.what, code, out)
		}
		if n := serverRows(t, r); n != 0 {
			t.Fatalf("%s: a refused request left %d rows", c.what, n)
		}
	}
	if got := f.sent(); got != (sent{}) {
		t.Fatalf("a request without a fingerprint reached the server: %+v", got)
	}

	// a wrong fingerprint (complete, of another key): the job fails in the
	// key exchange; no login request, no password, no command, no row
	wrong := ssh.FingerprintSHA256(testHostKey(t).PublicKey())
	var out addOut
	if c := r.call("POST", path, body(wrong), &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	j := waitJob(t, r, out.Job.ID)
	if j.Status != JobFailed || j.Error != "host_key_mismatch" || j.Detail != "ED25519" || j.HostKey != "" || j.Steps[0].Status != "failed" {
		t.Fatalf("wrong fingerprint: %+v", j)
	}
	if got := f.sent(); got != (sent{conns: 1}) {
		t.Fatalf("wrong fingerprint: something was sent: %+v", got)
	}
	if n := serverRows(t, r); n != 0 {
		t.Fatalf("wrong fingerprint: %d rows left", n)
	}
	_, jobText := r.raw("GET", "/api/admin/engine/install/"+out.Job.ID, nil)
	_, listText := r.raw("GET", "/api/admin/engine", nil)
	keyNowhere(t, "wrong fingerprint", f.key(), jobText, listText, logs.String())

	// trying again with what a client could guess is no way in
	for _, again := range []any{"SHA256:", "*"} {
		if c, _ := r.raw("POST", path, body(again)); c != http.StatusBadRequest {
			t.Fatalf("retry with %v: %d", again, c)
		}
	}
	if got := f.sent(); got != (sent{conns: 1}) {
		t.Fatalf("a retry without a fingerprint reached the server: %+v", got)
	}

	// the right fingerprint, a wrong password: the identity matched, so the
	// password is tried; no row stays
	bad := body(fp)
	bad["password"] = pw + "nope"
	if c := r.call("POST", path, bad, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	if j := waitJob(t, r, out.Job.ID); j.Status != JobFailed || j.Error != "wrong_password" || j.HostKey != fp {
		t.Fatalf("wrong password: %+v", j)
	}
	if n := serverRows(t, r); n != 0 {
		t.Fatalf("wrong password: %d rows left", n)
	}
	before := f.sent()
	if before.passwords == 0 || before.cmds != 0 {
		t.Fatalf("wrong password: %+v", before)
	}

	// the right fingerprint and password: installed, the key is the record
	if c := r.call("POST", path, body(fp), &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	if j := waitJob(t, r, out.Job.ID); j.Status != JobDone || j.HostKey != fp {
		t.Fatalf("install: %+v", j)
	}
	if got := f.sent().passwords - before.passwords; got != 1 {
		t.Fatalf("install: the password was sent %d times", got)
	}
	s, err := r.e.d.server(r.ctx, out.Server.ID)
	if err != nil || s.SSHHostKey != f.line() || !s.SSHPinned || s.CertFP == "" {
		t.Fatalf("server: %+v %v", s, err)
	}
	// the list says that a key is saved, never the key
	_, listText = r.raw("GET", "/api/admin/engine", nil)
	if !strings.Contains(listText, `"ssh_pinned":true`) || strings.Contains(listText, strings.Fields(f.line())[1]) {
		t.Fatalf("list: %s", listText)
	}

	// adding the same server again with another fingerprint replaces nothing
	rec := serverRecord(t, r, s.ID)
	if c, body := r.raw("POST", path, body(wrong)); c != http.StatusConflict || errCode(body) != "error.engine_host_taken" {
		t.Fatalf("second add: %d %s", c, body)
	}
	// nor do the routes that edit a server or make an enrollment code take a key
	other := keyLine(testHostKey(t).PublicKey())
	edit := map[string]any{"name": s.Name, "play_url": s.PlayURL, "relay_addr": "", "capacity": 0,
		"ssh_host_key": other, "ssh_pinned": false, "ssh_host": "198.51.100.7", "host_fingerprint": wrong}
	if c, body := r.raw("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", s.ID), edit); c >= 300 {
		t.Fatalf("edit: %d %s", c, body)
	}
	if c, body := r.raw("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/name", s.ID), map[string]any{"name": s.Name, "ssh_host_key": other}); c >= 300 {
		t.Fatalf("rename: %d %s", c, body)
	}
	if now := serverRecord(t, r, s.ID); now != rec {
		t.Fatalf("the record changed:\n%s\n%s", rec, now)
	}
	if c, body := r.raw("POST", "/api/admin/engine/servers", map[string]any{"name": "by command", "play_url": "https://198.51.100.9",
		"relay_addr": "", "capacity": 0, "ssh_host": "198.51.100.9", "ssh_host_key": other}); c != http.StatusCreated {
		t.Fatalf("command server: %d %s", c, body)
	}
	var n int
	if err := r.e.o.Pool.QueryRow(r.ctx, `SELECT count(*) FROM engine_servers WHERE ssh_host_key <> $1 AND (ssh_host_key <> '' OR ssh_host <> '')`, f.line()).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a route other than the install set an SSH identity: %d %v", n, err)
	}
	noSecret(t, r, logs, pw)
}

// TestHostIdentityUpdate: POST /api/admin/engine/servers/{id}/install. The
// saved key decides: the same server passes again and again; no request
// replaces the key; another key on the address gets no login request; a
// server without a saved key needs the fingerprint as a new one does.
func TestHostIdentityUpdate(t *testing.T) {
	r, logs := hostIdentityRig(t)
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-x"
	enrolled := false
	f := newFakeSSH(t, pw, fakeLB(r, &enrolled))
	first := f.key()
	var out addOut
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw,
		"host_fingerprint": f.fingerprint()}, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	if j := waitJob(t, r, out.Job.ID); j.Status != JobDone {
		t.Fatalf("install: %+v", j)
	}
	id := out.Server.ID
	path := fmt.Sprintf("/api/admin/engine/servers/%d/install", id)
	rec := serverRecord(t, r, id)
	update := func(what string, in map[string]any) InstallJob {
		t.Helper()
		var up struct {
			Job InstallJob `json:"job"`
		}
		if c := r.call("POST", path, in, &up); c != http.StatusAccepted {
			t.Fatalf("%s: %d", what, c)
		}
		return waitJob(t, r, up.Job.ID)
	}
	same := func(what string) {
		t.Helper()
		if now := serverRecord(t, r, id); now != rec {
			t.Fatalf("%s: the record changed:\n%s\n%s", what, rec, now)
		}
	}

	// the saved key again: no fingerprint needed; naming the saved key is fine
	for what, in := range map[string]map[string]any{
		"again":                      {"password": pw},
		"again, with its own key's":  {"password": pw, "host_fingerprint": ssh.FingerprintSHA256(first)},
		"again, with an empty field": {"password": pw, "host_fingerprint": ""},
	} {
		before := f.sent()
		if j := update(what, in); j.Status != JobDone || j.HostKey != ssh.FingerprintSHA256(first) {
			t.Fatalf("%s: %+v", what, j)
		}
		if got := f.sent().passwords - before.passwords; got != 1 {
			t.Fatalf("%s: the password was sent %d times", what, got)
		}
		same(what)
	}

	// a request that names another key: refused, nothing dialed, nothing changed
	stranger := testHostKey(t).PublicKey()
	before := f.sent()
	for what, x := range map[string]struct {
		fp   string
		code int
		key  string
	}{
		"another key's fingerprint": {ssh.FingerprintSHA256(stranger), http.StatusConflict, "error.engine_host_key_saved"},
		"half a fingerprint":        {f.fingerprint()[:30], http.StatusBadRequest, "error.engine_host_fingerprint_invalid"},
		"a blank":                   {" ", http.StatusBadRequest, "error.engine_host_fingerprint_invalid"},
		"the saved key itself":      {f.line(), http.StatusBadRequest, "error.engine_host_fingerprint_invalid"},
	} {
		c, body := r.raw("POST", path, map[string]any{"password": pw, "host_fingerprint": x.fp})
		if c != x.code || errCode(body) != x.key {
			t.Fatalf("%s: %d %s", what, c, body)
		}
		same(what)
	}
	// a wrong password: the key matched, so it is tried; the row stays as it was
	if j := update("wrong password", map[string]any{"password": pw + "nope"}); j.Error != "wrong_password" {
		t.Fatalf("wrong password: %+v", j)
	}
	same("wrong password")
	before = f.sent()
	if got := f.sent(); got != before {
		t.Fatalf("a refused request reached the server: %+v after %+v", got, before)
	}

	// the address answers with another key (a reinstall, or someone else):
	// no login request, no password, no command; the record stays
	second := f.newHostKey(t).PublicKey()
	before = f.sent()
	j := update("changed key", map[string]any{"password": pw})
	if j.Status != JobFailed || j.Error != "host_key_changed" || j.Detail != "" || j.HostKey != "" || j.Steps[0].Status != "failed" {
		t.Fatalf("changed key: %+v", j)
	}
	after := f.sent()
	if after.conns != before.conns+1 || after.auths != before.auths || after.credentials() != before.credentials() || after.cmds != before.cmds {
		t.Fatalf("changed key: something was sent: %+v after %+v", after, before)
	}
	same("changed key")
	_, jobText := r.raw("GET", "/api/admin/engine/install/"+j.ID, nil)
	_, pageText := r.raw("GET", fmt.Sprintf("/api/admin/engine/servers/%d", id), nil)
	keyNowhere(t, "changed key", second, jobText, pageText, logs.String())

	// the new key's fingerprint in the request does not replace the saved
	// key; the old key's fingerprint does not make the new server pass
	before = f.sent()
	if c, body := r.raw("POST", path, map[string]any{"password": pw, "host_fingerprint": ssh.FingerprintSHA256(second)}); c != http.StatusConflict || errCode(body) != "error.engine_host_key_saved" {
		t.Fatalf("the new key's fingerprint: %d %s", c, body)
	}
	if got := f.sent(); got != before {
		t.Fatalf("the new key's fingerprint reached the server: %+v", got)
	}
	if j := update("the old key's fingerprint", map[string]any{"password": pw, "host_fingerprint": ssh.FingerprintSHA256(first)}); j.Error != "host_key_changed" {
		t.Fatalf("the old key's fingerprint: %+v", j)
	}
	if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() {
		t.Fatalf("the old key's fingerprint: something was sent: %+v", got)
	}
	same("the new key in the request")

	// a server without a saved key (a row from before, here made by hand):
	// the fingerprint is needed as for a new server, and a wrong one leaves
	// the row as it is, still without a key
	if _, err := r.e.o.Pool.Exec(r.ctx, `UPDATE engine_servers SET ssh_host_key = '' WHERE id = $1`, int32(id)); err != nil {
		t.Fatal(err)
	}
	rec = serverRecord(t, r, id)
	before = f.sent()
	for what, c := range map[string]struct {
		in   map[string]any
		code string
	}{
		"half fingerprint": {map[string]any{"password": pw, "host_fingerprint": f.fingerprint()[:30]}, "error.engine_host_fingerprint_invalid"},
		"blank":            {map[string]any{"password": pw, "host_fingerprint": " "}, "error.engine_host_fingerprint_invalid"},
	} {
		code, body := r.raw("POST", path, c.in)
		if code != http.StatusBadRequest || errCode(body) != c.code {
			t.Fatalf("no saved key, %s: %d %s", what, code, body)
		}
		same("no saved key, " + what)
	}
	if got := f.sent(); got != before {
		t.Fatalf("no saved key: a refused request reached the server: %+v", got)
	}
	j = update("no saved key, wrong fingerprint", map[string]any{"password": pw, "host_fingerprint": ssh.FingerprintSHA256(first)})
	if j.Status != JobFailed || j.Error != "host_key_mismatch" || j.HostKey != "" {
		t.Fatalf("no saved key, wrong fingerprint: %+v", j)
	}
	if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() || got.cmds != before.cmds {
		t.Fatalf("no saved key, wrong fingerprint: something was sent: %+v", got)
	}
	same("no saved key, wrong fingerprint")
	_, jobText = r.raw("GET", "/api/admin/engine/install/"+j.ID, nil)
	keyNowhere(t, "no saved key, wrong fingerprint", second, jobText, logs.String())

	// the right one: logged in once, saved, and the tick changes now
	before = f.sent()
	j = update("no saved key, right fingerprint", map[string]any{"password": pw, "host_fingerprint": f.fingerprint()})
	if j.Status != JobDone || j.HostKey != ssh.FingerprintSHA256(second) {
		t.Fatalf("no saved key, right fingerprint: %+v", j)
	}
	if got := f.sent().passwords - before.passwords; got != 1 {
		t.Fatalf("no saved key, right fingerprint: the password was sent %d times", got)
	}
	s, err := r.e.d.server(r.ctx, id)
	if err != nil || s.SSHHostKey != keyLine(second) {
		t.Fatalf("server: %+v %v", s, err)
	}
	noSecret(t, r, logs, pw)
}

// TestHostIdentityStaleRequest: the job checks the server's record as it is
// when it dials, not as the request saw it. A request that passed while the
// server had no key cannot use its fingerprint once a key is saved.
func TestHostIdentityStaleRequest(t *testing.T) {
	r, _ := hostIdentityRig(t)
	const pw = "synthetic-test-password"
	f := newFakeSSH(t, pw, func(string, string) (string, string, int) { return "", "no", 2 })
	saved := keyLine(testHostKey(t).PublicKey())
	s, err := scanServer(r.e.o.Pool.QueryRow(r.ctx, `INSERT INTO engine_servers (name, play_url, role, ssh_host, ssh_port, cert_fp, status)
		VALUES ('lb', 'https://127.0.0.1', 'lb', '127.0.0.1', $1, 'enrolled', 'active') RETURNING `+serverCols, f.port()))
	if err != nil {
		t.Fatal(err)
	}
	stale := s // what a request read before the key was saved
	if _, err := r.e.o.Pool.Exec(r.ctx, `UPDATE engine_servers SET ssh_host_key = $2 WHERE id = $1`, int32(s.ID), saved); err != nil {
		t.Fatal(err)
	}
	rec := serverRecord(t, r, s.ID)
	j, jctx, err := r.e.inst().begin(s.ID, "update", stale.SSHHost, stale.SSHPort)
	if err != nil {
		t.Fatal(err)
	}
	r.e.runInstall(jctx, j, stale, false, pw, f.fingerprint())
	got, _ := r.e.inst().job(j.ID)
	if got.Status != JobFailed || got.Error != "record_changed" || got.HostKey != "" {
		t.Fatalf("stale request: %+v", got)
	}
	if got := f.sent(); got != (sent{}) {
		t.Fatalf("stale request: the server was dialed: %+v", got)
	}
	if now := serverRecord(t, r, s.ID); now != rec {
		t.Fatalf("stale request: the record changed:\n%s\n%s", rec, now)
	}
}

// TestHostIdentityConcurrent: many first installs of one address at once,
// half with the right fingerprint, half with a wrong one. Whoever gets the
// address, a wrong fingerprint never sends a credential, every right one
// sends exactly one, and no row is left behind (the stand-in refuses the
// system check, so no install completes). Then the saving itself: of many
// writers with two keys one key wins and stays.
func TestHostIdentityConcurrent(t *testing.T) {
	r, logs := hostIdentityRig(t)
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-x"
	f := newFakeSSH(t, pw, func(cmd, _ string) (string, string, int) {
		if ph, _ := phase(cmd); ph == "check" {
			time.Sleep(20 * time.Millisecond)
			return "", "Debian 12", 10
		}
		return "", "", 0
	})
	right, wrong := f.fingerprint(), ssh.FingerprintSHA256(testHostKey(t).PublicKey())
	var mu sync.Mutex
	accepted := map[string]string{} // job → the fingerprint it came with
	for round := 0; round < 5; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			fp := right
			if i%2 == 1 {
				fp = wrong
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				code, body := r.raw("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw, "host_fingerprint": fp})
				switch code {
				case http.StatusAccepted:
					var out addOut
					_ = json.Unmarshal([]byte(body), &out)
					mu.Lock()
					accepted[out.Job.ID] = fp
					mu.Unlock()
				case http.StatusConflict: // the address is taken, or its install runs
				default:
					t.Errorf("concurrent add: %d %s", code, body)
				}
			}()
		}
		wg.Wait()
	}
	if len(accepted) == 0 {
		t.Fatal("no install was accepted")
	}
	rights := 0
	for id, fp := range accepted {
		j := waitJob(t, r, id)
		switch {
		case fp == right && j.Error == "unsupported_os" && j.HostKey == right:
			rights++
		case fp == wrong && j.Error == "host_key_mismatch" && j.HostKey == "":
		default:
			t.Fatalf("job with %s: %+v", fp, j)
		}
	}
	waitUntil(t, "the failed installs' rows are gone", 10*time.Second, func() bool { return serverRows(t, r) == 0 })
	got := f.sent()
	if got.conns != len(accepted) || got.passwords != rights || got.kbd != 0 {
		t.Fatalf("%d installs accepted, %d with the right fingerprint: %+v", len(accepted), rights, got)
	}
	keyNowhere(t, "concurrent", testHostKey(t).PublicKey(), logs.String()) // (a key never used: the log holds no key at all)
	if strings.Contains(logs.String(), right) || strings.Contains(logs.String(), wrong) {
		t.Fatal("a fingerprint is in the log")
	}

	// saving: one key wins, the others are refused, nothing is overwritten
	s, err := scanServer(r.e.o.Pool.QueryRow(r.ctx, `INSERT INTO engine_servers (name, play_url, role, ssh_host, ssh_port)
		VALUES ('lb', 'https://198.51.100.20', 'lb', '198.51.100.20', 22) RETURNING `+serverCols))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.e.d.pinHostKey(r.ctx, s.ID, "", false); !errors.Is(err, errNoHostIdentity) {
		t.Fatalf("saving no key: %v", err)
	}
	keys := []string{keyLine(testHostKey(t).PublicKey()), keyLine(testHostKey(t).PublicKey())}
	won := make([]int, len(keys))
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := r.e.d.pinHostKey(r.ctx, s.ID, keys[i%2], i%3 == 0)
			switch {
			case err == nil:
				mu.Lock()
				won[i%2]++
				mu.Unlock()
			case !errors.Is(err, errRecordChanged):
				t.Errorf("saving: %v", err)
			}
		}()
	}
	wg.Wait()
	now, err := r.e.d.server(r.ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	winner := 0
	if now.SSHHostKey == keys[1] {
		winner = 1
	}
	if now.SSHHostKey != keys[winner] || won[winner] != 12 || won[1-winner] != 0 {
		t.Fatalf("saved %q; writers that passed: %v", now.SSHHostKey, won)
	}
	if err := r.e.d.pinHostKey(r.ctx, s.ID, keys[1-winner], false); !errors.Is(err, errRecordChanged) {
		t.Fatalf("a second key over a saved one: %v", err)
	}
	if err := r.e.d.pinHostKey(r.ctx, 4000000, keys[0], false); !errors.Is(err, errRecordChanged) {
		t.Fatalf("a key for no server: %v", err)
	}
	if again, _ := r.e.d.server(r.ctx, s.ID); again.SSHHostKey != keys[winner] {
		t.Fatal("the saved key was replaced")
	}
	noSecret(t, r, logs, pw)
}

// TestHostIdentityInterrupted: an install that is cancelled while it
// connects, and one whose server is removed while it logs in. Neither leaves
// a row or a key, and neither says that the server showed another key.
func TestHostIdentityInterrupted(t *testing.T) {
	r, logs := hostIdentityRig(t)
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-x"

	// a port that takes the connection and never answers: cancelled mid-connect
	ln := listen(t, "127.0.0.1:0")
	t.Cleanup(func() { ln.Close() })
	held := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			held <- c
		}
	}()
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(p)
	var out addOut
	fp := ssh.FingerprintSHA256(testHostKey(t).PublicKey())
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": port, "password": pw, "host_fingerprint": fp}, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	silent := <-held
	t.Cleanup(func() { silent.Close() })
	if c, _ := r.raw("DELETE", "/api/admin/engine/install/"+out.Job.ID, nil); c != http.StatusNoContent {
		t.Fatalf("cancel: %d", c)
	}
	if j := waitJob(t, r, out.Job.ID); j.Status != JobCancelled || j.Error != "cancelled" || j.HostKey != "" {
		t.Fatalf("cancelled: %+v", j)
	}
	waitUntil(t, "the cancelled install's row is gone", 5*time.Second, func() bool { return serverRows(t, r) == 0 })

	// the server is removed while the panel logs in to it: the login goes
	// to the right server, then there is no row to save its key in
	f := newFakeSSH(t, pw, func(string, string) (string, string, int) { return "", "no", 2 })
	f.mu.Lock()
	f.onLogin = func() { _, _ = r.e.o.Pool.Exec(r.ctx, `DELETE FROM engine_servers`) }
	f.mu.Unlock()
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw, "host_fingerprint": f.fingerprint()}, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	j := waitJob(t, r, out.Job.ID)
	if j.Status != JobFailed || j.Error != "record_changed" || j.Steps[0].Status != "failed" {
		t.Fatalf("removed meanwhile: %+v", j)
	}
	if got := f.sent(); got.passwords != 1 || got.cmds != 0 {
		t.Fatalf("removed meanwhile: %+v", got)
	}
	if n := serverRows(t, r); n != 0 {
		t.Fatalf("removed meanwhile: %d rows", n)
	}
	// removed before the job dials: said the same way, and nothing is dialed
	before := f.sent()
	gone := Server{ID: 4000000, Role: RoleLB, SSHHost: "127.0.0.1", SSHPort: f.port()}
	gj, gctx, err := r.e.inst().begin(gone.ID, "update", gone.SSHHost, gone.SSHPort)
	if err != nil {
		t.Fatal(err)
	}
	r.e.runInstall(gctx, gj, gone, false, pw, f.fingerprint())
	if got, _ := r.e.inst().job(gj.ID); got.Status != JobFailed || got.Error != "record_changed" {
		t.Fatalf("removed before the dial: %+v", got)
	}
	if got := f.sent(); got != before {
		t.Fatalf("removed before the dial: the server was dialed: %+v", got)
	}
	noSecret(t, r, logs, pw)
}

// TestHostIdentityOldRows: what earlier builds and a stopped panel left
// behind. The migration drops host keys that were saved on sight (load
// balancers only), so such a server takes a key again on its next update;
// the start removes installs that never got to the enrollment and have no
// job any more.
func TestHostIdentityOldRows(t *testing.T) {
	r, _ := hostIdentityRig(t)
	key := keyLine(testHostKey(t).PublicKey())
	add := func(name, host, cert, status, age string) uint32 {
		t.Helper()
		var id int32
		if err := r.e.o.Pool.QueryRow(r.ctx, `INSERT INTO engine_servers (name, play_url, role, ssh_host, ssh_port, ssh_host_key, cert_fp, status, created_at)
			VALUES ($1, 'https://' || $1 || '.example.com', 'lb', $2, 22, $3, $4, $5, now() - $6::interval) RETURNING id`,
			name, host, key, cert, status, age).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return uint32(id)
	}
	enrolled := add("enrolled", "198.51.100.31", "cert", "active", "3 days")
	stale := add("stale", "198.51.100.32", "", "pending", "2 hours")
	running := add("running", "198.51.100.33", "", "pending", "10 minutes")
	byCommand := add("command", "", "", "pending", "3 days")

	sql, err := os.ReadFile("../db/migrations/0204_lb_host_key_unchecked.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.e.o.Pool.Exec(r.ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{enrolled, stale, running} {
		s, err := r.e.d.server(r.ctx, id)
		if err != nil || s.SSHHostKey != "" || s.SSHPinned {
			t.Fatalf("server %d keeps a key saved on sight: %+v %v", id, s, err)
		}
	}

	n, err := r.e.d.dropUnfinishedInstalls(r.ctx)
	if err != nil || n != 1 {
		t.Fatalf("unfinished installs removed: %d %v", n, err)
	}
	if _, err := r.e.d.server(r.ctx, stale); !errors.Is(err, errNotFound) {
		t.Fatalf("the unfinished install stays: %v", err)
	}
	for what, id := range map[string]uint32{"enrolled": enrolled, "running": running, "by command": byCommand} {
		if _, err := r.e.d.server(r.ctx, id); err != nil {
			t.Fatalf("%s was removed: %v", what, err)
		}
	}
}

// TestHostIdentityFirstUseE2E: IP and password only (the owner's decision of
// 19 Dec 2026). The panel takes the key the server shows, installs, saves the
// key as the record and says that it was taken on first use (job, list,
// server page). A server that later shows another key gets no login request;
// "Forget SSH key" clears the record, and the next update takes the new key
// on first use again, or checks the fingerprint it is given before any login.
func TestHostIdentityFirstUseE2E(t *testing.T) {
	r, logs := hostIdentityRig(t)
	pw := "Pw-" + fmt.Sprint(time.Now().UnixNano()) + "-x"
	enrolled := false
	f := newFakeSSH(t, pw, fakeLB(r, &enrolled))
	first := f.key()

	// no fingerprint field at all (an empty one reads the same)
	var out addOut
	if c := r.call("POST", "/api/admin/engine/install", map[string]any{"host": "127.0.0.1", "port": f.port(), "password": pw}, &out); c != http.StatusAccepted {
		t.Fatalf("add: %d", c)
	}
	j := waitJob(t, r, out.Job.ID)
	if j.Status != JobDone || j.HostKey != ssh.FingerprintSHA256(first) || !j.HostKeyFirstUse {
		t.Fatalf("first use: %+v", j)
	}
	if got := f.sent(); got.passwords != 1 {
		t.Fatalf("first use: the password was sent %d times", got.passwords)
	}
	id := out.Server.ID
	s, err := r.e.d.server(r.ctx, id)
	if err != nil || s.SSHHostKey != keyLine(first) || !s.SSHPinned || !s.SSHKeyFirstUse {
		t.Fatalf("server: %+v %v", s, err)
	}
	_, pageText := r.raw("GET", fmt.Sprintf("/api/admin/engine/servers/%d", id), nil)
	if !strings.Contains(pageText, `"ssh_key_first_use":true`) || !strings.Contains(pageText, ssh.FingerprintSHA256(first)) {
		t.Fatalf("server page: %s", pageText)
	}
	path := fmt.Sprintf("/api/admin/engine/servers/%d/install", id)
	update := func(what string, in map[string]any) InstallJob {
		t.Helper()
		var up struct {
			Job InstallJob `json:"job"`
		}
		if c := r.call("POST", path, in, &up); c != http.StatusAccepted {
			t.Fatalf("%s: %d", what, c)
		}
		return waitJob(t, r, up.Job.ID)
	}

	// the saved key decides now: an update without a fingerprint passes,
	// still marked as a key taken on first use
	if j := update("again", map[string]any{"password": pw}); j.Status != JobDone || j.HostKeyFirstUse || j.HostKey != ssh.FingerprintSHA256(first) {
		t.Fatalf("again: %+v", j)
	}
	if s, _ := r.e.d.server(r.ctx, id); !s.SSHKeyFirstUse {
		t.Fatal("an update with the saved key lost how the key came")
	}

	// another key on the address: refused before the login, nothing changes
	second := f.newHostKey(t).PublicKey()
	rec := serverRecord(t, r, id)
	before := f.sent()
	if j := update("changed key", map[string]any{"password": pw}); j.Status != JobFailed || j.Error != "host_key_changed" || j.HostKey != "" {
		t.Fatalf("changed key: %+v", j)
	}
	if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() || got.cmds != before.cmds {
		t.Fatalf("changed key: something was sent: %+v after %+v", got, before)
	}
	if now := serverRecord(t, r, id); now != rec {
		t.Fatalf("changed key: the record changed:\n%s\n%s", rec, now)
	}

	// Forget SSH key: only for a server installed over SSH
	if c, body := r.raw("DELETE", "/api/admin/engine/servers/4000000/ssh-key", nil); c != http.StatusNotFound {
		t.Fatalf("forget, no server: %d %s", c, body)
	}
	var cmdID int32
	if err := r.e.o.Pool.QueryRow(r.ctx, `INSERT INTO engine_servers (name, play_url, role) VALUES ('cmd', 'https://198.51.100.40', 'lb') RETURNING id`).Scan(&cmdID); err != nil {
		t.Fatal(err)
	}
	if c, body := r.raw("DELETE", fmt.Sprintf("/api/admin/engine/servers/%d/ssh-key", cmdID), nil); c != http.StatusConflict || errCode(body) != "error.engine_no_ssh" {
		t.Fatalf("forget, no SSH: %d %s", c, body)
	}
	if c, body := r.raw("DELETE", fmt.Sprintf("/api/admin/engine/servers/%d/ssh-key", id), nil); c != http.StatusNoContent {
		t.Fatalf("forget: %d %s", c, body)
	}
	if s, _ := r.e.d.server(r.ctx, id); s.SSHHostKey != "" || s.SSHPinned || s.SSHKeyFirstUse {
		t.Fatalf("forget: %+v", s)
	}

	// after forgetting: a given fingerprint is still checked before the login
	before = f.sent()
	if j := update("forgotten, wrong fingerprint", map[string]any{"password": pw, "host_fingerprint": ssh.FingerprintSHA256(first)}); j.Error != "host_key_mismatch" || j.HostKey != "" {
		t.Fatalf("forgotten, wrong fingerprint: %+v", j)
	}
	if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() || got.cmds != before.cmds {
		t.Fatalf("forgotten, wrong fingerprint: something was sent: %+v", got)
	}
	// and without one the new key is taken on first use
	if j := update("forgotten, first use", map[string]any{"password": pw}); j.Status != JobDone || !j.HostKeyFirstUse || j.HostKey != ssh.FingerprintSHA256(second) {
		t.Fatalf("forgotten, first use: %+v", j)
	}
	if s, _ := r.e.d.server(r.ctx, id); s.SSHHostKey != keyLine(second) || !s.SSHKeyFirstUse {
		t.Fatalf("forgotten, first use: %+v", s)
	}
	keyNowhere(t, "first use", testHostKey(t).PublicKey(), logs.String())
	noSecret(t, r, logs, pw)
}
