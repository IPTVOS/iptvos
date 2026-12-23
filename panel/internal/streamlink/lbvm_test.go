package streamlink

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestInstallScriptOnRealServer runs lbinstall.sh on a real Ubuntu server
// with systemd and SSH (development: panel/dev/testvm in Docker), against a
// release mirror served from here and signed with a test key; the agent is a
// stub that tells systemd it is ready. Skipped unless IPTVOS_TEST_LBVM
// (host:port of its SSH), IPTVOS_TEST_LBVM_PASSWORD and IPTVOS_TEST_LBVM_MIRROR
// (the host name the server reaches this machine at) are set. The login is
// checked like the panel's: IPTVOS_TEST_LBVM_FINGERPRINT is the SHA256
// fingerprint of the server's SSH host key, read on the server itself
// (docker exec … ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub); without
// it the tests skip, they take no key on sight.
// lbvmIdentity is the test server's host identity from the environment.
func lbvmIdentity(t *testing.T) hostIdentity {
	t.Helper()
	fp, ok := parseHostFingerprint(os.Getenv("IPTVOS_TEST_LBVM_FINGERPRINT"))
	if !ok {
		t.Skip("IPTVOS_TEST_LBVM_FINGERPRINT is not the complete SHA256 fingerprint of the server's SSH host key")
	}
	return hostIdentity{fingerprint: fp}
}

// mainStandIn serves files as Main's control port serves the release
// (releaseserve.go), over TLS with a link CA, for host; it uploads that CA
// and a download token to the server as the panel does and returns Main's
// address.
func mainStandIn(t *testing.T, ctx context.Context, c *sshClient, host string, files func(path string) []byte) string {
	t.Helper()
	ca, err := uplink.NewCA("test link CA")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.ServerCert([]string{host}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	const token = "lbvmtesttoken"
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if b := files(r.URL.Path); b != nil {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}}
	go srv.ServeTLS(ln, "", "")
	t.Cleanup(func() { srv.Close() })
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw})
	if _, err := c.run(ctx, "install -d -m 700 /root/iptvos-lb && cat > /root/iptvos-lb/main-ca.pem", bytes.NewReader(caPEM)); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("https://%s:%d", host, ln.Addr().(*net.TCPAddr).Port)
}

// putToken uploads the download token header (lbinstall.sh download removes it after use).
func putToken(t *testing.T, ctx context.Context, c *sshClient) {
	t.Helper()
	if _, err := c.run(ctx, "umask 077 && cat > /root/iptvos-lb/main.header", strings.NewReader("Authorization: Bearer lbvmtesttoken\n")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallScriptOnRealServer(t *testing.T) {
	addr, pw, mirrorHost := os.Getenv("IPTVOS_TEST_LBVM"), os.Getenv("IPTVOS_TEST_LBVM_PASSWORD"), os.Getenv("IPTVOS_TEST_LBVM_MIRROR")
	if addr == "" || pw == "" || mirrorHost == "" {
		t.Skip("IPTVOS_TEST_LBVM, IPTVOS_TEST_LBVM_PASSWORD and IPTVOS_TEST_LBVM_MIRROR are not set")
	}
	who := lbvmIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	host, p, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(p)

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	e := &Engine{o: Options{ReleaseKey: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}}
	script, err := e.script()
	if err != nil {
		t.Fatal(err)
	}

	c, _, err := sshDial(ctx, host, port, pw, who, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	run := func(args ...string) (string, error) {
		q := make([]string, len(args))
		for i, a := range args {
			q[i] = shellQuote(a)
		}
		return c.run(ctx, "bash /root/iptvos-lb/lbinstall.sh "+strings.Join(q, " ")+" </dev/null", nil)
	}
	if _, err := c.run(ctx, "install -d -m 700 /root/iptvos-lb && cat > /root/iptvos-lb/lbinstall.sh", strings.NewReader(script)); err != nil {
		t.Fatal(err)
	}
	out, err := run("check")
	if err != nil {
		t.Fatal(err)
	}
	arch := strings.Fields(out)[0]
	t.Logf("check: %s", out)

	// the release: a stub agent that enrolls by writing a certificate, keeps
	// the config as it is (storage-setup) and, as a service, tells systemd it is ready
	agent := `#!/bin/sh
if [ "$1" = storage-setup ]; then echo same; exit 0; fi
if [ "$1" = enroll ]; then while [ $# -gt 0 ]; do [ "$1" = -state ] && st="$2"; shift; done; echo stub > "$st/cert.pem"; exit 0; fi
systemd-notify --ready
exec sleep infinity
`
	pkg := "iptvos-panel-1.2.3-linux-" + arch + ".tar.gz"
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"iptvos-1.2.3/VERSION": "1.2.3\n", "iptvos-1.2.3/ARCH": arch + "\n",
		"iptvos-1.2.3/bin/iptv-agent": agent, "iptvos-1.2.3/bin/iptv-worker": "#!/bin/sh\nexit 0\n"} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	sum := sha256.Sum256(tgz.Bytes())
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + pkg + "\n")
	sig := ed25519.Sign(priv, sums)
	badSig := ed25519.Sign(priv, []byte("something else"))
	bad := false
	main := mainStandIn(t, ctx, c, mirrorHost, func(path string) []byte {
		switch path {
		case "/lb/v1/release/1.2.3/SHA256SUMS":
			return sums
		case "/lb/v1/release/1.2.3/SHA256SUMS.sig":
			if bad {
				return badSig
			}
			return sig
		case "/lb/v1/release/1.2.3/" + pkg:
			return tgz.Bytes()
		}
		return nil
	})

	bad = true
	var re *remoteError
	putToken(t, ctx, c)
	if _, err := run("download", main, "1.2.3"); !errors.As(err, &re) || re.code != 21 {
		t.Fatalf("a wrong signature: %v", err)
	}
	putToken(t, ctx, c)
	if _, err := run("download", main, "9.9.9"); !errors.As(err, &re) || re.code != 23 {
		t.Fatalf("a version Main does not keep: %v", err)
	}
	bad = false
	putToken(t, ctx, c)
	if out, err := run("download", main, "1.2.3"); err != nil || out != "1.2.3" {
		t.Fatalf("download: %q %v", out, err)
	}
	out, err = run("install")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("install: %s", out)
	if _, err := run("enroll", "https://203.0.113.1:8444/lb/v1/enroll", "abcdefghijklmnop.0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("start", "1"); err != nil {
		t.Fatal(err)
	}
	unit, err := c.run(ctx, "systemctl is-active iptvos-agent && cat /etc/systemd/system/iptvos-agent.service && stat -c '%U %a' /var/lib/iptvos/agent && cat /etc/iptvos/agent.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"active", "Type=notify", "NotifyAccess=all", "KillMode=process", "AmbientCapabilities=CAP_NET_BIND_SERVICE",
		"iptvos 750", `"state_dir": "/var/lib/iptvos/agent"`} {
		if !strings.Contains(unit, want) {
			t.Fatalf("missing %q in:\n%s", want, unit)
		}
	}
	// a second install (Update agent): the same program, already enrolled
	putToken(t, ctx, c)
	if _, err := run("download", main, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if out, err := run("install"); err != nil || out != "current enrolled=1" {
		t.Fatalf("second install: %q %v", out, err)
	}
}
