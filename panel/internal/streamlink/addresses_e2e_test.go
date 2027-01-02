package streamlink

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// testDNS answers the play addresses' checks: names → addresses.
type testDNS map[string][]string

// testDNSMu: the address round looks names up while a test adds some.
var testDNSMu sync.Mutex

func (d testDNS) set(host string, addrs ...string) {
	testDNSMu.Lock()
	defer testDNSMu.Unlock()
	d[host] = addrs
}

func (d testDNS) lookup(_ context.Context, host string) ([]string, error) {
	testDNSMu.Lock()
	defer testDNSMu.Unlock()
	if a, ok := d[host]; ok {
		return a, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// testCountry is the rigs' GeoIP: 192.0.2.0/24 is Germany, the rest unknown.
func testCountry(ip string) string {
	if strings.HasPrefix(ip, "192.0.2.") {
		return "DE"
	}
	return ""
}

// resellerAccount makes a reseller account (the first group) and returns its id.
func (r *rig) resellerAccount(name string, parent int64) int64 {
	r.t.Helper()
	var id int64
	var p any
	if parent != 0 {
		p = parent
	}
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO admins (username, email, password, role, group_id, parent_id)
		VALUES ($1, $1 || '@example.com', 'x', 'reseller', (SELECT min(id) FROM reseller_groups), $2) RETURNING id`, name, p).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM admins WHERE id = $1`, id) })
	return id
}

// redirectHost is the host:port and path prefix of a panel redirect.
func redirectHost(t *testing.T, loc string) string {
	t.Helper()
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("redirect %q: %v", loc, err)
	}
	return u.Host
}

// addrState waits for an address's check.
func (r *rig) addrState(id uint32, u, want string) PlayAddress {
	r.t.Helper()
	var got PlayAddress
	waitUntil(r.t, u+" "+want, 15*time.Second, func() bool {
		v, err := r.e.Addresses(id)
		if err != nil {
			return false
		}
		for _, a := range v.Addresses {
			if a.URL == u {
				got = a
				return a.State == want
			}
		}
		return false
	})
	return got
}

