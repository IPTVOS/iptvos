package storefront

import (
	"embed"
)

// The panel ships a small set of hero pictures of its own (heroes/: abstract
// drawings made for it, free of any licence – see heroes/README.md), so a
// storefront whose theme wants a picture has one before anything is
// uploaded. Each theme names the ones that suit it; a storefront gets one of
// them by its id, so the pick is the same every time.
//
// Next to them are pictures for the other sections (features, devices, app
// screens), offered in the editor's image library. Every picture of the set
// has a purpose, the kind of section it is drawn for.

//go:embed heroes/*.webp heroes/*.jpg
var heroFS embed.FS

// The purposes of the demo pictures.
const (
	DemoHeroPurpose     = "hero"     // a hero picture (DemoHeroes)
	DemoFeaturesPurpose = "features" // a scene for a selling point
	DemoDevicesPurpose  = "devices"  // devices showing a made-up app
	DemoAppPurpose      = "app"      // a screen of a made-up app
)

// DemoPurposes are the purposes, in the order the library shows them.
var DemoPurposes = []string{DemoHeroPurpose, DemoFeaturesPurpose, DemoDevicesPurpose, DemoAppPurpose}

// DemoHero is a picture of the set: 1600×900, as WebP and as JPEG (for the
// few places that do not take WebP).
type DemoHero struct {
	Name    string
	Dark    bool   // a dark picture (light text reads on it)
	Purpose string // what it is drawn for (DemoPurposes)
	WebP    []byte
	JPEG    []byte
}

// demoHeroes are the names of the set, whether each is a dark picture, and
// what it is for.
var demoHeroes = []struct {
	name    string
	dark    bool
	purpose string
}{
	{"ember", true, "hero"}, {"velvet", true, "hero"}, {"aurora", true, "hero"}, {"floodlight", true, "hero"}, {"velocity", true, "hero"}, {"volt", true, "hero"},
	{"morning", false, "hero"}, {"paper", false, "hero"}, {"blocks", false, "hero"}, {"pop", false, "hero"}, {"slate", false, "hero"}, {"dusk", true, "hero"},
	// many channels, picture quality, works everywhere, support, secure payment, catch-up
	{"feat-channels", true, "features"}, {"feat-quality", true, "features"}, {"feat-everywhere", false, "features"},
	{"feat-support", false, "features"}, {"feat-payment", true, "features"}, {"feat-catchup", false, "features"},
	// a TV, a tablet and a phone, a set-top box, a laptop
	{"device-tv", true, "devices"}, {"device-mobile", false, "devices"}, {"device-box", true, "devices"}, {"device-laptop", false, "devices"},
	// the player, the channel list, the guide, the home screen
	{"app-player", true, "app"}, {"app-channels", false, "app"}, {"app-guide", true, "app"}, {"app-home", false, "app"},
}

// HeroKit is how a theme shows its hero: the style a storefront of it starts
// with, the demo pictures that suit it (the best first), and whether its
// brand art (HeroArtSVG) has the grid.
type HeroKit struct {
	Style  string
	Images []string
	Grid   bool
}

var heroKits = map[string]HeroKit{
	"cinema":  {Images: []string{"ember", "velvet", "aurora", "dusk"}},
	"clean":   {Images: []string{"morning", "slate", "dusk", "blocks"}},
	"bold":    {Images: []string{"volt", "pop", "dusk"}, Grid: true}, // shown dimmed on the dark side: dark ones
	"minimal": {Images: []string{"paper", "morning", "dusk"}},
	"sports":  {Images: []string{"floodlight", "velocity", "volt"}, Grid: true},
	"clarity": {Images: []string{"slate", "morning", "paper"}, Grid: true},
}

// HeroKitOf is the hero kit of a theme (the first theme's for an unknown id).
func HeroKitOf(theme string) HeroKit {
	t := ThemeByID(theme)
	k := heroKits[t.ID]
	k.Style = t.Tokens["hero_style"]
	k.Images = append([]string(nil), k.Images...)
	return k
}

// DemoHeroes are the hero pictures of the set.
func DemoHeroes() []DemoHero {
	return DemoPictures(DemoHeroPurpose)
}

// DemoPictures are the pictures of the set for a purpose, or all of them
// (the heroes first) for "".
func DemoPictures(purpose string) []DemoHero {
	out := make([]DemoHero, 0, len(demoHeroes))
	for _, h := range demoHeroes {
		if purpose != "" && h.purpose != purpose {
			continue
		}
		if d, ok := DemoHeroByName(h.name); ok {
			out = append(out, d)
		}
	}
	return out
}

// DemoHeroByName is a picture of the set by its name (of any purpose).
func DemoHeroByName(name string) (DemoHero, bool) {
	for _, h := range demoHeroes {
		if h.name != name {
			continue
		}
		webp, err1 := heroFS.ReadFile("heroes/" + name + ".webp")
		jpg, err2 := heroFS.ReadFile("heroes/" + name + ".jpg")
		if err1 != nil || err2 != nil {
			return DemoHero{}, false
		}
		return DemoHero{Name: name, Dark: h.dark, Purpose: h.purpose, WebP: webp, JPEG: jpg}, true
	}
	return DemoHero{}, false
}

// DemoHeroFor is the demo picture of a storefront: one of its theme's, picked
// by the storefront's id (the same one every time; neighbouring ids get
// different ones).
func DemoHeroFor(theme string, storefrontID int64) DemoHero {
	list := HeroKitOf(theme).Images
	i := storefrontID % int64(len(list))
	if i < 0 {
		i = -i
	}
	d, _ := DemoHeroByName(list[i])
	return d
}

// HeroArtFor is the brand art of a storefront: drawn from its tokens, laid
// out by its id, with the grid where its theme has one.
func HeroArtFor(theme string, tokens map[string]string, storefrontID int64) []byte {
	return HeroArtSVG(Tokens(theme, tokens), storefrontID, HeroKitOf(theme).Grid)
}
