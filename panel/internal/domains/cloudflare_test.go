package domains

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// fakeCloudflare stands in front of the panel like Cloudflare's proxy and
// the local proxy together: it passes requests on with the visitor's address
// in CF-Connecting-IP, or does what a zone's settings make Cloudflare do.
type fakeCloudflare struct {
	origin     http.Handler
	hop        string                 // the address the panel sees the request from
	flexible   bool                   // encryption mode Flexible: HTTPS from the visitor, HTTP to the server
	forceHTTPS bool                   // Always Use HTTPS
	status     int                    // Cloudflare's own error for every request (525, 522, …)
	challenge  func(path string) bool // a visitor check in front of these paths
	block      func(path string) bool // refused with 403
	cache      string                 // "" | "override" (cache everything, its own lifetime) | "respect" (cache everything, the server's headers count) | "no-query" (override, and the address without its query)
	rocket     bool                   // Rocket Loader
	email      bool                   // Email Address Obfuscation
	acme       string                 // "" | "challenge": what happens to /.well-known/acme-challenge/
	noVisitor  bool                   // the managed transform "Remove visitor IP headers"
	delay      time.Duration          // how long every answer takes
	mu         *sync.Mutex            // set where requests come side by side
	stored     map[string]*httptest.ResponseRecorder
}

func (f *fakeCloudflare) lock()   { f.mu.Lock() }
func (f *fakeCloudflare) unlock() { f.mu.Unlock() }

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	time.Sleep(f.delay)
	w.Header().Set("Server", "cloudflare")
	w.Header().Set("Cf-Ray", "0000000000000000-TST")
	acme := strings.HasPrefix(r.URL.Path, "/.well-known/acme-challenge/")
	switch {
	case f.status != 0:
		w.WriteHeader(f.status)
		return
	case f.forceHTTPS && r.TLS == nil:
		http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
		return
	case acme && f.acme == "challenge", f.challenge != nil && f.challenge(r.URL.Path):
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
		return
	case f.block != nil && f.block(r.URL.Path):
		w.WriteHeader(http.StatusForbidden)
		return
	}
	key := r.URL.RequestURI()
	if f.cache == "no-query" {
		key = r.URL.Path
	}
	f.lock()
	hit := f.stored[key]
	f.unlock()
	if hit != nil {
		for k, v := range hit.Header() {
			w.Header()[k] = v
		}
		w.Header().Set("Cf-Cache-Status", "HIT")
		w.Header().Set("Age", "7")
		w.WriteHeader(hit.Code)
		_, _ = w.Write(hit.Body.Bytes())
		return
	}
	in := r.Clone(r.Context())
	in.RemoteAddr = "127.0.0.1:40000" // the local proxy
	in.TLS = nil
	in.Header.Set("X-Forwarded-For", f.hop)
	if !f.noVisitor {
		in.Header.Set("CF-Connecting-IP", "203.0.113.77")
	}
	proto := "http"
	if r.TLS != nil && !f.flexible {
		proto = "https"
	}
	in.Header.Set("X-Forwarded-Proto", proto)
	rec := httptest.NewRecorder()
	f.origin.ServeHTTP(rec, in)
	cc := rec.Header().Get("Cache-Control")
	if f.cache == "override" || f.cache == "no-query" || f.cache == "respect" && !strings.Contains(cc, "no-store") && !strings.Contains(cc, "private") {
		f.lock()
		if f.stored == nil {
			f.stored = map[string]*httptest.ResponseRecorder{}
		}
		f.stored[key] = rec
		f.unlock()
	}
	body := rec.Body.String()
	if f.rocket {
		body = strings.Replace(body, `<script src=`, `<script src="/cdn-cgi/scripts/7d0fa10a/cloudflare-static/rocket-loader.min.js" data-cf-settings="x"></script><script type="x-text/javascript" src=`, 1)
	}
	if f.email {
		body = strings.Replace(body, `<a href="mailto:check@example.com">check@example.com</a>`, `<a href="/cdn-cgi/l/email-protection#00"><span class="__cf_email__">[email&#160;protected]</span></a>`, 1)
	}
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.Header().Set("Cf-Cache-Status", "DYNAMIC")
	w.WriteHeader(rec.Code)
	_, _ = w.Write([]byte(body))
}

