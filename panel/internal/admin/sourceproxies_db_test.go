package admin

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func (r *vodRig) do(t *testing.T, method string, handler http.HandlerFunc, id int64, query, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/"+query, strings.NewReader(body))
	req = req.WithContext(adminauth.WithPrincipal(r.ctx, &adminauth.Principal{Role: "owner", APIKey: true}))
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	rr := httptest.NewRecorder()
	handler(rr, req)
	return rr
}

// The forms a pasted line may have, and what is not a proxy.
func TestParseProxyLine(t *testing.T) {
	for line, want := range map[string]string{
		"192.0.2.10:8080":                          "http 192.0.2.10 8080  ",
		"192.0.2.10:8080:anna:s3cret":              "http 192.0.2.10 8080 anna s3cret",
		"192.0.2.10:8080:anna:with:colon":          "http 192.0.2.10 8080 anna with:colon",
		"anna:s3cret@proxy.example:3128":           "http proxy.example 3128 anna s3cret",
		"socks5://proxy.example:1080":              "socks5 proxy.example 1080  ",
		"socks5h://anna:p%40ss@proxy.example:1080": "socks5 proxy.example 1080 anna p@ss",
		"HTTPS://anna:s3cret@proxy.example:443/":   "https proxy.example 443 anna s3cret",
		"https://proxy.example:443:anna:s3cret":    "https proxy.example 443 anna s3cret",
		"anna:p/a#s?s@proxy.example:3128":          "http proxy.example 3128 anna p/a#s?s",
		"[2001:db8::1]:8080":                       "http 2001:db8::1 8080  ",
		"[2001:db8::1]:8080:anna:s3cret":           "http 2001:db8::1 8080 anna s3cret",
	} {
		in, pass, ok := parseProxyLine(line, "http")
		if !ok {
			t.Errorf("%q is not read", line)
			continue
		}
		if got := fmt.Sprintf("%s %s %d %s %s", *in.Kind, *in.Host, *in.Port, *in.Username, pass); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
	for _, line := range []string{"proxy.example", "proxy.example:0", "proxy.example:70000", "ftp://proxy.example:21", "proxy.example:8080:anna",
		"http://proxy.example:8080/path", "proxy example:8080", "anna:s3cret@proxy.example", "http://:8080"} {
		if _, _, ok := parseProxyLine(line, "http"); ok {
			t.Errorf("%q is taken as a proxy", line)
		}
	}
}

// TestSourceProxies: proxies are entries with a sealed password that no
// answer returns; a pasted list names its bad lines by number; a provider
// with a group reads its playlist through it, past a proxy that refuses
// the login; a proxy in use is not deleted without a second word; and the
// single proxy a provider had before becomes an entry it uses.
func TestSourceProxies(t *testing.T) {
	r := newVODRig(t)
	clean := func() {
		_, _ = r.pool.Exec(r.ctx, `DELETE FROM source_proxy_groups`)
		_, _ = r.pool.Exec(r.ctx, `DELETE FROM source_proxies`)
	}
	clean()
	t.Cleanup(clean)
	bad, good := proxytest.Start(t, srcproxy.KindHTTP), proxytest.Start(t, srcproxy.KindSOCKS5)
	bad.Set(proxytest.NoLogin)
	good.User, good.Pass = "anna", "a-long-secret-word"
	add := func(p *proxytest.Proxy) store.SourceProxy {
		t.Helper()
		host, port, _ := net.SplitHostPort(p.Addr)
		body, _ := json.Marshal(map[string]any{"kind": p.Kind, "host": host, "port": json.Number(port), "username": p.User, "password": p.Pass, "country": "de"})
		rr := r.do(t, "POST", r.createSourceProxy, 0, "", string(body))
		if rr.Code != http.StatusCreated {
			t.Fatalf("add a proxy: %d %s", rr.Code, rr.Body)
		}
		if p.Pass != "" && strings.Contains(rr.Body.String(), p.Pass) {
			t.Fatalf("the answer returns the password: %s", rr.Body)
		}
		var out store.SourceProxy
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if out.Name != p.Addr || out.Country != "DE" || out.HasPassword != (p.Pass != "") || !out.Enabled {
			t.Fatalf("the proxy: %s", rr.Body)
		}
		return out
	}
	first, second := add(bad), add(good)
	if rr := r.do(t, "POST", r.createSourceProxy, 0, "", `{"kind":"socks5","host":"`+strings.Split(good.Addr, ":")[0]+`","port":`+strings.Split(good.Addr, ":")[1]+`,"username":"anna"}`); rr.Code != http.StatusConflict {
		t.Fatalf("the same proxy twice: %d %s", rr.Code, rr.Body)
	}
	for _, body := range []string{`{"kind":"ftp","host":"p.example","port":21}`, `{"kind":"http","host":"p.example/x","port":80}`, `{"kind":"http","host":"p.example","port":0}`, `{"kind":"http","host":"p.example","port":80,"country":"Germany"}`} {
		if rr := r.do(t, "POST", r.createSourceProxy, 0, "", body); rr.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, rr.Code)
		}
	}
	var sealed string
	if err := r.pool.QueryRow(r.ctx, `SELECT password_enc FROM source_proxies WHERE id = $1`, second.ID).Scan(&sealed); err != nil || sealed == "" || strings.Contains(sealed, good.Pass) {
		t.Fatalf("the password at rest: %q %v", sealed, err)
	}

	// a pasted list
	list := "# my proxies\n192.0.2.10:8080\n\nnot a proxy\n192.0.2.11:8080:anna:list-secret-word\nsocks5://192.0.2.12:1080\nhttp://192.0.2.10:8080\nhost:port:only\n"
	body, _ := json.Marshal(map[string]string{"kind": "http", "secret_list": list})
	rr := r.do(t, "POST", r.importSourceProxies, 0, "", string(body))
	if got := strings.TrimSpace(rr.Body.String()); rr.Code != http.StatusOK || got != `{"added":3,"bad_lines":[4,8],"existing":1}` {
		t.Fatalf("the list: %d %s", rr.Code, got)
	}

	// a group, and the provider uses it
	gb, _ := json.Marshal(map[string]any{"name": "Group " + r.tag, "mode": "ordered", "proxies": []int64{first.ID, second.ID}})
	rr = r.do(t, "POST", r.saveProxyGroup, 0, "", string(gb))
	var group store.ProxyGroup
	if _ = json.Unmarshal(rr.Body.Bytes(), &group); rr.Code != http.StatusOK || group.ID == 0 {
		t.Fatalf("the group: %d %s", rr.Code, rr.Body)
	}
	if rr := r.do(t, "POST", r.saveProxyGroup, 0, "", `{"name":"x","mode":"ordered","proxies":[`+fmt.Sprint(first.ID, ",", first.ID)+`]}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("a proxy twice in a group: %d", rr.Code)
	}
	if rr := r.do(t, "PATCH", r.updateProvider, r.provider.ID, "", fmt.Sprintf(`{"proxy_group_id": %d}`, group.ID)); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), fmt.Sprintf(`"proxy_group_id":%d`, group.ID)) {
		t.Fatalf("the provider's group: %d %s", rr.Code, rr.Body)
	}
	r.list("News $T ; Demo News ; http://one.example/live/u/p/$T1.ts")
	through := good.Through.Load()
	r.provider, _ = r.st.ProviderByID(r.ctx, r.provider.ID)
	r.reload()
	if good.Through.Load() != through+1 || bad.Through.Load() != 0 {
		t.Fatalf("the playlist through the group: first %d, second %d (before %d)", bad.Through.Load(), good.Through.Load(), through)
	}

	// the page: no password, the state, who uses what
	rr = r.do(t, "GET", r.listSourceProxies, 0, "", "")
	var page struct {
		Proxies []sourceProxyView `json:"proxies"`
		Groups  []proxyGroupView  `json:"groups"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil || len(page.Proxies) != 5 || len(page.Groups) != 1 {
		t.Fatalf("the page: %v %s", err, rr.Body)
	}
	if s := rr.Body.String(); strings.Contains(s, good.Pass) || strings.Contains(s, "list-secret-word") || strings.Contains(s, sealed) {
		t.Fatalf("the page returns a password: %s", s)
	}
	if g := page.Groups[0]; len(g.UsedBy) != 1 || g.UsedBy[0].ID != r.provider.ID {
		t.Fatalf("who uses the group: %+v", g)
	}
	for _, p := range page.Proxies {
		if p.ID == first.ID && (len(p.On) != 1 || !p.On[0].Aside || p.On[0].Why != srcproxy.WhyLogin || len(p.Groups) != 1) {
			t.Fatalf("the first proxy's state: %+v", p)
		}
		if p.ID == second.ID && (len(p.On) != 1 || p.On[0].Aside || p.On[0].LastOK.IsZero()) {
			t.Fatalf("the second proxy's state: %+v", p)
		}
	}

	// deleting what is in use asks first
	if rr := r.do(t, "DELETE", r.deleteSourceProxy, second.ID, "", ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), r.provider.Name) {
		t.Fatalf("delete a proxy in use: %d %s", rr.Code, rr.Body)
	}
	if rr := r.do(t, "DELETE", r.deleteProxyGroup, group.ID, "", ""); rr.Code != http.StatusConflict {
		t.Fatalf("delete a group in use: %d %s", rr.Code, rr.Body)
	}
	if rr := r.do(t, "DELETE", r.deleteProxyGroup, group.ID, "?force=1&seen=1000001", ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), r.provider.Name) {
		t.Fatalf("delete a group a provider got since the page was read: %d %s", rr.Code, rr.Body)
	}
	if rr := r.do(t, "DELETE", r.deleteSourceProxy, second.ID, fmt.Sprintf("?force=1&seen=%d", r.provider.ID), ""); rr.Code != http.StatusNoContent {
		t.Fatalf("delete it anyway: %d %s", rr.Code, rr.Body)
	}
	// what is left of the group refuses the login: the playlist is not read past it
	if _, err := r.prov.Playlist(r.ctx, r.provider, true); err == nil {
		t.Fatal("the playlist was read although no proxy of the group works")
	}
	if rr := r.do(t, "DELETE", r.deleteProxyGroup, group.ID, "?force=1", ""); rr.Code != http.StatusNoContent {
		t.Fatalf("delete the group anyway: %d %s", rr.Code, rr.Body)
	}
	if p, _ := r.st.ProviderByID(r.ctx, r.provider.ID); p.ProxyGroupID != nil || p.ProxyID != nil || p.HasProxy {
		t.Fatalf("the provider after its group is gone: %+v", p)
	}

	// the single proxy of before: taken over as an entry, once
	plain := proxytest.Start(t, srcproxy.KindHTTP)
	plain.User, plain.Pass = "old", "old-secret-word"
	legacy := "http://" + plain.User + ":" + plain.Pass + "@" + plain.Addr
	if _, err := r.pool.Exec(r.ctx, `UPDATE providers SET proxy_enc = $2 WHERE id = $1`, r.provider.ID, r.prov.Seal(legacy)); err != nil {
		t.Fatal(err)
	}
	r.provider, _ = r.st.ProviderByID(r.ctx, r.provider.ID)
	r.reload() // as before the update: through the single proxy
	if plain.Through.Load() != 1 {
		t.Fatalf("the single proxy of before carried %d requests", plain.Through.Load())
	}
	for range 2 {
		if _, err := r.prov.AdoptLegacyProxies(r.ctx); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := r.st.ProviderByID(r.ctx, r.provider.ID)
	if p.ProxyID == nil || p.ProxyEnc != "" {
		t.Fatalf("the provider after the takeover: %+v", p)
	}
	entry, err := r.st.SourceProxyByID(r.ctx, *p.ProxyID)
	if err != nil || entry.Kind != srcproxy.KindHTTP || net.JoinHostPort(entry.Host, strconv.Itoa(entry.Port)) != plain.Addr || entry.Username != "old" || entry.Name != p.Name {
		t.Fatalf("the entry: %+v %v", entry, err)
	}
	r.provider = p
	r.reload()
	if plain.Through.Load() != 2 {
		t.Fatalf("after the takeover the proxy carried %d requests", plain.Through.Load())
	}
	// the address of before still sets it (an API client that sends "proxy")
	if rr := r.do(t, "PATCH", r.updateProvider, p.ID, "", `{"proxy": ""}`); rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), `"has_proxy":true`) {
		t.Fatalf("remove the proxy the old way: %d %s", rr.Code, rr.Body)
	}
	lb, _ := json.Marshal(map[string]string{"proxy": legacy})
	if rr := r.do(t, "PATCH", r.updateProvider, p.ID, "", string(lb)); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), fmt.Sprintf(`"proxy_id":%d`, entry.ID)) {
		t.Fatalf("set the proxy the old way: %d %s", rr.Code, rr.Body)
	}

	// the check: through the proxy to the panel's own address
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/proxy-echo/{nonce}", r.prov.ProxyEcho)
	panel := httptest.NewServer(mux)
	t.Cleanup(panel.Close)
	r.prov.SetProxyCheck(func() string { return panel.URL }, func(ip string) string { return "ZZ" })
	rr = r.do(t, "POST", r.checkSourceProxy, entry.ID, "", "")
	if got := rr.Body.String(); rr.Code != http.StatusOK || !strings.Contains(got, `"ok":true`) || !strings.Contains(got, `"exit_ip":"127.0.0.1"`) || !strings.Contains(got, `"exit_country":"ZZ"`) {
		t.Fatalf("the check: %d %s", rr.Code, got)
	}
	rr = r.do(t, "POST", r.checkSourceProxy, first.ID, "", "")
	if got := rr.Body.String(); rr.Code != http.StatusOK || !strings.Contains(got, `"ok":false`) || !strings.Contains(got, `"why":"login"`) {
		t.Fatalf("the check of a proxy that refuses the login: %d %s", rr.Code, got)
	}
	if resp, err := http.Get(panel.URL + "/api/proxy-echo/0123456789abcdef0123456789abcdef"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the echo path answers a stranger: %v %v", resp, err)
	}
	if c, _ := r.st.SourceProxyByID(r.ctx, entry.ID); c.CheckOK == nil || !*c.CheckOK || c.ExitCountry != "ZZ" || c.CheckedAt == nil {
		t.Fatalf("the stored check: %+v", c)
	}
}

