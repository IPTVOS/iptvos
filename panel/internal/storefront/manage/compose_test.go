package manage

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// A storefront whose pages are a copy of another's fails the check; the
// rewrite of each finding about words, as the editor sends it, gives it
// words of its own and a better score.
func TestRewriteFinding(t *testing.T) {
	s, st, ctx := fillService(t)
	mk := func(slug, name, primary string) *store.Storefront {
		f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: slug, Name: name, ThemeID: "clean", Landing: "ssr", DefaultLang: "en", Langs: []string{"en", "de"},
			Currency: "EUR", Tokens: map[string]string{"primary": primary}, Audience: store.SFAudience{Tone: "formal"}})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	a, b := mk("north", "North Stream", "#2563eb"), mk("harbour", "Harbour TV", "#dc2626")
	if err := s.fillDemo(ctx, a, staff, false); err != nil {
		t.Fatal(err)
	}
	// b: the same pages, word for word
	pages, err := st.StorefrontPages(ctx, a.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		p.ID, p.StorefrontID = 0, b.ID
		if _, err := st.SaveStorefrontPage(ctx, &p); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.check(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	var found []store.SFReason
	for _, r := range before.Reasons {
		if storefront.Rewritable(r.Code) {
			found = append(found, r)
		}
	}
	if len(found) == 0 {
		t.Fatalf("the copy is not found: %+v", before)
	}
	for _, r := range found {
		wr, pages, err := s.siteWriter(ctx, b, staff)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.avoidOther(ctx, b, wr, r.Other); err != nil {
			t.Fatal(err)
		}
		if err := s.rewriteFinding(ctx, b, wr, pages, r); err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
	}
	after, err := s.check(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if after.Score <= before.Score {
		t.Errorf("score %d after the rewrite, %d before", after.Score, before.Score)
	}
	for _, r := range after.Reasons {
		if r.Code == "text_overlap" && r.Block {
			t.Errorf("still a copy: %+v", r)
		}
	}
	// a finding that names nothing on the site
	wr, pages, _ := s.siteWriter(ctx, b, staff)
	if err := s.rewriteFinding(ctx, b, wr, pages, store.SFReason{Code: "sample_text", Page: "nope", Sect: "hero-1"}); err != errNothing {
		t.Errorf("a finding of no page: %v", err)
	}
}

// The tone is part of the audience: a known one is stored, the default is
// not, another is refused.
func TestCleanTone(t *testing.T) {
	for in, want := range map[string]string{"": "", "friendly": "", "formal": "formal", "short": "short"} {
		a, err := cleanAudience(store.SFAudience{Tone: in})
		if err != nil || a.Tone != want {
			t.Errorf("tone %q: %q, %v", in, a.Tone, err)
		}
	}
	if _, err := cleanAudience(store.SFAudience{Tone: "loud"}); err == nil {
		t.Error("an unknown tone is taken")
	}
}