// TestPlayAddresses (#190): today's play address is the first entry; a
// line's reseller gets its own domain, a viewer from a country the domain
// of that country, everyone else the general addresses by the server's
// distribution (failover, round robin); a failing address is skipped and
// is a server issue; a reseller's own domain goes live only after its
// check; the server form's play address is the first entry.
func TestPlayAddresses(t *testing.T) {
	dns := testDNS{"localhost": {"127.0.0.1"}}
	r := newRig(t, func(o *Options) {
		o.Country, o.LookupHost, o.AddrEvery = testCountry, dns.lookup, 200*time.Millisecond
	})
	reseller := r.resellerAccount(fmt.Sprintf("res%d", time.Now().UnixNano()%1e6), 0)
	sub := r.resellerAccount(fmt.Sprintf("sub%d", time.Now().UnixNano()%1e6), reseller)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("addr-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })

	lb := r.addServer("addresses")
	waitUntil(t, "connected", 10*time.Second, func() bool { return r.servers()[lb.id].Connected })
	_, port, _ := net.SplitHostPort(lb.v4)
	first := "http://" + lb.v4
	// the migration's rule: the play address is the first entry
	waitUntil(t, "first address", 5*time.Second, func() bool {
		v, _ := r.e.Addresses(lb.id)
		return len(v.Addresses) == 1 && v.Addresses[0].URL == first && v.Distribution == AddrFailover
	})
	v, _ := r.e.Addresses(lb.id)
	firstID := v.Addresses[0].ID

	dns.set("de.example.test", "127.0.0.1")
	dns.set("res.example.test", "127.0.0.1")
	dns.set("bad.example.test", "203.0.113.7") // not this server
	list := []map[string]any{
		{"id": firstID, "url": first, "enabled": true},
		{"url": "http://LOCALHOST:" + port + "/", "enabled": true},
		{"url": "http://de.example.test:" + port, "enabled": true, "countries": []string{"de"}},
		{"url": "http://res.example.test:" + port, "enabled": true, "reseller_id": reseller},
		{"url": "http://bad.example.test:" + port, "enabled": true, "countries": []string{"FR"}},
	}
	bad := []map[string]any{
		{"url": "ftp://x.example.test", "enabled": true},
		{"url": "http://x.example.test/path", "enabled": true},
		{"url": "http://x.example.test", "enabled": true, "countries": []string{"Germany"}},
		{"url": "http://x.example.test", "enabled": true, "reseller_id": reseller, "countries": []string{"DE"}},
	}
	for _, b := range bad {
		if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id), map[string]any{"addresses": []any{b}}, nil); c != http.StatusBadRequest {
			t.Fatalf("%v accepted: %d", b, c)
		}
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id),
		map[string]any{"addresses": []any{list[0], list[0]}}, nil); c != http.StatusConflict {
		t.Fatalf("an address twice: %d", c)
	}
	var out AddressesView
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id), map[string]any{"distribution": "failover",
		"addresses": list}, &out); c != http.StatusOK {
		t.Fatalf("set addresses: %d", c)
	}
	if len(out.Addresses) != 5 || out.Addresses[1].URL != "http://localhost:"+port || out.Addresses[2].Countries[0] != "DE" ||
		out.Addresses[0].ID != firstID {
		t.Fatalf("stored: %+v", out.Addresses)
	}
	r.addrState(lb.id, "http://localhost:"+port, AddrOK)
	r.addrState(lb.id, "http://de.example.test:"+port, AddrOK)
	failed := r.addrState(lb.id, "http://bad.example.test:"+port, AddrFailed)
	if failed.FailedStep != StepDNS || !strings.Contains(failed.LastError, "203.0.113.7") || failed.FailingSince == nil {
		t.Fatalf("bad address: %+v", failed)
	}
	// a server issue for it
	waitUntil(t, "address issue", 5*time.Second, func() bool {
		for _, is := range r.servers()[lb.id].Issues {
			if is.Kind == IssueAddress && is.Args["addr"] == "http://bad.example.test:"+port && is.Args["step"] == StepDNS {
				return true
			}
		}
		return false
	})

	u := r.line(fmt.Sprintf("addr%d", time.Now().UnixNano()%1e6), "pw-one", 0)
	play := func(ip string) string {
		t.Helper()
		code, loc := r.panelPlay(u.Username, "pw-one", ch, ip)
		if code != http.StatusFound {
			t.Fatalf("play from %s: %d", ip, code)
		}
		return redirectHost(t, loc)
	}
	waitUntil(t, "the channel on the server", 10*time.Second, func() bool {
		code, _ := r.panelPlay(u.Username, "pw-one", ch, "198.51.100.1")
		return code == http.StatusFound
	})
	// everyone: the first healthy general address (failover)
	for range 3 {
		if h := play("198.51.100.1"); h != lb.v4 {
			t.Fatalf("general viewer got %s", h)
		}
	}
	// a viewer from Germany: the German address
	if h := play("192.0.2.10"); h != "de.example.test:"+port {
		t.Fatalf("German viewer got %s", h)
	}
	// the line's reseller: its address, also for a line of an account below it
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE users SET owner_id = $2 WHERE id = $1`, u.ID, sub); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the line's owner", 5*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return r.e.lineOwner[u.ID] == sub
	})
	if h := play("192.0.2.10"); h != "res.example.test:"+port {
		t.Fatalf("reseller's viewer got %s", h)
	}
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE users SET owner_id = NULL WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the line without owner", 5*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		_, ok := r.e.lineOwner[u.ID]
		return !ok
	})

	// round robin over the healthy general addresses
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id), map[string]any{"distribution": "round_robin",
		"addresses": out.Addresses}, nil); c != http.StatusOK {
		t.Fatalf("round robin: %d", c)
	}
	seen := map[string]int{}
	for range 4 {
		seen[play("198.51.100.1")]++
	}
	if seen[lb.v4] != 2 || seen["localhost:"+port] != 2 {
		t.Fatalf("round robin: %v", seen)
	}
	// a switched-off address is skipped
	off := out.Addresses
	off[1].Enabled = false
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id), map[string]any{"distribution": "round_robin",
		"addresses": off}, nil); c != http.StatusOK {
		t.Fatalf("switch off: %d", c)
	}
	for range 3 {
		if h := play("198.51.100.1"); h != lb.v4 {
			t.Fatalf("switched off address used: %s", h)
		}
	}

	// a viewer plays through a second address of the server
	off[1].Enabled = true
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id), map[string]any{"distribution": "failover",
		"addresses": []PlayAddress{off[1], off[0], off[2], off[3], off[4]}}, nil); c != http.StatusOK {
		t.Fatalf("reorder: %d", c)
	}
	waitUntil(t, "play_url follows the first address", 5*time.Second, func() bool {
		s, err := r.e.d.server(r.ctx, lb.id)
		return err == nil && s.PlayURL == "http://localhost:"+port
	})
	_, loc := r.panelPlay(u.Username, "pw-one", ch, "127.0.0.1")
	if !strings.HasPrefix(loc, "http://localhost:"+port+"/live/") {
		t.Fatalf("reordered: %q", loc)
	}
	resp, err := http.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1880)
	_, err = io.ReadFull(resp.Body, b)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("play through the second address: %d %v", resp.StatusCode, err)
	}

	// the server form's play address replaces the first entry
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", lb.id), map[string]any{"name": "addresses",
		"play_url": first, "relay_addr": lb.relay}, nil); c != http.StatusNoContent {
		t.Fatalf("server form: %d", c)
	}
	waitUntil(t, "first entry replaced", 5*time.Second, func() bool {
		v, _ := r.e.Addresses(lb.id)
		return len(v.Addresses) == 5 && v.Addresses[0].URL == first
	})

	// Main has a list too (maindomains.go): its rows are http://name, the
	// panel mark is Main's only, a certificate can be switched off; an
	// address of a load balancer without a certificate is HTTP
	m, err := r.e.d.createMain(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mv AddressesView
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", m.ID), map[string]any{"addresses": []map[string]any{
		{"url": "https://Main1.Example.Test", "enabled": true, "panel": true},
		{"url": "main2.example.test", "enabled": true, "tls": false},
	}}, &mv); c != http.StatusOK || len(mv.Addresses) != 2 || mv.Addresses[0].URL != "http://main1.example.test" || !mv.Addresses[0].Panel ||
		!mv.Addresses[0].TLS || mv.Addresses[1].URL != "http://main2.example.test" || mv.Addresses[1].TLS || mv.Addresses[1].Cert == nil ||
		mv.Addresses[1].Cert.State != "off" {
		t.Fatalf("Main's list: %d %s", c, mustJSON(t, mv))
	}
	if known, panel := r.e.MainHost("MAIN1.example.test:443"); !known || !panel {
		t.Fatalf("Main's panel name: %v %v", known, panel)
	}
	if known, panel := r.e.MainHost("main2.example.test"); !known || panel {
		t.Fatalf("Main's name for viewers: %v %v", known, panel)
	}
	if known, _ := r.e.MainHost("127.0.0.1"); known {
		t.Fatal("an IP address is never Main's alone")
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id), map[string]any{"addresses": []map[string]any{
		{"id": firstID, "url": first, "enabled": true, "panel": true}}}, nil); c != http.StatusBadRequest {
		t.Fatalf("a load balancer's address for the panel: %d", c)
	}
	var lv AddressesView
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id), map[string]any{"addresses": []map[string]any{
		{"id": firstID, "url": first, "enabled": true}, {"url": "https://plain.example.test:" + port, "enabled": true, "tls": false}}}, &lv); c != http.StatusOK ||
		len(lv.Addresses) != 2 || lv.Addresses[1].URL != "http://plain.example.test:"+port || lv.Addresses[1].TLS || lv.Addresses[1].Cert.State != "off" {
		t.Fatalf("an address without a certificate: %d %s", c, mustJSON(t, lv))
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