// A provider and what its sources go out through are saved together or not
// at all: with a proxy that was deleted meanwhile no provider is left that
// reads directly, and a change saves nothing of itself.
func TestProviderAndProxyInOneStep(t *testing.T) {
	r := newVODRig(t)
	name := "Together " + r.tag
	t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM providers WHERE name = $1`, name) })
	count := func(q string, args ...any) (n int) {
		t.Helper()
		if err := r.pool.QueryRow(r.ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, choice := range []string{`"proxy_id":987654`, `"proxy_group_id":987654`, `"proxy":"http://192.0.2.1:99999"`} {
		rr := r.do(t, "POST", r.createProvider, 0, "", fmt.Sprintf(`{"name":%q,"url":"http://192.0.2.1:9/get.php?username=u&password=p","max_connections":1,%s}`, name, choice))
		if rr.Code < 400 || rr.Code >= 500 {
			t.Fatalf("%s: %d %s", choice, rr.Code, rr.Body)
		}
		if n := count(`SELECT count(*) FROM providers WHERE name = $1`, name); n != 0 {
			t.Fatalf("%s: a provider was saved without its proxy", choice)
		}
		rr = r.do(t, "PATCH", r.updateProvider, r.provider.ID, "", `{"notes":"half saved",`+choice+`}`)
		if rr.Code < 400 || rr.Code >= 500 || count(`SELECT count(*) FROM providers WHERE id = $1 AND notes = 'half saved'`, r.provider.ID) != 0 {
			t.Fatalf("%s: a change was saved by half: %d %s", choice, rr.Code, rr.Body)
		}
	}
}

// Another address, and the stored password is not sent there: it must be
// entered again. Everything else changes without it.
func TestProxyPasswordForAnotherAddress(t *testing.T) {
	r := newVODRig(t)
	t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM source_proxies WHERE host LIKE '%again.example'`) })
	rr := r.do(t, "POST", r.createSourceProxy, 0, "", `{"kind":"https","host":"one.again.example","port":443,"username":"anna","password":"kept-word"}`)
	var p store.SourceProxy
	if _ = json.Unmarshal(rr.Body.Bytes(), &p); rr.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rr.Code, rr.Body)
	}
	for body, want := range map[string]int{
		`{"host":"two.again.example"}`: 400,
		`{"port":8443}`:                400,
		`{"kind":"http","host":"two.again.example","port":443}`:            400,
		`{"kind":"http","host":"ONE.again.example","port":443,"name":"n"}`: 200, // the same place
		`{"host":"two.again.example","password":"new-word"}`:               200,
	} {
		rr := r.do(t, "PATCH", r.updateSourceProxy, p.ID, "", body)
		if rr.Code != want {
			t.Fatalf("%s: %d %s", body, rr.Code, rr.Body)
		}
		if want == 200 { // back to where it was
			if rr := r.do(t, "PATCH", r.updateSourceProxy, p.ID, "", `{"kind":"https","host":"one.again.example","port":443,"password":"kept-word"}`); rr.Code != 200 {
				t.Fatalf("back: %d %s", rr.Code, rr.Body)
			}
		}
	}
	if rr := r.do(t, "PATCH", r.updateSourceProxy, p.ID, "", `{"host":"two.again.example","password":""}`); rr.Code != 200 || strings.Contains(rr.Body.String(), `"has_password":true`) {
		t.Fatalf("another address without a password: %d %s", rr.Code, rr.Body)
	}
	if rr := r.do(t, "PATCH", r.updateSourceProxy, p.ID, "", `{"host":"three.again.example"}`); rr.Code != 200 { // none stored
		t.Fatalf("another address, and no password stored: %d %s", rr.Code, rr.Body)
	}
}

