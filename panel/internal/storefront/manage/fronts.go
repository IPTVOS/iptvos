package manage

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The storefronts themselves: the list, creating one from a theme or a
// template, editing, publishing, closing and restoring, copying.

type money30 struct {
	Cents    int    `json:"cents"`
	Currency string `json:"currency"`
}

type listRow struct {
	store.Storefront
	Visitors int       `json:"visitors_30d"`
	Orders   int       `json:"orders_30d"`
	Revenue  []money30 `json:"revenue_30d"`
	// Sub: a storefront of an account below the reseller asking (it may
	// close, delete and reset it, not edit it)
	Sub bool `json:"sub,omitempty"`
}

type templateRow struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	ThemeID string `json:"theme_id"`
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	a, ctx := who(r), r.Context()
	filter := store.StorefrontFilter{}
	if !a.staff {
		// its own and those of the accounts below it (sub: close, delete, reset only)
		filter.OwnerIDs = []int64{*a.owner}
		subs, err := s.st.ListAdmins(ctx, a.owner)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, sub := range subs {
			filter.OwnerIDs = append(filter.OwnerIDs, sub.ID)
		}
	}
	list, err := s.st.ListStorefronts(ctx, filter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	since := time.Now().Add(-30 * 24 * time.Hour)
	rows := make([]listRow, len(list))
	ids, sites := make([]int64, len(list)), make([]string, len(list))
	at := map[int64]int{}
	for i := range list {
		rows[i] = listRow{Storefront: list[i], Revenue: []money30{}, Sub: !a.staff && *list[i].OwnerID != *a.owner}
		s.panelAddress(r, &rows[i].Storefront)
		ids[i], sites[i] = list[i].ID, list[i].AnalyticsSite()
		at[list[i].ID] = i
	}
	if len(list) > 0 {
		visitors, err := s.st.StorefrontVisitorsSince(ctx, sites, since)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		sales, err := s.st.StorefrontSalesSince(ctx, since, ids)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for i := range rows {
			rows[i].Visitors = visitors[sites[i]]
		}
		for _, x := range sales {
			i := at[x.StorefrontID]
			rows[i].Orders += x.Orders
			rows[i].Revenue = append(rows[i].Revenue, money30{Cents: x.Cents, Currency: x.Currency})
		}
	}
	tpl, err := s.st.ListStorefronts(ctx, store.StorefrontFilter{Templates: true, NotClosed: true, Owned: true})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	templates := []templateRow{}
	for _, t := range tpl {
		templates = append(templates, templateRow{t.ID, t.Name, t.ThemeID})
	}
	cur := s.bill.Currencies(ctx)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"storefronts": rows, "can_create": a.canWrite(), "reseller": !a.staff,
		"themes": storefront.Themes(), "currencies": currencies(cur, a.staff), "base_currency": cur.Base,
		"langs": s.b.Supported(), "templates": templates,
	})
}

func (s *Service) slugTaken(ctx context.Context) func(string) bool {
	return func(slug string) bool {
		_, err := s.st.StorefrontBySlug(ctx, slug)
		return !errors.Is(err, store.ErrNotFound)
	}
}

