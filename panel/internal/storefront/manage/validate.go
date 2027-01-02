package manage

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/emailhtml"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Checks of what the panel sends. They are pure: everything they need to
// know about the panel (its languages, currencies, packages) comes in as a
// catalog, so they can be tested without a database.

// catalog is what a storefront may refer to.
type catalog struct {
	cur      store.Currencies
	langs    []string               // the panel's languages
	pkgs     map[int]*store.Package // every line package
	restream map[int]bool           // restream package ids
	cats     map[int]bool           // shop category ids
	// a reseller's storefront: the packages its owner may sell (package id →
	// what a line costs it); nil = no limit
	seller map[int]credit.Amount
	// the add-ons (store/addonshop.go) a storefront can price: every one, a
	// reseller's those its owner may sell
	addons map[int]*store.Package
	// the other add-ons there are (switched off, or not the owner's to sell
	// now): the form does not show them, and a price stored for one stays
	hiddenAddons map[int]bool
}

// mayList: a reseller's storefront lists only the packages its owner may sell.
func (c catalog) mayList(id int) bool {
	if c.seller == nil {
		return true
	}
	_, ok := c.seller[id]
	return ok
}

const (
	maxName        = 60
	maxPages       = 30
	maxTitle       = 120 // a page or site title
	maxDescription = 320 // a meta description
	maxPrice       = 100_000_00
)

func in(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// cleanName trims a storefront name: 1-60 characters, one line.
func cleanName(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if n := utf8.RuneCountInString(s); n < 1 || n > maxName {
		return "", errors.New("name: 1-60 characters")
	}
	return s, nil
}

var translit = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "ç", "c", "ş", "s", "ğ", "g", "ı", "i",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "á", "a", "à", "a", "â", "a", "ã", "a", "å", "a", "í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ø", "o", "ú", "u", "ù", "u", "û", "u", "ñ", "n", "ý", "y", "æ", "ae", "œ", "oe")

