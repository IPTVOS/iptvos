package site

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// thumbSource is the test panel without the catalogue's pictures (they are
// on other hosts): what a thumbnail shows has to be in the dump.
type thumbSource struct{ fakeSource }

func (*thumbSource) posters(context.Context) []string       { return nil }
func (*thumbSource) logos(context.Context, string) []string { return nil }

// TestThemeThumbPages writes the home page of every theme, with its sample
// content, to $SF_THUMBS/<theme>.html – with the theme files and the pictures
// it uses – for scripts/storefront-art.mjs (in ui/) to take the theme
// picker's thumbnails from. A theme whose hero shows a picture gets its first
// demo picture, as a new storefront of it does.
func TestThemeThumbPages(t *testing.T) {
	dir := os.Getenv("SF_THUMBS")
	if dir == "" {
		t.Skip("SF_THUMBS is not set")
	}
	write := func(name string, data []byte) {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, theme := range storefront.Themes() {
		pages := storefront.SamplePages(theme.ID, []string{"en"}, store.SFAudience{})
		home := pages[0]
		for i := range pages {
			if pages[i].Kind == "home" {
				home = pages[i]
			}
		}
		kit := storefront.HeroKitOf(theme.ID)
		if kit.Style == "image" || kit.Style == "posters" {
			pic := storefront.DemoHeroFor(theme.ID, 0)
			sum := sha256.Sum256(pic.WebP)
			path := "/sf/media/demo/" + hex.EncodeToString(sum[:])[:32] + ".webp"
			write(path, pic.WebP)
			for i, sec := range home.Sections {
				if sec.Type != "hero" {
					continue
				}
				var h map[string]any
				if err := json.Unmarshal(sec.Data, &h); err != nil {
					t.Fatal(err)
				}
				h["image"] = path
				home.Sections[i].Data, _ = json.Marshal(h)
			}
		}
		secs, err := storefront.Clean(home.Sections)
		if err != nil {
			t.Fatalf("%s: %v", theme.ID, err)
		}
		home.Sections = secs
		s := testService(t, &thumbSource{fakeSource{pg: pages}})
		out, err := s.Render(context.Background(), testFront(theme.ID), &home, "en", Options{Pages: pages})
		if err != nil {
			t.Fatalf("%s: %v", theme.ID, err)
		}
		write(theme.ID+".html", out)
		for name, a := range s.as.files {
			write("sf/assets/"+name, a.data)
		}
	}
}
