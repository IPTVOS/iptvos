package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/domains/dns"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestDeleteDomainRecord: when Cloudflare does not delete the record of a
// domain, the domain is gone and the answer says that the record is not.
func TestDeleteDomainRecord(t *testing.T) {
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
	refuse := false
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"example.net"}]}`))
	}))
	t.Cleanup(cf.Close)
	box, err := secure.NewBox(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	h.doms = domains.New(h.st, "")
	h.dns = dns.New(h.st, h.doms, box, cf.URL, "")
	if err := h.dns.SetDNSToken(ctx, "token"); err != nil {
		t.Fatal(err)
	}
	for _, refuse = range []bool{false, true} {
		id, err := h.st.SaveDomain(ctx, 0, store.Domain{Host: "tv.example.net", Roles: []string{"login"}, Enabled: true, DNSManaged: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.SetDomainDNS(ctx, id, "z1", "r1", true, "203.0.113.5", ""); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodDelete, "/", nil)
		req.SetPathValue("id", strconv.FormatInt(id, 10))
		rr := httptest.NewRecorder()
		h.deleteDomain(rr, req)
		body := rr.Body.String()
		if refuse && (rr.Code != http.StatusOK || !strings.Contains(body, `"dns_error":`) || !strings.Contains(body, "Authentication error")) || !refuse && (rr.Code != http.StatusNoContent || body != "") {
			t.Errorf("record refused %v: %d %s", refuse, rr.Code, body)
		}
		if h.domainByID(req, id) != nil {
			t.Errorf("record refused %v: the domain is still there", refuse)
		}
	}
}
