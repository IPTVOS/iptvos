package manage

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// sfMux serves the storefront endpoints the reset and delete tests use, as
// the account p (with the services the answers need).
func sfMux(s *Service) func(p *adminauth.Principal, method, path, body string) *httptest.ResponseRecorder {
	s.bill = billing.New(s.st, nil, nil, nil, s.b, s.log, nil, "")
	s.doms = &domains.Service{}
	mux := http.NewServeMux()
	const sf = "/api/admin/storefronts"
	mux.HandleFunc("PUT "+sf+"/{id}", s.update)
	mux.HandleFunc("DELETE "+sf+"/{id}", s.remove)
	mux.HandleFunc("POST "+sf+"/{id}/close", s.closeFront)
	mux.HandleFunc("POST "+sf+"/{id}/reset", s.reset)
	return func(p *adminauth.Principal, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, sf+path, strings.NewReader(body))
		req = req.WithContext(adminauth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
}

var owner = &adminauth.Principal{APIKey: true, Role: "owner"}

// Reset writes a storefront again from the theme picked, as if it were new:
// every page (the owner's own one is gone), demo posts and reviews, a logo
// and a hero of the new theme, the old uploads deleted. Its name, address,
// payment setup and prices stay. The name typed must match, the theme be one.
func TestResetStorefront(t *testing.T) {
	s, st, ctx := fillService(t)
	f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "harbour", Name: "Harbour TV", ThemeID: "clean", Landing: "ssr",
		DefaultLang: "en", Langs: []string{"en", "de"}, Currency: "EUR", PayMethods: []string{"manual"}, PriceAdjustPct: 15,
		Support: store.SFSupport{Email: "help@example.test", Telegram: "harbourhelp"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.prefill(ctx, f, staff, false); err != nil {
		t.Fatal(err)
	}
	oldLogo := f.Logo
	// the owner's own work: a page, a post, words on the home page
	own := store.StorefrontPage{StorefrontID: f.ID, Path: "about-us", Kind: "custom", Title: map[string]string{"en": "About us"}, Enabled: true}
	if _, err := st.SaveStorefrontPage(ctx, &own); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveStorefrontPost(ctx, store.StorefrontPost{StorefrontID: f.ID, Kind: "blog", Slug: "our-news", Lang: "en", Title: "Our news", Body: "<p>Hello</p>", Status: "draft"}); err != nil {
		t.Fatal(err)
	}
	call := sfMux(s)
	at := "/" + strconv.FormatInt(f.ID, 10) + "/reset"

	for _, body := range []string{`{"theme_id": "bold", "name": "Harbour"}`, `{"theme_id": "nope", "name": "Harbour TV"}`, `{"theme_id": "bold"}`} {
		if rec := call(owner, http.MethodPost, at, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if n, _ := st.StorefrontPageCount(ctx, f.ID); n == 0 {
		t.Fatal("a refused reset removed the pages")
	}

	if rec := call(owner, http.MethodPost, at, `{"theme_id": "bold", "name": "  harbour   tv "}`); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	got, err := st.StorefrontByID(ctx, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ThemeID != "bold" || got.Name != "Harbour TV" || got.Slug != "harbour" || got.Landing != "ssr" {
		t.Errorf("after the reset: theme %q, name %q, slug %q, landing %q", got.ThemeID, got.Name, got.Slug, got.Landing)
	}
	if got.PriceAdjustPct != 15 || len(got.PayMethods) != 1 || got.Support.Email != "help@example.test" || got.Support.Telegram != "harbourhelp" {
		t.Errorf("the reset lost the shop's setup: adjust %d, pay %v, support %+v", got.PriceAdjustPct, got.PayMethods, got.Support)
	}
	if got.Logo == "" || got.Logo == oldLogo || got.Legal.TermsURL != "/terms" || len(got.SEO.Title) == 0 || len(got.Support.Hours) == 0 {
		t.Errorf("identity after the reset: logo %q (was %q), legal %+v, seo %v", got.Logo, oldLogo, got.Legal, got.SEO.Title)
	}
	pages := filledIn(t, st, got)
	if pageAt(pages, "about-us") != nil {
		t.Error("the owner's own page survived the reset")
	}
	if pageAt(pages, "pricing") == nil {
		t.Error("no pricing page after the reset")
	}
	posts, err := st.StorefrontPosts(ctx, f.ID, store.PostFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range posts {
		if !p.Sample {
			t.Errorf("post %q survived the reset", p.Slug)
		}
	}
	if n, reviews, err := st.SampleContent(ctx, f.ID); err != nil || n != demoPosts*len(got.Langs) || reviews < demoReviewsMin {
		t.Errorf("demo content after the reset: %d posts, %d reviews, %v", n, reviews, err)
	}
	assets, err := st.StorefrontAssets(ctx, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range assets {
		if a.Path == oldLogo {
			t.Error("the old logo is still an upload")
		}
		if _, err := os.Stat(filepath.Join(s.mediaDir(got.Slug), filepath.Base(a.Path))); err != nil {
			t.Errorf("upload %s has no file: %v", a.Path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(s.mediaDir(got.Slug), filepath.Base(oldLogo))); !os.IsNotExist(err) {
		t.Errorf("the old logo's file is still there: %v", err)
	}
	d, err := s.check(ctx, got)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range d.Reasons {
		if r.Code == "sample_text" {
			t.Errorf("distinct after the reset: %+v", r)
		}
	}

	// the default storefront is reset, not deleted
	if err := st.EnsureDefaultStorefront(ctx, "Main Shop", "en"); err != nil {
		t.Fatal(err)
	}
	def, err := st.DefaultStorefront(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rec := call(owner, http.MethodDelete, "/"+strconv.FormatInt(def.ID, 10), ""); rec.Code != http.StatusBadRequest {
		t.Errorf("delete the default storefront: %d", rec.Code)
	}
	if rec := call(owner, http.MethodPost, "/"+strconv.FormatInt(def.ID, 10)+"/reset", `{"theme_id": "minimal", "name": "Main Shop"}`); rec.Code != http.StatusOK {
		t.Fatalf("reset the default storefront: %d %s", rec.Code, rec.Body.String())
	}
	if def, err = st.DefaultStorefront(ctx); err != nil || def.ThemeID != "minimal" || def.Landing != "ssr" || !def.IsDefault {
		t.Errorf("the default storefront after its reset: %+v %v", def, err)
	}
	filledIn(t, st, def)
}

// A reseller closes, deletes and resets the storefronts of the accounts
// below it (the whole tree), but does not edit them; one beside it does not
// see them at all. An open storefront is deleted in one go.
func TestSubResellerStorefronts(t *testing.T) {
	s, st, ctx := fillService(t)
	tag := strconv.FormatInt(int64(os.Getpid()), 36)
	acc := func(name, role string, parent *int64) *adminauth.Principal {
		t.Helper()
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + tag, Email: name + tag + "@example.test", PasswordHash: "x", Role: role, Lang: "en", ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		return &adminauth.Principal{Admin: a, Role: role}
	}
	top := acc("top", "reseller", nil)
	mid := acc("mid", "reseller", &top.Admin.ID)
	low := acc("low", "reseller", &mid.Admin.ID)
	beside := acc("beside", "reseller", nil)

	shop := func(slug string, by *adminauth.Principal) *store.Storefront {
		t.Helper()
		id := by.Admin.ID
		f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: slug, Name: "Shop " + slug, OwnerID: &id, ThemeID: "clean", Landing: "ssr", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.prefill(ctx, f, actor{id: &id, owner: &id, role: by.Role}, false); err != nil {
			t.Fatal(err)
		}
		return f
	}
	call := sfMux(s)
	path := func(f *store.Storefront, tail string) string { return "/" + strconv.FormatInt(f.ID, 10) + tail }

	a := shop("low-a", low)
	if rec := call(beside, http.MethodPost, path(a, "/reset"), `{"theme_id": "bold", "name": "Shop low-a"}`); rec.Code != http.StatusNotFound {
		t.Errorf("a reseller beside reset it: %d", rec.Code)
	}
	if rec := call(top, http.MethodPut, path(a, ""), `{"name": "Taken over"}`); rec.Code != http.StatusNotFound {
		t.Errorf("the reseller on top edited it: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(top, http.MethodPost, path(a, "/reset"), `{"theme_id": "bold", "name": "Shop low-a"}`); rec.Code != http.StatusOK {
		t.Fatalf("the reseller on top reset it: %d %s", rec.Code, rec.Body.String())
	}
	got, err := st.StorefrontByID(ctx, a.ID)
	if err != nil || got.ThemeID != "bold" || got.Support.Email != low.Admin.Email {
		t.Errorf("after the reset from above: %+v %v", got, err)
	}
	if rec := call(mid, http.MethodPost, path(a, "/close"), ``); rec.Code != http.StatusOK {
		t.Errorf("the reseller above closed it: %d %s", rec.Code, rec.Body.String())
	}

	// deleted in one go, open: by the one above and by its owner
	b, c := shop("low-b", low), shop("low-c", low)
	if rec := call(beside, http.MethodDelete, path(b, ""), ``); rec.Code != http.StatusNotFound {
		t.Errorf("a reseller beside deleted it: %d", rec.Code)
	}
	if rec := call(top, http.MethodDelete, path(b, ""), `{"name": "Shop low-b"}`); rec.Code != http.StatusNoContent {
		t.Errorf("the reseller on top deleted it: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(low, http.MethodDelete, path(c, ""), ``); rec.Code != http.StatusNoContent {
		t.Errorf("its owner deleted it: %d %s", rec.Code, rec.Body.String())
	}
	for _, f := range []*store.Storefront{b, c} {
		if _, err := st.StorefrontByID(ctx, f.ID); err == nil {
			t.Errorf("%s is still there", f.Slug)
		}
	}
	// the one below may not touch the storefront of the one above
	m := shop("mid-a", mid)
	if rec := call(low, http.MethodPost, path(m, "/reset"), `{"theme_id": "bold", "name": "Shop mid-a"}`); rec.Code != http.StatusNotFound {
		t.Errorf("the account below reset the one above's: %d", rec.Code)
	}
}
