package adminauth

import (
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

func TestScopeFor(t *testing.T) {
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/auth/me", ""},
		{"GET", "/api/v1/ping", ""},
		{"GET", "/api/auth/credits", ScopeCreditsRead},
		{"GET", "/api/v1/credits", ScopeCreditsRead},
		{"GET", "/api/admin/packages", ScopePackagesRead},
		{"GET", "/api/v1/packages", ScopePackagesRead},
		{"POST", "/api/admin/packages", ScopeAccountAdmin}, // changing packages is not provisioning
		{"GET", "/api/admin/lines", ScopeLinesRead},
		{"GET", "/api/admin/lines/12/access", ScopeLinesRead},
		{"GET", "/api/admin/users", ScopeLinesRead}, // the old alias
		{"GET", "/api/v1/lines/12", ScopeLinesRead},
		{"POST", "/api/admin/lines", ScopeLinesWrite},
		{"POST", "/api/admin/lines/12/extend", ScopeLinesWrite},
		{"PATCH", "/api/admin/users/12", ScopeLinesWrite},
		{"DELETE", "/api/v1/lines/12", ScopeLinesWrite},
		{"POST", "/api/v1/lines/12/renew", ScopeLinesWrite},
		{"POST", "/api/admin/lines/decode-link", ScopeLinesRead}, // reads only
		{"GET", "/api/admin/linesx", ScopeAccountRead},           // a prefix only counts as a whole segment
		{"GET", "/api/admin/webhooks", ScopeAccountRead},
		{"GET", "/api/admin/stats", ScopeAccountRead},
		{"POST", "/api/admin/webhooks", ScopeAccountAdmin},
		{"POST", "/api/admin/accounts/3/credits", ScopeAccountAdmin},
		{"POST", "/api/auth/me", ScopeAccountAdmin},
		{"POST", "/api/v1/lines/12/extend", ScopeLinesWrite},
		{"GET", "/api/v1/channels", ScopeAccountRead}, // more than a billing system needs
		{"GET", "/api/v1/servers", ScopeAccountRead},
		{"GET", "/api/v1/unknown", ScopeAccountRead},
		{"GET", "/api/v1/whmcs-module/download", ScopeLinesRead},
		{"GET", "/api/v1/storefront/external-urls", ScopeStorefront}, // read with the same scope
		{"PUT", "/api/v1/storefront/external-urls", ScopeStorefront},
		{"PUT", "/api/admin/storefronts/3", ScopeAccountAdmin}, // the panel's own storefront API stays account:admin
		{"POST", "/api/v1/sso", ScopePanelLogin},
	} {
		if got := scopeFor(c.method, c.path); got != c.want {
			t.Errorf("scopeFor(%s %s) = %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

func TestCleanScopes(t *testing.T) {
	if got, ok := CleanScopes([]string{"credits:read", "lines:write", "lines:read", "lines:read"}); !ok || !slices.Equal(got, []string{"lines:read", "lines:write", "credits:read"}) {
		t.Fatalf("CleanScopes = %v, %v", got, ok)
	}
	for _, bad := range [][]string{nil, {}, {"lines:delete"}, {"lines:read", "read_only"}} {
		if _, ok := CleanScopes(bad); ok {
			t.Errorf("CleanScopes(%v) accepted", bad)
		}
	}
	if writeScope(ReadScopes) || !writeScope([]string{ScopeLinesWrite}) || !writeScope([]string{ScopeAccountAdmin}) ||
		!writeScope([]string{ScopeStorefront}) || !writeScope([]string{ScopePanelLogin}) {
		t.Fatal("writeScope")
	}
	if hasScope([]string{ScopeAccountAdmin}, ScopePanelLogin) || hasScope([]string{ScopeAccountAdmin}, ScopeStorefront) {
		t.Fatal("account:admin includes the scopes given only by choice")
	}
	if !hasScope(nil, "") || !hasScope([]string{ScopeAccountAdmin}, ScopeAccountRead) || hasScope([]string{ScopeAccountRead}, ScopeAccountAdmin) || hasScope(ReadScopes, ScopeLinesWrite) {
		t.Fatal("hasScope")
	}
}

func TestAllowedIPs(t *testing.T) {
	got, bad := CleanAllowedIPs([]string{" 203.0.113.10 ", "198.51.100.77/24", "2001:DB8::1", "::ffff:192.0.2.1", "", "203.0.113.10", "2001:db8:1::/48"})
	want := []string{"203.0.113.10", "198.51.100.0/24", "2001:db8::1", "192.0.2.1", "2001:db8:1::/48"}
	if bad != "" || !slices.Equal(got, want) {
		t.Fatalf("CleanAllowedIPs = %v, %q; want %v", got, bad, want)
	}
	for _, b := range []string{"example.com", "10.0.0.0/33", "300.1.1.1", "10.0.0.1-10.0.0.9"} {
		if _, bad := CleanAllowedIPs([]string{"10.0.0.1", b}); bad != b {
			t.Errorf("CleanAllowedIPs(%q): bad = %q", b, bad)
		}
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = "10.0.0." + string(rune('0'+i/10)) + string(rune('0'+i%10))
	}
	if _, bad := CleanAllowedIPs(many); bad == "" {
		t.Fatal("51 entries accepted")
	}

	list := want
	for ip, ok := range map[string]bool{
		"203.0.113.10": true, "198.51.100.200": true, "::ffff:198.51.100.1": true, "2001:db8::1": true, "2001:db8:1:ff::9": true,
		"203.0.113.11": false, "198.51.101.1": false, "2001:db8::2": false, "": false, "not-an-ip": false,
	} {
		if got := ipAllowed(list, ip); got != ok {
			t.Errorf("ipAllowed(%q) = %v, want %v", ip, got, ok)
		}
	}
	if !ipAllowed(nil, "203.0.113.99") {
		t.Fatal("an empty list must allow every address")
	}
}

// TestKeyInput: a create without scopes keeps the old read_only meaning;
// panel:login only comes by choice.
func TestKeyInput(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{b: b}
	req := httptest.NewRequest("POST", "/api/auth/api-keys", nil)
	for _, c := range []struct {
		scopes   *[]string
		readOnly bool
		want     []string
	}{
		{nil, false, AllScopes[:len(AllScopes)-1]}, // a full key, without sign-in links (panel:login)
		{nil, true, ReadScopes},
		{&[]string{"packages:read", "lines:read"}, true, []string{"lines:read", "packages:read"}}, // scopes win
	} {
		got, ips, ok := s.keyInput(httptest.NewRecorder(), req, c.scopes, c.readOnly, []string{"203.0.113.0/24"})
		if !ok || !slices.Equal(got, c.want) || !slices.Equal(ips, []string{"203.0.113.0/24"}) {
			t.Errorf("keyInput(%v, %v) = %v %v %v, want %v", c.scopes, c.readOnly, got, ips, ok, c.want)
		}
	}
	for _, c := range []struct {
		scopes []string
		ips    []string
	}{{[]string{}, nil}, {[]string{"lines:all"}, nil}, {[]string{"lines:read"}, []string{"10.0.0.0/40"}}} {
		w := httptest.NewRecorder()
		if _, _, ok := s.keyInput(w, req, &c.scopes, false, c.ips); ok || w.Code != 400 {
			t.Errorf("keyInput(%v, %v) accepted (%d)", c.scopes, c.ips, w.Code)
		}
	}
}
