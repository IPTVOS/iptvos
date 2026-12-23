package apiv1

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Database tests of what the WHMCS module's management needs: ping's
// allow-list and caller address, a line's customer e-mail, re-linking a
// line and the panel orders on lines a billing system manages
// (IPTVOS_TEST_DATABASE_URL).

func TestPingAllowList(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 0)
	open, fenced := e.key(shop, whmcs), e.key(shop, whmcs, "198.51.100.0/24")
	p := e.ok(call{method: "GET", path: "/api/v1/ping", key: open, ip: "203.0.113.24"}, 200)
	if fmt.Sprint(p["allowed_ips"]) != "[]" || p["client_ip"] != "203.0.113.24" {
		t.Fatalf("open key: allowed_ips %v, client_ip %v", p["allowed_ips"], p["client_ip"])
	}
	p = e.ok(call{method: "GET", path: "/api/v1/ping", key: fenced, ip: "198.51.100.7"}, 200)
	if fmt.Sprint(p["allowed_ips"]) != "[198.51.100.0/24]" || p["client_ip"] != "198.51.100.7" {
		t.Fatalf("fenced key: allowed_ips %v, client_ip %v", p["allowed_ips"], p["client_ip"])
	}
}

func TestExternalRef(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 10)
	other := e.account("other", store.RoleReseller, nil, 10)
	k, ko := e.key(shop, whmcs), e.key(other, whmcs)
	monthly := e.pkg("Monthly", 30, 1, 1, false, true)
	a := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201))
	b := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"external_ref":"77"}`, monthly)}, 201))
	credits := func() int {
		var n int
		if err := e.pool.QueryRow(e.ctx, `SELECT credits FROM admins WHERE id = $1`, shop.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := credits()

	path := fmt.Sprintf("/api/v1/lines/%d/external-ref", a)
	if l := e.ok(call{method: "POST", path: path, key: k, body: `{"external_ref":"1042"}`}, 200); l["external_ref"] != "1042" {
		t.Fatalf("set: %v", l)
	}
	if got := ids(t, e.ok(call{method: "GET", path: "/api/v1/lines?external_ref=1042", key: k}, 200)); len(got) != 1 || got[0] != a {
		t.Fatalf("found by the new ref: %v", got)
	}
	e.fails(call{method: "POST", path: path, key: k, body: `{"external_ref":"77"}`}, 409, httpx.CodeExternalRefTaken)
	e.fails(call{method: "POST", path: path, key: k, body: `{"external_ref":"has space"}`}, 400, httpx.CodeBadRequest)
	e.fails(call{method: "POST", path: path, key: k, body: `{}`}, 400, httpx.CodeBadRequest)
	e.fails(call{method: "POST", path: path, key: ko, body: `{"external_ref":"9"}`}, 404, httpx.CodeNotFound)
	if l := e.ok(call{method: "POST", path: fmt.Sprintf("/api/v1/lines/%d/external-ref", b), key: k, body: `{"external_ref":""}`}, 200); l["external_ref"] != "" {
		t.Fatalf("cleared: %v", l)
	}
	if now := credits(); now != before {
		t.Fatalf("credits %d → %d: re-linking charged", before, now)
	}
}

func TestLineCustomerEmail(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 10)
	k := e.key(shop, whmcs)
	monthly := e.pkg("Monthly", 30, 1, 1, false, true)
	with := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201))
	without := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201))
	c, err := e.st.CreateCustomer(e.ctx, "viewer@example.com", "", "x", "en", true, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetLineCustomer(e.ctx, with, &c.ID); err != nil {
		t.Fatal(err)
	}
	if l := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/%d", with), key: k}, 200); l["customer_email"] != "viewer@example.com" {
		t.Fatalf("line with a customer: %v", l["customer_email"])
	}
	list, _ := e.ok(call{method: "GET", path: "/api/v1/lines", key: k}, 200)["lines"].([]any)
	got := map[int64]any{}
	for _, l := range list {
		m := l.(map[string]any)
		got[lineID(m)] = m["customer_email"]
	}
	if got[with] != "viewer@example.com" || got[without] != "" {
		t.Fatalf("list: %v", got)
	}
}

func TestPanelOrders(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 10)
	other := e.account("other", store.RoleReseller, nil, 10)
	k, ko := e.key(shop, whmcs), e.key(other, whmcs)
	monthly := e.pkg("Monthly", 30, 1, 1, false, true)
	billed := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"external_ref":"501"}`, monthly)}, 201))
	panelOnly := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201))
	theirs := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: ko, body: fmt.Sprintf(`{"package_id":%d,"external_ref":"502"}`, monthly)}, 201))
	order := func(line int64, kind, status string, addon bool) int64 {
		t.Helper()
		col := "user_id"
		if addon {
			col = "addon_user_id"
		}
		var id int64
		if err := e.pool.QueryRow(e.ctx, `INSERT INTO orders (ref, kind, status, `+col+`, description, amount_cents, currency, paid_at)
			VALUES (md5(random()::text), $1, $2, $3, 'test', 900, 'EUR', CASE WHEN $2 = 'paid' THEN now() END) RETURNING id`, kind, status, line).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	paid := order(billed, "renew", "paid", false)
	pending := order(billed, "renew", "pending", false)
	order(billed, "renew", "expired", false)
	order(billed, "renew", "failed", false)
	addon := order(billed, "renew", "paid", true)
	order(panelOnly, "renew", "paid", false)
	order(theirs, "renew", "paid", false)

	body := e.ok(call{method: "GET", path: "/api/v1/lines/panel-orders", key: k}, 200)
	list, _ := body["orders"].([]any)
	var got []int64
	for _, o := range list {
		m := o.(map[string]any)
		if lineID(map[string]any{"id": m["line_id"]}) != billed || m["external_ref"] != "501" {
			t.Fatalf("order on another line: %v", m)
		}
		got = append(got, lineID(m))
	}
	if fmt.Sprint(got) != fmt.Sprint([]int64{paid, pending, addon}) || body["next_after"] != nil {
		t.Fatalf("orders %v (next %v), want %v", got, body["next_after"], []int64{paid, pending, addon})
	}
	first := list[0].(map[string]any)
	if first["status"] != "paid" || first["kind"] != "renew" || first["amount_cents"] != float64(900) || first["currency"] != "EUR" || first["paid_at"] == nil {
		t.Fatalf("paid order: %v", first)
	}

	page := e.ok(call{method: "GET", path: "/api/v1/lines/panel-orders?limit=2", key: k}, 200)
	next, _ := page["next_after"].(float64)
	if n := len(page["orders"].([]any)); n != 2 || int64(next) != pending {
		t.Fatalf("first page: %d orders, next %v", n, page["next_after"])
	}
	rest := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/panel-orders?limit=2&after=%d", int64(next)), key: k}, 200)
	if l := rest["orders"].([]any); len(l) != 1 || lineID(l[0].(map[string]any)) != addon || rest["next_after"] != nil {
		t.Fatalf("second page: %v", rest)
	}
	for _, q := range []string{"limit=0", "limit=501", "after=-1"} {
		e.fails(call{method: "GET", path: "/api/v1/lines/panel-orders?" + q, key: k}, 400, httpx.CodeBadRequest)
	}
	if l := e.ok(call{method: "GET", path: "/api/v1/lines/panel-orders", key: ko}, 200)["orders"].([]any); len(l) != 1 {
		t.Fatalf("the other account sees %d orders, want its own 1", len(l))
	}
}
