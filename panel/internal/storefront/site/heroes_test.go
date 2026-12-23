package site

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

var artSrc = regexp.MustCompile(`src="(/sf/art/hero\.svg\?[^"]+)"`)

// An "image" hero without an upload shows the storefront's brand art, an
// uploaded picture wins, and the other styles show no picture – in every
// theme, in its own mode and in the other one.
func TestHeroStyles(t *testing.T) {
	const upload = "/sf/media/north/0123456789abcdef0123456789abcdef.webp"
	flip := map[string]map[string]string{
		"dark":  {"bg": "#fafafa", "surface": "#ffffff", "fg": "#111111", "muted": "#555555", "mode": "light"},
		"light": {"bg": "#0f1115", "surface": "#181b21", "fg": "#f2f3f5", "muted": "#a0a6b0", "mode": "dark"},
	}
	for _, theme := range storefront.Themes() {
		pages := storefront.SamplePages(theme.ID, []string{"en"}, store.SFAudience{})
		for _, own := range []map[string]string{{}, flip[theme.Tokens["mode"]]} {
			for _, c := range []struct{ style, image, want string }{
				{"image", "", "art"},
				{"image", upload, "upload"},
				{"gradient", "", "none"},
				{"plain", "", "none"},
			} {
				home := pages[0]
				home.Sections = append([]store.SFSection(nil), pages[0].Sections...)
				for i, sec := range home.Sections {
					if sec.Type == "hero" {
						var h map[string]any
						if err := json.Unmarshal(sec.Data, &h); err != nil {
							t.Fatal(err)
						}
						h["style"], h["image"] = c.style, c.image
						home.Sections[i].Data, _ = json.Marshal(h)
					}
				}
				s := testService(t, &thumbSource{fakeSource{pg: pages}})
				f := testFront(theme.ID)
				f.Tokens = own
				out, err := s.Render(context.Background(), f, &home, "en", Options{Pages: pages})
				if err != nil {
					t.Fatal(err)
				}
				name := theme.ID + "/" + own["mode"] + "/" + c.style + "/" + c.want
				page := string(out)
				checkHTML(t, name, page)
				m := artSrc.FindStringSubmatch(page)
				switch c.want {
				case "art":
					if m == nil {
						t.Fatalf("%s: no brand art", name)
					}
					tok := storefront.Tokens(theme.ID, own)
					// the address draws the storefront's art
					rec := httptest.NewRecorder()
					s.art(rec, httptest.NewRequest("GET", html.UnescapeString(m[1]), nil))
					if rec.Code != 200 || string(storefront.HeroArtFor(theme.ID, own, f.ID)) != rec.Body.String() ||
						!strings.Contains(rec.Body.String(), tok["primary"]) {
						t.Errorf("%s: the address draws another picture (%d)", name, rec.Code)
					}
				case "upload":
					if m != nil || !strings.Contains(page, `src="`+upload+`"`) {
						t.Errorf("%s: the upload is not shown", name)
					}
				default:
					if m != nil || strings.Contains(page, upload) {
						t.Errorf("%s: a picture in a hero without one", name)
					}
				}
			}
		}
	}
}

// The brand art's address: only what assets.artURL makes, kept for good with
// the build's version.
func TestArtHandler(t *testing.T) {
	s := testService(t, &fakeSource{})
	mux := http.NewServeMux()
	s.Register(mux)
	good := s.as.artURL("sports", storefront.ThemeByID("sports").Tokens, 9)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", good, nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") || !strings.Contains(rec.Body.String(), `id="g"`) {
		t.Errorf("good address: %d %v", rec.Code, rec.Header())
	}
	for _, bad := range []string{
		"/sf/art/hero.svg",
		"/sf/art/hero.svg?c=b6f23a-38bdf8-07130d&s=1&g=0",
		"/sf/art/hero.svg?c=B6F23A-38bdf8-07130d-f1f5f2&s=1&g=0",
		"/sf/art/hero.svg?c=b6f23a-38bdf8-07130d-f1f5f2&s=x&g=0",
		"/sf/art/hero.svg?c=b6f23a-38bdf8-07130d-f1f5f2&s=1&g=2",
		"/sf/art/hero.svg?c=b6f23a-38bdf8-07130d-f1f5f2%22%3E&s=1&g=1",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", bad, nil))
		if rec.Code != 404 {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
}

// Every theme has its thumbnail, and the panel gets its address.
func TestThemeThumbs(t *testing.T) {
	s := testService(t, &fakeSource{})
	mux := http.NewServeMux()
	s.Register(mux)
	for _, th := range storefront.Themes() {
		if th.Thumb != "/sf/assets/thumbs/"+th.ID+".webp" {
			t.Errorf("%s: thumb %q", th.ID, th.Thumb)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", th.Thumb, nil))
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/webp" || rec.Body.Len() < 1000 {
			t.Errorf("%s: %d %s %d bytes", th.ID, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
		}
	}
}
