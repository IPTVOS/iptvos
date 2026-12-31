package streamlink

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// localCaddy is a Caddy program for the tests that run the panel server's
// Caddyfile (deploy/panel/iptvos, caddyfile) for real: IPTVOS_CADDY_BIN, or
// the archive of deploy/thirdparty.lock in IPTVOS_THIRDPARTY_CACHE (the
// local CI's cache, docs/ci.md) checked against the lock's SHA-256. ""
// when there is none (the tests fall back to Docker or skip).
func localCaddy(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("IPTVOS_CADDY_BIN"); p != "" {
		return p
	}
	cache := os.Getenv("IPTVOS_THIRDPARTY_CACHE")
	if cache == "" || runtime.GOOS != "linux" {
		return ""
	}
	f, err := os.Open("../../deploy/thirdparty.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		v := strings.Fields(sc.Text())
		if len(v) != 6 || v[0] != "caddy" || v[1] != runtime.GOARCH {
			continue
		}
		sum, member, arc := v[3], v[4], filepath.Join(cache, filepath.Base(v[5]))
		b, err := os.ReadFile(arc)
		if err != nil {
			t.Logf("no Caddy archive in the cache: %v", err)
			return ""
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != sum {
			t.Fatalf("%s: checksum does not match deploy/thirdparty.lock", arc)
		}
		gz, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(gz)
		for {
			hd, err := tr.Next()
			if err != nil {
				t.Fatalf("%s: no %s in it (%v)", arc, member, err)
			}
			if hd.Name != member {
				continue
			}
			out := filepath.Join(t.TempDir(), "caddy")
			w, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY, 0o755)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.Copy(w, tr); err != nil {
				t.Fatal(err)
			}
			w.Close()
			return out
		}
	}
	return ""
}

// freePort is a free TCP port on 127.0.0.1.
func freePort(t *testing.T) string {
	t.Helper()
	for {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, p, _ := net.SplitHostPort(ln.Addr().String())
		ln.Close()
		if _, given := givenPorts.LoadOrStore(p, true); !given { // a closed one may come again
			return p
		}
	}
}

var givenPorts sync.Map

// caddyPorts are where a test's Caddy listens and what stands behind it.
type caddyPorts struct {
	HTTP, HTTPS        string // ports
	Panel, Agent, ACME string // host:port of the panel, the agent's proxy listener, its ACME listener
}

// testCaddyfile turns the panel server's Caddyfile into one a test can run
// unprivileged: its ports, the stand-ins' addresses, no admin socket,
// certificates from Caddy's own local CA (no request to a real CA).
func testCaddyfile(src string, p caddyPorts) string {
	r := strings.NewReplacer(
		"admin unix//run/iptvos-caddy/admin.sock|0600",
		"admin off\n\thttp_port "+p.HTTP+"\n\thttps_port "+p.HTTPS+"\n\tlocal_certs\n\tskip_install_trust\n\tstorage_clean_interval 365d",
		"127.0.0.1:8080", p.Panel, "127.0.0.1:8447", p.Agent, "127.0.0.1:8446", p.ACME,
		"\n:80 {", "\n:"+p.HTTP+" {", ", :80 {", ", :"+p.HTTP+" {")
	return r.Replace(src)
}

// startCaddy runs bin with the Caddyfile text (its data in data: the
// certificates under data/caddy/certificates) until the test ends or stop.
func startCaddy(t *testing.T, bin, caddyfile, data, httpPort string) (stop func()) {
	t.Helper()
	dir := t.TempDir()
	f := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(f, []byte(caddyfile), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "run", "--adapter", "caddyfile", "--config", f)
	cmd.Env = append(os.Environ(), "XDG_DATA_HOME="+data, "XDG_CONFIG_HOME="+filepath.Join(data, "config"), "HOME="+dir)
	logf, _ := os.Create(filepath.Join(dir, "caddy.log"))
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	stop = func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
		logf.Close()
	}
	t.Cleanup(stop)
	for i := 0; ; i++ {
		select {
		case <-done:
			b, _ := os.ReadFile(filepath.Join(dir, "caddy.log"))
			t.Fatalf("caddy stopped:\n%s", b)
		default:
		}
		if c, err := net.DialTimeout("tcp", "127.0.0.1:"+httpPort, 200*time.Millisecond); err == nil {
			c.Close()
			return stop
		}
		if i > 100 {
			b, _ := os.ReadFile(filepath.Join(dir, "caddy.log"))
			t.Fatalf("caddy does not listen on %s:\n%s", httpPort, b)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// caddyClient sends every name to the test's Caddy (port 80 to its HTTP
// port, 443 to its HTTPS port) and follows no redirect; it trusts any
// certificate (Caddy's local CA).
func caddyClient(p caddyPorts) *http.Client {
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		_, port, _ := net.SplitHostPort(addr)
		switch port {
		case "80":
			port = p.HTTP
		case "443":
			port = p.HTTPS
		}
		var d net.Dialer
		return d.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	}
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{DialContext: dial, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}, //nolint:gosec // Caddy's local CA in a test
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
