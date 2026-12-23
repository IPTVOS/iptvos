package streamlink

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestReadCaddyCertsStaging: a certificate from a CA's staging endpoint
// (Caddy's fallback after failures) is not one a player trusts: left out.
func TestReadCaddyCertsStaging(t *testing.T) {
	dir := t.TempDir()
	nb, na := time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
	for _, n := range []string{"real.example.test", "staged.example.test", "staged2.example.test"} {
		caddyCertFile(t, dir, n, nb, na)
	}
	le := filepath.Join(dir, "acme-v02.api.letsencrypt.org-directory")
	for n, issuer := range map[string]string{"staged.example.test": "acme-staging-v02.api.letsencrypt.org-directory",
		"staged2.example.test": "ACME-Staging.example.test-directory"} {
		if err := os.MkdirAll(filepath.Join(dir, issuer), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(le, n), filepath.Join(dir, issuer, n)); err != nil {
			t.Fatal(err)
		}
	}
	got := readCaddyCerts(dir)
	if _, ok := got["real.example.test"]; !ok || len(got) != 1 {
		t.Fatalf("certificates: %v", got)
	}
}

// mainEngine is an engine with Main (id 1) and its list, for the HTTPS
// sites without a database.
func mainEngine(t *testing.T, dataDir string, rows ...PlayAddress) *Engine {
	e := &Engine{o: Options{DataDir: dataDir, CaddyCertDir: t.TempDir()},
		servers: map[uint32]Server{1: {ID: 1, Role: RoleMain, Status: StatusActive}},
		addrs:   map[uint32][]PlayAddress{1: rows}, live: map[uint32]*lbLive{}}
	e.cs.domains = []string{"play.example.test"}
	return e
}

func mainRow(id int, name, state, step string, failing *time.Time) PlayAddress {
	return PlayAddress{ID: id, URL: "http://" + name, Enabled: true, TLS: true, State: state, FailedStep: step, FailingSince: failing}
}

// TestMainSitesPlayAndGrace: a name of the play certificate never becomes
// one of Caddy's sites (Caddy serves it with the play certificate) and its
// view says so, with HTTPS from the agent's play certificate and no alarm;
// a name that has its site keeps it through a failing DNS check for
// mainDNSGrace without a certificate, then loses it; back within the hour,
// its since time is the old one; a restart keeps the sites from the file.
func TestMainSitesPlayAndGrace(t *testing.T) {
	data := t.TempDir()
	t0 := time.Now().Add(-3 * time.Hour)
	ok := mainRow(1, "ok.example.test", AddrOK, "", nil)
	play := mainRow(2, "play.example.test", AddrOK, "", nil)
	dns := mainRow(3, "dns.example.test", AddrOK, "", nil)
	never := mainRow(4, "never.example.test", AddrFailed, StepDNS, &t0) // failing from the start: never a site
	e := mainEngine(t, data, ok, play, dns, never)
	sites := func() string {
		b, _ := os.ReadFile(filepath.Join(data, MainSitesFile))
		return strings.Join(strings.Fields(strings.ReplaceAll(string(b), mainSitesHeader, "")), " ")
	}
	since := func(n string) time.Time {
		e.mainTLS.mu.Lock()
		defer e.mainTLS.mu.Unlock()
		return e.mainTLS.https[n]
	}
	e.writeMainSitesAt(t0)
	if got := sites(); got != "dns.example.test ok.example.test" {
		t.Fatalf("sites: %q", got)
	}
	// the play name: "play", HTTPS from the agent's play certificate, no alarm
	e.live[1] = &lbLive{rep: uplink.Report{Cert: &uplink.CertInfo{Names: []string{"play.example.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour)}}}
	if v := e.mainCertView(play, time.Now(), []string{"play.example.test"}); v == nil || v.State != "play" {
		t.Fatalf("the play name's view: %+v", v)
	}
	e.mu.Lock()
	https := e.servesHTTPS(1, "play.example.test", time.Now())
	issues := e.mainCertIssues(time.Now())
	e.mu.Unlock()
	if !https {
		t.Fatal("no HTTPS for the play name")
	}
	for _, is := range issues {
		if strings.Contains(is.Args["names"], "play.example.test") {
			t.Fatalf("an alarm for the play name: %+v", is)
		}
	}

	// dns.example.test's DNS fails: kept for the hour, no certificate needed
	fail := t0.Add(time.Minute)
	e.addrs[1][2] = mainRow(3, "dns.example.test", AddrFailed, StepDNS, &fail)
	e.writeMainSitesAt(t0.Add(50 * time.Minute))
	if got := sites(); got != "dns.example.test ok.example.test" || !since("dns.example.test").Equal(t0) {
		t.Fatalf("within the grace: %q since %v", got, since("dns.example.test"))
	}
	// a restart within the hour: the file's sites stand
	e2 := mainEngine(t, data, e.addrs[1]...)
	e2.writeMainSitesAt(t0.Add(55 * time.Minute))
	if got := sites(); got != "dns.example.test ok.example.test" {
		t.Fatalf("after a restart: %q", got)
	}
	// past the hour: gone
	e.writeMainSitesAt(fail.Add(mainDNSGrace + time.Minute))
	if got := sites(); got != "ok.example.test" {
		t.Fatalf("past the grace: %q", got)
	}
	// back within the hour: the old since
	e.addrs[1][2] = mainRow(3, "dns.example.test", AddrOK, "", nil)
	e.writeMainSitesAt(fail.Add(mainDNSGrace + 10*time.Minute))
	if got := sites(); got != "dns.example.test ok.example.test" || !since("dns.example.test").Equal(t0) {
		t.Fatalf("back: %q since %v", got, since("dns.example.test"))
	}
}

// TestMainPortHairpin: a Main name whose DNS points at the server, whose
// public address does not answer from the server itself (NAT without
// hairpin), passes when Caddy listens on the host's port 80, with a
// remark; without Caddy there, and for a load balancer, port 80 fails.
func TestMainPortHairpin(t *testing.T) {
	closed := listen(t, "127.0.0.1:0")
	closedAddr := closed.Addr().String()
	closed.Close()
	local := listen(t, "127.0.0.1:0")
	defer local.Close()
	go func() {
		for {
			c, err := local.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	dns := testDNS{"tv.example.test": {"127.0.0.1"}}
	e := &Engine{o: Options{LookupHost: dns.lookup, MainHTTPAddr: closedAddr, MainLocalHTTP: local.Addr().String()}}
	tg := addrTarget{a: PlayAddress{URL: "http://tv.example.test", Enabled: true, TLS: true}, main: true,
		ips: map[netip.Addr]bool{netip.MustParseAddr("127.0.0.1"): true}}
	step, err := e.checkAddr(context.Background(), tg)
	var note addrNote
	if step != "" || !errors.As(err, &note) || !strings.Contains(string(note), "hairpin") {
		t.Fatalf("Main behind NAT: %q %v", step, err)
	}
	e.o.MainLocalHTTP = closedAddr
	if step, err := e.checkAddr(context.Background(), tg); step != StepPort || err == nil {
		t.Fatalf("no Caddy on the host: %q %v", step, err)
	}
	e.o.MainLocalHTTP = local.Addr().String()
	tg.main = false
	tg.a.URL = "http://tv.example.test:" + strings.Split(closedAddr, ":")[1]
	if step, err := e.checkAddr(context.Background(), tg); step != StepPort || err == nil {
		t.Fatalf("a load balancer: %q %v", step, err)
	}
}
