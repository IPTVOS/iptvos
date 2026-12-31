package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/mainmove"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestMoveNamesManagedRecords: Move Main names the DNS records the panel
// manages with the address each one has, and the address set for Main.
func TestMoveNamesManagedRecords(t *testing.T) {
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
	h := testHandler(t)
	h.st, h.cfg = store.New(pool), &config.Config{}
	h.SetMainMove(mainmove.New(h.st, t.TempDir()), nil)
	add := func(host string, managed bool, target, dnsErr string) {
		t.Helper()
		id, err := h.st.SaveDomain(ctx, 0, store.Domain{Host: host, Roles: []string{"customer"}, Enabled: true, DNSManaged: managed})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.st.DeleteDomain(context.Background(), id) })
		if err := h.st.SetDomainDNS(ctx, id, "zone", "rec", true, target, dnsErr); err != nil {
			t.Fatal(err)
		}
	}
	add("move-a.example.com", true, "192.0.2.10", "")
	add("move-b.example.com", false, "", "")
	add("move-c.example.com", true, "", "no Cloudflare zone")
	if err := h.st.SetSetting(ctx, "dns_main_ip", "192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.st.SetSetting(context.Background(), "dns_main_ip", "") })

	rr := httptest.NewRecorder()
	h.moveGet(rr, httptest.NewRequest(http.MethodGet, "/api/admin/move", nil))
	var out struct {
		MainIP  string `json:"dns_main_ip"`
		Records []struct {
			Host   string `json:"host"`
			Target string `json:"target"`
			Error  string `json:"error"`
		} `json:"dns_records"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.MainIP != "192.0.2.10" || len(out.Records) != 2 || out.Records[0].Host != "move-a.example.com" || out.Records[0].Target != "192.0.2.10" ||
		out.Records[1].Host != "move-c.example.com" || out.Records[1].Error == "" {
		t.Fatalf("%s", rr.Body)
	}
}
