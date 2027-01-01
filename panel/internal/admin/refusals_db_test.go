package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Monitor › Refusals, Security › Networks and the country rule's preview
// answer from the stored counts and the IP history.
func TestRefusalPages(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	const net, asn = "198.18.79.", 4200000079 // of this test only
	var line int64
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM refusals WHERE ip LIKE $1 || '%'`, net)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE username = 'refusal-page-line'`)
	}
	clean()
	t.Cleanup(clean)
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password) VALUES ('refusal-page-line', 'x') RETURNING id`).Scan(&line); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	n := int64(asn)
	if err := h.st.TouchLineIP(ctx, line, net+"1", "XQ", "", &n); err != nil {
		t.Fatal(err)
	}
	if err := h.st.AddRefusals(ctx, []store.Refusal{
		{Hour: now.Truncate(time.Hour), Reason: "country", Line: line, IP: net + "1", ASN: asn, Country: "XQ", Hits: 4, Last: now},
		{Hour: now.Truncate(time.Hour), Reason: "unknown_line", IP: net + "2", ASN: asn, Hits: 9, Last: now.Add(-time.Minute)},
	}); err != nil {
		t.Fatal(err)
	}
	get := func(f http.HandlerFunc, target string, out any) int {
		t.Helper()
		w := httptest.NewRecorder()
		f(w, httptest.NewRequest("GET", target, nil).WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: "viewer"})))
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatalf("%s: %v", target, err)
			}
		}
		return w.Code
	}

	var page struct {
		Hours   int
		Reasons map[string]int64
		Rows    []struct {
			Reason, IP, Username string
			LineID               int64 `json:"line_id"`
			Hits                 int64
		}
		TopIPs      []struct{ IP string } `json:"top_ips"`
		TopNetworks []struct {
			ASN  int64
			IP   string
			Hits int64
		} `json:"top_networks"`
		MaxPerHour int `json:"max_per_hour"`
		Names      bool
		Since      time.Time
	}
	if code := get(h.listRefusals, "/api/admin/security/refusals?q="+net, &page); code != http.StatusOK {
		t.Fatalf("refusals: %d", code)
	}
	if page.Hours != 24 || page.Reasons["country"] != 4 || page.Reasons["unknown_line"] != 9 || len(page.Rows) != 2 || page.MaxPerHour == 0 {
		t.Errorf("page: %+v", page)
	}
	if r := page.Rows[0]; r.Reason != "country" || r.Username != "refusal-page-line" || r.LineID != line || r.Hits != 4 {
		t.Errorf("first row: %+v", r)
	}
	if len(page.TopIPs) != 2 || page.TopIPs[0].IP != net+"2" || len(page.TopNetworks) != 1 || page.TopNetworks[0].Hits != 13 || page.TopNetworks[0].IP != "" {
		t.Errorf("top: %+v %+v", page.TopIPs, page.TopNetworks)
	}
	if code := get(h.listRefusals, "/api/admin/security/refusals?reason=country&hours=1&q="+net, &page); code != http.StatusOK || len(page.Rows) != 1 || page.Reasons["unknown_line"] != 9 {
		t.Errorf("a reason: %d %+v", code, page)
	}

	// Staff with Settings but without Lines: no user names, and a name finds nothing.
	staff := func(target string, out any) int {
		t.Helper()
		w := httptest.NewRecorder()
		p := &adminauth.Principal{Role: "staff", Admin: &store.Admin{Permissions: map[string]string{"settings": "read"}}}
		h.listRefusals(w, httptest.NewRequest("GET", target, nil).WithContext(adminauth.WithPrincipal(ctx, p)))
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		return w.Code
	}
	if code := staff("/api/admin/security/refusals?q="+net, &page); code != http.StatusOK || len(page.Rows) != 2 || page.Names {
		t.Fatalf("staff without lines: %d %+v", code, page)
	}
	for _, r := range page.Rows {
		if r.Username != "" {
			t.Errorf("a user name for staff without lines: %+v", r)
		}
	}
	page.Rows, page.Reasons = nil, nil
	if code := staff("/api/admin/security/refusals?q=refusal-page-line", &page); code != http.StatusOK || len(page.Rows) != 0 || len(page.Reasons) != 0 {
		t.Errorf("staff without lines found a line by its name: %d %+v", code, page)
	}
	if code := get(h.listRefusals, "/api/admin/security/refusals?q=refusal-page-line", &page); code != http.StatusOK || len(page.Rows) != 1 || !page.Names {
		t.Errorf("a name search with the right: %d %+v", code, page)
	}

	var nets struct {
		Days     int
		Networks []struct {
			ASN      int64
			Lines    int
			Refusals int64
		}
	}
	if code := get(h.lineNetworks, "/api/admin/security/networks", &nets); code != http.StatusOK || nets.Days != 30 {
		t.Fatalf("networks: %d %+v", code, nets)
	}
	found := false
	for _, x := range nets.Networks {
		if x.ASN == asn {
			found = x.Lines == 1 && x.Refusals == 13
		}
	}
	if !found && len(nets.Networks) < networkRows { // a full list of other tests' networks may leave ours out
		t.Errorf("the network is missing or wrong: %+v", nets.Networks)
	}

	var pre struct{ Refused, Active, Days int }
	if code := get(h.countryPreview, "/api/admin/security/countries/preview?mode=block&countries=xq", &pre); code != http.StatusOK || pre.Refused != 1 || pre.Active < 1 || pre.Days != 7 {
		t.Errorf("preview: %d %+v", code, pre)
	}
	if code := get(h.countryPreview, "/api/admin/security/countries/preview?mode=block&countries=", &pre); code != http.StatusOK || pre.Refused != 0 {
		t.Errorf("a rule without countries: %d %+v", code, pre)
	}
	for _, bad := range []string{"mode=off&countries=DE", "mode=block&countries=DEU", "countries=DE"} {
		if code := get(h.countryPreview, "/api/admin/security/countries/preview?"+bad, &pre); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
}
