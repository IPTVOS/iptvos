package adminauth

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestStaffAllows(t *testing.T) {
	perms := map[string]string{"lines": "write", "channels": "read", "support": "read"}
	cases := []struct {
		path  string
		write bool
		want  bool
	}{
		{"/api/admin/lines", false, true},
		{"/api/admin/lines/5/extend", true, true},
		{"/api/admin/packages", false, true},
		{"/api/admin/streams", false, true},
		{"/api/admin/streams/3", true, false}, // read only
		{"/api/admin/settings", false, false},
		{"/api/admin/accounts", false, false},
		{"/api/admin/dashboard", false, true}, // monitor is always readable
		{"/api/admin/dashboard", true, false},
		{"/api/admin/lookup", false, true}, // via support
		{"/api/admin/unknown-thing", false, false},
		{"/api/auth/me", false, false},
		{"/api/admin/requests/4/approve", true, false},
		{"/api/admin/restream", false, true}, // via lines
		{"/api/admin/restream/7/ignore", true, true},
		{"/api/admin/ops-incidents", false, false}, // servers: no right
		{"/api/admin/features", false, true},       // monitor
		{"/api/v1/whmcs-module/download", false, true},
		{"/api/v1/sso", true, true},                       // via lines
		{"/api/v1/storefront/external-urls", true, false}, // storefronts or billing: no right
		{"/api/v1/storefront/external-urls", false, false},
	}
	for _, c := range cases {
		if got := staffAllows(perms, c.path, c.write); got != c.want {
			t.Errorf("%s write=%v: got %v", c.path, c.write, got)
		}
	}
}

// TestStorefrontSettingsArea: the "Resellers may sell through another shop"
// switch belongs to the shops, like the slots: Storefronts or Billing.
func TestStorefrontSettingsArea(t *testing.T) {
	const p = "/api/admin/storefront-settings"
	for _, area := range []string{"storefronts", "billing"} {
		w := map[string]string{area: "write"}
		if !staffAllows(w, p, false) || !staffAllows(w, p, true) {
			t.Errorf("%s write: denied", area)
		}
		r := map[string]string{area: "read"}
		if !staffAllows(r, p, false) {
			t.Errorf("%s read: denied to read", area)
		}
		if staffAllows(r, p, true) {
			t.Errorf("%s read: allowed to write", area)
		}
	}
	if staffAllows(map[string]string{"lines": "write"}, p, false) {
		t.Error("lines write: allowed")
	}
}

// TestPrincipalSees: what a response may include for an account (the menu's
// counts): staff with custom rights by their right, every other role always.
func TestPrincipalSees(t *testing.T) {
	staff := &Principal{Role: "staff", Admin: &store.Admin{Permissions: map[string]string{"billing": "read", "lines": "none"}}}
	if !staff.Sees("billing") || staff.Sees("lines") || staff.Sees("servers") {
		t.Errorf("staff: billing %v lines %v servers %v", staff.Sees("billing"), staff.Sees("lines"), staff.Sees("servers"))
	}
	for _, p := range []*Principal{{Role: "owner", Admin: &store.Admin{}}, {Role: "admin", Admin: &store.Admin{}}, {APIKey: true, Role: "owner"}} {
		if !p.Sees("billing") {
			t.Errorf("%s: billing hidden", p.Role)
		}
	}
	var none *Principal
	if none.Sees("billing") {
		t.Error("no account sees billing")
	}
}
