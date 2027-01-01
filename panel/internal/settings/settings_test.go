package settings

import (
	"slices"
	"strings"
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

// TestTextLimits: the limits count letters, not the bytes of an umlaut or a
// Turkish or Cyrillic letter.
func TestTextLimits(t *testing.T) {
	for key, max := range map[string]int{"server_name": 60, "portal_name": 60, "broadcast_message": 500, "portal_css": 20000} {
		if _, err := normalize(key, strings.Repeat("ü", max)); err != nil {
			t.Errorf("%s: %d letters refused: %v", key, max, err)
		}
		if _, err := normalize(key, strings.Repeat("ü", max+1)); err == nil {
			t.Errorf("%s: %d letters taken", key, max+1)
		}
	}
	logo := "https://example.com/"
	if _, err := normalize("portal_logo", logo+strings.Repeat("ü", 500-len(logo))); err != nil {
		t.Errorf("portal_logo: 500 letters refused: %v", err)
	}
	if _, err := normalize("portal_logo", logo+strings.Repeat("ü", 501-len(logo))); err == nil {
		t.Error("portal_logo: 501 letters taken")
	}
}

// A user agent rule is a part of the user agent or the whole of it; clients
// without a user agent pass unless the switch (or the old "<empty>" rule) says no.
func TestUARules(t *testing.T) {
	v := defaults()
	v.UABlocklist = "curl/"
	v.UAExactList = "VLC\nLavf/58.76.100"
	_ = v.compile()
	for ua, want := range map[string]bool{
		"curl/8.1": true, "libCURL/7": true, // a part, as before
		"vlc": true, " VLC ": true, "VLC/3.0.20 LibVLC/3.0.20": false, // the whole text only
		"lavf/58.76.100": true, "Lavf/58.76.1000": false,
		"": false, "TiviMate/5.1": false,
	} {
		if got := v.UABlocked(ua); got != want {
			t.Errorf("%q: blocked %v, want %v", ua, got, want)
		}
	}
	v.UARefuseEmpty = true
	if !v.UABlocked("") || !v.UABlocked("  ") || v.UABlocked("TiviMate/5.1") {
		t.Error("refuse clients without a user agent")
	}
	e := defaults()
	e.UARefuseEmpty = true
	_ = e.compile()
	if !e.UABlocked("") || e.UABlocked("x") {
		t.Error("the switch works without any rule")
	}
}

func TestCountryRule(t *testing.T) {
	if got, ok := NormCountries(" de, AT\nde,ch "); !ok || got != "AT,CH,DE" {
		t.Errorf("NormCountries: %q %v", got, ok)
	}
	for _, bad := range []string{"DEU", "D", "D1", "de;at"} {
		if _, ok := NormCountries(bad); ok {
			t.Errorf("NormCountries took %q", bad)
		}
	}
	v := defaults()
	_ = v.compile()
	if v.CountryRule() || v.CountryRefused("US") {
		t.Error("off by default")
	}
	v.CountryMode, v.CountryList = "allow", "AT,DE"
	_ = v.compile()
	if !v.CountryRule() || v.CountryRefused("DE") || v.CountryRefused("de") || !v.CountryRefused("US") || v.CountryRefused("") {
		t.Error("allow only these")
	}
	v.CountryMode = "block"
	_ = v.compile()
	if !v.CountryRefused("DE") || v.CountryRefused("US") || v.CountryRefused("") {
		t.Error("block these")
	}
	v.CountryList = "" // "allow only" nothing would refuse everybody: the rule is off
	v.CountryMode = "allow"
	_ = v.compile()
	if v.CountryRule() || v.CountryRefused("US") {
		t.Error("a rule without countries is off")
	}
	if _, err := normalize("country_mode", "maybe"); err == nil {
		t.Error("country_mode takes anything")
	}
	if got, err := normalize("country_list", "de , fr"); err != nil || got != "DE,FR" {
		t.Errorf("country_list: %q %v", got, err)
	}
}