// TestCheckCloudflare: each fault a zone's settings can cause is found, with
// a fake Cloudflare in front of the panel's own answer.
func TestCheckCloudflare(t *testing.T) {
	const cdn, main = "104.16.0.9", "203.0.113.5"
	if err := clientip.SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	defer clientip.SetTrustedProxies("")
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")})
	defer clientip.SetEdgeNetworks(nil)
	api := func(p string) bool { return strings.HasSuffix(p, ".php") }
	for name, c := range map[string]struct {
		cf      fakeCloudflare
		ips     []string
		noTLS   bool     // Cloudflare has no certificate for the name
		want    []string // the findings that are not "ok", as key or key:arg=value
		wantOK  []string
		wantNot []string
	}{
		"all in order":                        {cf: fakeCloudflare{}, wantOK: []string{"ssl_ok", "http_ok", "apps_ok", "cache_ok", "pages_ok"}},
		"not through Cloudflare":              {ips: []string{main}, want: []string{"not_proxied"}},
		"half through Cloudflare":             {ips: []string{cdn, main}, want: []string{"not_proxied"}},
		"mode Flexible":                       {cf: fakeCloudflare{flexible: true}, want: []string{"ssl_flexible"}, wantNot: []string{"ssl_ok"}},
		"no certificate here (525)":           {cf: fakeCloudflare{status: 525}, want: []string{"ssl_origin:code=525"}},
		"certificate not valid (526)":         {cf: fakeCloudflare{status: 526}, want: []string{"ssl_origin:code=526"}},
		"server not reached (522)":            {cf: fakeCloudflare{status: 522}, want: []string{"unreachable:code=522"}},
		"no certificate at Cloudflare":        {noTLS: true, want: []string{"edge_cert"}},
		"Always Use HTTPS":                    {cf: fakeCloudflare{forceHTTPS: true}, want: []string{"https_forced"}, wantOK: []string{"ssl_ok", "apps_ok"}, wantNot: []string{"acme_blocked", "http_ok"}},
		"certificate check stopped":           {cf: fakeCloudflare{acme: "challenge"}, want: []string{"acme_blocked:how=challenge"}},
		"visitor check for everything":        {cf: fakeCloudflare{challenge: func(string) bool { return true }}, want: []string{"challenge"}, wantNot: []string{"ssl_ok", "cache_ok"}},
		"visitor check for the player API":    {cf: fakeCloudflare{challenge: api}, want: []string{"challenge:paths=/player_api.php, /get.php, /xmltv.php, /c/portal.php"}, wantOK: []string{"ssl_ok"}, wantNot: []string{"apps_ok"}},
		"a rule that blocks the portal":       {cf: fakeCloudflare{block: func(p string) bool { return strings.HasPrefix(p, "/c/") }}, want: []string{"challenge:paths=/c/portal.php"}},
		"cache everything, own lifetime":      {cf: fakeCloudflare{cache: "override"}, want: []string{"cached:status=HIT"}, wantNot: []string{"cache_ok"}},
		"cache without the query":             {cf: fakeCloudflare{cache: "no-query"}, want: []string{"cached:age=7"}},
		"cache everything, our headers count": {cf: fakeCloudflare{cache: "respect"}, wantOK: []string{"cache_ok"}},
		"Rocket Loader":                       {cf: fakeCloudflare{rocket: true}, want: []string{"html_changed:what=rocket_loader"}, wantNot: []string{"pages_ok"}},
		"e-mail obfuscation":                  {cf: fakeCloudflare{email: true}, want: []string{"html_changed:what=email_obfuscation"}},
		"the visitor's address taken out":     {cf: fakeCloudflare{noVisitor: true}, want: []string{"no_visitor_ip"}},
		"a network the panel does not know":   {cf: fakeCloudflare{hop: "198.41.128.1"}, want: []string{"networks_old"}},
	} {
		s := New(nil, "https://panel.example.com")
		if c.ips == nil {
			c.ips = []string{cdn}
		}
		s.resolver = names{"tv.example.com": c.ips}
		s.SetNetwork(func(ip string) bool { return ip == cdn }, func(context.Context) []string { return []string{main} })
		cf := c.cf
		if cf.hop == "" {
			cf.hop = cdn
		}
		cf.mu = &sync.Mutex{}
		cf.origin = s.Middleware(http.NotFoundHandler())
		secure, plain := httptest.NewTLSServer(&cf), httptest.NewServer(&cf)
		s.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: !c.noTLS}, DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				to := plain.Listener.Addr().String()
				if strings.HasSuffix(addr, ":443") {
					to = secure.Listener.Addr().String()
				}
				return (&net.Dialer{}).DialContext(ctx, "tcp", to)
			}}
		got := map[string]Finding{}
		var all []string
		for _, f := range s.CheckCloudflare(context.Background(), "tv.example.com") {
			got[f.Key] = f
			all = append(all, f.Key)
		}
		for _, w := range append(c.want, c.wantOK...) {
			key, arg, _ := strings.Cut(w, ":")
			f, ok := got[key]
			if !ok {
				t.Errorf("%s: %s not found in %v", name, key, all)
				continue
			}
			if k, v, ok := strings.Cut(arg, "="); ok && f.Args[k] != v {
				t.Errorf("%s: %s %s = %q, want %q", name, key, k, f.Args[k], v)
			}
		}
		for _, key := range c.wantOK {
			if got[key].Level != LevelOK {
				t.Errorf("%s: %s is %q", name, key, got[key].Level)
			}
		}
		for _, key := range c.wantNot {
			if _, ok := got[key]; ok {
				t.Errorf("%s: %s found in %v", name, key, all)
			}
		}
		if len(c.want) == 0 {
			for _, f := range got {
				if f.Level != LevelOK {
					t.Errorf("%s: %s (%s) %v", name, f.Key, f.Level, f.Args)
				}
			}
		}
		secure.Close()
		plain.Close()
	}
}

