package streamlink

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// caddyImage is the Caddy of deploy/thirdparty.lock.
const caddyImage = "caddy:2.11.9-alpine"

// hostCmd runs a function of the panel server's host command
// (deploy/panel/iptvos, sourced with IPTVOS_LIB_ONLY=1) in dir.
func hostCmd(t *testing.T, dir, script string) string {
	t.Helper()
	lib, err := filepath.Abs("../../deploy/panel/iptvos")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `. "$LIB"; `+script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "IPTVOS_LIB_ONLY=1", "LIB="+lib)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

// playPEM writes a key and certificate in one file, as the agent keeps the
// play certificate (play.pem).
func playPEM(t *testing.T, path string, names ...string) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalPKCS8PrivateKey(k)
	b := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd})
	b = append(b, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestMainCaddyfile: the Caddyfile of the panel's server forwards Main's
// agent (#69): the names of the play certificate, the four forms (domain or
// not, play domain or not) checked by `caddy validate`, and the routes
// checked with Caddy running in a container (Docker; without it, or without
// the image, only the text is checked).
func TestMainCaddyfile(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("no openssl")
	}
	dir := t.TempDir()
	playPEM(t, filepath.Join(dir, "play.pem"), "play.example.test", "Play2.Example.Test", "panel.example.test", "bad_name.example.test")
	if got := hostCmd(t, dir, `play_names panel.example.test < play.pem`); got != "play.example.test\nplay2.example.test\n" {
		t.Fatalf("play names: %q", got)
	}
	if got := hostCmd(t, dir, `play_names Panel.Example.TEST < play.pem`); got != "play.example.test\nplay2.example.test\n" {
		t.Fatalf("play names, the domain in capitals: %q", got)
	}
	playPEM(t, filepath.Join(dir, "other.pem"), "other.example.test")
	if got := hostCmd(t, dir, `pem_pair_ok < play.pem && echo fits
		{ head -5 other.pem; sed -n '/BEGIN CERTIFICATE/,$p' play.pem; } > mixed.pem
		pem_pair_ok < mixed.pem || echo mixed refused
		echo garbage | pem_pair_ok || echo garbage refused`); got != "fits\nmixed refused\ngarbage refused\n" {
		t.Fatalf("pem_pair_ok: %q", got)
	}
	if got := hostCmd(t, dir, `echo garbage | play_names x`); got != "" {
		t.Fatalf("play names of garbage: %q", got)
	}
	hostCmd(t, dir, `n=$(play_names panel.example.test < play.pem)
		caddyfile panel.example.test ops@example.test /c/play.pem $n > domain-play.Caddyfile
		caddyfile panel.example.test "" /c/play.pem > domain.Caddyfile
		caddyfile "" "" /c/play.pem $n > nodomain-play.Caddyfile
		caddyfile "" "" /c/play.pem > nodomain.Caddyfile
		CADDY_PANEL_IP=203.0.113.7 caddyfile "" "" /c/play.pem > nodomain-ip.Caddyfile
		CADDY_PANEL_IP=2001:db8::7 caddyfile "" "" /c/play.pem > nodomain-ip6.Caddyfile
		CADDY_MAIN_SITES="tv1.example.test tv2.example.test" caddyfile panel.example.test "" /c/play.pem $n > domain-main.Caddyfile
		CADDY_MAIN_SITES="tv1.example.test" caddyfile "" "" /c/play.pem > nodomain-main.Caddyfile`)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, f := range []string{"domain-play", "domain", "nodomain-play", "nodomain"} {
		c := read(f + ".Caddyfile")
		if strings.Count(c, "{") != strings.Count(c, "}") || strings.Count(c, "import agent") < 1 || !strings.Contains(c, "import acme") ||
			!strings.Contains(c, "reverse_proxy 127.0.0.1:8447") {
			t.Fatalf("%s:\n%s", f, c)
		}
		play := strings.Contains(c, "https://play.example.test, https://play2.example.test {") &&
			strings.Contains(c, "tls /c/play.pem /c/play.pem") && strings.Contains(c, "http://play.example.test, http://play2.example.test {")
		if play != strings.HasSuffix(f, "-play") || strings.Contains(c, "https://panel.example.test,") {
			t.Fatalf("%s: play domain block %v:\n%s", f, play, c)
		}
		// #192: HTTP is never redirected by Caddy (old set-top boxes); no IP certificate without an address
		if !strings.Contains(c, "auto_https disable_redirects") || strings.Contains(c, "redir ") || strings.Contains(c, "profile shortlived") {
			t.Fatalf("%s: redirects or an IP certificate:\n%s", f, c)
		}
	}
	// old set-top boxes (owner, 19 Dec 2026): no HSTS anywhere, TLS 1.2 on
	// every HTTPS site; Main's names with HTTPS are sites of their own
	all := []string{"domain-play", "domain", "nodomain-play", "nodomain", "nodomain-ip", "nodomain-ip6", "domain-main", "nodomain-main"}
	for _, f := range all {
		c := read(f + ".Caddyfile")
		if strings.Contains(strings.ToLower(c), "strict-transport") || strings.Contains(c, "redir ") || !strings.Contains(c, "protocols tls1.2 tls1.3") {
			t.Fatalf("%s: HSTS, a redirect or no TLS 1.2:\n%s", f, c)
		}
		// domains entered in the panel get HTTPS, also when the panel has none of its own
		if strings.Count(c, "ask http://127.0.0.1:8080/api/tls/allowed") != 1 || strings.Count(c, "\nhttps:// {\n\ttls {\n\t\ton_demand\n") != 1 {
			t.Fatalf("%s: no HTTPS on demand:\n%s", f, c)
		}
		tlsSites := strings.Count(c, "import tls\n")
		wantTLS := map[string]int{"domain-play": 3, "domain": 2, "nodomain-play": 2, "nodomain": 1, "nodomain-ip": 2, "nodomain-ip6": 2,
			"domain-main": 4, "nodomain-main": 2}[f]
		if tlsSites != wantTLS {
			t.Fatalf("%s: %d HTTPS sites import the TLS settings, want %d:\n%s", f, tlsSites, wantTLS, c)
		}
	}
	for f, site := range map[string]string{"domain-main": "\nhttps://tv1.example.test, https://tv2.example.test {", "nodomain-main": "\nhttps://tv1.example.test {"} {
		c := read(f + ".Caddyfile")
		if strings.Count(c, "{") != strings.Count(c, "}") || !strings.Contains(c, site) || !strings.Contains(c, "auto_https disable_redirects") {
			t.Fatalf("%s:\n%s", f, c)
		}
	}
	// the panel's list of Main's names: valid names only, each once, not
	// the panel's domain nor a play certificate name, at most MAX_MAIN_SITES
	if got := hostCmd(t, dir, `printf '# a comment\nTV1.example.test\r\ntv1.example.test\nbad_name.example.test\n-x.example.test\nPanel.example.test\nplay.example.test\n1.2.3.4\nlocalhost\n\nz.example.test\n' |
		main_sites panel.example.test play.example.test play2.example.test; echo --
		printf 'a.example.test\n' | main_sites; echo --
		printf 'a.example.test\n' | main_sites "" play.example.test; echo --
		for i in $(seq 1 250); do echo "n$i.example.test"; done | main_sites x.example.test | wc -l | tr -d " "; echo --
		for i in $(seq 1 6000); do echo "name-$i.a-long-label-for-the-pipe-buffer.example.test"; done | main_sites | wc -l | tr -d " "`); got !=
		"tv1.example.test\nz.example.test\n--\na.example.test\n--\na.example.test\n--\n200\n--\n200\n" {
		t.Fatalf("main_sites:\n%q", got)
	}
	// #192: without a domain, a public IP address gets HTTPS with an IP certificate; HTTP stays
	for f, site := range map[string]string{"nodomain-ip": "https://203.0.113.7 {", "nodomain-ip6": "https://[2001:db8::7] {"} {
		c := read(f + ".Caddyfile")
		if strings.Count(c, "{") != strings.Count(c, "}") || !strings.Contains(c, site) || !strings.Contains(c, "profile shortlived") ||
			!strings.Contains(c, "auto_https disable_redirects") || !strings.Contains(c, "\n:80 {") {
			t.Fatalf("%s:\n%s", f, c)
		}
	}
	if got := hostCmd(t, dir, `APP=$PWD
		for h in "" 203.0.113.7 10.0.0.5 192.168.1.2 127.0.0.1 2001:db8::7 '[2001:db8::7]:8444' fd00::1 panel.example.test 203.0.113.7:8444; do
			printf 'ENGINE_LINK_HOST=%s\n' "$h" > .env; printf '%s=%s\n' "$h" "$(panel_ip_cert)"
		done
		printf 'ENGINE_LINK_HOST=203.0.113.7\nPANEL_IP_CERT=off\n' > .env; printf 'off=%s\n' "$(panel_ip_cert)"
		printf 'ENGINE_LINK_HOST=203.0.113.7\nDOMAIN=panel.example.test\n' > .env; printf 'domain=%s\n' "$(panel_ip_cert)"`); got !=
		"=\n203.0.113.7=203.0.113.7\n10.0.0.5=\n192.168.1.2=\n127.0.0.1=\n2001:db8::7=2001:db8::7\n[2001:db8::7]:8444=2001:db8::7\n"+
			"fd00::1=\npanel.example.test=\n203.0.113.7:8444=203.0.113.7\noff=\ndomain=\n" {
		t.Fatalf("panel_ip_cert:\n%s", got)
	}
	// M3: the panel learns the IP certificate's address from core.env
	if got := hostCmd(t, dir, `APP=$PWD
		printf 'HTTP_ADDR=127.0.0.1:8080\nPANEL_HTTPS_IP=192.0.2.1\nTRUSTED_PROXIES=127.0.0.1\n' > core.env
		core_env_https_ip 203.0.113.7; cat core.env; echo --
		core_env_https_ip ""; cat core.env`); got !=
		"HTTP_ADDR=127.0.0.1:8080\nTRUSTED_PROXIES=127.0.0.1\nPANEL_HTTPS_IP=203.0.113.7\n--\nHTTP_ADDR=127.0.0.1:8080\nTRUSTED_PROXIES=127.0.0.1\n" {
		t.Fatalf("core_env_https_ip:\n%s", got)
	}

	if bin := localCaddy(t); bin != "" {
		for _, f := range all {
			// the play certificate where the test wrote it (/c/ in the container)
			local := filepath.Join(dir, f+".local.Caddyfile")
			if err := os.WriteFile(local, []byte(strings.ReplaceAll(read(f+".Caddyfile"), "/c/play.pem", filepath.Join(dir, "play.pem"))), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(bin, "validate", "--adapter", "caddyfile", "--config", local).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "Valid configuration") {
				t.Fatalf("caddy validate %s: %v\n%s", f, err, out)
			}
		}
		mainCaddyRoutesLocal(t, bin, dir, read("domain-play.Caddyfile"))
		return
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Log("no docker and no Caddy (IPTVOS_CADDY_BIN, IPTVOS_THIRDPARTY_CACHE): caddy validate and the routes not checked")
		return
	}
	if out, err := exec.Command("docker", "image", "inspect", caddyImage).CombinedOutput(); err != nil {
		if out, err = exec.Command("docker", "pull", "-q", caddyImage).CombinedOutput(); err != nil {
			t.Logf("no %s (%v): caddy validate and the routes not checked\n%s", caddyImage, err, out)
			return
		}
	}
	docker := func(script string) string {
		t.Helper()
		out, err := exec.Command("docker", "run", "--rm", "-v", dir+":/c:ro", caddyImage, "sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("docker: %v\n%s", err, out)
		}
		return string(out)
	}
	for _, f := range all {
		if out := docker("caddy validate --adapter caddyfile --config /c/" + f + ".Caddyfile 2>&1"); !strings.Contains(out, "Valid configuration") {
			t.Fatalf("caddy validate %s:\n%s", f, out)
		}
	}
	// the routes: the panel, the agent's proxy listener and its ACME
	// listener stand in as plain responders
	fn := strings.Replace(read("domain-play.Caddyfile"), "admin unix//run/iptvos-caddy/admin.sock|0600", "admin off", 1) + `
http://:8080 {
	respond "panel {uri}"
}
http://:8447 {
	respond "agent {uri} xff={header.X-Forwarded-For}"
}
http://:8446 {
	respond "acme {uri}"
}
`
	if err := os.WriteFile(filepath.Join(dir, "func.Caddyfile"), []byte(fn), 0o644); err != nil {
		t.Fatal(err)
	}
	out := docker(`echo "127.0.0.1 play.example.test panel.example.test" >> /etc/hosts
caddy start --adapter caddyfile --config /c/func.Caddyfile >/dev/null 2>&1
for i in 1 2 3 4 5 6 7 8 9 10; do wget -qO- http://127.0.0.1:8080/ >/dev/null 2>&1 && break; sleep 0.5; done
get() { printf '%s|%s => ' "$1" "$2"; wget -qO- --header "Host: $1" "http://127.0.0.1$2" 2>&1; echo; }
get panel.example.test '/live/u/p/1.ts'
get panel.example.test '/admin/'
get panel.example.test '/live/1.ts?t=abc'
get panel.example.test '/live/1/seg.ts?s=x'
get panel.example.test '/live/1.ts?t='
get panel.example.test '/timeshift/-/-/5/2026-12-13:10-00/1.ts?t=x'
get panel.example.test '/streaming/timeshift.php?username=u&password=p&stream=1'
get panel.example.test '/vod/1.mp4?s=x'
get panel.example.test '/movie/u/p/1.mp4'
get panel.example.test '/.well-known/acme-challenge/tok'
get play.example.test '/.well-known/acme-challenge/tok2'
printf 'https play => '; wget --no-check-certificate -qO- 'https://play.example.test/live/u/p/1.ts' 2>&1; echo
printf 'http play => '; wget -qO- 'http://play.example.test/live/1.ts?t=x' 2>&1; echo
`)
	for _, want := range mainRoutes {
		if !strings.Contains(out, want) {
			t.Fatalf("route %q missing:\n%s", want, out)
		}
	}
}

