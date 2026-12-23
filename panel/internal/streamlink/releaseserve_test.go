package streamlink

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// writeFakeRelease puts the release files of version v into dir/v as the
// host command keeps them (iptvos release-keep); the packages are stand-ins
// (Main only hands over bytes, the load balancer checks them).
func writeFakeRelease(t *testing.T, dir, v string) {
	t.Helper()
	d := filepath.Join(dir, v)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	var sums strings.Builder
	for _, a := range []string{"amd64", "arm64"} {
		name := "iptvos-panel-" + v + "-linux-" + a + ".tar.gz"
		body := []byte("package " + a + " " + v)
		h := sha256.Sum256(body)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), name)
		if err := os.WriteFile(filepath.Join(d, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(d, "SHA256SUMS"), []byte(sums.String()), 0o644)
	_ = os.WriteFile(filepath.Join(d, "SHA256SUMS.sig"), []byte("signature"), 0o644)
}

// releaseRig is Main's control port with only the release routes, and a
// load balancer's link identity (lb 7).
type releaseRig struct {
	e      *Engine
	srv    *httptest.Server
	ca     *uplink.CA
	lbCert tls.Certificate
	dir    string
}

func newReleaseRig(t *testing.T, version string) *releaseRig {
	t.Helper()
	ca, err := uplink.NewCA("test link CA")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFakeRelease(t, dir, "1.2.3")
	e := &Engine{o: Options{ReleaseDir: dir, Version: version}, keys: &Keys{CA: ca}, servers: map[uint32]Server{}}
	e.srvCert, err = ca.ServerCert([]string{"127.0.0.1"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	e.registerRelease(mux)
	srv := httptest.NewUnstartedServer(mux)
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	// as the control port: a certificate is checked when one is given
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{e.srvCert}, ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: pool}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	e.mainURL = srv.URL
	// an enrolled load balancer
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c, err := ca.IssueLB(7, pub, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	e.servers[7] = Server{ID: 7, Status: StatusActive, CertFP: uplink.Fingerprint(c.Raw)}
	return &releaseRig{e: e, srv: srv, ca: ca, dir: dir, lbCert: tls.Certificate{Certificate: [][]byte{c.Raw}, PrivateKey: priv}}
}

// get fetches path from Main as a load balancer would: Main's certificate
// checked against the link CA, with a token or the link certificate.
func (r *releaseRig) get(t *testing.T, path, token string, withCert bool) (int, string) {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(r.ca.Cert)
	cfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}
	if withCert {
		cfg.Certificates = []tls.Certificate{r.lbCert}
	}
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 10 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, r.srv.URL+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestReleaseServing(t *testing.T) {
	r := newReleaseRig(t, "1.2.3")
	const pkg = "/lb/v1/release/1.2.3/iptvos-panel-1.2.3-linux-amd64.tar.gz"

	// nobody without a token or a link certificate
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", "", false); c != http.StatusForbidden {
		t.Fatalf("anonymous: %d", c)
	}
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", "wrongtoken", false); c != http.StatusForbidden {
		t.Fatalf("a wrong token: %d", c)
	}

	// an install's token: its version's files only
	tok := r.e.newDownloadToken(9, "1.2.3", time.Hour)
	if c, b := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", tok, false); c != http.StatusOK || !strings.Contains(b, "iptvos-panel-1.2.3-linux-arm64.tar.gz") {
		t.Fatalf("SHA256SUMS with the token: %d %q", c, b)
	}
	if c, b := r.get(t, pkg, tok, false); c != http.StatusOK || b != "package amd64 1.2.3" {
		t.Fatalf("package with the token: %d %q", c, b)
	}
	writeFakeRelease(t, r.dir, "1.2.4")
	if c, _ := r.get(t, "/lb/v1/release/1.2.4/SHA256SUMS", tok, false); c != http.StatusForbidden {
		t.Fatalf("the token for another version: %d", c)
	}
	// the files Main keeps, nothing else: no other name, no way out of the directory
	_ = os.WriteFile(filepath.Join(r.dir, "secret"), []byte("x"), 0o644)
	_ = os.Symlink(filepath.Join(r.dir, "secret"), filepath.Join(r.dir, "1.2.3", "iptvos-panel-1.2.3-linux-arm64.tar.gz.lnk"))
	if err := os.Remove(filepath.Join(r.dir, "1.2.3", "iptvos-panel-1.2.3-linux-arm64.tar.gz")); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(filepath.Join(r.dir, "secret"), filepath.Join(r.dir, "1.2.3", "iptvos-panel-1.2.3-linux-arm64.tar.gz"))
	for _, p := range []string{
		"/lb/v1/release/1.2.3/..%2fsecret", "/lb/v1/release/1.2.3/%2e%2e%2fsecret", "/lb/v1/release/1.2.3/VERSION",
		"/lb/v1/release/1.2.3/iptvos-panel-1.2.4-linux-amd64.tar.gz", "/lb/v1/release/1.2.3/iptvos-panel-1.2.3-linux-arm64.tar.gz",
		"/lb/v1/release/1.2.3/iptvos-panel-1.2.3-linux-mips.tar.gz",
	} {
		if c, b := r.get(t, p, tok, false); c == http.StatusOK || strings.Contains(b, "x") && len(b) == 1 {
			t.Fatalf("%s: %d %q", p, c, b)
		}
	}
	// an expired token
	r.e.relMu.Lock()
	for k, d := range r.e.relTokens {
		d.expires = time.Now().Add(-time.Second)
		r.e.relTokens[k] = d
	}
	r.e.relMu.Unlock()
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", tok, false); c != http.StatusForbidden {
		t.Fatalf("an expired token: %d", c)
	}
	// dropped with its install
	tok = r.e.newDownloadToken(9, "1.2.3", time.Hour)
	r.e.dropDownloadTokens(9)
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", tok, false); c != http.StatusForbidden {
		t.Fatalf("a dropped token: %d", c)
	}

	// an enrolled load balancer (its updater): its link certificate, any version Main keeps
	if c, b := r.get(t, "/lb/v1/release/1.2.4/iptvos-panel-1.2.4-linux-amd64.tar.gz", "", true); c != http.StatusOK || b != "package amd64 1.2.4" {
		t.Fatalf("with the link certificate: %d %q", c, b)
	}
	if c, _ := r.get(t, "/lb/v1/release/9.9.9/SHA256SUMS", "", true); c != http.StatusNotFound {
		t.Fatalf("a version Main does not keep: %d", c)
	}
	// ... not once the server is cancelled
	s := r.e.servers[7]
	s.Status = StatusCancelled
	r.e.servers[7] = s
	if c, _ := r.get(t, "/lb/v1/release/1.2.4/SHA256SUMS", "", true); c != http.StatusForbidden {
		t.Fatalf("a cancelled server: %d", c)
	}

	// the installer: with a token, the release key in it
	tok = r.e.newDownloadToken(9, "1.2.3", time.Hour)
	if c, b := r.get(t, "/lb/v1/release/lbinstall.sh", tok, false); c != http.StatusOK || !strings.Contains(b, "MCowBQYDK2VwAyEA") || strings.Contains(b, "@@RELEASE_KEY@@") {
		t.Fatalf("lbinstall.sh: %d", c)
	}
	if c, _ := r.get(t, "/lb/v1/release/lbinstall.sh", "", false); c != http.StatusForbidden {
		t.Fatalf("lbinstall.sh without a token: %d", c)
	}
}

