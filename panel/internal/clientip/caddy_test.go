package clientip

import (
	"context"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// caddyImages: the Caddy of deploy/thirdparty.lock, or the same release
// under its short tag. The test pulls nothing.
var caddyImages = []string{"caddy:2.11.9-alpine", "caddy:2-alpine"}

// TestVisitorAddressThroughCaddy: the visitor's address with the server's
// real Caddyfile (deploy/panel/iptvos) in front of the panel, as core.env
// trusts it (127.0.0.1 and ::1). Caddy runs in a container; stand-ins in it
// are the panel (it answers with the two headers Caddy hands on) and
// Cloudflare: a proxy that connects from one of Cloudflare's addresses, over
// IPv4 and over IPv6, and sets CF-Connecting-IP. A visitor who comes
// straight to the server and sets both headers itself connects from another
// address. Skipped without Docker or without the image.
func TestVisitorAddressThroughCaddy(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("no docker")
	}
	image := ""
	for _, im := range caddyImages {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err := exec.CommandContext(ctx, "docker", "image", "inspect", im).Run()
		cancel()
		if err == nil {
			image = im
			break
		}
	}
	if image == "" {
		t.Skip("no Caddy image here (nothing is pulled)")
	}
	lib, err := filepath.Abs("../../deploy/panel/iptvos")
	if err != nil {
		t.Fatal(err)
	}
	gen := exec.Command("bash", "-c", `. "$LIB"; caddyfile "" "" /c/play.pem`)
	gen.Env = append(os.Environ(), "IPTVOS_LIB_ONLY=1", "LIB="+lib)
	out, err := gen.Output()
	if err != nil {
		t.Fatalf("caddyfile: %v", err)
	}
	const admin = "admin unix//run/iptvos-caddy/admin.sock|0600"
	if !strings.Contains(string(out), admin) {
		t.Fatalf("the Caddyfile has no admin line:\n%s", out)
	}
	conf := strings.Replace(string(out), admin, "admin off", 1) + `
http://:8080 {
	respond "xff={header.X-Forwarded-For} cf={header.Cf-Connecting-Ip} host={host}"
}
http://:9001 {
	reverse_proxy 127.0.0.1:80 {
		header_up Cf-Connecting-Ip 203.0.113.9
		header_up Host panel.example.test
		transport http {
			local_address 173.245.48.7
		}
	}
}
http://:9002 {
	reverse_proxy [::1]:80 {
		header_up Cf-Connecting-Ip 2001:db8::77
		header_up Host panel.example.test
		transport http {
			local_address 2400:cb00::7
		}
	}
}
http://:9003 {
	reverse_proxy 127.0.0.1:80 {
		header_up X-Forwarded-For 173.245.48.7
		header_up Host panel.example.test
		transport http {
			local_address 198.51.100.4
		}
	}
}
`
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	run := exec.CommandContext(ctx, "docker", "run", "-i", "--rm", "--cap-add", "NET_ADMIN",
		"--sysctl", "net.ipv6.conf.all.disable_ipv6=0", "--sysctl", "net.ipv6.conf.lo.disable_ipv6=0", image, "sh", "-c", `
cat > /tmp/Caddyfile
ip addr add 173.245.48.7/32 dev lo && ip addr add 198.51.100.4/32 dev lo && ip -6 addr add 2400:cb00::7/128 dev lo || { echo NOADDR; exit 0; }
caddy start --adapter caddyfile --config /tmp/Caddyfile >/tmp/log 2>&1 || { cat /tmp/log; exit 1; }
for i in 1 2 3 4 5 6 7 8 9 10; do wget -qO- http://127.0.0.1:8080/ >/dev/null 2>&1 && break; sleep 0.5; done
get() { printf '%s => ' "$1"; shift; wget -qO- "$@" 2>&1; echo; }
get direct4 --header 'Host: panel.example.test' http://127.0.0.1/player_api.php
get direct6 --header 'Host: panel.example.test' 'http://[::1]/player_api.php'
get own --header 'Cf-Connecting-Ip: 203.0.113.9' --header 'X-Forwarded-For: 173.245.48.7' http://127.0.0.1:9003/player_api.php
get cloudflare4 --header 'X-Forwarded-For: 10.9.9.9' http://127.0.0.1:9001/player_api.php
get cloudflare6 http://127.0.0.1:9002/player_api.php
get stream http://127.0.0.1:9001/play/x
`)
	run.Stdin = strings.NewReader(conf)
	got, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("docker: %v\n%s", err, got)
	}
	if strings.Contains(string(got), "NOADDR") {
		t.Skipf("the container may not add addresses:\n%s", got)
	}

	if err := SetTrustedProxies("127.0.0.1,::1"); err != nil {
		t.Fatal(err)
	}
	defer SetTrustedProxies("")
	SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("173.245.48.0/20"), netip.MustParsePrefix("2400:cb00::/32")})
	defer SetEdgeNetworks(nil)
	SetEdgeHosts([]string{"panel.example.test"}, nil) // the panel found this name proxied: its word counts with the mode off too
	defer SetEdgeHosts(nil, nil)
	// what Caddy handed on, then who the panel takes the visitor for
	for _, c := range []struct {
		name, handed, want string
		via                bool
	}{
		{"direct4", "xff=127.0.0.1 cf=", "127.0.0.1", false},
		{"direct6", "xff=::1 cf=", "127.0.0.1", false},                    // the test's client is the server itself, a trusted address: the walk ends at the connection
		{"own", "xff=198.51.100.4 cf=203.0.113.9", "198.51.100.4", false}, // headers the sender set itself count for nothing
		{"cloudflare4", "xff=173.245.48.7 cf=203.0.113.9", "203.0.113.9", true},
		{"cloudflare6", "xff=2400:cb00::7 cf=2001:db8::77", "2001:db8::77", true},
		{"stream", "xff=173.245.48.7 cf=203.0.113.9", "203.0.113.9", true}, // the unbuffered routes too
	} {
		if !strings.Contains(string(got), c.name+" => "+c.handed+" host=panel.example.test\n") { // the name asked for arrives too
			t.Fatalf("%s: Caddy did not hand on %q:\n%s", c.name, c.handed, got)
		}
		for _, mode := range []bool{false, true} {
			SetEdgeMode(mode)
			r := httptest.NewRequest("GET", "/player_api.php", nil)
			r.RemoteAddr, r.Host = "127.0.0.1:5000", "panel.example.test"
			f := strings.Fields(c.handed)
			r.Header.Set("X-Forwarded-For", strings.TrimPrefix(f[0], "xff="))
			if cf := strings.TrimPrefix(f[1], "cf="); cf != "" {
				r.Header.Set("CF-Connecting-IP", cf)
			}
			if ip := ClientIP(r); ip != c.want || ViaEdge(r) != c.via {
				t.Errorf("%s, mode %v: visitor %s (through Cloudflare %v), want %s (%v)", c.name, mode, ip, ViaEdge(r), c.want, c.via)
			}
		}
	}
	SetEdgeMode(false)
}