// mainRoutes are where the domain-play Caddyfile sends requests ("host|path
// => what answered").
var mainRoutes = []string{
	"panel.example.test|/live/u/p/1.ts => panel /live/u/p/1.ts",
	"panel.example.test|/live/1.ts?t=abc => agent /live/1.ts?t=abc xff=127.0.0.1",
	"panel.example.test|/live/1/seg.ts?s=x => agent /live/1/seg.ts?s=x",
	"panel.example.test|/live/1.ts?t= => panel /live/1.ts?t=",
	"panel.example.test|/timeshift/-/-/5/2026-12-13:10-00/1.ts?t=x => agent ",
	"panel.example.test|/streaming/timeshift.php?username=u&password=p&stream=1 => panel ",
	"panel.example.test|/vod/1.mp4?s=x => agent ",
	"panel.example.test|/movie/u/p/1.mp4 => panel ",
	"panel.example.test|/.well-known/acme-challenge/tok => acme ",
	"play.example.test|/.well-known/acme-challenge/tok2 => acme ",
	"https play => agent /live/u/p/1.ts",          // the play certificate's names: everything to the agent
	"http play => agent /live/1.ts?t=x",           // #192: HTTP stays HTTP for old set-top boxes
	"panel.example.test|/admin/ => panel /admin/", // Caddy redirects nothing: the panel does (web.Panels)
}