// TestInstallCommand: the install command pins Main's key and carries a
// bootstrap token only (no download token, no enrollment code), handed to
// curl by the shell's printf; the first GET of install.sh spends it. Its
// script brings the link CA, a download token for its server and version,
// and the code on the installer's standard input; the download token ends
// when the server enrolls.
func TestInstallCommand(t *testing.T) {
	r := newReleaseRig(t, "1.2.3")
	const code = "secret.0123"
	leaf, _ := x509.ParseCertificate(r.e.srvCert.Certificate[0])
	h := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	pin := "sha256//" + base64.StdEncoding.EncodeToString(h[:])
	bootOf := func(cmd string) string {
		t.Helper()
		const pre = `printf 'Authorization: Bearer %s\n' '`
		if !strings.HasPrefix(cmd, pre) {
			t.Fatalf("command: %s", cmd)
		}
		b := cmd[len(pre):]
		return b[:strings.Index(b, "'")]
	}
	cmd := r.e.InstallCommand(9, code)
	if !strings.Contains(cmd, "--pinnedpubkey '"+pin+"'") || !strings.HasSuffix(cmd, " -H @- "+r.srv.URL+"/lb/v1/install.sh | sudo bash") ||
		strings.Contains(cmd, code) {
		t.Fatalf("command: %s", cmd)
	}
	boot := bootOf(cmd)
	// the bootstrap token reads nothing but install.sh
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", boot, false); c != http.StatusForbidden {
		t.Fatalf("release file with the bootstrap token: %d", c)
	}
	if c, _ := r.get(t, "/lb/v1/release/lbinstall.sh", boot, false); c != http.StatusForbidden {
		t.Fatalf("lbinstall.sh with the bootstrap token: %d", c)
	}
	// a download token is no bootstrap token
	if c, _ := r.get(t, "/lb/v1/install.sh", r.e.newDownloadToken(9, "1.2.3", time.Hour), false); c != http.StatusForbidden {
		t.Fatalf("install.sh with a download token: %d", c)
	}
	c, script := r.get(t, "/lb/v1/install.sh", boot, false)
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.ca.Cert.Raw}))
	if c != http.StatusOK || !strings.Contains(script, caPEM) || strings.Contains(script, boot) ||
		!strings.Contains(script, "lbinstall.sh\" bootstrap '"+r.srv.URL+"' '1.2.3' <<'IPTVOS_CODE'\n"+code+"\nIPTVOS_CODE\n") {
		t.Fatalf("install.sh: %d\n%s", c, script)
	}
	if out, err := exec.Command("bash", "-n", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("install.sh: %v %s", err, out)
	}
	// spent: a second GET (a copy of the command line) gets nothing
	if c, _ := r.get(t, "/lb/v1/install.sh", boot, false); c != http.StatusForbidden {
		t.Fatalf("the bootstrap token twice: %d", c)
	}
	// the script's download token reads the release
	i := strings.Index(script, "printf 'Authorization: Bearer %s\\n' '")
	if i < 0 {
		t.Fatalf("no download token in:\n%s", script)
	}
	tok := script[i+len("printf 'Authorization: Bearer %s\\n' '"):]
	tok = tok[:strings.Index(tok, "'")]
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", tok, false); c != http.StatusOK {
		t.Fatalf("the script's download token: %d", c)
	}
	// curl (on the load balancer) takes Main's certificate by the pin, and
	// nothing else; the header comes from standard input
	if opensslCurl() {
		pinned := func(pin, boot string) error {
			c := exec.Command("curl", "-fsS", "-k", "--pinnedpubkey", pin, "-H", "@-", "-o", "/dev/null", r.srv.URL+"/lb/v1/install.sh")
			c.Stdin = strings.NewReader("Authorization: Bearer " + boot + "\n")
			return c.Run()
		}
		if err := pinned(pin, bootOf(r.e.InstallCommand(9, code))); err != nil {
			t.Fatalf("curl with the pin: %v", err)
		}
		if err := pinned("sha256//"+base64.StdEncoding.EncodeToString(make([]byte, 32)), bootOf(r.e.InstallCommand(9, code))); err == nil {
			t.Fatal("curl took another key")
		}
	}
	// enrolled: every token of the server has done its work
	r.e.dropDownloadTokens(9)
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", tok, false); c != http.StatusForbidden {
		t.Fatalf("after the enrollment: %d", c)
	}
	// a development build has no release to give: the enrollment alone
	dev := newReleaseRig(t, "dev")
	if cmd := dev.e.InstallCommand(9, "secret.0123"); !strings.HasPrefix(cmd, "iptv-agent enroll -url ") || strings.Contains(cmd, "Bearer") {
		t.Fatalf("dev build: %s", cmd)
	}
}