// insert creates a storefront under a slug made from its name; a slug that
// was taken in the same moment is made again.
func (s *Service) insert(ctx context.Context, f *store.Storefront) (*store.Storefront, error) {
	for try := 0; ; try++ {
		f.Slug = makeSlug(f.Name, s.slugTaken(ctx))
		out, err := s.st.CreateStorefront(ctx, f)
		if errors.Is(err, store.ErrConflict) && try < 3 {
			continue
		}
		return out, err
	}
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	a, ctx := who(r), r.Context()
	var in struct {
		Name        string           `json:"name"`
		ThemeID     string           `json:"theme_id"`
		Currency    string           `json:"currency"`
		DefaultLang string           `json:"default_lang"`
		Langs       []string         `json:"langs"`
		Primary     string           `json:"primary"`
		Audience    store.SFAudience `json:"audience"`
		TemplateID  int64            `json:"template_id"`
	}
	if err := decode(w, r, &in, 1<<16); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	cur := s.bill.Currencies(ctx)
	f := &store.Storefront{OwnerID: a.owner, Landing: "ssr", ThemeID: in.ThemeID, Currency: in.Currency, DefaultLang: in.DefaultLang}
	var tpl *store.Storefront
	var err error
	if in.TemplateID > 0 {
		// a template: one of the operator's storefronts offered as a start
		tpl, err = s.st.StorefrontByID(ctx, in.TemplateID)
		if err != nil || !tpl.IsTemplate || tpl.OwnerID != nil || tpl.Status == "disabled" {
			s.bad(w, r, "template_id: not a template")
			return
		}
		f.ThemeID, f.Tokens, f.CopiedFrom = tpl.ThemeID, tpl.Tokens, &tpl.ID
	}
	if f.Currency == "" {
		f.Currency = cur.Base
	}
	if f.DefaultLang == "" {
		f.DefaultLang = s.b.Default()
	}
	if f.Name, err = cleanName(in.Name); err == nil && !storefront.ValidTheme(f.ThemeID) {
		err = errors.New("theme_id: unknown theme")
	}
	if err == nil {
		err = checkCurrency(f.Currency, cur, a.staff)
	}
	if err == nil {
		f.Langs, err = cleanLangs(f.DefaultLang, in.Langs, s.b.Supported())
	}
	if err == nil {
		f.Audience, err = cleanAudience(in.Audience)
	}
	if err == nil {
		f.Tokens, err = primaryTokens(f.ThemeID, f.Tokens, in.Primary)
	}
	if err != nil {
		s.bad(w, r, err.Error())
		return
	}
	out, err := s.insert(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if tpl != nil {
		err = s.copyPages(ctx, tpl, out)
	}
	if err == nil {
		err = s.prefill(ctx, out, a, tpl != nil) // its pages with its name in the texts, a logo, the legal pages (prefill.go)
	}
	if err != nil {
		_ = s.st.DeleteStorefront(ctx, out.ID)
		_ = os.RemoveAll(s.mediaDir(out.Slug))
		s.failFill(w, r, err)
		return
	}
	if _, err := s.check(ctx, out); err != nil {
		s.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	}
	s.changed()
	httpx.JSON(w, http.StatusCreated, out)
}

// suggest makes up the identity of a new storefront of a theme for the
// wizard: a name no storefront of the panel has, and a main colour away from
// the panel's other storefronts of the theme. The owner may change both.
func (s *Service) suggest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	theme := r.URL.Query().Get("theme_id")
	if !storefront.ValidTheme(theme) {
		s.bad(w, r, "theme_id: unknown theme")
		return
	}
	list, err := s.st.ListStorefronts(ctx, store.StorefrontFilter{})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	names := map[string]bool{}
	var used []string
	for _, f := range list {
		names[strings.ToLower(strings.TrimSpace(f.Name))] = true
		if f.ThemeID == theme && f.Status != "disabled" && f.Landing != "spa" {
			used = append(used, storefront.Tokens(theme, f.Tokens)["primary"])
		}
	}
	name := storefront.RandomName(nil, func(n string) bool { return names[n] })
	primary, fg := storefront.PickPrimary(nil, used)
	httpx.JSON(w, http.StatusOK, map[string]string{"name": name, "primary": primary, "primary_fg": fg})
}

// addSamples gives a new storefront the starter pages of its theme, every
// section marked as sample text.
func (s *Service) addSamples(ctx context.Context, f *store.Storefront) error {
	for _, p := range storefront.SamplePages(f.ThemeID, f.Langs, f.Audience) {
		p.StorefrontID = f.ID
		if clean, err := storefront.Clean(p.Sections); err == nil {
			p.Sections = clean // stored as an edit would store them
		}
		if _, err := s.st.SaveStorefrontPage(ctx, &p); err != nil {
			return err
		}
	}
	return nil
}

var fileRe = regexp.MustCompile(`[a-f0-9]{16,64}\.(?:webp|png|jpg|svg)`)

