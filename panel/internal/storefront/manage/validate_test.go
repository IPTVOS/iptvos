package manage

import (
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

func testCatalog() catalog {
	return catalog{
		cur:   store.Currencies{Base: "EUR", FX: map[string]float64{"USD": 1.1}},
		langs: []string{"en", "de", "tr", "es", "fr"},
		pkgs: map[int]*store.Package{
			1: {ID: 1, Name: "Month", DurationDays: 30, Credits: 1, PriceCents: 1000, Enabled: true, MinPrices: map[string]int{"EUR": 900, "GBP": 800}},
			2: {ID: 2, Name: "Year", DurationDays: 365, Credits: 10, PriceCents: 9000, Enabled: true},
			6: {ID: 6, Name: "Week", DurationDays: 7, Credits: 1, PriceCents: 300, Enabled: true},
			3: {ID: 3, Name: "Gift", Credits: 0, PriceCents: 500, Enabled: true},
			4: {ID: 4, Name: "Trial", Credits: 0, IsTrial: true, Enabled: true},
		},
		restream: map[int]bool{7: true},
		cats:     map[int]bool{5: true},
	}
}

func TestCleanName(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"  North   TV \n", "North TV", true},
		{"", "", false},
		{"   ", "", false},
		{strings.Repeat("ä", 60), strings.Repeat("ä", 60), true},
		{strings.Repeat("a", 61), "", false},
	}
	for _, c := range cases {
		got, err := cleanName(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%q: got %q, %v", c.in, got, err)
		}
	}
}

// what the database accepts as a slug
var slugRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

func TestMakeSlug(t *testing.T) {
	none := func(string) bool { return false }
	taken := func(list ...string) func(string) bool {
		return func(s string) bool { return in(list, s) }
	}
	cases := []struct {
		name  string
		taken func(string) bool
		want  string
	}{
		{"North TV", none, "north-tv"},
		{"  Müller & Söhne – Çay! ", none, "mueller-soehne-cay"},
		{"---", none, "shop"},
		{"日本", none, "shop"},
		{"North TV", taken("north-tv"), "north-tv-2"},
		{"North TV", taken("north-tv", "north-tv-2"), "north-tv-3"},
		{"Default", none, "default-2"}, // the default storefront's slug stays its own
		{strings.Repeat("a", 60), none, strings.Repeat("a", 32)},
		{strings.Repeat("ab-", 20), none, "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab"},
		{"4K Sports", none, "4k-sports"},
	}
	for _, c := range cases {
		got := makeSlug(c.name, c.taken)
		if got != c.want {
			t.Errorf("%q: got %q, want %q", c.name, got, c.want)
		}
		if !slugRe.MatchString(got) {
			t.Errorf("%q: %q is not a slug", c.name, got)
		}
	}
}

func TestCleanLangs(t *testing.T) {
	panel := []string{"en", "de", "tr"}
	cases := []struct {
		def   string
		langs []string
		want  []string
	}{
		{"en", []string{"en", "de"}, []string{"en", "de"}},
		{"de", nil, []string{"de"}},
		{"de", []string{"de", "de", "en"}, []string{"de", "en"}},
		{"en", []string{"de"}, nil},       // default not among them
		{"en", []string{"en", "it"}, nil}, // not a language of the panel
		{"it", []string{"it"}, nil},
		{"", []string{"en"}, nil},
	}
	for _, c := range cases {
		got, err := cleanLangs(c.def, c.langs, panel)
		if (err == nil) != (c.want != nil) || (err == nil && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("%s %v: got %v, %v", c.def, c.langs, got, err)
		}
	}
}

func TestCurrencies(t *testing.T) {
	cur := testCatalog().cur
	cases := []struct {
		cur      string
		operator bool
		ok       bool
	}{
		{"EUR", true, true},
		{"USD", true, true},
		{"GBP", true, false}, // no exchange rate: the operator's prices cannot be converted
		{"GBP", false, true}, // a reseller sets its own prices
		{"XXX", false, false},
		{"", true, false},
	}
	for _, c := range cases {
		if err := checkCurrency(c.cur, cur, c.operator); (err == nil) != c.ok {
			t.Errorf("%s operator=%v: %v", c.cur, c.operator, err)
		}
	}
	if got := currencies(cur, true); !reflect.DeepEqual(got, []string{"EUR", "USD"}) {
		t.Errorf("operator currencies: %v", got)
	}
	if got := currencies(cur, false); got[0] != "EUR" || len(got) != len(store.StorefrontCurrencies) {
		t.Errorf("reseller currencies: %v", got)
	}
	// a base currency outside the list is offered too
	if got := currencies(store.Currencies{Base: "SEK"}, true); !reflect.DeepEqual(got, []string{"SEK"}) {
		t.Errorf("other base: %v", got)
	}
	if err := checkCurrency("SEK", store.Currencies{Base: "SEK"}, true); err != nil {
		t.Errorf("the base currency is always allowed: %v", err)
	}
}

func TestCleanURL(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"", "", true},
		{" https://example.com/terms ", "https://example.com/terms", true},
		{"/terms", "/terms", true},
		{"//evil.example/x", "", false},
		{"http://example.com", "", false},
		{"javascript:alert(1)", "", false},
		{"https://", "", false},
		{"https://example.com/a b", "", false},
		{"/a\"onclick", "", false},
		{"terms", "", false},
		{"https://example.com/" + strings.Repeat("a", 500), "", false},
	}
	for _, c := range cases {
		got, err := cleanURL("link", c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%q: got %q, %v", c.in, got, err)
		}
	}
}