// slugBase turns a name into the letters of a slug ("" when nothing is left).
func slugBase(name string) string {
	var b strings.Builder
	dash := true // no leading dash
	for _, r := range translit.Replace(strings.ToLower(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if len(s) > 32 { // room for a number behind it (40 at most)
		s = strings.TrimRight(s[:32], "-")
	}
	return s
}

// makeSlug derives the slug of a new storefront from its name: lower-case
// letters, digits and dashes, and not taken yet (a number is added).
func makeSlug(name string, taken func(string) bool) string {
	base := slugBase(name)
	if base == "" {
		base = "shop"
	}
	if base != "default" && !taken(base) {
		return base
	}
	for i := 2; ; i++ {
		if s := base + "-" + strconv.Itoa(i); !taken(s) {
			return s
		}
	}
}

// cleanLangs checks the languages of a storefront: each one of the panel's,
// no doubles, the default one among them (none given = only the default).
func cleanLangs(def string, langs, panel []string) ([]string, error) {
	if !in(panel, def) {
		return nil, errors.New("default_lang: not a language of the panel")
	}
	out := []string{}
	for _, l := range langs {
		if !in(panel, l) {
			return nil, fmt.Errorf("langs: %q is not a language of the panel", l)
		}
		if !in(out, l) {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return []string{def}, nil
	}
	if !in(out, def) {
		return nil, errors.New("langs must contain default_lang")
	}
	return out, nil
}

// currencies lists what a storefront can sell in: the base currency first.
// The operator's need an exchange rate (its prices are converted), a
// reseller's set their own prices in any of them.
func currencies(c store.Currencies, operator bool) []string {
	out := []string{c.Base}
	for _, x := range store.StorefrontCurrencies {
		if x != c.Base && (!operator || c.Has(x)) {
			out = append(out, x)
		}
	}
	return out
}

func checkCurrency(cur string, c store.Currencies, operator bool) error {
	if cur != c.Base && !in(store.StorefrontCurrencies, cur) {
		return fmt.Errorf("currency: %q is not offered", cur)
	}
	if operator && !c.Has(cur) {
		return fmt.Errorf("currency: set an exchange rate for %s first (Shop & Payment)", cur)
	}
	return nil
}

// cleanURL accepts "" (none), an https address or a path of the site.
func cleanURL(name, u string) (string, error) {
	u = strings.TrimSpace(u)
	switch {
	case u == "":
		return "", nil
	case len(u) > 500 || strings.ContainsAny(u, " \t\r\n\"<>"):
		return "", errors.New(name + ": not a link")
	case strings.HasPrefix(u, "https://") && len(u) > len("https://"):
		return u, nil
	case strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"):
		return u, nil
	}
	return "", errors.New(name + ": links start with https:// or /")
}

// cleanShopURL accepts "" (none) or the https address of another shop's
// page: no other scheme, no user name or password in it.
func cleanShopURL(name, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || len(raw) > 500 || strings.ContainsAny(raw, " \t\r\n\"'<>\\`"):
		return "", errors.New(name + ": not a link")
	case !strings.HasPrefix(raw, "https://") || u.Scheme != "https" || u.Opaque != "" || u.Hostname() == "":
		return "", errors.New(name + ": the address starts with https://")
	case u.User != nil:
		return "", errors.New(name + ": no user name or password in the address")
	}
	return raw, nil
}

// sellsElsewhere checks what a storefront that sells through another shop
// needs: the other shop bills everything, so an order address and the
// client area where customers renew.
func sellsElsewhere(e store.SFExternal) error {
	if e.URL == "" && len(e.Packages) == 0 {
		return errors.New("external shop: give the shop's order address or one per package")
	}
	if e.RenewURL == "" {
		return errors.New("external shop: give the client area where customers renew (renew address)")
	}
	return nil
}

// cleanExternal checks how a storefront sells through another shop: https
// addresses only, per package only packages the panel has.
func cleanExternal(e store.SFExternal, cat catalog) (store.SFExternal, error) {
	var err error
	if e.URL, err = cleanShopURL("external shop address", e.URL); err != nil {
		return e, err
	}
	if e.RenewURL, err = cleanShopURL("renew address", e.RenewURL); err != nil {
		return e, err
	}
	switch e.PanelLogin {
	case "", store.PanelLoginReadonly:
		e.PanelLogin = store.PanelLoginReadonly
	case store.PanelLoginOff:
		if e.PanelTrials { // a trial needs a customer account here
			return e, errors.New("external shop: free trials on the panel need the customer sign-in (panel_login readonly)")
		}
	default:
		return e, errors.New("external shop: panel_login must be readonly or off")
	}
	if len(e.Packages) > 500 {
		return e, errors.New("external shop: at most 500 package addresses")
	}
	pkgs := map[string]string{}
	for k, v := range e.Packages {
		id, err := strconv.Atoi(k)
		if err != nil || cat.pkgs[id] == nil || strconv.Itoa(id) != k {
			return e, fmt.Errorf("external shop: %q is not a package", k)
		}
		if v, err = cleanShopURL("order address of "+cat.pkgs[id].Name, v); err != nil {
			return e, err
		}
		if v != "" {
			pkgs[k] = v
		}
	}
	e.Packages = nil
	if len(pkgs) > 0 {
		e.Packages = pkgs
	}
	return e, nil
}

// cleanTexts trims a text per language and checks languages and length.
func cleanTexts(name string, m map[string]string, langs []string, max int) (map[string]string, error) {
	if len(m) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for l, v := range m {
		if !in(langs, l) {
			return nil, fmt.Errorf("%s: %q is not a language of the panel", name, l)
		}
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		if utf8.RuneCountInString(v) > max {
			return nil, fmt.Errorf("%s (%s): at most %d characters", name, l, max)
		}
		out[l] = v
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// cleanIDs drops doubles and checks that every id is known.
func cleanIDs(name string, ids []int, known func(int) error) ([]int, error) {
	if len(ids) > 500 {
		return nil, errors.New(name + ": too many")
	}
	out, seen := []int{}, map[int]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		if err := known(id); err != nil {
			return nil, fmt.Errorf("%s: %d %w", name, id, err)
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

var errUnknown = errors.New("does not exist")

// cleanPrices checks a reseller's own prices {"<package id>": {"EUR": 1900}}:
// only packages that cost credits, only currencies a storefront can have,
// and never below the operator's minimum. A price of 0 means "none" and is dropped.
// cleanPeriods checks the periods a storefront sells its packages for and
// their own prices: known packages (a reseller's: those it may sell, never
// under the operator's minimum for the period), periods the package can be
// sold for, currencies of storefronts, amounts in range. A package without
// periods is left out (it is sold for its default ones).
func cleanPeriods(src store.SFOfferPeriods, cat catalog, reseller bool) (store.SFOfferPeriods, error) {
	out := store.SFOfferPeriods{Line: store.SFPeriods{}, Restream: store.SFPeriods{}}
	prices := func(name string, byCur map[string]int, min func(cur string) int) (map[string]int, error) {
		clean := map[string]int{}
		for cur, cents := range byCur {
			if cur != cat.cur.Base && !in(store.StorefrontCurrencies, cur) {
				return nil, fmt.Errorf("periods: %q is not a currency of storefronts", cur)
			}
			if cents == 0 {
				continue
			}
			if cents < 0 || cents > maxPrice {
				return nil, fmt.Errorf("periods: %s in %s is out of range", name, cur)
			}
			if m := min(cur); cents < m {
				return nil, fmt.Errorf("periods: %s costs at least %s %s", name, money(m), cur)
			}
			clean[cur] = cents
		}
		return clean, nil
	}
	for key, byMonths := range src.Line {
		id, err := strconv.Atoi(key)
		p := cat.pkgs[id]
		if err != nil || p == nil {
			return out, fmt.Errorf("periods: package %q does not exist", key)
		}
		if p.IsTrial {
			return out, fmt.Errorf("periods: %s is a trial package", p.Name)
		}
		if reseller && (p.Credits <= 0 || !cat.mayList(id)) {
			return out, fmt.Errorf("periods: %s is not a package you may sell", p.Name)
		}
		own := store.PackageMonths(p.DurationDays)
		for mk, byCur := range byMonths {
			m, err := strconv.Atoi(mk)
			if err != nil || !store.LinePeriodOK(own, m) {
				return out, fmt.Errorf("periods: %s cannot be sold for %q months", p.Name, mk)
			}
			clean, err := prices(p.Name, byCur, func(cur string) int {
				if !reseller {
					return 0
				}
				return store.Scale(store.MinPrice(p, cat.cur, cur), own, m)
			})
			if err != nil {
				return out, err
			}
			if out.Line[key] == nil {
				out.Line[key] = map[string]map[string]int{}
			}
			out.Line[key][strconv.Itoa(m)] = clean
		}
	}
	for key, byCur := range src.LineAddons {
		id, err := strconv.Atoi(key)
		p := cat.addons[id]
		if err != nil || p == nil && !cat.hiddenAddons[id] {
			return out, fmt.Errorf("periods: add-on %q does not exist", key)
		}
		name := "add-on " + key
		if p != nil {
			name = p.Name
		}
		clean, err := prices(name, byCur, func(cur string) int {
			if !reseller || p == nil { // not sold now; when it is again, never under the minimum (StorefrontAddonPrice)
				return 0
			}
			return store.MinPrice(p, cat.cur, cur)
		})
		if err != nil {
			return out, err
		}
		if len(clean) > 0 {
			if out.LineAddons == nil {
				out.LineAddons = map[string]map[string]int{}
			}
			out.LineAddons[key] = clean
		}
	}
	for key, byMonths := range src.Restream {
		id, err := strconv.Atoi(key)
		if err != nil || !cat.restream[id] {
			return out, fmt.Errorf("periods: restream package %q does not exist", key)
		}
		for mk, byCur := range byMonths {
			m, err := strconv.Atoi(mk)
			if err != nil || !store.ValidPeriod(m) {
				return out, fmt.Errorf("periods: %q is not a period (1-12 months or 24)", mk)
			}
			clean, err := prices("restream package "+key, byCur, func(string) int { return 0 })
			if err != nil {
				return out, err
			}
			if out.Restream[key] == nil {
				out.Restream[key] = map[string]map[string]int{}
			}
			out.Restream[key][strconv.Itoa(m)] = clean
		}
	}
	return out, nil
}

func money(cents int) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

func cleanLegal(l store.SFLegal, langs []string) (store.SFLegal, error) {
	var err error
	if l.TermsURL, err = cleanURL("terms_url", l.TermsURL); err != nil {
		return l, err
	}
	if l.PrivacyURL, err = cleanURL("privacy_url", l.PrivacyURL); err != nil {
		return l, err
	}
	if l.ImprintURL, err = cleanURL("imprint_url", l.ImprintURL); err != nil {
		return l, err
	}
	l.Refund, err = cleanTexts("refund", l.Refund, langs, 500)
	return l, err
}

var (
	emailRe    = regexp.MustCompile(`^[^@\s<>"]+@[^@\s<>"]+\.[^@\s<>"]+$`)
	telegramRe = regexp.MustCompile(`^[A-Za-z0-9_]{3,64}$`)
	digitsRe   = regexp.MustCompile(`^[0-9]{6,20}$`)
)

func cleanSupport(v store.SFSupport, langs []string) (store.SFSupport, error) {
	v.Email = strings.TrimSpace(v.Email)
	if v.Email != "" && (len(v.Email) > 200 || !emailRe.MatchString(v.Email)) {
		return v, errors.New("support e-mail: not an address")
	}
	v.Telegram = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v.Telegram), "https://t.me/"), "@")
	if v.Telegram != "" && !telegramRe.MatchString(v.Telegram) {
		return v, errors.New("telegram: the user or channel name, without @")
	}
	v.WhatsApp = strings.NewReplacer(" ", "", "+", "", "-", "", "(", "", ")", "").Replace(v.WhatsApp)
	if v.WhatsApp != "" && !digitsRe.MatchString(v.WhatsApp) {
		return v, errors.New("whatsapp: the number in international form, digits only")
	}
	v.Text = strings.TrimSpace(v.Text)
	if utf8.RuneCountInString(v.Text) > 300 {
		return v, errors.New("support text: at most 300 characters")
	}
	var err error
	v.Hours, err = cleanTexts("support hours", v.Hours, langs, 200)
	return v, err
}

func cleanSEO(v store.SFSEO, langs []string) (store.SFSEO, error) {
	var err error
	if v.Title, err = cleanTexts("seo title", v.Title, langs, maxTitle); err != nil {
		return v, err
	}
	v.Description, err = cleanTexts("seo description", v.Description, langs, maxDescription)
	return v, err
}

func cleanOptions(o store.SFOptions, cat catalog) (store.SFOptions, error) {
	langs := cat.langs
	var err error
	if o.Announcement.Link, err = cleanURL("announcement link", o.Announcement.Link); err != nil {
		return o, err
	}
	if o.Announcement.Text, err = cleanTexts("announcement", o.Announcement.Text, langs, 300); err != nil {
		return o, err
	}
	if o.Announcement.Tone == "" {
		o.Announcement.Tone = "primary"
	}
	if !in([]string{"primary", "success", "warning"}, o.Announcement.Tone) {
		return o, errors.New("announcement tone must be primary, success or warning")
	}
	if o.SuccessNote, err = cleanTexts("success note", o.SuccessNote, langs, 500); err != nil {
		return o, err
	}
	// the legal links live in the storefront's own legal block
	o.Legal.TermsURL, o.Legal.PrivacyURL, o.Legal.Refund = "", "", nil
	if o.Recovery.Hours < 1 {
		o.Recovery.Hours = 6
	}
	if o.Recovery.Hours > 48 {
		o.Recovery.Hours = 48
	}
	o.Recovery.Coupon = strings.ToUpper(strings.TrimSpace(o.Recovery.Coupon))
	if len(o.Recovery.Coupon) > 40 {
		return o, errors.New("recovery coupon: too long")
	}
	if o.NoApp && o.NoMAG {
		return o, errors.New("at least one device kind stays")
	}
	if !in([]string{"", "extra", "only", "external"}, o.OrderVia.Mode) {
		return o, errors.New("order_via mode must be extra, only or external")
	}
	if o.OrderVia.External, err = cleanExternal(o.OrderVia.External, cat); err != nil {
		return o, err
	}
	if o.OrderVia.Mode == "external" {
		if err := sellsElsewhere(o.OrderVia.External); err != nil {
			return o, err
		}
	}
	tp := &o.TrialPopup
	if tp.Delay == 0 {
		tp.Delay = 25
	}
	tp.Delay = min(max(tp.Delay, 10), 120)
	if tp.Title, err = cleanTexts("trial offer title", tp.Title, langs, 80); err != nil {
		return o, err
	}
	if tp.Text, err = cleanTexts("trial offer text", tp.Text, langs, 300); err != nil {
		return o, err
	}
	if d := o.Trial.IPDays; d < 0 || d > 365 {
		return o, errors.New("trial.ip_days: 1-365 (0 = 30)")
	}
	return o, nil
}

func cleanTranslations(m map[string]store.ShopText, langs []string) (map[string]store.ShopText, error) {
	out := map[string]store.ShopText{}
	for l, t := range m {
		if !in(langs, l) {
			return nil, fmt.Errorf("translations: %q is not a language of the panel", l)
		}
		t.Headline, t.Subline, t.Trust = strings.TrimSpace(t.Headline), strings.TrimSpace(t.Subline), strings.TrimSpace(t.Trust)
		if utf8.RuneCountInString(t.Headline) > 200 || utf8.RuneCountInString(t.Subline) > 500 || utf8.RuneCountInString(t.Trust) > 1000 {
			return nil, fmt.Errorf("translations (%s): text too long", l)
		}
		if len(t.FAQ) > 40 {
			return nil, fmt.Errorf("translations (%s): at most 40 questions", l)
		}
		for _, q := range t.FAQ {
			if utf8.RuneCountInString(q.Q) > 300 || utf8.RuneCountInString(q.A) > 3000 {
				return nil, fmt.Errorf("translations (%s): question or answer too long", l)
			}
		}
		out[l] = t
	}
	return out, nil
}

var countryRe = regexp.MustCompile(`^[A-Z]{2}$`)

func cleanAudience(a store.SFAudience) (store.SFAudience, error) {
	a.Country = strings.ToUpper(strings.TrimSpace(a.Country))
	if a.Country != "" && !countryRe.MatchString(a.Country) {
		return a, errors.New("audience country: a two-letter code")
	}
	if !in([]string{"", "sports", "movies", "family", "expats"}, a.Focus) {
		return a, errors.New("audience focus must be sports, movies, family or expats")
	}
	if a.Tone == storefront.DefaultTone {
		a.Tone = "" // the default is not stored
	}
	if a.Tone != "" && !in(storefront.Tones, a.Tone) {
		return a, errors.New("audience tone must be friendly, formal or short")
	}
	return a, nil
}

var hexRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// primaryTokens makes the tokens of a new storefront from the main colour
// picked in the wizard: the button text becomes black or white, whichever
// reads better on it, when the theme's own does not.
func primaryTokens(theme string, own map[string]string, primary string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range own {
		out[k] = v
	}
	if primary != "" {
		if !hexRe.MatchString(primary) {
			return nil, errors.New("primary must be a colour like #1a2b3c")
		}
		out["primary"] = strings.ToLower(primary)
		if storefront.Contrast(storefront.Tokens(theme, out)["primary_fg"], primary) < 3 {
			out["primary_fg"] = "#ffffff"
			if storefront.Contrast("#000000", primary) > storefront.Contrast("#ffffff", primary) {
				out["primary_fg"] = "#000000"
			}
		}
	}
	return storefront.CleanTokens(theme, out)
}

var mediaRe = regexp.MustCompile(`/sf/media/([a-z0-9-]{1,40})/`)

// foreignMedia reports whether data points to an upload of another
// storefront (every storefront uses its own files).
func foreignMedia(data []byte, slug string) bool {
	for _, m := range mediaRe.FindAllSubmatch(data, -1) {
		if string(m[1]) != slug {
			return true
		}
	}
	return false
}

// ownAsset checks an image field: none, or an upload of this storefront.
func ownAsset(name, p, slug string, exists func(string) bool) error {
	if p == "" {
		return nil
	}
	if !storefront.ValidAsset(p) || !strings.HasPrefix(p, "/sf/media/"+slug+"/") || (exists != nil && !exists(p)) {
		return errors.New(name + ": not an upload of this storefront")
	}
	return nil
}

// patch applies the fields of a PUT to a storefront: only the ones sent
// change. A reseller's storefront has the reduced set – it sells no
// restream lines, has prices of its own instead of a percentage, is never a
// template and always shows the rendered pages. Fields that cannot be
// edited (slug, status, owner …) are ignored, so the panel may send the
// record it got.
func patch(f *store.Storefront, raw map[string]json.RawMessage, cat catalog, exists func(string) bool) error {
	reseller := f.OwnerID != nil
	get := func(key string, v any) (bool, error) {
		data, ok := raw[key]
		if !ok {
			return false, nil
		}
		// a field that is sent replaces the stored one (no merging into maps)
		dst := reflect.ValueOf(v).Elem()
		dst.Set(reflect.Zero(dst.Type()))
		if err := json.Unmarshal(data, v); err != nil {
			return false, fmt.Errorf("%s: %s", key, err.Error())
		}
		return true, nil
	}
	var err error
	if ok, e := get("name", &f.Name); e != nil {
		return e
	} else if ok {
		if f.Name, err = cleanName(f.Name); err != nil {
			return err
		}
	}
	themeSent, e := get("theme_id", &f.ThemeID)
	if e != nil {
		return e
	}
	if themeSent && !storefront.ValidTheme(f.ThemeID) {
		return errors.New("theme_id: unknown theme")
	}
	tokensSent, e := get("tokens", &f.Tokens)
	if e != nil {
		return e
	}
	if themeSent || tokensSent {
		// a new theme must still be readable with the storefront's own colours
		if f.Tokens, err = storefront.CleanTokens(f.ThemeID, f.Tokens); err != nil {
			return err
		}
	}
	for _, img := range []struct {
		key string
		dst *string
	}{{"logo", &f.Logo}, {"logo_dark", &f.LogoDark}, {"favicon", &f.Favicon}, {"og_image", &f.OGImage}} {
		if ok, e := get(img.key, img.dst); e != nil {
			return e
		} else if ok {
			if err := ownAsset(img.key, *img.dst, f.Slug, exists); err != nil {
				return err
			}
		}
	}
	a, e := get("default_lang", &f.DefaultLang)
	if e != nil {
		return e
	}
	b, e := get("langs", &f.Langs)
	if e != nil {
		return e
	}
	if a || b {
		if f.Langs, err = cleanLangs(f.DefaultLang, f.Langs, cat.langs); err != nil {
			return err
		}
	}
	if ok, e := get("currency", &f.Currency); e != nil {
		return e
	} else if ok {
		if err := checkCurrency(f.Currency, cat.cur, !reseller); err != nil {
			return err
		}
	}
	if ok, e := get("package_ids", &f.PackageIDs); e != nil {
		return e
	} else if ok {
		f.PackageIDs, err = cleanIDs("package_ids", f.PackageIDs, func(id int) error {
			p := cat.pkgs[id]
			switch {
			case p == nil:
				return errUnknown
			case p.IsTrial:
				return errors.New("is a trial package")
			case reseller && p.Credits <= 0:
				return errors.New("costs no credits: a reseller storefront cannot sell it")
			case reseller && !cat.mayList(id):
				return errors.New("is not a package you may sell")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if ok, e := get("trial_package_ids", &f.TrialPackageIDs); e != nil {
		return e
	} else if ok {
		f.TrialPackageIDs, err = cleanIDs("trial_package_ids", f.TrialPackageIDs, func(id int) error {
			if p := cat.pkgs[id]; p == nil {
				return errUnknown
			} else if !p.IsTrial {
				return errors.New("is not a trial package")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if ok, e := get("category_ids", &f.CategoryIDs); e != nil {
		return e
	} else if ok {
		f.CategoryIDs, err = cleanIDs("category_ids", f.CategoryIDs, func(id int) error {
			if !cat.cats[id] {
				return errUnknown
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if ok, e := get("restream_package_ids", &f.RestreamPackageIDs); e != nil {
		return e
	} else if ok {
		f.RestreamPackageIDs, err = cleanIDs("restream_package_ids", f.RestreamPackageIDs, func(id int) error {
			if !cat.restream[id] {
				return errUnknown
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if ok, e := get("price_adjust_pct", &f.PriceAdjustPct); e != nil {
		return e
	} else if ok && (f.PriceAdjustPct < -50 || f.PriceAdjustPct > 100) {
		return errors.New("price_adjust_pct: -50 to 100")
	}
	if ok, e := get("periods", &f.Periods); e != nil {
		return e
	} else if ok {
		if f.Periods, err = cleanPeriods(f.Periods, cat, reseller); err != nil {
			return err
		}
	}
	if ok, e := get("pay_methods", &f.PayMethods); e != nil {
		return e
	} else if ok {
		out := []string{}
		for _, m := range f.PayMethods {
			if m != "11pay" && m != "manual" {
				return errors.New("pay_methods: 11pay and manual")
			}
			if !in(out, m) {
				out = append(out, m)
			}
		}
		f.PayMethods = out
	}
	if ok, e := get("legal", &f.Legal); e != nil {
		return e
	} else if ok {
		if f.Legal, err = cleanLegal(f.Legal, cat.langs); err != nil {
			return err
		}
	}
	if ok, e := get("support", &f.Support); e != nil {
		return e
	} else if ok {
		if f.Support, err = cleanSupport(f.Support, cat.langs); err != nil {
			return err
		}
	}
	if ok, e := get("seo", &f.SEO); e != nil {
		return e
	} else if ok {
		if f.SEO, err = cleanSEO(f.SEO, cat.langs); err != nil {
			return err
		}
	}
	if ok, e := get("options", &f.Options); e != nil {
		return e
	} else if ok {
		if f.Options, err = cleanOptions(f.Options, cat); err != nil {
			return err
		}
	}
	if ok, e := get("translations", &f.Translations); e != nil {
		return e
	} else if ok {
		if f.Translations, err = cleanTranslations(f.Translations, cat.langs); err != nil {
			return err
		}
	}
	if ok, e := get("audience", &f.Audience); e != nil {
		return e
	} else if ok {
		if f.Audience, err = cleanAudience(f.Audience); err != nil {
			return err
		}
	}
	if ok, e := get("landing", &f.Landing); e != nil {
		return e
	} else if ok && f.Landing != "spa" && f.Landing != "ssr" {
		return errors.New("landing must be spa or ssr")
	}
	if _, e := get("is_template", &f.IsTemplate); e != nil {
		return e
	}
	if f.IsDefault && f.IsTemplate {
		return errors.New("the default storefront cannot be a template")
	}
	if reseller && (len(f.RestreamPackageIDs) > 0 || len(f.Periods.Restream) > 0 || f.PriceAdjustPct != 0 || f.IsTemplate || f.Landing != "ssr") {
		return errForbiddenField
	}
	return nil
}

// errForbiddenField: a reseller tried to set a field of the operator's storefronts.
var errForbiddenField = errors.New("restream packages and their periods, the price percentage, templates and the landing page are not part of a reseller storefront")

// pagePath maps the path of the URL to the stored one ("_home" = the home page).
func pagePath(urlPath string) string {
	if urlPath == "_home" {
		return ""
	}
	return urlPath
}

// cleanPage checks a page for the path it is saved at and tidies it. The
// kinds other than custom have their fixed path (pricing at /pricing).
func cleanPage(p *store.StorefrontPage, path, slug string, langs []string) error {
	p.Path = path
	if p.Kind == "" {
		switch {
		case path == "":
			p.Kind = "home"
		case in(storefront.PageKinds, path) && path != "custom" && path != "home":
			p.Kind = path
		default:
			p.Kind = "custom"
		}
	}
	switch {
	case !in(storefront.PageKinds, p.Kind):
		return errors.New("kind: unknown page kind")
	case (p.Kind == "home") != (path == ""):
		return errors.New("the home page (and only it) is of kind home")
	case p.Kind == "custom" && (!storefront.ValidPath(path) || in(storefront.PageKinds, path)):
		return errors.New("path: 1-40 lower-case letters, digits and dashes; not a name the panel uses")
	case p.Kind != "home" && p.Kind != "custom" && path != p.Kind:
		return fmt.Errorf("a page of kind %s has the path %s", p.Kind, p.Kind)
	}
	var err error
	if p.Title, err = cleanTexts("title", p.Title, langs, maxTitle); err != nil {
		return err
	}
	if p.Description, err = cleanTexts("description", p.Description, langs, maxDescription); err != nil {
		return err
	}
	if p.SortOrder < 0 || p.SortOrder > 100000 {
		p.SortOrder = 0
	}
	if p.Sections, err = storefront.Clean(p.Sections); err != nil {
		return err
	}
	for _, sec := range p.Sections {
		if foreignMedia(sec.Data, slug) {
			return fmt.Errorf("section %s: an image of another storefront – upload it here", sec.ID)
		}
	}
	return nil
}

// sectionKey is what a section says, per language, without spacing and
// punctuation: two versions with the same key carry the same text.
func sectionKey(sec store.SFSection, langs []string) string {
	var b strings.Builder
	for _, l := range langs {
		b.WriteString(strings.Join(storefront.Words(storefront.Text(sec, l, "")), " "))
		b.WriteByte(0)
	}
	return b.String()
}

// keepFlags decides the sample/copied flags of the sections of a saved
// page. The panel cannot set or clear them: a section keeps the flags of
// its stored version while its text is the same, and loses them once the
// text was really rewritten. A section under a new id that carries the text
// of a flagged one – of this page (old) or of another page of the
// storefront (elsewhere) – keeps that flag too.
func keepFlags(old, elsewhere, in []store.SFSection, langs []string) []store.SFSection {
	byID := map[string]store.SFSection{}
	byText := map[string]store.SFSection{}
	for _, o := range elsewhere {
		if o.Sample || o.Copied {
			byText[o.Type+"\x00"+sectionKey(o, langs)] = o
		}
	}
	for _, o := range old {
		byID[o.ID] = o
		if o.Sample || o.Copied {
			byText[o.Type+"\x00"+sectionKey(o, langs)] = o
		}
	}
	out := make([]store.SFSection, len(in))
	for i, sec := range in {
		sec.Sample, sec.Copied = false, false
		key := sectionKey(sec, langs)
		if o, ok := byID[sec.ID]; ok && o.Type == sec.Type {
			if sectionKey(o, langs) == key {
				sec.Sample, sec.Copied = o.Sample, o.Copied
			}
		} else if o, ok := byText[sec.Type+"\x00"+key]; ok && strings.Trim(key, "\x00") != "" {
			sec.Sample, sec.Copied = o.Sample, o.Copied
		}
		out[i] = sec
	}
	return out
}

// abChanged lists the A/B tests (hero section ids) whose texts differ from
// the stored page: their counts start again.
func abChanged(old, in []store.SFSection) []string {
	type variant struct {
		A, B string
		On   bool
	}
	read := func(sec store.SFSection) variant {
		var h storefront.Hero
		_ = json.Unmarshal(sec.Data, &h)
		a, _ := json.Marshal([]any{h.Headline, h.Subline, h.CTALabel})
		b, _ := json.Marshal(h.B)
		return variant{string(a), string(b), h.AB}
	}
	before := map[string]variant{}
	for _, o := range old {
		if o.Type == "hero" {
			before[o.ID] = read(o)
		}
	}
	var out []string
	for _, sec := range in {
		if sec.Type != "hero" {
			continue
		}
		if o, ok := before[sec.ID]; ok && o.On && o != read(sec) {
			out = append(out, sec.ID)
		}
		delete(before, sec.ID)
	}
	for id, o := range before { // the test's section is gone
		if o.On {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

var postSlugRe = regexp.MustCompile(`^[a-z0-9-]{1,80}$`)

// PostKinds are the kinds of post.
var postKinds = []string{"blog", "news", "offer", "help"}

// cleanPost checks a post and sanitises its body. A post without a slug
// gets one from its title.
func cleanPost(p *store.StorefrontPost, f *store.Storefront, exists func(string) bool) error {
	if p.Kind == "" {
		p.Kind = "blog"
	}
	if !in(postKinds, p.Kind) {
		return errors.New("kind must be blog, news, offer or help")
	}
	if p.Lang == "" {
		p.Lang = f.DefaultLang
	}
	if !f.HasLang(p.Lang) {
		return errors.New("lang: not a language of the storefront")
	}
	p.Title = strings.Join(strings.Fields(p.Title), " ")
	if n := utf8.RuneCountInString(p.Title); n < 1 || n > 200 {
		return errors.New("title: 1-200 characters")
	}
	p.Slug = strings.TrimSpace(p.Slug)
	if p.Slug == "" {
		p.Slug = slugBase(p.Title)
	}
	if !postSlugRe.MatchString(p.Slug) {
		return errors.New("slug: 1-80 lower-case letters, digits and dashes")
	}
	p.Summary = strings.TrimSpace(p.Summary)
	if utf8.RuneCountInString(p.Summary) > 500 {
		return errors.New("summary: at most 500 characters")
	}
	if len(p.Body) > 200_000 {
		return errors.New("body: too long")
	}
	html, _ := emailhtml.Clean(p.Body)
	p.Body = strings.TrimSpace(html)
	if foreignMedia([]byte(p.Body), f.Slug) {
		return errors.New("body: an image of another storefront – upload it here")
	}
	if err := ownAsset("cover", p.Cover, f.Slug, exists); err != nil {
		return err
	}
	if p.Status == "" {
		p.Status = "draft"
	}
	if p.Status != "draft" && p.Status != "published" {
		return errors.New("status must be draft or published")
	}
	return nil
}

// Problem is one thing that keeps a storefront from being published.
type Problem struct {
	Code   string `json:"code"` // no_domain | no_legal | no_plans | no_payment | not_distinct | sample_text
	Detail string `json:"detail"`
}

// publishState is what publishing looks at.
type publishState struct {
	Domains  []store.StorefrontDomain
	Legal    store.SFLegal
	Plans    int  // packages on sale with a price in the storefront's currency
	Payment  bool // the owner can be paid
	PayNote  string
	Distinct store.SFDistinct
}

// publishProblems lists what is missing before a storefront can go live: a
// working domain, the legal links, something to sell, a way to be paid and
// a passed distinctness check.
func publishProblems(st publishState) []Problem {
	out := []Problem{}
	ok, waiting := false, []string{}
	for _, d := range st.Domains {
		if d.Enabled && d.Status == "ok" {
			ok = true
			break
		}
		state := d.Status
		switch {
		case !d.Enabled:
			state = "waits for the operator"
		case state == "":
			state = "not checked yet"
		}
		waiting = append(waiting, d.Host+": "+state)
	}
	if !ok {
		detail := "no domain yet"
		if len(waiting) > 0 {
			detail = strings.Join(waiting, "; ")
		}
		out = append(out, Problem{"no_domain", detail})
	}
	var missing []string
	if st.Legal.TermsURL == "" {
		missing = append(missing, "terms_url")
	}
	if st.Legal.PrivacyURL == "" {
		missing = append(missing, "privacy_url")
	}
	if len(missing) > 0 {
		out = append(out, Problem{"no_legal", strings.Join(missing, ", ")})
	}
	if st.Plans == 0 {
		out = append(out, Problem{"no_plans", "no package with a price in the storefront's currency"})
	}
	if !st.Payment {
		out = append(out, Problem{"no_payment", st.PayNote})
	}
	sample, other := 0, []string{}
	for _, r := range st.Distinct.Reasons {
		switch {
		case !r.Block:
		case r.Code == "sample_text":
			sample++
		case !in(other, r.Code):
			other = append(other, r.Code)
		}
	}
	if len(other) > 0 {
		out = append(out, Problem{"not_distinct", strings.Join(other, ", ")})
	}
	if sample > 0 {
		out = append(out, Problem{"sample_text", strconv.Itoa(sample) + " section(s)"})
	}
	return out
}