// TestCheckCloudflareAll: many names are checked side by side; with a
// Cloudflare that takes its time for every answer the whole check stays far
// below the time a proxy in front of the panel allows a request, and the
// findings keep the order of the names.
func TestCheckCloudflareAll(t *testing.T) {
	const cdn = "104.16.0.9"
	if err := clientip.SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	defer clientip.SetTrustedProxies("")
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")})
	defer clientip.SetEdgeNetworks(nil)
	s := New(nil, "https://panel.example.com")
	res := names{}
	var hosts []string
	for i := range 24 {
		h := "tv" + string(rune('a'+i)) + ".example.com"
		hosts = append(hosts, h)
		res[h] = []string{cdn}
	}
	hosts = append(hosts, "direct.example.com")
	res["direct.example.com"] = []string{"203.0.113.5"}
	s.resolver = res
	s.SetNetwork(func(ip string) bool { return ip == cdn }, func(context.Context) []string { return nil })
	cf := &fakeCloudflare{hop: cdn, delay: 300 * time.Millisecond, mu: &sync.Mutex{}, origin: s.Middleware(http.NotFoundHandler())}
	secure, plain := httptest.NewTLSServer(cf), httptest.NewServer(cf)
	defer secure.Close()
	defer plain.Close()
	s.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			to := plain.Listener.Addr().String()
			if strings.HasSuffix(addr, ":443") {
				to = secure.Listener.Addr().String()
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", to)
		}}
	start := time.Now()
	got := s.CheckCloudflareAll(context.Background(), hosts)
	// one after the other these 24 names took 24 × 18 answers × 0.3 s, over two minutes
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("the check of %d names took %s", len(hosts), took)
	}
	if len(got) != len(hosts) {
		t.Fatalf("%d results for %d names", len(got), len(hosts))
	}
	for i, fs := range got[:24] {
		if len(fs) < 5 || fs[0].Key != "ssl_ok" {
			t.Fatalf("%s: %+v", hosts[i], fs)
		}
		for _, f := range fs {
			if f.Level != LevelOK {
				t.Errorf("%s: %s (%s)", hosts[i], f.Key, f.Level)
			}
		}
	}
	if fs := got[24]; len(fs) != 1 || fs[0].Key != "not_proxied" {
		t.Fatalf("the name that is not proxied: %+v", fs)
	}
	// a Cloudflare that does not answer in time: the names whose turn did
	// not come say so, and the check ends
	if allTime >= 60*time.Second || hostTime >= allTime {
		t.Fatalf("the check of all names may take %s, one name %s", allTime, hostTime)
	}
}

// A probe is answered only to this panel's own signature, and its answer is
// kept out of caches.
func TestProbeOnlyOwn(t *testing.T) {
	s := New(nil, "")
	reached := false
	h := s.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	nonce := "0123456789abcdef0123456789abcdef"
	for _, v := range []string{"plain." + nonce + ".", "plain." + nonce + "." + New(nil, "").probeSig("plain", nonce), "page." + nonce + "." + s.probeSig("plain", nonce), nonce} {
		r := httptest.NewRequest("GET", "/player_api.php", nil)
		r.Header.Set(probeHeader, v)
		rec := httptest.NewRecorder()
		reached = false
		h.ServeHTTP(rec, r)
		if !reached || rec.Header().Get(answerHeader) != "" {
			t.Errorf("%q answered", v)
		}
	}
	r := httptest.NewRequest("GET", "/player_api.php?username=a&password=b", nil)
	r.Header.Set(probeHeader, "plain."+nonce+"."+s.probeSig("plain", nonce))
	rec := httptest.NewRecorder()
	reached = false
	h.ServeHTTP(rec, r)
	if reached || rec.Header().Get(answerHeader) != s.answer(nonce) || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("own probe: reached %v, %v", reached, rec.Header())
	}
}