func TestCleanPeriods(t *testing.T) {
	cat := testCatalog()
	type per = store.SFPeriods
	line := func(p per) store.SFOfferPeriods { return store.SFOfferPeriods{Line: p} }
	cases := []struct {
		name     string
		in       store.SFOfferPeriods
		reseller bool
		want     per // nil = an error
	}{
		{"periods with and without a price", line(per{"1": {"1": {"EUR": 1500}, "3": {}, "24": {"EUR": 0}}}), false, per{"1": {"1": {"EUR": 1500}, "3": {}, "24": {}}}},
		{"a year package per month", line(per{"2": {"1": {}, "12": {}}}), false, per{"2": {"1": {}, "12": {}}}},
		{"not a period", line(per{"1": {"13": {}}}), false, nil},
		{"a week package in months", line(per{"6": {"1": {}}}), false, nil},
		{"a week package for its days", line(per{"6": {"0": {}}}), false, per{"6": {"0": {}}}},
		{"operator: no minimum", line(per{"1": {"1": {"EUR": 100}}}), false, per{"1": {"1": {"EUR": 100}}}},
		{"reseller: exactly the minimum", line(per{"1": {"1": {"EUR": 900}}}), true, per{"1": {"1": {"EUR": 900}}}},
		{"reseller: below the minimum", line(per{"1": {"1": {"EUR": 899}}}), true, nil},
		{"reseller: the minimum scales with the period", line(per{"1": {"3": {"EUR": 2699}}}), true, nil},
		{"reseller: minimum of that currency", line(per{"1": {"1": {"GBP": 799}}}), true, nil},
		{"reseller: minimum converted", line(per{"1": {"1": {"USD": 989}}}), true, nil}, // 9.00 EUR × 1.1 = 9.90 USD
		{"reseller: converted minimum met", line(per{"1": {"1": {"USD": 990}}}), true, per{"1": {"1": {"USD": 990}}}},
		{"negative", line(per{"2": {"12": {"EUR": -5}}}), false, nil},
		{"too high", line(per{"2": {"12": {"EUR": maxPrice + 1}}}), false, nil},
		{"reseller: package without credits", line(per{"3": {"0": {}}}), true, nil},
		{"trial package", line(per{"4": {"0": {}}}), false, nil},
		{"unknown package", line(per{"99": {"1": {}}}), false, nil},
		{"unknown currency", line(per{"2": {"12": {"XXX": 500}}}), false, nil},
		{"empty", store.SFOfferPeriods{}, false, per{}},
	}
	for _, c := range cases {
		got, err := cleanPeriods(c.in, cat, c.reseller)
		if (err == nil) != (c.want != nil) || (err == nil && !reflect.DeepEqual(got.Line, c.want)) {
			t.Errorf("%s: got %v, %v", c.name, got.Line, err)
		}
	}
	r, err := cleanPeriods(store.SFOfferPeriods{Restream: per{"7": {"24": {"EUR": 50000}, "6": {}}}}, cat, false)
	if err != nil || r.Restream["7"]["24"]["EUR"] != 50000 || r.Restream["7"]["6"] == nil {
		t.Errorf("restream: %v %v", r, err)
	}
	if _, err := cleanPeriods(store.SFOfferPeriods{Restream: per{"7": {"0": {}}}}, cat, false); err == nil {
		t.Error("restream period 0 accepted")
	}
}

// A reseller's storefront prices only the packages its owner may sell.
func TestCleanPeriodsSeller(t *testing.T) {
	cat := testCatalog()
	cat.seller = map[int]credit.Amount{1: 4}
	if _, err := cleanPeriods(store.SFOfferPeriods{Line: store.SFPeriods{"1": {"1": {"EUR": 1500}}}}, cat, true); err != nil {
		t.Errorf("a package it may sell: %v", err)
	}
	if _, err := cleanPeriods(store.SFOfferPeriods{Line: store.SFPeriods{"2": {"12": {"EUR": 500}}}}, cat, true); err == nil {
		t.Error("a package it may not sell was priced")
	}
}

// TestCleanAddonPrices: a storefront's own price for a month of an add-on –
// known add-ons only (a reseller's: those in its catalog), currencies of
// storefronts, a reseller's never under the operator's minimum.
func TestCleanAddonPrices(t *testing.T) {
	cat := testCatalog()
	cat.addons = map[int]*store.Package{50: {ID: 50, Name: "Sports", IsAddon: true, Enabled: true, PriceCents: 900, MinPrices: map[string]int{"EUR": 700}}}
	cat.hiddenAddons = map[int]bool{51: true}
	of := func(m map[string]map[string]int) store.SFOfferPeriods { return store.SFOfferPeriods{LineAddons: m} }
	for _, c := range []struct {
		name     string
		in       map[string]map[string]int
		reseller bool
		want     map[string]map[string]int // nil = an error
	}{
		{"an own price", map[string]map[string]int{"50": {"EUR": 1200}}, false, map[string]map[string]int{"50": {"EUR": 1200}}},
		{"no price is no entry", map[string]map[string]int{"50": {"EUR": 0}}, false, map[string]map[string]int{}},
		{"operator: under the minimum", map[string]map[string]int{"50": {"EUR": 100}}, false, map[string]map[string]int{"50": {"EUR": 100}}},
		{"reseller: the minimum", map[string]map[string]int{"50": {"EUR": 700}}, true, map[string]map[string]int{"50": {"EUR": 700}}},
		{"reseller: under the minimum", map[string]map[string]int{"50": {"EUR": 699}}, true, nil},
		{"one that is switched off keeps its price", map[string]map[string]int{"51": {"EUR": 100}, "50": {"EUR": 800}}, true, map[string]map[string]int{"51": {"EUR": 100}, "50": {"EUR": 800}}},
		{"not an add-on", map[string]map[string]int{"1": {"EUR": 500}}, false, nil},
		{"unknown currency", map[string]map[string]int{"50": {"XXX": 500}}, false, nil},
		{"negative", map[string]map[string]int{"50": {"EUR": -1}}, false, nil},
	} {
		got, err := cleanPeriods(of(c.in), cat, c.reseller)
		if (err != nil) != (c.want == nil) {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if c.want != nil && len(c.want)+len(got.LineAddons) > 0 && !reflect.DeepEqual(got.LineAddons, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got.LineAddons, c.want)
		}
	}
}