// TestSSHInstallDropsOnlyItsToken: an install over SSH ends by dropping its
// own download token; an install command made for the same server keeps
// working.
func TestSSHInstallDropsOnlyItsToken(t *testing.T) {
	r := newReleaseRig(t, "1.2.3")
	cmd := r.e.InstallCommand(9, "secret.0123")
	const pre = `printf 'Authorization: Bearer %s\n' '`
	boot := strings.TrimPrefix(cmd, pre)
	boot = boot[:strings.Index(boot, "'")]
	ssh := r.e.newDownloadToken(9, "1.2.3", sshTokenTTL)
	r.e.dropDownloadToken(ssh)
	if c, _ := r.get(t, "/lb/v1/release/1.2.3/SHA256SUMS", ssh, false); c != http.StatusForbidden {
		t.Fatalf("the SSH install's token after its end: %d", c)
	}
	if c, _ := r.get(t, "/lb/v1/install.sh", boot, false); c != http.StatusOK {
		t.Fatalf("the install command after an SSH install ended: %d", c)
	}
}

// opensslCurl: a curl built with OpenSSL, as on Ubuntu (macOS's cannot do
// Ed25519 certificates).
func opensslCurl() bool {
	out, err := exec.Command("curl", "--version").Output()
	return err == nil && strings.Contains(string(out), "OpenSSL/3")
}

