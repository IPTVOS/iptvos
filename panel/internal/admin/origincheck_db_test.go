package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/domains/dns"
	"github.com/IPTVOS/iptvos/panel/internal/origin"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestCloudflareCheckOnlyWhereItWorks: the full check and a fix are for the
// names the panel answers on (Main's, switched on). A stream server's name
// and a switched-off name get only the answer whether Cloudflare proxies
// them, and nothing is asked of or changed at Cloudflare for them. A large
// upload behind Cloudflare is a warning with the zone's own limit when the
// token gives it, never a refusal.
func TestCloudflareCheckOnlyWhereItWorks(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var asked []string
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		switch {
		case r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"example.net"}]}`))
		case strings.HasSuffix(r.URL.Path, "/settings/max_upload"):
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"max_upload","value":200,"editable":true}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":1006,"message":"not here"}]}`))
		}
	}))
	t.Cleanup(cf.Close)
	box, err := secure.NewBox(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	if err := h.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h.doms = domains.New(h.st, "")
	h.dns = dns.New(h.st, h.doms, box, cf.URL, "")
	if err := h.dns.SetDNSToken(ctx, "token"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.dns.SetDNSToken(context.Background(), "") })
	h.origin = origin.New(h.set, h.st, nil, "")
	ips := map[string][]string{"cfc-node.example.net": {"104.16.0.9"}, "cfc-node-direct.example.net": {"203.0.113.5"}, "cfc-off.example.net": {"104.16.0.9"}}
	h.origin.SetResolver(func(_ context.Context, host string) []string { return ips[host] })

	var node int
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (name, api_url, public_url, secret_enc) VALUES ('cfc-node', 'http://10.0.0.11:8090', 'https://cfc-node.example.net', 'x') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM nodes WHERE id = $1`, node) })
	save := func(host string, nodeID *int, enabled bool) int64 {
		id, err := h.st.SaveDomain(ctx, 0, store.Domain{Host: host, NodeID: nodeID, Roles: []string{"login"}, Enabled: enabled})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.st.DeleteDomain(context.Background(), id) })
		return id
	}
	check := func(id int64) (cfChecked, int) {
		body, _ := json.Marshal(map[string]int64{"domain_id": id})
		rr := httptest.NewRecorder()
		h.checkCloudflare(rr, httptest.NewRequest(http.MethodPost, "/api/admin/origin/cloudflare", strings.NewReader(string(body))))
		var out struct {
			Domains []cfChecked `json:"domains"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if len(out.Domains) != 1 {
			return cfChecked{}, rr.Code
		}
		return out.Domains[0], rr.Code
	}
	for name, c := range map[string]struct {
		id      int64
		proxied bool
		key     string
		level   string
	}{
		"a stream server's name through Cloudflare": {save("cfc-node.example.net", &node, true), true, "node_proxied", domains.LevelBad},
		"a stream server's name, DNS only":          {save("cfc-node-direct.example.net", &node, true), false, "not_proxied", domains.LevelInfo},
		"a switched-off name through Cloudflare":    {save("cfc-off.example.net", nil, false), true, "off_proxied", domains.LevelInfo},
	} {
		asked = nil
		got, code := check(c.id)
		if code != http.StatusOK || !got.Limited || got.Proxied != c.proxied || len(got.Findings) != 1 || got.Findings[0].Key != c.key || got.Findings[0].Level != c.level || got.Findings[0].Fix != nil {
			t.Errorf("%s: %d %+v", name, code, got)
		}
		for _, a := range asked {
			if a != "GET /zones" { // whether a token is connected
				t.Errorf("%s: Cloudflare was asked %s", name, a)
			}
		}
	}
	// a name the panel answers on gets the full check (this one does not resolve: not proxied)
	if got, code := check(save("cfc-main.invalid", nil, true)); code != http.StatusOK || got.Limited || got.Proxied || len(got.Findings) != 1 || got.Findings[0].Key != "not_proxied" {
		t.Errorf("a name of Main: %d %+v", code, got)
	}
	if _, code := check(987654321); code != http.StatusNotFound {
		t.Errorf("an unknown domain: %d", code)
	}

	// a fix only for a name the panel answers on
	for _, host := range []string{"cfc-node.example.net", "cfc-off.example.net", "www.example.net", ""} {
		asked = nil
		body, _ := json.Marshal(map[string]string{"host": host, "fix": "https_off"})
		rr := httptest.NewRecorder()
		h.fixCloudflare(rr, httptest.NewRequest(http.MethodPost, "/api/admin/origin/cloudflare/fix", strings.NewReader(string(body))))
		if rr.Code != http.StatusNotFound || len(asked) != 0 {
			t.Errorf("a fix for %q: %d, Cloudflare asked %v", host, rr.Code, asked)
		}
	}

	// a large upload: a warning, with the zone's limit when the token gives it
	if err := clientip.SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")})
	t.Cleanup(func() { clientip.SetEdgeNetworks(nil); _ = clientip.SetTrustedProxies("") })
	upload := func(host, hop string, mb int64) (warn bool, limit int, known bool) {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/origin/upload?size="+strconv.FormatInt(mb<<20, 10), nil)
		req.Host, req.RemoteAddr = host, "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-For", hop)
		rr := httptest.NewRecorder()
		h.uploadFits(rr, req)
		var out struct {
			Warn  bool `json:"warn"`
			Limit int  `json:"limit_mb"`
			Known bool `json:"known"`
		}
		if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &out) != nil {
			t.Fatalf("upload: %d %s", rr.Code, rr.Body)
		}
		return out.Warn, out.Limit, out.Known
	}
	const edge, direct = "104.16.0.9", "198.51.100.7"
	for name, c := range map[string]struct {
		host, hop string
		mb        int64
		warn      bool
		limit     int
		known     bool
	}{
		"not through Cloudflare, any size":      {"panel.example.net", direct, 5000, false, 0, false},
		"through Cloudflare, the zone's limit":  {"panel.example.net:443", edge, 150, false, 200, true},
		"through Cloudflare, above the zone's":  {"panel.example.net", edge, 201, true, 200, true},
		"through Cloudflare, at the zone's":     {"panel.example.net", edge, 200, false, 200, true},
		"a zone the token does not see, small":  {"panel.example.org", edge, 100, false, 100, false},
		"a zone the token does not see, 150 MB": {"panel.example.org", edge, 150, true, 100, false},
	} {
		if warn, limit, known := upload(c.host, c.hop, c.mb); warn != c.warn || limit != c.limit || known != c.known {
			t.Errorf("%s: warn %v, limit %d, known %v", name, warn, limit, known)
		}
	}
}
