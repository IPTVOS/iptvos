package storefront

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// A new storefront gets an identity of its own: a made-up name the owner may
// keep or change, and colours and a hero far enough from the panel's other
// storefronts of its theme that the distinctness check does not see the same
// look (LookDelta). The owner picks the theme; everything here can be edited
// afterwards.

// nameSuffixes end a made-up name ("Bright Harbor TV").
var nameSuffixes = []string{"TV", "Stream", "Play", "Live", "View", "Vision", "Media"}

// RandomName makes up a storefront name from the word lists – "Bright Harbor
// TV", sometimes only "Harbor Play" – that taken does not report (taken gets
// the name in lower case; nil = nothing is taken). At most 60 characters.
func RandomName(r *rand.Rand, taken func(lower string) bool) string {
	if r == nil {
		r = rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	}
	free := func(n string) bool { return taken == nil || !taken(strings.ToLower(n)) }
	var name string
	for try := 0; try < 64; try++ {
		parts := []string{words.Title(words.Noun(r)), nameSuffixes[r.IntN(len(nameSuffixes))]}
		if r.IntN(4) > 0 {
			parts = append([]string{words.Title(words.Adjective(r))}, parts...)
		}
		if name = strings.Join(parts, " "); free(name) {
			return name
		}
	}
	for i := 2; ; i++ { // a panel with thousands of storefronts: a number makes it unique
		if n := fmt.Sprintf("%s %d", name, i); free(n) {
			return n
		}
	}
}

// PickPrimary picks a main colour that is at least LookDelta away from each
// of others (the main colours of the panel's other storefronts of the theme),
// with the text colour that reads on it: one of the palette when one is free,
// else a made-up one, else the one farthest from the others (about 16 main
// colours fit at LookDelta from each other: past that, two storefronts of
// the theme differ by their hero or their texts).
func PickPrimary(r *rand.Rand, others []string) (primary, fg string) {
	if r == nil {
		r = rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	}
	primary = farFrom(r, palette, others, LookDelta, func(c string) bool { return true })
	return primary, textOn(primary)
}

// textOn is black or white, whichever reads better on c.
func textOn(c string) string {
	if Contrast("#000000", c) > Contrast("#ffffff", c) {
		return "#000000"
	}
	return "#ffffff"
}

// farFrom picks a colour that passes ok and is at least min away from every
// colour of others: from pool in a random order first, then made-up ones;
// when none is, the candidate farthest from the others ("" when no
// candidate passes ok).
func farFrom(r *rand.Rand, pool, others []string, min float64, ok func(string) bool) string {
	dist := func(c string) float64 {
		d := math.Inf(1)
		for _, o := range others {
			if o != "" {
				d = math.Min(d, ColorDistance(c, o))
			}
		}
		return d
	}
	best, bestD := "", -1.0
	try := func(c string) bool {
		if !ok(c) {
			return false
		}
		d := dist(c)
		if d > bestD {
			best, bestD = c, d
		}
		return d >= min
	}
	for _, i := range r.Perm(len(pool)) {
		if try(pool[i]) {
			return pool[i]
		}
	}
	for n := 0; n < 1000; n++ {
		if c := hsl(r.Float64()*360, 0.35+r.Float64()*0.65, 0.2+r.Float64()*0.5); try(c) {
			return c
		}
	}
	return best
}

// hsl is a colour as #rrggbb (hue 0-360, saturation and lightness 0-1).
func hsl(h, s, l float64) string {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	to := func(v float64) int { return int(math.Round((v + m) * 255)) }
	return fmt.Sprintf("#%02x%02x%02x", to(r), to(g), to(b))
}

// heroChoices are the hero styles that look different in a theme without an
// upload (an "image" hero without an image shows the gradient): a new
// storefront of these themes gets one of them.
var heroChoices = map[string][]string{
	"cinema": {"posters", "gradient"},
	"clean":  {"gradient", "posters"},
	"sports": {"image", "posters"},
}

// Look gives a new storefront of a theme its own colours and hero on top of
// own (its tokens so far; a main colour already there is kept): a main colour
// away from others (the tokens of the panel's other storefronts of the theme),
// an accent that reads on the page and differs from the main colour, and a
// hero style where the theme has several.
func (w *Writer) Look(own map[string]string, others []map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range own {
		out[k] = v
	}
	th := ThemeByID(w.theme).Tokens
	if out["primary"] == "" || strings.EqualFold(out["primary"], th["primary"]) {
		var used []string
		for _, o := range others {
			used = append(used, Tokens(w.theme, o)["primary"])
		}
		out["primary"], out["primary_fg"] = PickPrimary(w.rnd, used)
	}
	if out["accent"] == "" {
		all := Tokens(w.theme, out)
		if c := farFrom(w.rnd, palette, []string{all["primary"]}, 2*LookDelta, func(c string) bool {
			return Contrast(c, all["bg"]) >= 3 && Contrast(c, all["surface"]) >= 3
		}); c != "" {
			out["accent"] = c
		}
	}
	if list := heroChoices[w.theme]; len(list) > 0 && out["hero_style"] == "" {
		out["hero_style"] = list[w.rnd.IntN(len(list))]
	}
	return out
}
