package streamlink

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestMainNamesAndMAGOverCaddy (owner, 19 Dec 2026): Main's own names with
// the panel server's real Caddyfile in front (deploy/panel/iptvos, a local
// Caddy with its own CA instead of Let's Encrypt). A name with its
// certificate on gets its HTTPS site once its DNS check passed (the panel's
// file, the host's main_sites, render), one with the certificate off stays
// HTTP only and never reaches Caddy's list; Main hands out HTTPS only once
// Caddy holds the certificate. A MAG box over HTTP through Caddy – portal
// handshake, create_link, the panel's stream redirect, the stream from
// Main's agent – meets no https:// link, no HSTS header and no redirect to
// HTTPS; the same box with an https:// portal URL is served and its links
// stay HTTP; a browser on HTTPS gets HTTPS.
func TestMainNamesAndMAGOverCaddy(t *testing.T) {
	bin := localCaddy(t)
	if bin == "" {
		t.Skip("no Caddy (IPTVOS_CADDY_BIN, or IPTVOS_THIRDPARTY_CACHE as in the local CI)")
	}
	if err := clientip.SetTrustedProxies("127.0.0.1,::1"); err != nil { // Caddy in front, as core.env says
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientip.SetTrustedProxies("") })
	caddyData := t.TempDir()
	p := caddyPorts{HTTP: freePort(t), HTTPS: freePort(t)}
	dns := testDNS{"tv1.example.test": {"127.0.0.1"}, "tv2.example.test": {"127.0.0.1"}}
	r, m := newMainRig(t, nil, func(o *Options) {
		o.LookupHost, o.AddrEvery = dns.lookup, 200*time.Millisecond
		o.MainHTTPAddr = "127.0.0.1:" + p.HTTP
		o.CaddyCertDir = filepath.Join(caddyData, "caddy", "certificates")
	})
	// Caddy's upstreams: the panel's player routes, Main's agent, its ACME listener
	panel := listen(t, "127.0.0.1:0")
	psrv := &http.Server{Handler: r.xc}
	go psrv.Serve(panel)
	t.Cleanup(func() { psrv.Close() })
	acme := listen(t, "127.0.0.1:0")
	go http.Serve(acme, http.NotFoundHandler())
	t.Cleanup(func() { acme.Close() })
	p.Panel, p.Agent, p.ACME = panel.Addr().String(), m.proxy, acme.Addr().String()
	caddyfile := func(mains string) string {
		return testCaddyfile(hostCmd(t, t.TempDir(), `CADDY_MAIN_SITES="`+mains+`" caddyfile "" "" /c/play.pem`), p)
	}
	stop := startCaddy(t, bin, caddyfile(""), caddyData, p.HTTP)

	ch := r.newLiveChannel(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	waitUntil(t, "Main connected", 10*time.Second, func() bool { return r.servers()[m.id].Connected })
	waitUntil(t, "Main carries the channel", 10*time.Second, func() bool {
		pl, ok := r.plan(ch)
		return carries(m.testLB, ch) && ok && pl.Source == m.id
	})

	// two names: tv1 with its certificate (and the panel), tv2 HTTP only
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", m.id), map[string]any{"addresses": []map[string]any{
		{"url": "tv1.example.test", "enabled": true, "panel": true}, {"url": "tv2.example.test", "enabled": true, "tls": false},
	}}, nil); c != http.StatusOK {
		t.Fatalf("Main's names: %d", c)
	}
	r.addrState(m.id, "http://tv1.example.test", AddrOK)
	r.addrState(m.id, "http://tv2.example.test", AddrOK)
	sites := filepath.Join(r.e.o.DataDir, MainSitesFile)
	waitUntil(t, "the panel lists tv1 for HTTPS", 5*time.Second, func() bool {
		b, _ := os.ReadFile(sites)
		return strings.Contains(string(b), "\ntv1.example.test\n")
	})
	if b, _ := os.ReadFile(sites); strings.Contains(string(b), "tv2") {
		t.Fatalf("a name without a certificate reached Caddy's list:\n%s", b)
	}
	httpsFor := func(host string) bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return r.e.servesHTTPS(m.id, host, time.Now())
	}
	if httpsFor("tv1.example.test") {
		t.Fatal("HTTPS handed out before Caddy holds a certificate")
	}
	// the host renders the panel's list (render_caddy) and reloads Caddy
	mains := strings.TrimSpace(hostCmd(t, t.TempDir(), `main_sites < "`+sites+`" | tr '\n' ' '`))
	if mains != "tv1.example.test" {
		t.Fatalf("main_sites: %q", mains)
	}
	stop()
	startCaddy(t, bin, caddyfile(mains), caddyData, p.HTTP)
	waitUntil(t, "Caddy's certificate for tv1, seen by the panel", 20*time.Second, func() bool { return httpsFor("tv1.example.test") })
	if httpsFor("tv2.example.test") {
		t.Fatal("HTTPS for a name without a certificate")
	}
	v, _ := r.e.Addresses(m.id)
	if c := v.Addresses[0].Cert; c == nil || c.State != "ok" || c.NotAfter == nil || v.Addresses[1].Cert == nil || v.Addresses[1].Cert.State != "off" {
		t.Fatalf("certificates: %s", mustJSON(t, v.Addresses))
	}

	// a MAG box over HTTP through Caddy
	const mac = "00:1A:79:00:00:42"
	if old, err := r.st.DeviceByMAC(r.ctx, mac); err == nil {
		_, _ = r.st.DeleteUser(r.ctx, old.UserID)
	}
	u, err := r.st.CreateUser(r.ctx, store.NewUser{Username: "magline", Status: "active", MaxConnections: 3, Kind: "mag", MACs: []string{mac}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.DeleteUser(context.Background(), u.ID) })
	web := r.line("webline", "secret-web", 3)
	tok, err := r.st.EnsurePortalToken(r.ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	cl := caddyClient(p)
	const mag = "Mozilla/5.0 (QtEmbedded; U; Linux; C) AppleWebKit/533.3 (KHTML, like Gecko) MAG200 stbapp ver: 2 rev: 250 Safari/533.3"
	clean := func(what string, resp *http.Response, body []byte) {
		t.Helper()
		if h := resp.Header.Get("Strict-Transport-Security"); h != "" {
			t.Fatalf("%s: HSTS %q", what, h)
		}
		if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, "https:") {
			t.Fatalf("%s: redirected to HTTPS: %s", what, loc)
		}
		if body != nil && strings.Contains(string(body), "https:") {
			t.Fatalf("%s: an https link: %s", what, body)
		}
	}
	get := func(what, u string, hdr map[string]string, n int64) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("User-Agent", mag)
		req.Header.Set("Cookie", "mac="+url.QueryEscape(mac)+"; stb_lang=en; timezone=Europe%2FBerlin")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, n))
		return resp, b
	}
	bearer := ""
	portal := func(base string) func(q string) map[string]any {
		bearer = ""
		call := func(q string) map[string]any {
			t.Helper()
			hdr := map[string]string{}
			if bearer != "" {
				hdr["Authorization"] = "Bearer " + bearer
			}
			resp, b := get(q, base+"/s/"+tok+"/portal.php?"+q+"&JsHttpRequest=1-xml", hdr, 1<<20)
			clean(base+" "+q, resp, nil)
			var out struct {
				JS map[string]any `json:"js"`
			}
			if err := json.Unmarshal(b, &out); err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("portal %s: %d %s", q, resp.StatusCode, b)
			}
			return out.JS
		}
		js := call("type=stb&action=handshake")
		bearer, _ = js["token"].(string)
		if bearer == "" {
			t.Fatalf("handshake: %v", js)
		}
		if js = call("type=stb&action=get_profile&sn=TEST0042&stb_type=MAG250&device_id=test-dev-42"); js["status"] != float64(0) {
			t.Fatalf("get_profile: %v", js)
		}
		return call
	}
	for _, base := range []string{"http://tv1.example.test", "https://tv1.example.test"} { // a portal URL typed with https:// keeps working
		call := portal(base)
		js := call(fmt.Sprintf("type=itv&action=create_link&cmd=%s", url.QueryEscape(fmt.Sprintf("ffrt http://localhost/ch/%d.ts", ch))))
		cmd, _ := js["cmd"].(string)
		link, ok := strings.CutPrefix(cmd, "ffrt ")
		if !ok || !strings.HasPrefix(link, "http://tv1.example.test/") || strings.Contains(cmd, "https") {
			t.Fatalf("%s: create_link: %v", base, js)
		}
		// the box plays it (the panel's link redirects to Main's address):
		// through Caddy to Main's agent
		resp, b := get("the stream", link, nil, 188*4)
		clean("the stream", resp, nil)
		for hop := 0; resp.StatusCode == http.StatusFound && hop < 3; hop++ { // the panel's, then the agent's session
			cur, _ := url.Parse(link)
			next, err := cur.Parse(resp.Header.Get("Location")) // the agent's is relative: the same scheme and name
			if err != nil {
				t.Fatal(err)
			}
			loc := next.String()
			if !strings.HasPrefix(loc, "http://tv1.example.test/live/") {
				t.Fatalf("%s: redirect %d: %q", base, hop, loc)
			}
			link = loc
			resp, b = get("the stream", link, nil, 188*4)
			clean("the stream", resp, nil)
		}
		if resp.StatusCode != http.StatusOK || len(b) < 188 || b[0] != 0x47 {
			t.Fatalf("%s: the stream %s: %d %x", base, link, resp.StatusCode, b[:min(len(b), 8)])
		}
		// the panel's stream path (a box's own link): redirected to Main's
		// HTTP address
		resp, b = get("the panel's redirect", fmt.Sprintf("%s/live/%s/%s/%d.ts", base, u.Username, bearer, ch), nil, 1024)
		clean("the panel's redirect", resp, b)
		if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !strings.HasPrefix(loc, "http://tv1.example.test/live/") {
			t.Fatalf("%s: the panel's redirect: %d %q", base, resp.StatusCode, loc)
		}
		// the session outlives the connection (a reconnect takes it, or it
		// idles out after a minute): Main's report lists it, then the
		// operator's kick ends it, so the next round starts without it
		var sids []string
		waitUntil(t, "Main reports the box's session", 10*time.Second, func() bool {
			r.e.mu.Lock()
			defer r.e.mu.Unlock()
			sids = sids[:0]
			for _, s := range r.e.live[m.id].rep.Sessions {
				if s.Line == uint64(u.ID) {
					sids = append(sids, s.Session)
				}
			}
			return len(sids) > 0
		})
		for _, sid := range sids {
			if err := r.e.Kick(m.id, sid); err != nil {
				t.Fatalf("kick %s: %v", sid, err)
			}
		}
		waitUntil(t, "the box's session ends", 10*time.Second, func() bool { return r.servers()[m.id].Sessions == 0 })
	}
	// the player API over HTTP: no https anywhere
	resp, b := get("player_api", fmt.Sprintf("http://tv2.example.test/player_api.php?username=%s&password=%s", web.Username, "secret-web"), nil, 1<<20)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"server_protocol":"http"`) {
		t.Fatalf("player_api: %d %s", resp.StatusCode, b)
	}
	clean("player_api", resp, nil)
	// a browser on HTTPS gets HTTPS (tv1 has its certificate)
	browser := map[string]string{"User-Agent": "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0", "Sec-Fetch-Mode": "navigate", "Cookie": ""}
	resp, _ = get("a browser", fmt.Sprintf("https://tv1.example.test/live/%s/%s/%d.ts", web.Username, "secret-web", ch), browser, 1024)
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !strings.HasPrefix(loc, "https://tv1.example.test/live/") {
		t.Fatalf("a browser on HTTPS: %d %q", resp.StatusCode, loc)
	}
	if h := resp.Header.Get("Strict-Transport-Security"); h != "" {
		t.Fatalf("HSTS on HTTPS: %q", h)
	}
}
