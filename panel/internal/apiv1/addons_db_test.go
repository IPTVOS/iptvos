package apiv1

import (
	"fmt"
	"testing"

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
