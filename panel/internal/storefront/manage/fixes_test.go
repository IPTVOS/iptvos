package manage

import (
	"errors"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The fixes on a stored storefront: a demo-filled one is broken in a few
// places, "fix all safe items" and single fixes are saved, the checks find
// nothing of it afterwards and a second run changes nothing.
func TestApplyFix(t *testing.T) {
	s, st, ctx := fillService(t)
	f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "lantern", Name: "Lantern View", ThemeID: "clean", Landing: "ssr", DefaultLang: "en", Langs: []string{"en", "de"},
		Currency: "EUR", Support: store.SFSupport{Email: "help@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.fillDemo(ctx, f, staff, false); err != nil {
		t.Fatal(err)
	}
	// broken: no FAQ page, a call to action to it, a reviews section with
	// no reviews, a deleted logo, a section not in German
	if err := st.DeleteStorefrontPage(ctx, f.ID, "faq"); err != nil {
		t.Fatal(err)
	}
	pages, err := st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	home := pageAt(pages, "")
	if home == nil || len(home.Sections) == 0 || home.Sections[0].Type != "hero" {
		t.Fatalf("home page %+v", home)
	}
	if !editAs(&home.Sections[0], func(h *storefront.Hero) {
		h.CTATarget, h.CTAURL, h.Style = "url", "/faq", "gradient"
		delete(h.Subline, "de")
	}) {
		t.Fatal("hero")
	}
	reviews, err := encodeSection(store.SFSection{Type: "reviews", ID: "reviews-9"}, storefront.Reviews{Title: L{"en": "Reviews", "de": "Bewertungen"}})
	if err != nil {
		t.Fatal(err)
	}
	home.Sections = append(home.Sections, reviews)
	if _, err := st.SaveStorefrontPage(ctx, home); err != nil {
		t.Fatal(err)
	}
	f.Logo = "/sf/media/lantern/" + "0123456789abcdef0123456789abcdef.svg"
	if f, err = st.SaveStorefront(ctx, f); err != nil {
		t.Fatal(err)
	}
	state := func() contentState {
		t.Helper()
		f, err := st.StorefrontByID(ctx, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		pages, err := st.StorefrontPages(ctx, f.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := s.contentState(ctx, f, pages)
		if err != nil {
			t.Fatal(err)
		}
		return cs
	}
	codes := func(cs contentState) map[string]int {
		out := map[string]int{}
		for _, it := range problems(contentFindings(cs), "") {
			out[it.Code]++
		}
		return out
	}
	before := codes(state())
	for _, c := range []string{findPages, findLinks, findReviews, findAssets, findLangs} {
		if before[c] == 0 {
			t.Errorf("%s not found: %v", c, before)
		}
	}

	n, err := s.applyFix(ctx, f, staff, fixRequest{All: true})
	if err != nil || n < 4 {
		t.Fatalf("fix all: %d, %v", n, err)
	}
	after := codes(state())
	for _, c := range []string{findPages, findLinks, findReviews, findAssets} {
		if after[c] > 0 {
			t.Errorf("%s left after fix all: %v", c, after)
		}
	}
	// the language is no safe fix: it is done on its own
	var lang *HealthItem
	for _, it := range problems(contentFindings(state()), findLangs) {
		if it.Section == "hero-1" {
			lang = &it
			break
		}
	}
	if lang == nil {
		t.Fatalf("the hero's German is not missing any more: %v", after)
	}
	req := fixRequest{Code: lang.Code, Page: lang.Page, Section: lang.Section, Field: lang.Field, Lang: lang.Lang, Action: "fill_lang"}
	if n, err := s.applyFix(ctx, f, staff, req); err != nil || n != 1 {
		t.Fatalf("fill_lang: %d, %v", n, err)
	}
	for _, it := range problems(contentFindings(state()), findLangs) {
		if it.Section == "hero-1" {
			t.Errorf("hero still not in German: %+v", it)
		}
	}
	// again: nothing to do
	if n, err := s.applyFix(ctx, f, staff, req); err != nil || n != 0 {
		t.Errorf("fill_lang again: %d, %v", n, err)
	}
	if n, err := s.applyFix(ctx, f, staff, fixRequest{All: true}); err != nil || n != 0 {
		t.Errorf("fix all again: %d, %v", n, err)
	}
	// a fix the finding does not offer
	cs := state()
	for _, it := range problems(contentFindings(cs), "") {
		if len(it.Fixes) == 0 {
			continue
		}
		_, err := s.applyFix(ctx, f, staff, fixRequest{Code: it.Code, Page: it.Page, Section: it.Section, Field: it.Field, Lang: it.Lang, Action: "relink"})
		if it.Code != findLinks && !errors.Is(err, errCannotFix) {
			t.Errorf("%s with relink: %v", it.Code, err)
		}
		break
	}
}
