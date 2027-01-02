package apiv1

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// addon makes an add-on with one bouquet of its own.
func (e *env) addon(name string, monthly int) int {
	e.t.Helper()
	var id, bouquet int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO packages (name, duration_days, credits, enabled, is_addon) VALUES ($1, 30, $2, true, true) RETURNING id`, name, monthly*10).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO bouquets (name) VALUES ($1) ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`, name+" channels").Scan(&bouquet); err != nil {
		e.t.Fatal(err)
	}
	e.pkgBouquet(id, bouquet)
	return id
}

// TestAddonsOverV1: a billing system that knows add-ons lists, prices, adds
// and removes them; a renewal takes them along and says what they cost on
// its own, and leaves them out only when asked; a repeated call charges once.
func TestAddonsOverV1(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("addons", store.RoleReseller, nil, 100)
	k := e.key(shop, whmcs)
	home := e.pkg("Home with bouquet", 30, 10, 1, false, true)
	var base int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO bouquets (name) VALUES ('Home channels') ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`).Scan(&base); err != nil {
		t.Fatal(err)
	}
	e.pkgBouquet(home, base)
	open := e.pkg("Everything", 30, 10, 1, false, true) // no bouquets: every channel
	sports := e.addon("Sports", 6)

	// listed apart from the packages
	body := e.ok(call{method: "GET", path: "/api/v1/addons", key: k}, 200)
	if list, _ := body["addons"].([]any); len(list) != 1 || list[0].(map[string]any)["credits"] != 6.0 {
		t.Fatalf("add-ons: %v", body)
	}
	pkgs, _ := e.ok(call{method: "GET", path: "/api/v1/packages", key: k}, 200)["packages"].([]any)
	for _, p := range pkgs {
		if p.(map[string]any)["name"] == "Sports" {
			t.Fatal("an add-on is listed as a package")
		}
	}
	// no line is made or renewed with an add-on as its package
	if status, _, _ := e.do(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, sports)}); status < 400 {
		t.Fatalf("a line made with an add-on: %d", status)
	}

	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, home)}, 201)
	path := fmt.Sprintf("/api/v1/lines/%d", lineID(line))
	if ids, ok := line["addon_ids"].([]any); !ok || len(ids) != 0 {
		t.Fatalf("a new line's addon_ids: %v", line["addon_ids"])
	}
	// 30 days left: a month
	q := e.ok(call{method: "GET", path: path + "/addons", key: k}, 200)
	offers, _ := q["offers"].([]any)
	if q["block"] != "" || len(offers) != 1 || offers[0].(map[string]any)["credits"] != 6.0 || q["days"] != 30.0 {
		t.Fatalf("quote: %v", q)
	}
	add := call{method: "POST", path: path + "/addons", key: k, body: fmt.Sprintf(`{"addon_ids":[%d]}`, sports), idem: "addon-1"}
	got := e.ok(add, 200)
	if got["charged"] != 6.0 || len(got["added"].([]any)) != 1 || len(got["line"].(map[string]any)["addon_ids"].([]any)) != 1 {
		t.Fatalf("add: %v", got)
	}
	// the same call again, and one without a key: nothing more is charged
	if again := e.ok(add, 200); again["charged"] != 6.0 {
		t.Fatalf("the repeated call answers %v", again)
	}
	if again := e.ok(call{method: "POST", path: path + "/addons", key: k, body: add.body}, 200); again["charged"] != 0.0 {
		t.Fatalf("a second call: %v", again)
	}
	if c := e.credits(shop.ID); c != 100-10-6 {
		t.Fatalf("credits %v, want 84", c)
	}

	// a renewal takes the add-on along and names its price apart
	r := e.ok(call{method: "POST", path: path + "/renew", key: k}, 200)
	if r["charged"] != 10.0 || r["addons_charged"] != 6.0 || len(r["addons"].([]any)) != 1 {
		t.Fatalf("renew: charged %v, add-ons %v %v", r["charged"], r["addons_charged"], r["addons"])
	}
	// without it only when asked: it ends with the end the line had
	r = e.ok(call{method: "POST", path: path + "/renew", key: k, body: `{"addon_ids":[]}`}, 200)
	ended, _ := r["addons_ended"].([]any)
	if r["charged"] != 10.0 || r["addons_charged"] != 0.0 || len(ended) != 1 || ended[0].(map[string]any)["ends_at"] == nil {
		t.Fatalf("renew without add-ons: %v %v %v", r["charged"], r["addons_charged"], r["addons_ended"])
	}
	if c := e.credits(shop.ID); c != 84-16-10 {
		t.Fatalf("credits %v, want 58", c)
	}
	// removed: gone from the line
	del := e.ok(call{method: "DELETE", path: fmt.Sprintf("%s/addons/%d", path, sports), key: k}, 200)
	if len(del["line"].(map[string]any)["addon_ids"].([]any)) != 0 {
		t.Fatalf("remove: %v", del)
	}
	e.fails(call{method: "DELETE", path: fmt.Sprintf("%s/addons/%d", path, sports), key: k}, 404, "not_found")

	// the stable codes
	all := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, open)}, 201)
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/lines/%d/addons", lineID(all)), key: k, body: add.body}, 409, "addon_not_possible")
	e.fails(call{method: "POST", path: path + "/addons", key: k, body: `{"addon_ids":[999999]}`}, 403, "addon_not_allowed")
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET fits_package_ids = ARRAY[$2::int] WHERE id = $1`, sports, open); err != nil {
		t.Fatal(err)
	}
	e.fails(call{method: "POST", path: path + "/addons", key: k, body: add.body}, 409, "addon_no_fit")
	// another account's line does not exist
	other := e.key(e.account("addons-other", store.RoleReseller, nil, 50), whmcs)
	e.fails(call{method: "GET", path: path + "/addons", key: other}, 404, "not_found")
	e.fails(call{method: "POST", path: path + "/addons", key: other, body: add.body}, 404, "not_found")
	// a key that only reads changes nothing
	e.fails(call{method: "POST", path: path + "/addons", key: e.key(shop, []string{"lines:read"}), body: add.body}, 403, "scope_missing")
}