// TestReleaseFetchCurl: lbinstall.sh's requests with curl: Main's
// certificate checked against the link CA, the token from a header file, the
// updater's link certificate (Ed25519) for mutual TLS.
func TestReleaseFetchCurl(t *testing.T) {
	if !opensslCurl() {
		t.Skip("no curl with OpenSSL (the load balancers' Ubuntu has one; Ed25519 certificates need it)")
	}
	r := newReleaseRig(t, "1.2.3")
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.ca.Cert.Raw}), 0o600)
	tok := r.e.newDownloadToken(9, "1.2.3", time.Hour)
	hdr := filepath.Join(dir, "main.header")
	_ = os.WriteFile(hdr, []byte("Authorization: Bearer "+tok+"\n"), 0o600)
	url := r.srv.URL + "/lb/v1/release/1.2.3/SHA256SUMS"
	code := func(args ...string) string {
		out, _ := exec.Command("curl", append([]string{"-sS", "--proto", "=https", "-o", "/dev/null", "-w", "%{http_code}"}, args...)...).Output()
		return string(out)
	}
	if c := code("--cacert", ca, "-H", "@"+hdr, url); c != "200" {
		t.Fatalf("token: %s", c)
	}
	if c := code("--cacert", ca, url); c != "403" {
		t.Fatalf("no token: %s", c)
	}
	// another CA: refused before anything is sent
	other, _ := uplink.NewCA("other")
	oca := filepath.Join(dir, "other.pem")
	_ = os.WriteFile(oca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: other.Cert.Raw}), 0o600)
	if c := code("--cacert", oca, "-H", "@"+hdr, url); c != "000" {
		t.Fatalf("another CA: %s", c)
	}
	// the updater: the link certificate and key as the agent keeps them
	keyDER, _ := x509.MarshalPKCS8PrivateKey(r.lbCert.PrivateKey)
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	_ = os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.lbCert.Certificate[0]}), 0o600)
	_ = os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600)
	if c := code("--cacert", ca, "--cert", cert, "--key", key, url); c != "200" {
		t.Fatalf("link certificate: %s", c)
	}
}
