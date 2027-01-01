package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestCustomerPages: every customer is found, also beyond the newest 5,000;
// the pages follow the sort without a gap or a repeat; without ?page= the
// answer is the list as before.
func TestCustomerPages(t *testing.T) {
	e := newLineEnv(t)
	for _, q := range []string{`TRUNCATE customers CASCADE`,
		`INSERT INTO customers (email, name, notes, password_hash, lang, created_at)
			SELECT 'c' || n || '@example.com', CASE WHEN n = 1 THEN 'First_Buyer' ELSE '' END, CASE WHEN n = 2 THEN '100% Sample' ELSE '' END, 'x', 'en', now() - (6000 - n) * interval '1 minute'
			FROM generate_series(1, 5100) n`,
		`INSERT INTO orders (ref, kind, description, amount_cents, currency, method, status, customer_id)
			SELECT 'page' || id, 'line', 'test', 100 * id, 'EUR', 'manual', 'paid', id FROM customers WHERE email IN ('c1@example.com', 'c2@example.com')`,
		`UPDATE customers SET last_login_at = now() WHERE email = 'c3@example.com'`} {
		if _, err := e.pool.Exec(e.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	get := func(query string, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		e.h.listCustomers(w, httptest.NewRequest(http.MethodGet, "/api/admin/customers"+query, nil))
		if err := json.Unmarshal(w.Body.Bytes(), out); w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %v", query, w.Code, err)
		}
	}
	type answer struct {
		Items   []store.Customer
		Page    int
		PerPage int `json:"per_page"`
		Total   int
	}
	page := func(query string) (a answer, mails []string) {
		t.Helper()
		get(query, &a)
		for _, c := range a.Items {
			mails = append(mails, c.Email)
		}
		return a, mails
	}
	for query, want := range map[string]string{
		"?page=1&q=c1@example": "c1@example.com", "?page=1&q=first_buyer": "c1@example.com", "?page=1&q=100%25+s": "c2@example.com",
	} {
		if a, mails := page(query); a.Total != 1 || !slices.Equal(mails, []string{want}) {
			t.Errorf("%s: %d %v", query, a.Total, mails)
		}
	}
	for query, want := range map[string][]string{
		"?page=1&per_page=2":                         {"c5100@example.com", "c5099@example.com"},
		"?page=1&per_page=2&sort=created&dir=asc":    {"c1@example.com", "c2@example.com"},
		"?page=1&per_page=2&sort=paid&dir=desc":      {"c2@example.com", "c1@example.com"},
		"?page=1&per_page=1&sort=login&dir=desc":     {"c3@example.com"},
		"?page=999&per_page=200&sort=email&dir=desc": nil,
	} {
		a, mails := page(query)
		if a.Total != 5100 || want != nil && !slices.Equal(mails, want) {
			t.Errorf("%s: %d %v, want %v", query, a.Total, mails, want)
		}
		if want == nil && (a.Page != 26 || len(mails) != 100) {
			t.Errorf("%s: page %d with %d", query, a.Page, len(mails))
		}
	}
	_, four := page("?page=1&per_page=4&sort=email&dir=asc")
	if _, mails := page("?page=2&per_page=2&sort=email&dir=asc"); len(four) != 4 || !slices.Equal(mails, four[2:]) {
		t.Errorf("by e-mail: %v is not the end of %v", mails, four)
	}
	seen := map[int64]bool{}
	for n := 1; n <= 26; n++ {
		a, _ := page(fmt.Sprintf("?page=%d&per_page=200&sort=lines&dir=desc", n)) // all equal
		for _, c := range a.Items {
			seen[c.ID] = true
		}
	}
	if len(seen) != 5100 {
		t.Errorf("%d customers on the pages, want 5100", len(seen))
	}
	var old []store.Customer
	if get("", &old); len(old) != 5000 || old[0].Email != "c5100@example.com" {
		t.Errorf("without a page: %d", len(old))
	}
}