func TestCleanSupportLegalAudience(t *testing.T) {
	langs := []string{"en", "de"}
	s, err := cleanSupport(store.SFSupport{Email: " help@example.com ", Telegram: "https://t.me/north_tv", WhatsApp: "+49 (170) 123-4567"}, langs)
	if err != nil || s.Email != "help@example.com" || s.Telegram != "north_tv" || s.WhatsApp != "491701234567" {
		t.Errorf("support: %+v, %v", s, err)
	}
	for _, bad := range []store.SFSupport{{Email: "nobody"}, {Telegram: "a b"}, {WhatsApp: "12ab"}, {Text: strings.Repeat("x", 301)},
		{Hours: map[string]string{"it": "9-17"}}} {
		if _, err := cleanSupport(bad, langs); err == nil {
			t.Errorf("support %+v should fail", bad)
		}
	}
	l, err := cleanLegal(store.SFLegal{TermsURL: "/terms", PrivacyURL: "https://example.com/p", Refund: map[string]string{"en": " 14 days ", "de": ""}}, langs)
	if err != nil || l.Refund["en"] != "14 days" || len(l.Refund) != 1 {
		t.Errorf("legal: %+v, %v", l, err)
	}
	if _, err := cleanLegal(store.SFLegal{TermsURL: "ftp://x"}, langs); err == nil {
		t.Error("a bad terms link should fail")
	}
	a, err := cleanAudience(store.SFAudience{Country: " de ", Focus: "sports"})
	if err != nil || a.Country != "DE" {
		t.Errorf("audience: %+v, %v", a, err)
	}
	for _, bad := range []store.SFAudience{{Country: "DEU"}, {Focus: "news"}} {
		if _, err := cleanAudience(bad); err == nil {
			t.Errorf("audience %+v should fail", bad)
		}
	}
}

// The trial card opens after 10 to 120 seconds (25 when not set); its
// texts are kept to the storefront's languages.
func TestCleanTrialPopup(t *testing.T) {
	langs := catalog{langs: []string{"en", "de"}}
	for in, want := range map[int]int{0: 25, 3: 10, 40: 40, 900: 120} {
		var o store.SFOptions
		o.TrialPopup.On, o.TrialPopup.Delay = true, in
		got, err := cleanOptions(o, langs)
		if err != nil || got.TrialPopup.Delay != want {
			t.Errorf("delay %d: %d, %v; want %d", in, got.TrialPopup.Delay, err, want)
		}
	}
	var o store.SFOptions
	o.TrialPopup.Title = map[string]string{"en": " Try first ", "de": ""}
	got, err := cleanOptions(o, langs)
	if err != nil || got.TrialPopup.Title["en"] != "Try first" || len(got.TrialPopup.Title) != 1 {
		t.Errorf("title: %+v, %v", got.TrialPopup.Title, err)
	}
	for _, bad := range []func(*store.SFOptions){
		func(o *store.SFOptions) { o.TrialPopup.Title = map[string]string{"it": "Prova"} },
		func(o *store.SFOptions) { o.TrialPopup.Text = map[string]string{"en": strings.Repeat("x", 301)} },
	} {
		var o store.SFOptions
		bad(&o)
		if _, err := cleanOptions(o, langs); err == nil {
			t.Errorf("%+v should fail", o.TrialPopup)
		}
	}
}

// Selling through another shop: https addresses only, per package only the
// panel's packages, an address to send the buyers to and the client area
// they renew in; the customer login is read-only unless switched off.
func TestCleanExternal(t *testing.T) {
	cat := testCatalog()
	var o store.SFOptions
	o.OrderVia.Mode = "external"
	o.OrderVia.External = store.SFExternal{URL: " https://billing.example.com/cart.php?a=add&pid=12&billingcycle=monthly ",
		Packages: map[string]string{"1": "https://billing.example.com/cart.php?a=add&pid=3", "2": ""}, RenewURL: "https://billing.example.com/clientarea.php"}
	got, err := cleanOptions(o, cat)
	if err != nil {
		t.Fatal(err)
	}
	e := got.OrderVia.External
	if e.URL != "https://billing.example.com/cart.php?a=add&pid=12&billingcycle=monthly" || len(e.Packages) != 1 || e.OrderURL(1) != "https://billing.example.com/cart.php?a=add&pid=3" || e.OrderURL(2) != e.URL {
		t.Errorf("%+v", e)
	}
	if e.PanelLogin != store.PanelLoginReadonly {
		t.Errorf("panel_login defaults to readonly: %q", e.PanelLogin)
	}
	o.OrderVia.External.PanelLogin = store.PanelLoginOff
	if got, err := cleanOptions(o, cat); err != nil || got.OrderVia.External.PanelLogin != store.PanelLoginOff {
		t.Errorf("panel_login off: %+v %v", got.OrderVia.External, err)
	}
	o.OrderVia.External.PanelLogin = ""
	// no mixed mode: an "only" sent by an older page changes nothing
	var raw store.SFOptions
	if err := json.Unmarshal([]byte(`{"order_via":{"mode":"external","external":{"packages":{"1":"https://billing.example.com/cart.php?a=add&pid=3"},"only":false,"renew_url":"https://billing.example.com/clientarea.php"}}}`), &raw); err != nil {
		t.Fatal(err)
	} else if got, err := cleanOptions(raw, cat); err != nil || !got.OrderVia.External.Hides(2) || got.OrderVia.External.Hides(1) {
		t.Errorf("only: %+v %v", got.OrderVia.External, err)
	}
	for name, bad := range map[string]func(*store.SFExternal){
		"http":       func(e *store.SFExternal) { e.URL = "http://billing.example.com/cart.php" },
		"javascript": func(e *store.SFExternal) { e.URL = "javascript:alert(1)" },
		"script scheme": func(e *store.SFExternal) {
			e.Packages = map[string]string{"1": "JavaScript://billing.example.com/%0aalert(1)"}
		},
		"data":        func(e *store.SFExternal) { e.RenewURL = "data:text/html,hi" },
		"no host":     func(e *store.SFExternal) { e.URL = "https:///cart.php" },
		"relative":    func(e *store.SFExternal) { e.URL = "/cart.php" },
		"user":        func(e *store.SFExternal) { e.URL = "https://me:pw@billing.example.com/" },
		"quote":       func(e *store.SFExternal) { e.URL = `https://billing.example.com/"onclick` },
		"space":       func(e *store.SFExternal) { e.URL = "https://billing.example.com/a b" },
		"unknown pkg": func(e *store.SFExternal) { e.Packages = map[string]string{"99": "https://billing.example.com/"} },
		"not an id":   func(e *store.SFExternal) { e.Packages = map[string]string{"01": "https://billing.example.com/"} },
		"nowhere":     func(e *store.SFExternal) { *e = store.SFExternal{RenewURL: "https://billing.example.com/"} },
		"no renew":    func(e *store.SFExternal) { e.RenewURL = "" },
		"login":       func(e *store.SFExternal) { e.PanelLogin = "full" },
		"trials, no login": func(e *store.SFExternal) {
			e.PanelLogin, e.PanelTrials = store.PanelLoginOff, true // a trial needs a customer account
		},
	} {
		o := o
		bad(&o.OrderVia.External)
		if _, err := cleanOptions(o, cat); err == nil {
			t.Errorf("%s: %+v should fail", name, o.OrderVia.External)
		}
	}
	// off: the addresses are kept for later, still checked
	o.OrderVia.Mode, o.OrderVia.External = "", store.SFExternal{}
	if _, err := cleanOptions(o, cat); err != nil {
		t.Errorf("off: %v", err)
	}
	o.OrderVia.External.URL = "ftp://billing.example.com/"
	if _, err := cleanOptions(o, cat); err == nil {
		t.Error("off: a bad address should fail")
	}
}

