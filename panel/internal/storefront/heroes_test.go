package storefront

import (
	"bytes"
	"encoding/xml"
	"image/jpeg"
	"io"
	"strings"
	"testing"

	"golang.org/x/image/webp"
)

// The brand art is an SVG of the storefront's colours, the same for the same
// seed and another for another one.
func TestHeroArtSVG(t *testing.T) {
	for _, th := range Themes() {
		for _, grid := range []bool{false, true} {
			svg := HeroArtSVG(th.Tokens, 42, grid)
			d := xml.NewDecoder(bytes.NewReader(svg))
			for {
				if _, err := d.Token(); err == io.EOF {
					break
				} else if err != nil {
					t.Fatalf("%s: not XML: %v", th.ID, err)
				}
			}
			s := string(svg)
			if !strings.HasPrefix(s, `<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900"`) {
				t.Errorf("%s: %.80s", th.ID, s)
			}
			for _, k := range []string{"primary", "accent", "fg"} {
				if !strings.Contains(s, strings.ToLower(th.Tokens[k])) {
					t.Errorf("%s: %s %s is not in the art", th.ID, k, th.Tokens[k])
				}
			}
			if strings.Contains(s, `id="g"`) != grid {
				t.Errorf("%s: grid %v", th.ID, grid)
			}
			if len(svg) > 8<<10 {
				t.Errorf("%s: %d bytes", th.ID, len(svg))
			}
		}
		if !bytes.Equal(HeroArtSVG(th.Tokens, 7, false), HeroArtSVG(th.Tokens, 7, false)) {
			t.Errorf("%s: the same seed draws another picture", th.ID)
		}
		if bytes.Equal(HeroArtSVG(th.Tokens, 7, false), HeroArtSVG(th.Tokens, 8, false)) {
			t.Errorf("%s: another seed draws the same picture", th.ID)
		}
	}
	// bad colours fall back to the Clean theme's; nothing of them gets in
	svg := string(HeroArtSVG(map[string]string{"primary": `"/><script>`, "fg": "red"}, 1, true))
	if strings.Contains(svg, "script") || strings.Contains(svg, "red") || !strings.Contains(svg, ThemeByID("clean").Tokens["primary"]) {
		t.Errorf("bad colours: %s", svg)
	}
	if !bytes.Equal(HeroArtFor("bold", nil, 3), HeroArtSVG(ThemeByID("bold").Tokens, 3, true)) {
		t.Error("HeroArtFor is not the theme's art")
	}
}

// Every hero picture of the set suits at least one theme; every theme has
// pictures. Every picture of the set is there in both formats, 1600×900 and
// under 300 KB.
func TestDemoHeroes(t *testing.T) {
	used := map[string]bool{}
	for _, th := range Themes() {
		kit := HeroKitOf(th.ID)
		if kit.Style != th.Tokens["hero_style"] || len(kit.Images) == 0 {
			t.Errorf("%s: kit %+v", th.ID, kit)
		}
		for _, name := range kit.Images {
			if _, ok := DemoHeroByName(name); !ok {
				t.Errorf("%s: no picture %q", th.ID, name)
			}
			used[name] = true
		}
	}
	heroes := DemoHeroes()
	if len(heroes) < 8 || len(heroes) > 12 {
		t.Errorf("%d hero pictures in the set", len(heroes))
	}
	for _, h := range heroes {
		if !used[h.Name] || h.Purpose != DemoHeroPurpose {
			t.Errorf("%s (%s) suits no theme", h.Name, h.Purpose)
		}
	}
	all := DemoPictures("")
	for _, h := range all {
		for _, f := range []struct {
			ext  string
			data []byte
		}{{"webp", h.WebP}, {"jpg", h.JPEG}} {
			if len(f.data) > 300<<10 {
				t.Errorf("%s.%s: %d bytes", h.Name, f.ext, len(f.data))
			}
			var w, ht int
			if f.ext == "webp" {
				c, err := webp.DecodeConfig(bytes.NewReader(f.data))
				if err != nil {
					t.Fatalf("%s.webp: %v", h.Name, err)
				}
				w, ht = c.Width, c.Height
			} else {
				c, err := jpeg.DecodeConfig(bytes.NewReader(f.data))
				if err != nil {
					t.Fatalf("%s.jpg: %v", h.Name, err)
				}
				w, ht = c.Width, c.Height
			}
			if w != 1600 || ht != 900 {
				t.Errorf("%s.%s: %d×%d", h.Name, f.ext, w, ht)
			}
		}
	}
	if _, ok := DemoHeroByName("../storefront"); ok {
		t.Error("a name that is not in the set")
	}
}

// Every purpose has its pictures, light and dark ones, and every picture of
// the set has one of the purposes.
func TestDemoPictures(t *testing.T) {
	total := 0
	for _, p := range DemoPurposes {
		list := DemoPictures(p)
		dark := 0
		for _, h := range list {
			if h.Purpose != p {
				t.Errorf("%s: purpose %q under %q", h.Name, h.Purpose, p)
			}
			if h.Dark {
				dark++
			}
		}
		if len(list) < 4 || dark == 0 || dark == len(list) {
			t.Errorf("%s: %d pictures, %d dark", p, len(list), dark)
		}
		total += len(list)
	}
	all := DemoPictures("")
	if total != len(all) || total != len(demoHeroes) {
		t.Errorf("%d pictures by purpose, %d in all, %d named", total, len(all), len(demoHeroes))
	}
	if all[0].Purpose != DemoHeroPurpose {
		t.Errorf("first %s", all[0].Purpose)
	}
	if h, ok := DemoHeroByName("app-guide"); !ok || h.Purpose != DemoAppPurpose || !h.Dark {
		t.Errorf("app-guide: %v %+v", ok, h.Purpose)
	}
}

// A storefront gets the same picture every time, one of its theme's, and
// its neighbours other ones.
func TestDemoHeroFor(t *testing.T) {
	for _, th := range Themes() {
		kit := HeroKitOf(th.ID)
		seen := map[string]bool{}
		for id := int64(-3); id < 12; id++ {
			h := DemoHeroFor(th.ID, id)
			if h.Name == "" || len(h.WebP) == 0 {
				t.Fatalf("%s/%d: no picture", th.ID, id)
			}
			if h.Name != DemoHeroFor(th.ID, id).Name {
				t.Errorf("%s/%d: another pick", th.ID, id)
			}
			ok := false
			for _, n := range kit.Images {
				ok = ok || n == h.Name
			}
			if !ok {
				t.Errorf("%s/%d: %s is not the theme's", th.ID, id, h.Name)
			}
			if id > 0 && h.Name == DemoHeroFor(th.ID, id-1).Name {
				t.Errorf("%s/%d: the same picture as the storefront before", th.ID, id)
			}
			seen[h.Name] = true
		}
		if len(seen) != len(kit.Images) {
			t.Errorf("%s: %d of %d pictures picked", th.ID, len(seen), len(kit.Images))
		}
	}
	if DemoHeroFor("nope", 1).Name != DemoHeroFor(Themes()[0].ID, 1).Name {
		t.Error("an unknown theme is not the first one")
	}
}
