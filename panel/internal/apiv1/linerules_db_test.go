package apiv1

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPackageRulesOverV1: a line made over the API – the way the WHMCS
// module makes one – starts with its package's access rules; the package and
// the line show them; a package for the other kind of line is refused.
func TestPackageRulesOverV1(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("rules", store.RoleReseller, nil, 20)
	k := e.key(shop, whmcs)
	home := e.pkg("Home", 30, 1, 2, false, true) // one credit
	magOnly := e.pkg("Boxes", 30, 1, 1, false, true)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET allowed_countries = '{DE,AT}', allowed_uas = '{PlayerOne}', isp_lock = true WHERE id = $1`, home); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET line_kinds = 'mag' WHERE id = $1`, magOnly); err != nil {
		t.Fatal(err)
	}
	list := func(v any) string { return fmt.Sprint(v) }

	body := e.ok(call{method: "GET", path: "/api/v1/packages", key: k}, 200)
	pkgs, _ := body["packages"].([]any)
	seen := map[string]map[string]any{}
	for _, p := range pkgs {
		m, _ := p.(map[string]any)
		seen[fmt.Sprint(m["name"])] = m
	}
	if p := seen["Home"]; p == nil || list(p["allowed_countries"]) != "[DE AT]" || list(p["allowed_uas"]) != "[PlayerOne]" || p["isp_lock"] != true || p["allow_vpn"] != false || p["line_kinds"] != "all" {
		t.Errorf("the package: %v", p)
	}
	if p := seen["Boxes"]; p == nil || p["line_kinds"] != "mag" || list(p["allowed_countries"]) != "[]" {
		t.Errorf("the package for MAG lines: %v", p)
	}

	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"external_ref":"rules-1"}`, home)}, 201)
	if list(line["allowed_countries"]) != "[DE AT]" || list(line["allowed_uas"]) != "[PlayerOne]" || line["isp_lock"] != true || line["allow_vpn"] != false {
		t.Errorf("the new line: %v", line)
	}
	got := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/%d", lineID(line)), key: k}, 200)
	if list(got["allowed_countries"]) != "[DE AT]" || got["isp_lock"] != true {
		t.Errorf("the line read again: %v", got)
	}
	// how the line is served (store/linedelivery.go) is the team's to read
	team := e.key(e.account("rules-team", "owner", nil, 0), whmcs)
	linePath := fmt.Sprintf("/api/v1/lines/%d", lineID(line))
	for _, f := range []string{"prefer_server", "out_formats", "conn_rule"} {
		if _, ok := got[f]; ok {
			t.Errorf("a reseller's key reads %s of a line", f)
		}
		if _, ok := seen["Home"][f]; ok {
			t.Errorf("a reseller's key reads %s of a package", f)
		}
		if _, ok := e.ok(call{method: "GET", path: linePath, key: team}, 200)[f]; !ok {
			t.Errorf("the team's key does not read %s", f)
		}
	}
	// a package for MAG lines makes no line with a user name
	if status, body, _ := e.do(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, magOnly)}); status != 409 {
		t.Errorf("a line with a package for MAG lines: %d %v", status, body)
	}
	// nor does the line move to it, by a package change or a renewal; its own package renews it
	path := fmt.Sprintf("/api/v1/lines/%d", lineID(line))
	for _, action := range []string{"/change-package", "/renew"} {
		if status, body, _ := e.do(call{method: "POST", path: path + action, key: k, body: fmt.Sprintf(`{"package_id":%d}`, magOnly)}); status != 409 || errCode(body) != "conflict" {
			t.Errorf("%s with a package for MAG lines: %d %v", action, status, body)
		}
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET line_kinds = 'mag' WHERE id = $1`, home); err != nil {
		t.Fatal(err)
	}
	e.ok(call{method: "POST", path: path + "/renew", key: k, body: fmt.Sprintf(`{"package_id":%d}`, home)}, 200)
	if got := e.credits(shop.ID); got != 18 {
		t.Errorf("credits %v, want 18: a refused request was charged", got)
	}
}