// mainRouteReqs are the requests of mainRoutes (host, path; "https play"
// and "http play" are the play domain's over HTTPS and HTTP).
var mainRouteReqs = [][2]string{
	{"panel.example.test", "/live/u/p/1.ts"}, {"panel.example.test", "/admin/"}, {"panel.example.test", "/live/1.ts?t=abc"},
	{"panel.example.test", "/live/1/seg.ts?s=x"}, {"panel.example.test", "/live/1.ts?t="},
	{"panel.example.test", "/timeshift/-/-/5/2026-12-13:10-00/1.ts?t=x"},
	{"panel.example.test", "/streaming/timeshift.php?username=u&password=p&stream=1"}, {"panel.example.test", "/vod/1.mp4?s=x"},
	{"panel.example.test", "/movie/u/p/1.mp4"}, {"panel.example.test", "/.well-known/acme-challenge/tok"},
	{"play.example.test", "/.well-known/acme-challenge/tok2"},
}

// mainCaddyRoutesLocal runs the domain-play Caddyfile with a local Caddy
// (its play certificate from dir) and checks mainRoutes, and that no
// answer carries HSTS or sends to HTTPS (old set-top boxes).
func mainCaddyRoutesLocal(t *testing.T, bin, dir, caddyfile string) {
	t.Helper()
	stand := func(name string) string {
		ln := listen(t, "127.0.0.1:0")
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			out := name + " " + r.URL.RequestURI()
			if name == "agent" {
				out += " xff=" + r.Header.Get("X-Forwarded-For")
			}
			_, _ = io.WriteString(w, out)
		})}
		go srv.Serve(ln)
		t.Cleanup(func() { srv.Close() })
		return ln.Addr().String()
	}
	p := caddyPorts{HTTP: freePort(t), HTTPS: freePort(t), Panel: stand("panel"), Agent: stand("agent"), ACME: stand("acme")}
	cf := strings.ReplaceAll(testCaddyfile(caddyfile, p), "/c/play.pem", filepath.Join(dir, "play.pem"))
	startCaddy(t, bin, cf, t.TempDir(), p.HTTP)
	c := caddyClient(p)
	var out strings.Builder
	get := func(label, u, host string) {
		req, _ := http.NewRequest("GET", u, nil)
		if host != "" {
			req.Host = host
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.Header.Get("Strict-Transport-Security") != "" || strings.HasPrefix(resp.Header.Get("Location"), "https:") {
			t.Fatalf("%s: HSTS or a redirect to HTTPS: %v", label, resp.Header)
		}
		fmt.Fprintf(&out, "%s => %s\n", label, b)
	}
	for _, q := range mainRouteReqs {
		get(q[0]+"|"+q[1], "http://127.0.0.1:"+p.HTTP+q[1], q[0])
	}
	get("https play", "https://play.example.test/live/u/p/1.ts", "")
	get("http play", "http://play.example.test/live/1.ts?t=x", "")
	get("https panel", "https://panel.example.test/live/u/p/1.ts", "") // Caddy's local CA here
	for _, want := range append(mainRoutes, "https panel => panel /live/u/p/1.ts") {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("route %q missing:\n%s", want, out.String())
		}
	}
	t.Logf("routes checked with %s", bin)
}