func TestPrimaryTokens(t *testing.T) {
	tok, err := primaryTokens("clean", nil, "#FFE000") // a bright yellow: white text would not be readable
	if err != nil || tok["primary"] != "#ffe000" || tok["primary_fg"] != "#000000" {
		t.Errorf("bright colour: %v, %v", tok, err)
	}
	tok, err = primaryTokens("clean", nil, "#1d4ed8")
	if err != nil || tok["primary_fg"] != "" {
		t.Errorf("the theme's button text stays when it is readable: %v, %v", tok, err)
	}
	if tok, err := primaryTokens("clean", map[string]string{"radius": "sm"}, ""); err != nil || tok["radius"] != "sm" || tok["primary"] != "" {
		t.Errorf("no colour picked: %v, %v", tok, err)
	}
	if _, err := primaryTokens("clean", nil, "blue"); err == nil {
		t.Error("not a colour")
	}
}

func raw(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPatch(t *testing.T) {
	cat := testCatalog()
	owner := int64(9)
	operator := func() *store.Storefront {
		return &store.Storefront{Slug: "north", Name: "North", ThemeID: "cinema", Landing: "ssr", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR",
			Tokens: map[string]string{"radius": "lg"}, Legal: store.SFLegal{TermsURL: "/t", PrivacyURL: "/p"}}
	}
	reseller := func() *store.Storefront {
		f := operator()
		f.OwnerID = &owner
		return f
	}
	exists := func(p string) bool { return p == "/sf/media/north/0123456789abcdef0123456789abcdef.png" }
	type M = map[string]any
	cases := []struct {
		name  string
		f     func() *store.Storefront
		in    M
		err   string // "" = fine; else part of the message ("forbidden" = errForbiddenField)
		check func(*testing.T, *store.Storefront)
	}{
		{"only the fields sent change", operator, M{"name": " North  Star "}, "", func(t *testing.T, f *store.Storefront) {
			if f.Name != "North Star" || f.ThemeID != "cinema" || f.Tokens["radius"] != "lg" || f.Legal.TermsURL != "/t" {
				t.Errorf("%+v", f)
			}
		}},
		{"fields that cannot be edited are ignored", operator, M{"id": 5, "slug": "other", "status": "published", "owner_id": 3, "is_default": true}, "",
			func(t *testing.T, f *store.Storefront) {
				if f.Slug != "north" || f.Status != "" || f.OwnerID != nil || f.IsDefault {
					t.Errorf("%+v", f)
				}
			}},
		{"tokens replace the stored ones", operator, M{"tokens": M{"primary": "#2563eb", "unknown": "x"}}, "", func(t *testing.T, f *store.Storefront) {
			if len(f.Tokens) != 1 || f.Tokens["primary"] != "#2563eb" {
				t.Errorf("%v", f.Tokens)
			}
		}},
		{"a sent block replaces the stored one", operator, M{"legal": M{"terms_url": "/terms"}}, "", func(t *testing.T, f *store.Storefront) {
			if f.Legal.TermsURL != "/terms" || f.Legal.PrivacyURL != "" {
				t.Errorf("%+v", f.Legal)
			}
		}},
		{"bad token", operator, M{"tokens": M{"primary": "red"}}, "colour", nil},
		{"unreadable colours", operator, M{"tokens": M{"fg": "#111111", "bg": "#121212"}}, "contrast", nil},
		{"a new theme is checked with the own colours", func() *store.Storefront {
			f := operator()
			f.Tokens = map[string]string{"fg": "#f4f4f5"} // light text: fine on cinema, not on clean
			return f
		}, M{"theme_id": "clean"}, "contrast", nil},
		{"unknown theme", operator, M{"theme_id": "neon"}, "theme", nil},
		{"name too long", operator, M{"name": strings.Repeat("a", 61)}, "name", nil},
		{"wrong type", operator, M{"name": 5}, "name", nil},
		{"languages", operator, M{"default_lang": "de", "langs": []string{"de", "en"}}, "", func(t *testing.T, f *store.Storefront) {
			if f.DefaultLang != "de" || len(f.Langs) != 2 {
				t.Errorf("%+v", f)
			}
		}},
		{"default language not offered", operator, M{"default_lang": "de"}, "default_lang", nil},
		{"operator currency without a rate", operator, M{"currency": "GBP"}, "exchange rate", nil},
		{"reseller currency without a rate", reseller, M{"currency": "GBP"}, "", nil},
		{"own upload", operator, M{"logo": "/sf/media/north/0123456789abcdef0123456789abcdef.png"}, "", nil},
		{"upload that does not exist", operator, M{"logo": "/sf/media/north/ffffffffffffffffffffffffffffffff.png"}, "upload", nil},
		{"upload of another storefront", operator, M{"og_image": "/sf/media/south/0123456789abcdef0123456789abcdef.png"}, "upload", nil},
		{"an address is no upload", operator, M{"favicon": "https://example.com/x.png"}, "upload", nil},
		{"clearing an image", operator, M{"logo": ""}, "", nil},
		{"packages", operator, M{"package_ids": []int{1, 2, 2, 3}, "category_ids": []int{5}, "restream_package_ids": []int{7}, "trial_package_ids": []int{4}}, "",
			func(t *testing.T, f *store.Storefront) {
				if !reflect.DeepEqual(f.PackageIDs, []int{1, 2, 3}) || len(f.RestreamPackageIDs) != 1 || len(f.TrialPackageIDs) != 1 {
					t.Errorf("%+v", f)
				}
			}},
		{"unknown package", operator, M{"package_ids": []int{99}}, "does not exist", nil},
		{"a trial is no package to sell", operator, M{"package_ids": []int{4}}, "trial", nil},
		{"not a trial", operator, M{"trial_package_ids": []int{1}}, "trial", nil},
		{"unknown category", operator, M{"category_ids": []int{6}}, "does not exist", nil},
		{"unknown restream package", operator, M{"restream_package_ids": []int{8}}, "does not exist", nil},
		{"percentage", operator, M{"price_adjust_pct": -20}, "", nil},
		{"percentage out of range", operator, M{"price_adjust_pct": 101}, "price_adjust_pct", nil},
		{"pay methods", operator, M{"pay_methods": []string{"manual", "manual", "11pay"}}, "", func(t *testing.T, f *store.Storefront) {
			if !reflect.DeepEqual(f.PayMethods, []string{"manual", "11pay"}) {
				t.Errorf("%v", f.PayMethods)
			}
		}},
		{"unknown pay method", operator, M{"pay_methods": []string{"card"}}, "pay_methods", nil},
		{"landing", operator, M{"landing": "spa", "is_template": true}, "", nil},
		{"bad landing", operator, M{"landing": "x"}, "landing", nil},
		{"the default storefront is no template", func() *store.Storefront {
			f := operator()
			f.IsDefault = true
			return f
		}, M{"is_template": true}, "template", nil},
		{"the operator's periods and prices", operator, M{"periods": M{"line": M{"1": M{"1": M{"EUR": 100}, "12": M{}}}, "restream": M{"7": M{"3": M{}}}}}, "", func(t *testing.T, f *store.Storefront) {
			if f.Periods.Line["1"]["1"]["EUR"] != 100 || f.Periods.Line["1"]["12"] == nil || f.Periods.Restream["7"]["3"] == nil {
				t.Errorf("%+v", f.Periods)
			}
		}},
		{"reseller prices", reseller, M{"periods": M{"line": M{"1": M{"1": M{"EUR": 1200}}}}}, "", func(t *testing.T, f *store.Storefront) {
			if f.Periods.Line["1"]["1"]["EUR"] != 1200 {
				t.Errorf("%v", f.Periods)
			}
		}},
		{"reseller price below the minimum", reseller, M{"periods": M{"line": M{"1": M{"1": M{"EUR": 100}}}}}, "at least", nil},
		{"reseller: restream periods", reseller, M{"periods": M{"restream": M{"7": M{"3": M{}}}}}, "forbidden", nil},
		{"reseller: package without credits", reseller, M{"package_ids": []int{3}}, "credits", nil},
		{"reseller: restream", reseller, M{"restream_package_ids": []int{7}}, "forbidden", nil},
		{"reseller: percentage", reseller, M{"price_adjust_pct": 10}, "forbidden", nil},
		{"reseller: template", reseller, M{"is_template": true}, "forbidden", nil},
		{"reseller: landing", reseller, M{"landing": "spa"}, "forbidden", nil},
		{"reseller: the same record sent back", reseller, M{"landing": "ssr", "is_template": false, "price_adjust_pct": 0, "restream_package_ids": []int{}}, "", nil},
		{"options", operator, M{"options": M{"reviews": true, "order_via": M{"mode": "extra", "whatsapp": true}, "announcement": M{"link": "/offers"}}}, "",
			func(t *testing.T, f *store.Storefront) {
				if !f.Options.Reviews || f.Options.OrderVia.Mode != "extra" || f.Options.Announcement.Tone != "primary" {
					t.Errorf("%+v", f.Options)
				}
			}},
		{"bad order mode", operator, M{"options": M{"order_via": M{"mode": "always"}}}, "order_via", nil},
		{"seo too long", operator, M{"seo": M{"title": M{"en": strings.Repeat("a", 121)}}}, "seo title", nil},
		{"translations in a language the panel lacks", operator, M{"translations": M{"it": M{"headline": "Ciao"}}}, "language", nil},
		{"audience", operator, M{"audience": M{"country": "tr", "focus": "expats"}}, "", func(t *testing.T, f *store.Storefront) {
			if f.Audience.Country != "TR" {
				t.Errorf("%+v", f.Audience)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := c.f()
			err := patch(f, raw(t, c.in), cat, exists)
			switch {
			case c.err == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case c.err == "forbidden" && !errors.Is(err, errForbiddenField):
				t.Fatalf("want the reseller refusal, got %v", err)
			case c.err != "" && c.err != "forbidden" && (err == nil || !strings.Contains(err.Error(), c.err)):
				t.Fatalf("want an error about %q, got %v", c.err, err)
			}
			if c.check != nil && err == nil {
				c.check(t, f)
			}
		})
	}
}

func section(t *testing.T, typ, id string, data any) store.SFSection {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return store.SFSection{Type: typ, ID: id, Data: b}
}

func heroSec(t *testing.T, id, headline string) store.SFSection {
	return section(t, "hero", id, storefront.Hero{Headline: storefront.L{"en": headline}})
}

func TestCleanPage(t *testing.T) {
	langs := []string{"en", "de"}
	cases := []struct {
		name string
		path string
		page store.StorefrontPage
		kind string // expected kind; "" = an error
	}{
		{"home", "", store.StorefrontPage{Kind: "home"}, "home"},
		{"home without a kind", "", store.StorefrontPage{}, "home"},
		{"pricing without a kind", "pricing", store.StorefrontPage{}, "pricing"},
		{"custom without a kind", "about-us", store.StorefrontPage{}, "custom"},
		{"home at a path", "start", store.StorefrontPage{Kind: "home"}, ""},
		{"another kind at the home path", "", store.StorefrontPage{Kind: "faq"}, ""},
		{"faq at its path", "faq", store.StorefrontPage{Kind: "faq"}, "faq"},
		{"faq at another path", "questions", store.StorefrontPage{Kind: "faq"}, ""},
		{"custom at a kind's path", "pricing", store.StorefrontPage{Kind: "custom"}, ""},
		{"reserved path", "shop", store.StorefrontPage{Kind: "custom"}, ""},
		{"language code as path", "de", store.StorefrontPage{Kind: "custom"}, ""},
		{"upper case path", "About", store.StorefrontPage{Kind: "custom"}, ""},
		{"unknown kind", "x", store.StorefrontPage{Kind: "landing"}, ""},
		{"title too long", "about", store.StorefrontPage{Title: map[string]string{"en": strings.Repeat("a", 121)}}, ""},
		{"title in a language the panel lacks", "about", store.StorefrontPage{Title: map[string]string{"it": "Ciao"}}, ""},
		{"description too long", "about", store.StorefrontPage{Description: map[string]string{"en": strings.Repeat("a", 321)}}, ""},
		{"unknown section type", "about", store.StorefrontPage{Sections: []store.SFSection{{Type: "banner", ID: "b"}}}, ""},
		{"image of this storefront", "about", store.StorefrontPage{Sections: []store.SFSection{
			section(t, "hero", "h", storefront.Hero{Image: "/sf/media/north/0123456789abcdef0123456789abcdef.png"})}}, "custom"},
		{"image of another storefront", "about", store.StorefrontPage{Sections: []store.SFSection{
			section(t, "hero", "h", storefront.Hero{Image: "/sf/media/south/0123456789abcdef0123456789abcdef.png"})}}, ""},
	}
	for _, c := range cases {
		p := c.page
		err := cleanPage(&p, c.path, "north", langs)
		if (err == nil) != (c.kind != "") || (err == nil && (p.Kind != c.kind || p.Path != c.path)) {
			t.Errorf("%s: kind %q path %q, %v", c.name, p.Kind, p.Path, err)
		}
	}
	if pagePath("_home") != "" || pagePath("faq") != "faq" {
		t.Error("pagePath")
	}
	p := store.StorefrontPage{Title: map[string]string{"en": "  About us ", "de": " "}}
	if err := cleanPage(&p, "about", "north", langs); err != nil || p.Title["en"] != "About us" || len(p.Title) != 1 {
		t.Errorf("titles are trimmed: %+v, %v", p.Title, err)
	}
}

func TestKeepFlags(t *testing.T) {
	langs := []string{"en", "de"}
	flagged := func(s store.SFSection, sample, copied bool) store.SFSection {
		s.Sample, s.Copied = sample, copied
		return s
	}
	old := []store.SFSection{
		flagged(heroSec(t, "hero-1", "Watch what you love"), true, false),
		flagged(section(t, "cta", "cta-1", storefront.CTA{Headline: storefront.L{"en": "Start today", "de": "Heute starten"}}), false, true),
		heroSec(t, "hero-2", "Our own words"),
		flagged(section(t, "stats", "stats-1", storefront.Stats{Show: []string{"channels"}}), true, false),
	}
	elsewhere := []store.SFSection{flagged(heroSec(t, "hero-9", "Text of another page"), true, false)}
	cases := []struct {
		name           string
		in             store.SFSection
		sample, copied bool
	}{
		{"unchanged text keeps the flag", flagged(heroSec(t, "hero-1", "Watch what you love"), false, false), true, false},
		{"the panel cannot clear the flag", heroSec(t, "hero-1", "Watch what you love"), true, false},
		{"spacing and punctuation are no rewrite", heroSec(t, "hero-1", "  Watch what you love!  "), true, false},
		{"another picture is no rewrite", section(t, "hero", "hero-1", storefront.Hero{Headline: storefront.L{"en": "Watch what you love"}, Style: "plain"}), true, false},
		{"rewritten text clears it", heroSec(t, "hero-1", "Television the way we like it"), false, false},
		{"a rewrite in one language clears it",
			section(t, "cta", "cta-1", storefront.CTA{Headline: storefront.L{"en": "Start today", "de": "Jetzt loslegen"}}), false, false},
		{"copied stays while unchanged",
			section(t, "cta", "cta-1", storefront.CTA{Headline: storefront.L{"en": "Start today", "de": "Heute starten"}}), false, true},
		{"the panel cannot set a flag", flagged(heroSec(t, "hero-2", "Our own words"), true, true), false, false},
		{"the same text under a new id keeps the flag", heroSec(t, "hero-5", "Watch what you love"), true, false},
		{"the text of another page under a new id keeps the flag", heroSec(t, "hero-6", "Text of another page"), true, false},
		{"a new section with own text has none", flagged(heroSec(t, "hero-7", "Brand new"), true, false), false, false},
		{"a section without words keeps its flag", section(t, "stats", "stats-1", storefront.Stats{Show: []string{"movies"}}), true, false},
		{"a new section without words has none", section(t, "stats", "stats-2", storefront.Stats{Show: []string{"movies"}}), false, false},
		{"another type under the old id is a new section", section(t, "cta", "hero-1", storefront.CTA{Headline: storefront.L{"en": "Watch what you love"}}), false, false},
	}
	for _, c := range cases {
		got := keepFlags(old, elsewhere, []store.SFSection{c.in}, langs)
		if len(got) != 1 || got[0].Sample != c.sample || got[0].Copied != c.copied {
			t.Errorf("%s: sample %v copied %v", c.name, got[0].Sample, got[0].Copied)
		}
	}
	if got := keepFlags(nil, nil, []store.SFSection{flagged(heroSec(t, "h", "x"), true, true)}, langs); got[0].Sample || got[0].Copied {
		t.Error("a new page has no flags")
	}
}

func TestABChanged(t *testing.T) {
	ab := func(id, a, b string, on bool) store.SFSection {
		h := storefront.Hero{Headline: storefront.L{"en": a}, AB: on}
		if b != "" {
			h.B = &struct {
				Headline storefront.L `json:"headline"`
				Subline  storefront.L `json:"subline"`
				CTALabel storefront.L `json:"cta_label"`
			}{Headline: storefront.L{"en": b}}
		}
		return section(t, "hero", id, h)
	}
	old := []store.SFSection{ab("hero-1", "A", "B", true), ab("hero-2", "A", "", false), ab("hero-3", "A", "B", true)}
	cases := []struct {
		name string
		in   []store.SFSection
		want []string
	}{
		{"nothing changed", []store.SFSection{ab("hero-1", "A", "B", true), ab("hero-2", "A", "", false), ab("hero-3", "A", "B", true)}, nil},
		{"variant B rewritten", []store.SFSection{ab("hero-1", "A", "B2", true), ab("hero-2", "A", "", false), ab("hero-3", "A", "B", true)}, []string{"hero-1"}},
		{"variant A rewritten", []store.SFSection{ab("hero-1", "A2", "B", true), ab("hero-2", "A", "", false), ab("hero-3", "A", "B", true)}, []string{"hero-1"}},
		{"test switched off", []store.SFSection{ab("hero-1", "A", "B", false), ab("hero-2", "A", "", false), ab("hero-3", "A", "B", true)}, []string{"hero-1"}},
		{"a hero without a test may change", []store.SFSection{ab("hero-1", "A", "B", true), ab("hero-2", "A2", "", false), ab("hero-3", "A", "B", true)}, nil},
		{"the section is gone", []store.SFSection{ab("hero-2", "A", "", false)}, []string{"hero-1", "hero-3"}},
	}
	for _, c := range cases {
		if got := abChanged(old, c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestCleanPost(t *testing.T) {
	f := &store.Storefront{Slug: "north", DefaultLang: "en", Langs: []string{"en", "de"}}
	exists := func(p string) bool { return strings.HasPrefix(p, "/sf/media/north/0123") }
	cases := []struct {
		name string
		in   store.StorefrontPost
		ok   bool
		slug string
	}{
		{"defaults", store.StorefrontPost{Title: "  Hello   World "}, true, "hello-world"},
		{"own slug", store.StorefrontPost{Title: "Hello", Slug: "my-post", Kind: "news", Lang: "de", Status: "published"}, true, "my-post"},
		{"no title", store.StorefrontPost{}, false, ""},
		{"title without letters gives no slug", store.StorefrontPost{Title: "!!!"}, false, ""},
		{"bad slug", store.StorefrontPost{Title: "Hello", Slug: "My Post"}, false, ""},
		{"unknown kind", store.StorefrontPost{Title: "Hello", Kind: "page"}, false, ""},
		{"language the storefront lacks", store.StorefrontPost{Title: "Hello", Lang: "tr"}, false, ""},
		{"unknown status", store.StorefrontPost{Title: "Hello", Status: "live"}, false, ""},
		{"summary too long", store.StorefrontPost{Title: "Hello", Summary: strings.Repeat("a", 501)}, false, ""},
		{"own cover", store.StorefrontPost{Title: "Hello", Cover: "/sf/media/north/0123456789abcdef0123456789abcdef.webp"}, true, "hello"},
		{"cover of another storefront", store.StorefrontPost{Title: "Hello", Cover: "/sf/media/south/0123456789abcdef0123456789abcdef.webp"}, false, ""},
		{"cover that is no upload", store.StorefrontPost{Title: "Hello", Cover: "/sf/media/north/ffff456789abcdef0123456789abcdef.webp"}, false, ""},
	}
	for _, c := range cases {
		p := c.in
		err := cleanPost(&p, f, exists)
		if (err == nil) != c.ok || (err == nil && p.Slug != c.slug) {
			t.Errorf("%s: slug %q, %v", c.name, p.Slug, err)
		}
		if err == nil && (p.Kind == "" || p.Lang == "" || p.Status == "") {
			t.Errorf("%s: defaults missing: %+v", c.name, p)
		}
	}
	p := store.StorefrontPost{Title: "Hello", Body: `<p onclick="x()">Hi</p><script>alert(1)</script>`}
	if err := cleanPost(&p, f, exists); err != nil || strings.Contains(p.Body, "script") || strings.Contains(p.Body, "onclick") || !strings.Contains(p.Body, "Hi") {
		t.Errorf("the body is sanitised: %q, %v", p.Body, err)
	}
}

func TestForeignMedia(t *testing.T) {
	cases := []struct {
		data string
		want bool
	}{
		{`{"image":"/sf/media/north/0123456789abcdef.png"}`, false},
		{`{"image":"/sf/media/south/0123456789abcdef.png"}`, true},
		{`{"a":"/sf/media/north/a.png","b":"/sf/media/north-2/a.png"}`, true},
		{`{"html":"no images"}`, false},
	}
	for _, c := range cases {
		if got := foreignMedia([]byte(c.data), "north"); got != c.want {
			t.Errorf("%s: %v", c.data, got)
		}
	}
}

func TestPublishProblems(t *testing.T) {
	ready := func() publishState {
		return publishState{
			Domains: []store.StorefrontDomain{{Host: "shop.example.com", Enabled: true, Status: "ok"}},
			Legal:   store.SFLegal{TermsURL: "/terms", PrivacyURL: "/privacy"},
			Plans:   2, Payment: true,
			Distinct: store.SFDistinct{Passed: true, Score: 100},
		}
	}
	cases := []struct {
		name string
		edit func(*publishState)
		want []string
	}{
		{"ready", func(*publishState) {}, nil},
		{"no domain", func(s *publishState) { s.Domains = nil }, []string{"no_domain"}},
		{"domain not checked yet", func(s *publishState) { s.Domains[0].Status = "" }, []string{"no_domain"}},
		{"domain with a DNS problem", func(s *publishState) { s.Domains[0].Status = "dns_missing" }, []string{"no_domain"}},
		{"domain waiting for the operator", func(s *publishState) { s.Domains[0].Enabled = false }, []string{"no_domain"}},
		{"one working domain is enough", func(s *publishState) {
			s.Domains = append([]store.StorefrontDomain{{Host: "old.example.com", Enabled: true, Status: "tls"}}, s.Domains...)
		}, nil},
		{"no terms", func(s *publishState) { s.Legal.TermsURL = "" }, []string{"no_legal"}},
		{"no privacy", func(s *publishState) { s.Legal.PrivacyURL = "" }, []string{"no_legal"}},
		{"the imprint is not required", func(s *publishState) { s.Legal.ImprintURL = "" }, nil},
		{"nothing to sell", func(s *publishState) { s.Plans = 0 }, []string{"no_plans"}},
		{"no payment", func(s *publishState) { s.Payment, s.PayNote = false, "no payment method" }, []string{"no_payment"}},
		{"not distinct", func(s *publishState) {
			s.Distinct = store.SFDistinct{Reasons: []store.SFReason{{Code: "same_look", Block: true}, {Code: "thin", Block: true}, {Code: "same_look", Block: true}}}
		}, []string{"not_distinct"}},
		{"sample text", func(s *publishState) {
			s.Distinct = store.SFDistinct{Reasons: []store.SFReason{{Code: "sample_text", Block: true}, {Code: "sample_text", Block: true}}}
		}, []string{"sample_text"}},
		{"both", func(s *publishState) {
			s.Distinct = store.SFDistinct{Reasons: []store.SFReason{{Code: "sample_text", Block: true}, {Code: "text_overlap", Block: true}}}
		}, []string{"not_distinct", "sample_text"}},
		{"warnings do not block", func(s *publishState) {
			s.Distinct = store.SFDistinct{Passed: true, Reasons: []store.SFReason{{Code: "text_overlap"}, {Code: "same_identity"}}}
		}, nil},
		{"everything missing", func(s *publishState) { *s = publishState{} }, []string{"no_domain", "no_legal", "no_plans", "no_payment"}},
	}
	for _, c := range cases {
		st := ready()
		c.edit(&st)
		got := publishProblems(st)
		var codes []string
		for _, p := range got {
			codes = append(codes, p.Code)
			if p.Code != "no_payment" && p.Detail == "" {
				t.Errorf("%s: %s has no detail", c.name, p.Code)
			}
		}
		if !reflect.DeepEqual(codes, c.want) {
			t.Errorf("%s: %v", c.name, codes)
		}
		if got == nil {
			t.Errorf("%s: problems must not be nil", c.name)
		}
	}
	p := publishProblems(publishState{Domains: []store.StorefrontDomain{{Host: "a.example.com", Enabled: false}, {Host: "b.example.com", Enabled: true, Status: "dns_mismatch"}}})
	if !strings.Contains(p[0].Detail, "a.example.com: waits for the operator") || !strings.Contains(p[0].Detail, "b.example.com: dns_mismatch") {
		t.Errorf("domain detail: %q", p[0].Detail)
	}
	d := publishProblems(publishState{Distinct: store.SFDistinct{Reasons: []store.SFReason{{Code: "same_look", Block: true}, {Code: "thin", Block: true}, {Code: "sample_text", Block: true}}}})
	if d[len(d)-2].Detail != "same_look, thin" || d[len(d)-1].Detail != "1 section(s)" {
		t.Errorf("distinct details: %+v", d)
	}
}

func TestReviewLang(t *testing.T) {
	f := &store.Storefront{DefaultLang: "de", Langs: []string{"de", "tr"}}
	for in, want := range map[string]string{"tr": "tr", "de": "de", "en": "de", "": "de"} {
		if got := reviewLang(f, in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// A made-up name of a new storefront is a valid name with a slug of its own.
func TestRandomNameIsValid(t *testing.T) {
	for i := 0; i < 500; i++ {
		n := storefront.RandomName(nil, nil)
		if got, err := cleanName(n); err != nil || got != n {
			t.Fatalf("cleanName(%q) = %q, %v", n, got, err)
		}
		if slugBase(n) == "" {
			t.Fatalf("no slug for %q", n)
		}
	}
}