// copyPages copies the pages of a storefront into a new one, every section
// marked as copied, and takes the images the pages show along: each
// storefront has its own files.
func (s *Service) copyPages(ctx context.Context, from, to *store.Storefront) error {
	if err := s.st.CopyStorefrontPages(ctx, from.ID, to.ID); err != nil {
		return err
	}
	assets, err := s.st.StorefrontAssets(ctx, from.ID)
	if err != nil {
		return err
	}
	byPath := map[string]store.StorefrontAsset{}
	for _, a := range assets {
		byPath[a.Path] = a
	}
	pages, err := s.st.StorefrontPages(ctx, to.ID, false)
	if err != nil {
		return err
	}
	oldPrefix, newPrefix := "/sf/media/"+from.Slug+"/", "/sf/media/"+to.Slug+"/"
	re := regexp.MustCompile(regexp.QuoteMeta(oldPrefix) + fileRe.String())
	copied := map[string]bool{}
	for i := range pages {
		p := &pages[i]
		dirty := false
		for j := range p.Sections {
			data := string(p.Sections[j].Data)
			found := re.FindAllString(data, -1)
			if len(found) == 0 {
				continue
			}
			for _, src := range found {
				if copied[src] {
					continue
				}
				copied[src] = true
				name := strings.TrimPrefix(src, oldPrefix)
				raw, err := os.ReadFile(filepath.Join(s.mediaDir(from.Slug), name))
				if err != nil {
					continue // the picture is gone: the copy shows none either
				}
				if err := s.writeMedia(to.Slug, name, raw); err != nil {
					return err
				}
				rec := byPath[src]
				if rec.Kind == "" {
					rec.Kind = "section"
				}
				if _, err := s.st.AddStorefrontAsset(ctx, store.StorefrontAsset{StorefrontID: to.ID, Path: newPrefix + name, Kind: rec.Kind,
					Width: rec.Width, Height: rec.Height, Bytes: len(raw)}); err != nil {
					return err
				}
			}
			p.Sections[j].Data = json.RawMessage(strings.ReplaceAll(data, oldPrefix, newPrefix))
			dirty = true
		}
		if dirty {
			if _, err := s.st.SaveStorefrontPage(ctx, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	s.answerDetail(w, r, f, nil)
}

// answerDetail answers what the editor loads: the storefront, its pages,
// domains and health, and the section types and icons (with extra fields).
func (s *Service) answerDetail(w http.ResponseWriter, r *http.Request, f *store.Storefront, extra map[string]any) {
	ctx := r.Context()
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	doms, err := s.st.StorefrontDomains(ctx, f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	health := s.health(ctx, f, pages, doms)
	s.panelAddress(r, f)
	out := map[string]any{"storefront": f, "pages": pages, "domains": doms, "health": health,
		"section_types": storefront.SectionTypes, "icons": storefront.Icons}
	for k, v := range extra {
		out[k] = v
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) update(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	var raw map[string]json.RawMessage
	if err := decode(w, r, &raw, 1<<20); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	cat, err := s.catalog(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	exists, err := s.assetCheck(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	wasExternal := f.Options.OrderVia.Mode == "external"
	if err := patch(f, raw, cat, exists); err != nil {
		if errors.Is(err, errForbiddenField) {
			httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
			return
		}
		s.bad(w, r, err.Error())
		return
	}
	if f.OwnerID != nil && !wasExternal && f.Options.OrderVia.Mode == "external" && !s.st.ExternalShopForResellers(ctx) {
		s.bad(w, r, "selling through another shop is switched off for reseller storefronts")
		return
	}
	saved, err := s.st.SaveStorefront(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.check(ctx, saved)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	s.panelAddress(r, saved)
	httpx.JSON(w, http.StatusOK, map[string]any{"storefront": saved, "distinct": d})
}

func (s *Service) remove(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, life)
	if !ok {
		return
	}
	if f.IsDefault {
		s.bad(w, r, "the default storefront cannot be deleted")
		return
	}
	if err := s.st.DeleteStorefront(r.Context(), f.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = os.RemoveAll(s.mediaDir(f.Slug))
	s.doms.Invalidate()
	s.changed()
	w.WriteHeader(http.StatusNoContent)
}

// payment reports whether the owner of a storefront can be paid there: a
// connected BTCPay store or manual payment (of the methods the storefront
// takes), and – a reseller – selling through storefronts switched on. A
// storefront that sells through another shop needs neither.
func (s *Service) payment(ctx context.Context, f *store.Storefront) (bool, string) {
	if s.bill.ExternalIn(ctx, f) != nil {
		return true, ""
	}
	o := s.bill.OfferFor(ctx, f.OwnerID)
	pay11, btc, manual := o.Pay11, o.BTCPay, o.Manual
	if len(f.PayMethods) > 0 {
		pay11 = pay11 && in(f.PayMethods, "11pay")
		btc, manual = btc && in(f.PayMethods, "btcpay"), manual && in(f.PayMethods, "manual")
	}
	if !pay11 && !btc && !manual {
		return false, "no payment method is set up: connect 11Pay, BTCPay or allow manual payment"
	}
	if f.OwnerID != nil {
		cfg, err := s.st.SellerBillingConfig(ctx, *f.OwnerID)
		if err != nil || !cfg.SellerShop {
			return false, "selling through storefronts is switched off in your payment setup"
		}
	}
	return true, ""
}

// plans counts what the storefront has on sale right now.
func (s *Service) plans(ctx context.Context, f *store.Storefront) int {
	n := 0
	if list, err := s.bill.PackagesIn(ctx, f); err == nil {
		n += len(list)
	}
	if f.OwnerID == nil {
		if list, err := s.bill.RestreamPackagesIn(ctx, f); err == nil {
			n += len(list)
		}
	}
	return n
}

func (s *Service) publish(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	if f.Status == "disabled" {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
		return
	}
	d, err := s.check(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	doms, err := s.st.StorefrontDomains(ctx, f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// a domain that was not reachable a moment ago may be by now
	rechecked := false
	for i, dom := range doms {
		if dom.Enabled && dom.Status != "ok" && i < 3 {
			s.checkDomain(ctx, dom.ID)
			rechecked = true
		}
	}
	if rechecked {
		if doms, err = s.st.StorefrontDomains(ctx, f.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	state := publishState{Domains: doms, Legal: f.Legal, Plans: s.plans(ctx, f), Distinct: d}
	state.Payment, state.PayNote = s.payment(ctx, f)
	if f.IsDefault {
		state.Domains = []store.StorefrontDomain{{Enabled: true, Status: "ok"}} // it answers on every host without a storefront
	}
	if problems := publishProblems(state); len(problems) > 0 {
		code(w, http.StatusUnprocessableEntity, "not_ready", map[string]any{"problems": problems, "distinct": d})
		return
	}
	if err := s.st.SetStorefrontStatus(ctx, f.ID, "published", nil); err != nil {
		s.fail(w, r, err)
		return
	}
	s.answerFront(w, r, f.ID)
}

// answerFront answers {storefront} after a change of its state.
func (s *Service) answerFront(w http.ResponseWriter, r *http.Request, id int64) {
	s.changed()
	f, err := s.st.StorefrontByID(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"storefront": f})
}

func (s *Service) unpublish(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	switch {
	case f.IsDefault:
		s.bad(w, r, "the default storefront stays published")
		return
	case f.Status == "disabled":
		httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
		return
	}
	if err := s.st.SetStorefrontStatus(r.Context(), f.ID, "draft", nil); err != nil {
		s.fail(w, r, err)
		return
	}
	s.answerFront(w, r, f.ID)
}

// closeFront closes a storefront: its hosts answer "closed", and it can be
// restored for 30 days.
func (s *Service) closeFront(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, life)
	if !ok {
		return
	}
	if f.IsDefault {
		s.bad(w, r, "the default storefront cannot be closed")
		return
	}
	if f.Status != "disabled" {
		if err := s.st.SetStorefrontStatus(r.Context(), f.ID, "disabled", a.id); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.answerFront(w, r, f.ID)
}

// restore reopens a closed storefront as a draft.
func (s *Service) restore(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, life)
	if !ok {
		return
	}
	if err := s.st.RestoreStorefront(r.Context(), f.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.answerFront(w, r, f.ID)
}

// duplicate makes a draft with the settings and pages of a storefront under
// a new name. What makes a shop its own – logo, images of the brand, the
// search engine texts – is not copied, and every section is marked as
// copied until it is rewritten.
func (s *Service) duplicate(w http.ResponseWriter, r *http.Request) {
	src, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(w, r, &in, 1<<12); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	name, err := cleanName(in.Name)
	if err != nil {
		s.bad(w, r, err.Error())
		return
	}
	f := *src
	f.ID, f.Name, f.Status, f.IsDefault, f.IsTemplate, f.Landing = 0, name, "draft", false, false, "ssr"
	f.Logo, f.LogoDark, f.Favicon, f.OGImage, f.SEO = "", "", "", "", store.SFSEO{}
	f.CopiedFrom = &src.ID
	out, err := s.insert(ctx, &f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	err = s.copyPages(ctx, src, out)
	if n, cerr := s.st.StorefrontPageCount(ctx, out.ID); err == nil && cerr == nil && n == 0 {
		err = s.addSamples(ctx, out) // the source had no pages (the shop of before): start from the theme's
	}
	if err != nil {
		_ = s.st.DeleteStorefront(ctx, out.ID)
		_ = os.RemoveAll(s.mediaDir(out.Slug))
		s.fail(w, r, err)
		return
	}
	if _, err := s.check(ctx, out); err != nil {
		s.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	}
	s.changed()
	httpx.JSON(w, http.StatusCreated, out)
}

// randomToken is 32 random bytes, base64url.
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// preview issues a token that shows the storefront – a draft too – for an hour.
func (s *Service) preview(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	token, err := randomToken()
	if err == nil {
		err = s.c.KVSet(r.Context(), "sf:preview:"+token, strconv.FormatInt(f.ID, 10), time.Hour)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"token": token, "url": "/_sf/" + f.Slug + "/?preview=" + token})
}

func (s *Service) distinctNow(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	d, err := s.check(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

// panelAddress: the main storefront without a domain of its own answers on the
// panel's address – the list and the editor show that one.
func (s *Service) panelAddress(r *http.Request, f *store.Storefront) {
	if f == nil || !f.IsDefault || f.PrimaryHost != "" {
		return
	}
	if f.PrimaryHost = s.doms.PublicHost(); f.PrimaryHost == "" {
		f.PrimaryHost = domains.HostOnly(r.Host)
	}
}
