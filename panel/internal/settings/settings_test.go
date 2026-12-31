package settings

import (
	"slices"
	"testing"
)

func TestBlocklists(t *testing.T) {
	v := defaults()
	v.IPBlocklist = "# office\n10.0.0.0/8\n203.0.113.7\n"
	v.UABlocklist = "python-requests\n<empty>"
	if err := v.compile(); err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]bool{"10.1.2.3": true, "203.0.113.7": true, "203.0.113.8": false, "::ffff:10.0.0.1": true} {
		if got := v.IPBlocked(ip); got != want {
			t.Errorf("IPBlocked(%s) = %v", ip, got)
		}
	}
	if !v.UABlocked("Python-Requests/2.31") || !v.UABlocked("") || v.UABlocked("TiviMate/5.1") {
		t.Error("UABlocked")
	}
	v.IPBlocklist = "not-an-ip"
	if v.compile() == nil {
		t.Error("invalid IP accepted")
	}
}

func TestNormalize(t *testing.T) {
	if _, err := normalize("token_ttl_hours", float64(0)); err == nil {
		t.Error("0 hours accepted")
	}
	if v, err := normalize("api_per_minute", float64(120)); err != nil || v != "120" {
		t.Error(v, err)
	}
	if _, err := normalize("unknown", true); err == nil {
		t.Error("unknown key accepted")
	}
}

func TestServerSettings(t *testing.T) {
	SetLanguages([]string{"en", "de", "tr"})
	defer SetLanguages(nil)
	for k, ok := range map[[2]string]bool{
		{"server_name", " My TV "}: true, {"server_name", ""}: false, {"server_name", "a\nb"}: false,
		{"default_lang", "de"}: true, {"default_lang", "xx"}: false,
		{"timezone", "Europe/Berlin"}: true, {"timezone", "Mars/Base"}: false, {"timezone", ""}: false,
		{"update_channel", "stable"}: true, {"update_channel", "../x"}: false,
	} {
		if _, err := normalize(k[0], k[1]); (err == nil) != ok {
			t.Errorf("%s=%q: err %v", k[0], k[1], err)
		}
	}
	v := defaults()
	v.Timezone = "Europe/Berlin"
	_ = v.compile()
	if v.Location().String() != "Europe/Berlin" {
		t.Error(v.Location())
	}
}

// TestMagPortalHost: the host of MAG portal URLs (a bare host name); the
// settings of the removed apps module and VPN are no longer accepted (#39).
func TestMagPortalHost(t *testing.T) {
	if v, err := normalize("mag_portal_host", "MAG.Example.com"); err != nil || v != "mag.example.com" {
		t.Fatalf("host: %v %q", err, v)
	}
	if _, err := normalize("mag_portal_host", "https://mag.example.com/x"); err == nil {
		t.Fatal("URL accepted as host")
	}
	v := Values{MagPortalHost: "mag.example.com"}
	if v.MagPortalBase("http://panel.example.com") != "http://mag.example.com" || (&Values{}).MagPortalBase("https://p.example") != "https://p.example" {
		t.Fatal("MagPortalBase")
	}
	for _, k := range []string{"playlist_logins", "hide_server_address", "hide_server_address_resellers", "mag_portal_visible_customers",
		"app_device_prefix", "app_device_changes_per_day", "app_live_format", "vpn_enabled", "vpn_mode", "vpn_dns", "vpn_show_region"} {
		if _, ok := fields[k]; ok {
			t.Fatalf("%s is still a setting", k)
		}
		if _, err := normalize(k, "x"); err == nil {
			t.Fatalf("%s accepted", k)
		}
	}
}

// TestKeysDefaults: Keys lists every setting a PATCH takes, sorted (Settings ›
// Export / Import); Defaults is a fresh panel (Settings › Changed).
func TestKeysDefaults(t *testing.T) {
	keys := Keys()
	if len(keys) != len(fields) || !slices.IsSorted(keys) || !slices.Contains(keys, "server_name") {
		t.Fatalf("keys: %d of %d, sorted %v", len(keys), len(fields), slices.IsSorted(keys))
	}
	if d := Defaults(); !d.PlaylistEnabled || d.ResellerPath != "reseller" {
		t.Fatalf("defaults: %+v", d)
	}
}

// TestLinkProtectionDefault: a new panel, and "Reset all", leave the link
// protection off.
func TestLinkProtectionDefault(t *testing.T) {
	if v := Defaults(); v.BindTokenIP || v.PlaylistLinks != "play" || v.TokenTTLHours != 24 {
		t.Fatalf("bound %v, links %s, %d h", v.BindTokenIP, v.PlaylistLinks, v.TokenTTLHours)
	}
}
