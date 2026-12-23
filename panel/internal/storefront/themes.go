package storefront

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

// A theme is a complete preset: a layout, a palette, fonts, corner radius,
// spacing and a hero style. A storefront picks one and may change its
// tokens – nothing else styles a storefront (no custom CSS), so every one
// keeps working across releases.

// Theme describes a preset for the panel's picker and the renderer.
type Theme struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Tokens map[string]string `json:"tokens"` // the preset's values of every token
	Thumb  string            `json:"thumb"`  // the picker's picture: the theme's home page (site/assets/thumbs)
}

// Token names. Colours are #rrggbb; the others are picked from a list.
var (
	ColorTokens = []string{"primary", "primary_fg", "accent", "bg", "surface", "fg", "muted"}
	Fonts       = []string{"inter", "archivo", "oswald", "barlow-condensed", "source-serif", "system"}
	Radii       = []string{"none", "sm", "md", "lg", "xl"}
	Densities   = []string{"compact", "normal", "airy"}
	Modes       = []string{"dark", "light"}
	HeroStyles  = []string{"posters", "gradient", "image", "plain"}
)

var themes = []Theme{
	{ID: "cinema", Name: "Cinema", Tokens: map[string]string{
		"primary": "#e5484d", "primary_fg": "#ffffff", "accent": "#f5a524", "bg": "#0b0b0f", "surface": "#16161d", "fg": "#f4f4f5", "muted": "#a1a1aa",
		"font_heading": "oswald", "font_body": "inter", "radius": "md", "density": "normal", "mode": "dark", "hero_style": "posters"}},
	{ID: "clean", Name: "Clean", Tokens: map[string]string{
		"primary": "#2563eb", "primary_fg": "#ffffff", "accent": "#0ea5e9", "bg": "#f8fafc", "surface": "#ffffff", "fg": "#0f172a", "muted": "#5b6677",
		"font_heading": "inter", "font_body": "inter", "radius": "lg", "density": "airy", "mode": "light", "hero_style": "gradient"}},
	{ID: "bold", Name: "Bold", Tokens: map[string]string{
		"primary": "#7c3aed", "primary_fg": "#ffffff", "accent": "#facc15", "bg": "#ffffff", "surface": "#f4f1fb", "fg": "#111111", "muted": "#55525e",
		"font_heading": "archivo", "font_body": "inter", "radius": "none", "density": "normal", "mode": "light", "hero_style": "image"}},
	{ID: "minimal", Name: "Minimal", Tokens: map[string]string{
		"primary": "#1f5f4a", "primary_fg": "#ffffff", "accent": "#b4541a", "bg": "#faf8f4", "surface": "#ffffff", "fg": "#1c1b19", "muted": "#66625b",
		"font_heading": "source-serif", "font_body": "source-serif", "radius": "sm", "density": "airy", "mode": "light", "hero_style": "plain"}},
	{ID: "sports", Name: "Sports", Tokens: map[string]string{
		"primary": "#b6f23a", "primary_fg": "#0a1a0f", "accent": "#38bdf8", "bg": "#07130d", "surface": "#0f2018", "fg": "#f1f5f2", "muted": "#9db3a6",
		"font_heading": "barlow-condensed", "font_body": "inter", "radius": "sm", "density": "compact", "mode": "dark", "hero_style": "image"}},
	{ID: "clarity", Name: "Clarity", Tokens: map[string]string{
		"primary": "#1e3a8a", "primary_fg": "#ffffff", "accent": "#b45309", "bg": "#ffffff", "surface": "#f4f6f8", "fg": "#14202b", "muted": "#55606b",
		"font_heading": "inter", "font_body": "system", "radius": "sm", "density": "airy", "mode": "light", "hero_style": "plain"}},
}

func init() {
	for i := range themes {
		themes[i].Thumb = "/sf/assets/thumbs/" + themes[i].ID + ".webp"
	}
}

// Themes lists the presets.
func Themes() []Theme { return themes }

// ThemeByID returns a preset (the first one for an unknown id).
func ThemeByID(id string) Theme {
	for _, t := range themes {
		if t.ID == id {
			return t
		}
	}
	return themes[0]
}

// ValidTheme reports whether id is a preset.
func ValidTheme(id string) bool {
	for _, t := range themes {
		if t.ID == id {
			return true
		}
	}
	return false
}

// Tokens returns the tokens of a storefront: the theme's preset with the
// storefront's own values on top.
func Tokens(theme string, own map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range ThemeByID(theme).Tokens {
		out[k] = v
	}
	for k, v := range own {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

var hexRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// CleanTokens validates a storefront's own tokens against the theme: only
// known names, colours as #rrggbb, the rest from their lists, and text that
// stays readable (WCAG AA: 4.5 for text on the page, 3 for the button).
func CleanTokens(theme string, own map[string]string) (map[string]string, error) {
	out := map[string]string{}
	lists := map[string][]string{"font_heading": Fonts, "font_body": Fonts, "radius": Radii, "density": Densities, "mode": Modes, "hero_style": HeroStyles}
	for k, v := range own {
		if v == "" {
			continue
		}
		if in(ColorTokens, k) {
			if !hexRe.MatchString(v) {
				return nil, fmt.Errorf("%s must be a colour like #1a2b3c", k)
			}
			out[k] = v
			continue
		}
		list, ok := lists[k]
		if !ok {
			continue // unknown token: dropped
		}
		if !in(list, v) {
			return nil, fmt.Errorf("%s: unknown value %q", k, v)
		}
		out[k] = v
	}
	all := Tokens(theme, out)
	if Contrast(all["fg"], all["bg"]) < 4.5 || Contrast(all["fg"], all["surface"]) < 4.5 {
		return nil, errors.New("text and background are too close: pick colours with more contrast")
	}
	if Contrast(all["primary_fg"], all["primary"]) < 3 {
		return nil, errors.New("the button text is hard to read on the main colour: pick colours with more contrast")
	}
	return out, nil
}

func rgb(hex string) (r, g, b float64, ok bool) {
	if !hexRe.MatchString(hex) {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64(v>>16&255) / 255, float64(v>>8&255) / 255, float64(v&255) / 255, true
}

func linear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// Contrast is the WCAG contrast ratio of two colours (1-21; 0 for a bad value).
func Contrast(a, b string) float64 {
	lum := func(hex string) (float64, bool) {
		r, g, bl, ok := rgb(hex)
		return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(bl), ok
	}
	la, ok1 := lum(a)
	lb, ok2 := lum(b)
	if !ok1 || !ok2 {
		return 0
	}
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// ColorDistance is how far two colours are apart to the eye (ΔE in OKLab,
// scaled so that 100 is black to white; under ~15 they read as the same).
func ColorDistance(a, b string) float64 {
	lab := func(hex string) (l, aa, bb float64, ok bool) {
		r, g, bl, ok := rgb(hex)
		if !ok {
			return
		}
		r, g, bl = linear(r), linear(g), linear(bl)
		l1 := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*bl)
		m1 := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*bl)
		s1 := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*bl)
		return 0.2104542553*l1 + 0.7936177850*m1 - 0.0040720468*s1,
			1.9779984951*l1 - 2.4285922050*m1 + 0.4505937099*s1,
			0.0259040371*l1 + 0.7827717662*m1 - 0.8086757660*s1, true
	}
	l1, a1, b1, ok1 := lab(a)
	l2, a2, b2, ok2 := lab(b)
	if !ok1 || !ok2 {
		return 100
	}
	return 100 * math.Sqrt((l1-l2)*(l1-l2)+(a1-a2)*(a1-a2)+(b1-b2)*(b1-b2))
}