// TestReadMainSites: render_caddy reads the panel's list of Main's names
// only from a regular file (not a link, a directory or a FIFO), at most
// 64 KiB, and a FIFO without a writer cannot hold it up (5 s).
func TestReadMainSites(t *testing.T) {
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("no timeout(1)")
	}
	dir := t.TempDir()
	// runuser as the test's user: drop "-u iptvos --"
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "runuser"), []byte("#!/bin/sh\nshift 3\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sites"), []byte("# header\ntv.example.test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big"), []byte(strings.Repeat("a", 100000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "sites"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("mkfifo", filepath.Join(dir, "fifo")).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	read := func(name string) string {
		return hostCmd(t, dir, `PATH="$PWD/bin:$PATH"; read_main_sites "$PWD/`+name+`"`)
	}
	if got := read("sites"); got != "# header\ntv.example.test\n" {
		t.Fatalf("a regular file: %q", got)
	}
	if got := read("big"); len(got) != 65536 {
		t.Fatalf("a large file: %d bytes", len(got))
	}
	for _, n := range []string{"link", "adir", "missing"} {
		if got := read(n); got != "" {
			t.Fatalf("%s: %q", n, got)
		}
	}
	// a FIFO passes the test only when it is swapped in afterwards: read it
	// past the test, as head would
	start := time.Now()
	if got := hostCmd(t, dir, `PATH="$PWD/bin:$PATH"; timeout -k 1 5 runuser -u iptvos -- head -c 65536 -- "$PWD/fifo" || true`); got != "" ||
		time.Since(start) > 8*time.Second {
		t.Fatalf("a FIFO: %q after %v", got, time.Since(start))
	}
	if got := read("fifo"); got != "" {
		t.Fatalf("a FIFO: %q", got)
	}
}
