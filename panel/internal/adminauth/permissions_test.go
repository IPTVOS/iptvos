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
		{"/api/admin/tickets/kb", false, true},
		{"/api/admin/tickets/mailbox", false, false}, // settings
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

// TestStaffPagesReachTheirRoutes: what the pages of an area ask the server
// for is open to that area, and nothing more than reading in another one.
func TestStaffPagesReachTheirRoutes(t *testing.T) {
	cases := []struct {
		area, path  string
		read, write bool
	}{
		{"", "/api/admin/move/state", true, false}, // every page
		{"", "/api/admin/modules", true, false},
		{"", "/api/admin/whmcs-module", true, false}, // the account's own page
		{"", "/api/admin/geo", true, false},
		{"lines", "/api/admin/trials", true, true},
		{"lines", "/api/admin/restream-packages", true, true},
		{"lines", "/api/admin/fingerprint/detect", true, true},
		{"lines", "/api/admin/bouquets", true, false}, // chosen on the line and the package
		{"lines", "/api/admin/categories", true, false},
		{"vod", "/api/admin/categories", true, false},
		{"channels", "/api/admin/start-passes/3", true, true},
		{"channels", "/api/admin/catalog/templates/apply", true, true},
		{"lines", "/api/admin/catalog/templates", false, false},
		{"channels", "/api/admin/streams/12/picture", true, true},
		{"servers", "/api/admin/streams/12/picture", false, false},
		{"billing", "/api/admin/plans", true, true},
		{"billing", "/api/admin/account-plans", true, true},
		{"accounts", "/api/admin/plans", true, false}, // chosen on the account
		{"settings", "/api/admin/status-page", true, true},
		{"settings", "/api/admin/status-page/components/live", true, true},
		{"servers", "/api/admin/status-page", true, false}, // the components' names in the tab Maintenance
		{"servers", "/api/admin/status-page/components/live", true, false},
		{"servers", "/api/admin/status-page/incidents/4/updates", true, true}, // those the status watch opened (admin/statuspage.go)
		{"support", "/api/admin/status-page/incidents/4/updates", true, true},
		{"settings", "/api/admin/status-page/incidents/4/updates", false, false},
		{"servers", "/api/admin/status-page/notes", true, true},
		{"settings", "/api/admin/status-page/notes", false, false},
		{"servers", "/api/admin/engine/reach/overview", true, true},
		{"lines", "/api/admin/engine/reach/overview", false, false},
		{"support", "/api/admin/status-page", false, false},
		{"servers", "/api/admin/maintenance", true, true}, // the tab of Incidents
		{"support", "/api/admin/bouquets", false, false},
		// a title's file: by the title's right or the servers'; the library's imports, moves and settings by the servers' only
		{"vod", "/api/admin/engine/vod/12", true, true},
		{"vod", "/api/admin/engine/vod/12/check", true, true},
		{"vod", "/api/admin/engine/vod/12/use", true, true},
		{"vod", "/api/admin/titles/bulk", true, true},
		{"vod", "/api/admin/titles/bulk/preview", true, true},
		{"servers", "/api/admin/engine/vod/12", true, true},
		{"servers", "/api/admin/engine/vod/12/check", true, true},
		{"servers", "/api/admin/titles/bulk", false, false},
		{"channels", "/api/admin/engine/vod/12", false, false},
		{"vod", "/api/admin/engine/vod", false, false},
		{"vod", "/api/admin/engine/vod/", false, false},
		{"vod", "/api/admin/engine/vod/upload", false, false},
		{"vod", "/api/admin/engine/vod/settings", false, false},
		{"vod", "/api/admin/engine/vod/12/move", false, false},
		{"vod", "/api/admin/engine/vod/12/retry", false, false},
		{"vod", "/api/admin/engine/vod/12/check/x", false, false},
		{"vod", "/api/admin/engine/servers/12", false, false},
		// a channel's own encoder: by the channels' right (reading shows the state, changing the key), not the servers'
		{"channels", "/api/admin/engine/channels/12/ingest", true, true},
		{"channels", "/api/admin/engine/channels/12/ingest/secrets", true, true},
		{"channels", "/api/admin/engine/channels/12/ingest/new-key", true, true},
		{"servers", "/api/admin/engine/channels/12/ingest", false, false},
		{"servers", "/api/admin/engine/channels/12/ingest/secrets", false, false},
		{"channels", "/api/admin/engine/channels/12", false, false},
		{"channels", "/api/admin/engine/channels/x/ingest", false, false},
		{"channels", "/api/admin/engine/channels/ingest", false, false},
		// the Watch Folders of the stream servers: by the library's right only
		{"vod", "/api/admin/vod/watch-folders", true, true},
		{"vod", "/api/admin/vod/watch-folders/3", true, true},
		{"vod", "/api/admin/vod/watch-folders/scan", true, true},
		{"vod", "/api/admin/vod/watch-folders/dirs", true, true},
		{"servers", "/api/admin/vod/watch-folders", false, false},
		{"servers", "/api/admin/vod/watch-folders/dirs", false, false},
		{"channels", "/api/admin/vod/watch-folders", false, false},
		{"lines", "/api/admin/plans", false, false},
		// the events of all channels and servers: by either right; the logs by the servers' only; the thresholds by the settings'
		{"channels", "/api/admin/events", true, true},
		{"servers", "/api/admin/events", true, true},
		{"lines", "/api/admin/events", false, false},
		{"connections", "/api/admin/events", false, false},
		{"servers", "/api/admin/server-logs", true, true},
		{"servers", "/api/admin/server-logs/sources", true, true},
		{"channels", "/api/admin/server-logs", false, false},
		{"settings", "/api/admin/server-logs", false, false},
		{"settings", "/api/admin/alert-rules", true, true},
		{"servers", "/api/admin/alert-rules", false, false},
		{"connections", "/api/admin/connections/quality", true, true},
		{"servers", "/api/admin/connections/quality", false, false},
		{"servers", "/api/admin/support-bundle", false, false}, // and the route admits the owner only
	}
	for _, c := range cases {
		perms := map[string]string{c.area: "write"}
		if got := staffAllows(perms, c.path, false); got != c.read {
			t.Errorf("%s reads %s: %v", c.area, c.path, got)
		}
		if got := staffAllows(perms, c.path, true); got != c.write {
			t.Errorf("%s changes %s: %v", c.area, c.path, got)
		}
		if staffAllows(map[string]string{c.area: "read"}, c.path, true) {
			t.Errorf("%s read only: changes %s", c.area, c.path)
		}
	}
}