// The guide of a provider goes the provider's way: one on its host, and one
// its playlist names. Another guide is none of its business.
func TestGuideThroughTheProvidersProxy(t *testing.T) {
	r := newVODRig(t)
	clean := func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM source_proxies`) }
	clean()
	t.Cleanup(clean)
	const guide = `<?xml version="1.0"?><tv><channel id="demo.one"><display-name>Demo One</display-name></channel></tv>`
	hits := map[string]int{}
	h := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { hits[q.URL.Path]++; _, _ = w.Write([]byte(guide)) })
	elsewhere := httptest.NewServer(h)
	t.Cleanup(elsewhere.Close)
	p := proxytest.Start(t, srcproxy.KindHTTP)
	host, port, _ := net.SplitHostPort(p.Addr)
	n, _ := strconv.Atoi(port)
	kind := p.Kind
	row, err := r.st.CreateSourceProxy(r.ctx, store.SourceProxyInput{Name: &p.Addr, Kind: &kind, Host: &host, Port: &n})
	if err != nil {
		t.Fatal(err)
	}
	if rr := r.do(t, "PATCH", r.updateProvider, r.provider.ID, "", fmt.Sprintf(`{"proxy_id":%d}`, row.ID)); rr.Code != 200 {
		t.Fatalf("the provider's proxy: %d %s", rr.Code, rr.Body)
	}
	r.provider, _ = r.st.ProviderByID(r.ctx, r.provider.ID)
	// "localhost" is another host than the provider's 127.0.0.1
	named := strings.Replace(elsewhere.URL, "127.0.0.1", "localhost", 1) + "/named.xml"
	r.playlist.Store("#EXTM3U x-tvg-url=\"" + named + "\"\n#EXTINF:-1 group-title=\"Demo News\",Demo\nhttp://one.example/live/u/p/1.ts\n")
	r.reload()
	own := strings.Replace(r.url, "/get.php", "/xmltv.php?username=u&password=p", 1)
	before := p.Through.Load()
	for i, c := range []struct {
		url     string
		through bool
	}{{named, true}, {own, true}, {strings.Replace(elsewhere.URL, "127.0.0.1", "localhost", 1) + "/other.xml", false}} {
		client, done, err := r.prov.GuideClient(r.ctx, c.url, 5*time.Second)
		if err != nil || (client != nil) != c.through {
			t.Fatalf("guide %d: client %v, %v", i+1, client != nil, err)
		}
		if client == nil {
			continue
		}
		resp, err := client.Get(c.url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		done()
		if before++; p.Through.Load() != before {
			t.Fatalf("guide %d did not go through the proxy", i+1)
		}
	}
	// the import itself uses it, and with the proxy gone it fails instead of going past
	svc := epg.New(r.st, r.log)
	svc.SetGuideClient(r.prov.GuideClient)
	src := &store.EPGSource{Name: "Guide " + r.tag, URL: named, Enabled: true, RefreshHours: 12, Priority: 100}
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO epg_sources (name, url) VALUES ($1, $2) RETURNING id`, src.Name, src.URL).Scan(&src.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM epg_sources WHERE id = $1`, src.ID) })
	_, _, _ = svc.Import(r.ctx, src)
	if before++; p.Through.Load() != before || hits["/named.xml"] != 2 {
		t.Fatalf("the import: %d through the proxy (want %d), %d requests", p.Through.Load(), before, hits["/named.xml"])
	}
	p.Stop()
	if _, _, err := svc.Import(r.ctx, src); err == nil || hits["/named.xml"] != 2 {
		t.Fatalf("without the proxy: %v, %d requests", err, hits["/named.xml"])
	}
}
