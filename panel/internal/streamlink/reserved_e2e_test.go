package streamlink

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMainNamesReserved (IPTVOS_TEST_DATABASE_URL): no play address takes
// one of the panel's own names – its address (DOMAIN), a shop's or a
// storefront's domain, a reseller's brand domain, a name of the play
// certificate – in the operator's list of Main. A row whose name the play
// certificate names later is no Caddy site and shows "play". Resellers add
// no addresses (owner, 20 Dec 2026: their domain is a CNAME to Main): the
// old routes are gone.
func TestMainNamesReserved(t *testing.T) {
	dns := testDNS{}
	caddy80 := listen(t, "127.0.0.1:0") // Caddy's port 80 for Main's names
	t.Cleanup(func() { caddy80.Close() })
	go func() {
		for {
			c, err := caddy80.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	r, m := newMainRig(t, nil, func(o *Options) {
		o.LookupHost, o.AddrEvery, o.PanelDomain = dns.lookup, 200*time.Millisecond, "panel.example.test"
		o.MainHTTPAddr = caddy80.Addr().String()
		o.CaddyCertDir = t.TempDir()
	})
	other := r.resellerAccount(fmt.Sprintf("rso%d", time.Now().UnixNano()%1e6), 0)
	pool := r.st.Pool()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(r.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var front int64
	if err := pool.QueryRow(r.ctx, `INSERT INTO storefronts (slug, name) VALUES ($1, 'Test front') RETURNING id`,
		fmt.Sprintf("rsv-%d", time.Now().UnixNano()%1e6)).Scan(&front); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO domains (host, roles) VALUES ('shop.example.test', '{shop}'), ('login.example.test', '{login}')`)
	exec(`INSERT INTO domains (host, roles, storefront_id) VALUES ('front.example.test', '{}', $1)`, front)
	exec(`UPDATE admins SET dns = 'http://Brand.Example.Test:8080' WHERE id = $1`, other)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM domains WHERE host LIKE '%.example.test'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM storefronts WHERE id = $1`, front)
	})
	r.e.certMu.Lock()
	r.e.cs.domains = []string{"play.example.test"}
	r.e.certMu.Unlock()

	// the answer and its error key
	do := func(account int64, method, path string, in any) (int, string) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(mustJSON(t, in)))
		if account != 0 {
			req.Header.Set("X-Test-Account", strconv.FormatInt(account, 10))
		}
		r.api.ServeHTTP(w, req)
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		return w.Code, e.Error.Code
	}
	mainPath := fmt.Sprintf("/api/admin/engine/servers/%d/addresses", m.id)
	for _, n := range []string{"panel.example.test", "Shop.Example.Test", "front.example.test", "brand.example.test", "play.example.test"} {
		if c, key := do(0, "PUT", mainPath, map[string]any{"addresses": []map[string]any{{"url": n, "enabled": true}}}); c != http.StatusConflict ||
			key != "error.engine_address_reserved" {
			t.Errorf("the operator's %s on Main: %d %s", n, c, key)
		}
	}
	// the operator's own name on Main
	var mv AddressesView
	if c := r.call("PUT", mainPath, map[string]any{"addresses": []map[string]any{{"url": "tv.example.test", "enabled": true}}}, &mv); c != http.StatusOK {
		t.Fatalf("Main's name: %d", c)
	}
	// the resellers' own play domains are gone
	for _, method := range []string{"GET", "POST"} {
		if c, _ := do(other, method, "/api/admin/play-domains", map[string]any{"server_id": m.id, "domain": "mine.example.test"}); c != http.StatusNotFound &&
			c != http.StatusMethodNotAllowed {
			t.Errorf("%s /api/admin/play-domains: %d", method, c)
		}
	}
	// the operator's list kept unchanged passes, though its name is now
	// the play certificate's: a row that is no Caddy site, "play"
	r.e.certMu.Lock()
	r.e.cs.domains = []string{"play.example.test", "tv.example.test"}
	r.e.certMu.Unlock()
	if c := r.call("PUT", mainPath, map[string]any{"addresses": []map[string]any{{"id": mv.Addresses[0].ID, "url": "tv.example.test", "enabled": true}}}, &mv); c != http.StatusOK {
		t.Fatalf("Main's list again: %d", c)
	}
	dns["tv.example.test"] = []string{"127.0.0.1"}
	row := r.addrState(m.id, "http://tv.example.test", AddrOK)
	if row.Cert == nil || row.Cert.State != "play" {
		t.Fatalf("the play name's certificate: %s", mustJSON(t, row))
	}
	r.e.writeMainSites()
	if b, _ := os.ReadFile(filepath.Join(r.e.o.DataDir, MainSitesFile)); strings.Contains(string(b), "tv.example.test") {
		t.Fatalf("the play name became a Caddy site:\n%s", b)
	}
}
