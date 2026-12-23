package manage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// fillService is a Service on a throwaway database (IPTVOS_TEST_DATABASE_URL).
func fillService(t *testing.T) (*Service, *store.Store, context.Context) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM storefronts`); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	s := New(Deps{Store: st, I18n: b, Log: i18n.NewLogger(b, "en", slog.New(slog.DiscardHandler)), DataDir: t.TempDir()})
	return s, st, ctx
}

var staff = actor{staff: true, role: "owner"}

// filledIn checks that a storefront has every standard page and the legal
// ones, written in each of its languages, without sample or copied marks.
func filledIn(t *testing.T, st *store.Store, f *store.Storefront) []store.StorefrontPage {
	t.Helper()
	pages, err := st.StorefrontPages(context.Background(), f.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, p := range pages {
		have[p.Path] = true
		for _, sec := range p.Sections {
			if (sec.Sample || sec.Copied) && !storefront.LegalPage(f, p.Path) {
				t.Errorf("/%s %s: still marked (sample %v, copied %v)", p.Path, sec.ID, sec.Sample, sec.Copied)
			}
			if sec.Type == "pricing" || sec.Type == "compare" || sec.Type == "logos" || sec.Type == "reviews" || sec.Type == "posts" {
				continue // their substance comes from the panel
			}
			for _, l := range f.Langs {
				if strings.TrimSpace(storefront.Text(sec, l, "")) == "" {
					t.Errorf("/%s %s: no text in %s", p.Path, sec.ID, l)
				}
			}
		}
		if p.Kind != "custom" {
			for _, l := range f.Langs {
				if p.Description[l] == "" {
					t.Errorf("/%s: no description in %s", p.Path, l)
				}
			}
		}
	}
	for _, p := range []string{"", "pricing", "faq", "devices", "contact", "channels", "terms", "privacy"} {
		if !have[p] {
			t.Errorf("page /%s is missing", p)
		}
	}
	return pages
}

func pageAt(pages []store.StorefrontPage, path string) *store.StorefrontPage {
	for i := range pages {
		if pages[i].Path == path {
			return &pages[i]
		}
	}
	return nil
}

func heroHeadline(t *testing.T, p *store.StorefrontPage) (int, *storefront.Hero) {
	t.Helper()
	for i, sec := range p.Sections {
		if sec.Type == "hero" {
			v, err := storefront.Decode(sec)
			if err != nil {
				t.Fatal(err)
			}
			return i, v.(*storefront.Hero)
		}
	}
	t.Fatal("no hero")
	return 0, nil
}

// The default storefront of a panel that had a shop starts without pages:
// one fill gives it every page in every language, the legal links, demo
// posts and reviews, a site title. A second fill keeps what the owner wrote
// and adds what was deleted; replace makes the pages again.
func TestFillDefaultStorefront(t *testing.T) {
	s, st, ctx := fillService(t)
	if err := st.EnsureDefaultStorefront(ctx, "Harbour TV", "en"); err != nil {
		t.Fatal(err)
	}
	f, err := st.DefaultStorefront(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := st.StorefrontPageCount(ctx, f.ID); n != 0 {
		t.Fatalf("the default storefront starts with %d pages", n)
	}
	if err := s.fillDemo(ctx, f, staff, false); err != nil {
		t.Fatal(err)
	}
	pages := filledIn(t, st, f)
	if f.Legal.TermsURL != "/terms" || f.Legal.PrivacyURL != "/privacy" || f.SEO.Title["de"] == "" || len(f.Support.Hours) == 0 || f.Logo == "" {
		t.Errorf("identity: legal %+v, seo %v, hours %v, logo %q", f.Legal, f.SEO.Title, f.Support.Hours, f.Logo)
	}
	if f.Landing != "spa" {
		t.Errorf("filling switched the landing to %q", f.Landing)
	}
	posts, reviews, err := st.SampleContent(ctx, f.ID)
	if err != nil || posts != demoPosts*len(f.Langs) || reviews < demoReviewsMin || reviews > demoReviewsMax {
		t.Errorf("demo content: %d posts, %d reviews, %v", posts, reviews, err)
	}
	d, err := s.check(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range d.Reasons {
		if r.Code == "sample_text" {
			t.Errorf("distinct: %+v", r)
		}
	}

	// the owner's words stay; a deleted page comes back
	home := pageAt(pages, "")
	at, hero := heroHeadline(t, home)
	hero.Headline = map[string]string{"en": "Our very own headline"}
	if home.Sections[at], err = encodeSection(home.Sections[at], hero); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveStorefrontPage(ctx, home); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteStorefrontPage(ctx, f.ID, "faq"); err != nil {
		t.Fatal(err)
	}
	if err := s.fillDemo(ctx, f, staff, false); err != nil {
		t.Fatal(err)
	}
	pages = filledIn(t, st, f)
	if _, h := heroHeadline(t, pageAt(pages, "")); h.Headline["en"] != "Our very own headline" {
		t.Errorf("fill rewrote the owner's headline: %v", h.Headline)
	}
	if again, _, _ := st.SampleContent(ctx, f.ID); again != posts {
		t.Errorf("a second fill added posts: %d, before %d", again, posts)
	}

	// replace: the theme's pages again
	if err := s.fillDemo(ctx, f, staff, true); err != nil {
		t.Fatal(err)
	}
	pages = filledIn(t, st, f)
	if _, h := heroHeadline(t, pageAt(pages, "")); h.Headline["en"] == "Our very own headline" {
		t.Error("replace kept the old headline")
	}
}

// A storefront started from a template keeps the build of the template's
// pages and gets words of its own in them, at once (prefill) or later
// (fill): no section stays marked as copied, no page reads like the
// template's.
func TestFillTemplateBorn(t *testing.T) {
	s, st, ctx := fillService(t)
	tpl, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "tpl", Name: "Template One", ThemeID: "bold", IsTemplate: true, Landing: "ssr",
		DefaultLang: "en", Langs: []string{"en", "tr"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.prefill(ctx, tpl, staff, false); err != nil {
		t.Fatal(err)
	}
	tplPages, err := st.StorefrontPages(ctx, tpl.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	structure := func(p *store.StorefrontPage) string {
		var out []string
		for _, sec := range p.Sections {
			out = append(out, sec.Type)
		}
		return strings.Join(out, ",")
	}

	for _, later := range []bool{false, true} {
		name := "Born " + strconv.FormatBool(later)
		f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "born-" + strconv.FormatBool(later), Name: name, ThemeID: "bold", Landing: "ssr",
			DefaultLang: "en", Langs: []string{"en", "tr"}, Currency: "EUR", Tokens: tpl.Tokens, CopiedFrom: &tpl.ID})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.copyPages(ctx, tpl, f); err != nil {
			t.Fatal(err)
		}
		if later {
			err = s.fillDemo(ctx, f, staff, false)
		} else {
			err = s.prefill(ctx, f, staff, true)
		}
		if err != nil {
			t.Fatal(err)
		}
		pages := filledIn(t, st, f)
		if a, b := structure(pageAt(pages, "")), structure(pageAt(tplPages, "")); a != b {
			t.Errorf("%s: the home page lost the template's build:\n%s\n%s", name, a, b)
		}
		d, err := s.check(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range d.Reasons {
			if r.Code == "sample_text" || r.Code == "text_overlap" || r.Code == "same_title" || r.Code == "thin" {
				t.Errorf("%s: distinct finding %s %s %s", name, r.Code, r.Page, r.Detail)
			}
		}
	}
}

// A new storefront whose hero shows a picture (the style picked: a new
// storefront gets one at random otherwise) gets its demo picture, stored as
// an upload is; filling it again adds none, and one whose hero shows none
// gets none.
func TestFillDemoHero(t *testing.T) {
	s, st, ctx := fillService(t)
	f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "pitch", Name: "Pitch Side", ThemeID: "sports", Landing: "ssr",
		Tokens: map[string]string{"hero_style": "image"}, DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.prefill(ctx, f, staff, false); err != nil {
		t.Fatal(err)
	}
	heroAsset := func(f *store.Storefront) (string, int) {
		t.Helper()
		pages, err := st.StorefrontPages(ctx, f.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		_, h := heroHeadline(t, pageAt(pages, ""))
		list, err := st.StorefrontAssets(ctx, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, a := range list {
			if a.Kind == "hero" {
				n++
			}
		}
		return h.Image, n
	}
	img, n := heroAsset(f)
	want := storefront.DemoHeroFor(f.ThemeID, f.ID)
	if n != 1 || !strings.HasPrefix(img, "/sf/media/pitch/") || !strings.HasSuffix(img, ".webp") {
		t.Fatalf("hero image %q, %d hero upload(s)", img, n)
	}
	data, err := os.ReadFile(filepath.Join(s.mediaDir(f.Slug), filepath.Base(img)))
	if err != nil || !bytes.Equal(data, want.WebP) {
		t.Fatalf("the stored picture is not %s: %v", want.Name, err)
	}
	if err := s.fillDemo(ctx, f, staff, false); err != nil {
		t.Fatal(err)
	}
	if again, n := heroAsset(f); again != img || n != 1 {
		t.Errorf("a second fill: hero image %q, %d hero upload(s)", again, n)
	}

	plain, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "quiet", Name: "Quiet Room", ThemeID: "minimal", Landing: "ssr", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.prefill(ctx, plain, staff, false); err != nil {
		t.Fatal(err)
	}
	if img, n := heroAsset(plain); img != "" || n != 0 {
		t.Errorf("a plain hero got a picture: %q, %d hero upload(s)", img, n)
	}
}

// A copy bank that cannot be read stops the storefront from being made and
// says so (500 with its own message), the fill endpoint as well, and the
// health check lists it.
func TestCopyBankFailure(t *testing.T) {
	s, st, ctx := fillService(t)
	broken := errors.New("unexpected end of JSON input")
	s.writer = func(string, string, string, store.SFAudience, []string) (*storefront.Writer, error) {
		return nil, broken
	}
	f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "broken", Name: "Broken Bank", ThemeID: "clean", Landing: "ssr", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.prefill(ctx, f, staff, false); !errors.Is(err, errCopyBank) || !strings.Contains(err.Error(), broken.Error()) {
		t.Fatalf("prefill: %v", err)
	}
	if n, _ := st.StorefrontPageCount(ctx, f.ID); n != 0 {
		t.Errorf("pages written without a copy bank: %d", n)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/storefronts/{id}/fill", s.fill)
	req := httptest.NewRequest(http.MethodPost, "/api/admin/storefronts/"+strconv.FormatInt(f.ID, 10)+"/fill", strings.NewReader(`{}`))
	req = req.WithContext(adminauth.WithPrincipal(req.Context(), &adminauth.Principal{APIKey: true, Role: "owner"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusInternalServerError || body.Error.Code != "error.sf_copy_bank" || !strings.Contains(body.Error.Message, broken.Error()) {
		t.Errorf("fill: %d %s", rec.Code, rec.Body.String())
	}
}

// encodeSection stores the data of a section from its struct.
func encodeSection(sec store.SFSection, v any) (store.SFSection, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return sec, err
	}
	sec.Data = raw
	return sec, nil
}

// "Sample post" in the editor adds a demo post the storefront does not have
// yet, in each of its languages and marked as sample, until it has them all.
func TestAddSamplePost(t *testing.T) {
	s, st, ctx := fillService(t)
	f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "posts", Name: "Harbour TV", ThemeID: "clean", Landing: "ssr", DefaultLang: "en", Langs: []string{"en", "tr"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/storefronts/{id}/posts/sample", s.addSamplePost)
	add := func() (int, []store.StorefrontPost) {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/storefronts/"+strconv.FormatInt(f.ID, 10)+"/posts/sample", nil)
		req = req.WithContext(adminauth.WithPrincipal(req.Context(), &adminauth.Principal{APIKey: true, Role: "owner"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var out []store.StorefrontPost
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	slugs := map[string]bool{}
	for {
		code, out := add()
		if code == http.StatusConflict {
			break
		}
		if code != http.StatusCreated || len(out) != 2 || out[0].Slug != out[1].Slug || !out[0].Sample || out[0].Lang == out[1].Lang {
			t.Fatalf("add: %d %+v", code, out)
		}
		if slugs[out[0].Slug] {
			t.Fatalf("%s added twice", out[0].Slug)
		}
		slugs[out[0].Slug] = true
		if len(slugs) > 50 {
			t.Fatal("no end")
		}
	}
	if len(slugs) < 10 {
		t.Errorf("%d demo posts before the bank runs out", len(slugs))
	}
	if n, _, err := st.SampleContent(ctx, f.ID); err != nil || n != 2*len(slugs) {
		t.Errorf("demo posts stored: %d, %v", n, err)
	}
}