// TestAddonsForClientsOfBefore: a billing system that knows only packages
// keeps working. Its renewal, which names no add-ons, renews the line alone
// when the credits do not cover a gift of the team too; add-ons are never
// among the package prices, and writing those leaves the add-on prices.
func TestAddonsForClientsOfBefore(t *testing.T) {
	e, _ := setupLines(t)
	team := e.account("before-team", "owner", nil, 0)
	tk := e.key(team, adminauth.AllScopes)
	shop := e.account("before", store.RoleReseller, nil, 20)
	k := e.key(shop, whmcs)
	home := e.pkg("Home before", 30, 10, 1, false, true)
	var base int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO bouquets (name) VALUES ('Home before channels') ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`).Scan(&base); err != nil {
		t.Fatal(err)
	}
	e.pkgBouquet(home, base)
	sports := e.addon("Sports before", 6)

	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, home)}, 201)
	path := fmt.Sprintf("/api/v1/lines/%d", lineID(line))
	// the team puts the add-on on the line: nobody pays
	e.ok(call{method: "POST", path: path + "/addons", key: tk, body: fmt.Sprintf(`{"addon_ids":[%d]}`, sports)}, 200)
	if c := e.credits(shop.ID); c != 10 {
		t.Fatalf("credits %v, want 10", c)
	}
	// 10 credits: the line, not the add-on too. Naming it changes nothing …
	e.fails(call{method: "POST", path: path + "/renew", key: k, body: fmt.Sprintf(`{"addon_ids":[%d]}`, sports)}, 409, "insufficient_credits")
	// … naming none renews the line
	r := e.ok(call{method: "POST", path: path + "/renew", key: k}, 200)
	ended, _ := r["addons_ended"].([]any)
	if r["charged"] != 10.0 || r["addons_charged"] != 0.0 || r["charged_total"] != 10.0 || len(ended) != 1 || ended[0].(map[string]any)["reason"] != "credits" {
		t.Fatalf("renew with credits for the line only: %v %v %v %v", r["charged"], r["addons_charged"], r["charged_total"], r["addons_ended"])
	}
	if c := e.credits(shop.ID); c != 0 {
		t.Fatalf("credits %v, want 0", c)
	}

	// prices: add-ons under a key of their own
	prices := fmt.Sprintf("/api/v1/resellers/%d/prices", shop.ID)
	got := e.ok(call{method: "GET", path: prices, key: tk}, 200)
	for _, p := range got["prices"].([]any) {
		if int(p.(map[string]any)["package_id"].(float64)) == sports {
			t.Fatal("an add-on among the package prices")
		}
	}
	found := false
	for _, p := range got["addon_prices"].([]any) {
		if m := p.(map[string]any); int(m["addon_id"].(float64)) == sports {
			found = m["list_credits"] == 6.0 && m["credits"] == nil
		}
	}
	if !found {
		t.Fatalf("addon_prices: %v", got["addon_prices"])
	}
	e.ok(call{method: "PUT", path: prices, key: tk, body: fmt.Sprintf(`{"prices":[{"package_id":%d,"credits":8}],"addon_prices":[{"addon_id":%d,"credits":4}]}`, home, sports)}, 200)
	// a client that knows only packages writes its prices: the add-on's stays
	e.ok(call{method: "PUT", path: prices, key: tk, body: `{"prices":[]}`}, 200)
	own, err := e.st.ResellerPrices(e.ctx, shop.ID)
	if err != nil || len(own) != 1 || own[sports] != credit.Whole(4) {
		t.Fatalf("prices after a write without addon_prices: %v %v", own, err)
	}
	// each under its own key only
	e.fails(call{method: "PUT", path: prices, key: tk, body: fmt.Sprintf(`{"prices":[{"package_id":%d,"credits":8}]}`, sports)}, 400, "bad_request")
	e.fails(call{method: "PUT", path: prices, key: tk, body: fmt.Sprintf(`{"prices":[],"addon_prices":[{"addon_id":%d,"credits":8}]}`, home)}, 400, "bad_request")
	if own, _ := e.st.ResellerPrices(e.ctx, shop.ID); len(own) != 1 || own[sports] != credit.Whole(4) {
		t.Fatalf("a refused write changed the prices: %v", own)
	}
	e.ok(call{method: "PUT", path: prices, key: tk, body: `{"prices":[],"addon_prices":[]}`}, 200)
	if own, _ := e.st.ResellerPrices(e.ctx, shop.ID); len(own) != 0 {
		t.Fatalf("prices after both were cleared: %v", own)
	}
}

// TestCatalogOfAnAddon: a reseller that may sell an add-on sees its channels.
func TestCatalogOfAnAddon(t *testing.T) {
	e, _ := setupCatalog(t)
	c := e.content()
	shop := e.account("addon-catalog", store.RoleReseller, nil, 0)
	k := e.key(shop, adminauth.AllScopes)
	p := e.pkg("Catalog base", 30, 1, 1, false, true)
	e.pkgBouquet(p, c.bq["a"])
	if got := names(t, e.ok(call{method: "GET", path: "/api/v1/channels", key: k}, 200), "channels", "name"); len(got) != 1 || got[0] != "Channel a" {
		t.Fatalf("without the add-on: %v", got)
	}
	var addon int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO packages (name, duration_days, credits, enabled, is_addon) VALUES ('Catalog add-on', 30, 10, true, true) RETURNING id`).Scan(&addon); err != nil {
		t.Fatal(err)
	}
	e.pkgBouquet(addon, c.bq["b"])
	if got := names(t, e.ok(call{method: "GET", path: "/api/v1/channels", key: k}, 200), "channels", "name"); len(got) != 2 || got[0] != "Channel a" || got[1] != "Channel b" {
		t.Fatalf("with the add-on: %v", got)
	}
}
