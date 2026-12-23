package storefront

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
)

// Every storefront can have a hero picture in its own colours without an
// upload: soft fields of the main colour and the accent over the page's
// background (a mesh gradient), a few quiet shapes and, if asked, a faint
// grid. The layout follows a seed – the storefront's id – so a shop always
// gets the same picture and two shops of the same colours still differ.

// HeroArtW and HeroArtH are the size of the hero art (16:9; it scales).
const (
	HeroArtW = 1600
	HeroArtH = 900
)

// HeroArtSVG draws the hero art from a storefront's tokens (primary, accent,
// bg and fg; a missing or bad one is the Clean theme's). seed varies the
// layout; grid adds the faint grid.
func HeroArtSVG(tok map[string]string, seed int64, grid bool) []byte {
	def := ThemeByID("clean").Tokens
	c := func(k string) string {
		if v := tok[k]; hexRe.MatchString(v) {
			return strings.ToLower(v)
		}
		return def[k]
	}
	primary, accent, bg, fg := c("primary"), c("accent"), c("bg"), c("fg")
	dark := luminance(bg) < 0.25
	r := rand.New(rand.NewPCG(uint64(seed), 0x9e3779b97f4a7c15))
	jit := func(v, d float64) float64 { return v + (r.Float64()*2-1)*d }

	// on a dark page the colours glow out of the dark; on a light one they are
	// soft washes with a pale highlight
	base0, base1 := mixHex(bg, primary, 0.06), mixHex(bg, primary, 0.18)
	tint, depth := mixHex(primary, "#ffffff", 0.55), mixHex(primary, fg, 0.3)
	op, inkOp := 0.55, 0.14
	if dark {
		base0, base1 = bg, mixHex(bg, primary, 0.22)
		tint, depth = mixHex(primary, "#ffffff", 0.3), mixHex(primary, bg, 0.5)
		op, inkOp = 0.8, 0.18
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" preserveAspectRatio="xMidYMid slice">`, HeroArtW, HeroArtH, HeroArtW, HeroArtH)
	b.WriteString(`<defs>`)
	fmt.Fprintf(&b, `<linearGradient id="b" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="%s"/><stop offset="1" stop-color="%s"/></linearGradient>`, base0, base1)

	// the mesh: four large fields of colour, one per corner of a jittered
	// layout (which corner gets which colour follows the seed)
	type field struct {
		color      string
		opacity, r float64 // r: radius, a share of the width
	}
	fields := []field{{primary, op, 0.55}, {accent, op * 0.75, 0.45}, {tint, op * 0.85, 0.42}, {depth, op * 0.6, 0.4}}
	for i, f := range fields {
		fmt.Fprintf(&b, `<radialGradient id="m%d"><stop offset="0" stop-color="%s" stop-opacity="%.2f"/><stop offset=".5" stop-color="%s" stop-opacity="%.2f"/><stop offset="1" stop-color="%s" stop-opacity="0"/></radialGradient>`,
			i, f.color, f.opacity, f.color, f.opacity*0.5, f.color)
	}
	// the discs fade out towards the bottom left, into the mesh
	for i, c := range []string{primary, accent} {
		fmt.Fprintf(&b, `<linearGradient id="d%d" x1="1" y1="0" x2="0" y2="1"><stop offset="0" stop-color="%s" stop-opacity="%.2f"/><stop offset=".85" stop-color="%s" stop-opacity="0"/></linearGradient>`,
			i, c, 0.9-0.15*float64(i), c)
	}
	if grid {
		fmt.Fprintf(&b, `<pattern id="g" width="64" height="64" patternUnits="userSpaceOnUse"><path d="M64 0H0V64" fill="none" stroke="%s" stroke-opacity="%.2f" stroke-width="1.5"/></pattern>`, fg, inkOp*0.8)
		b.WriteString(`<radialGradient id="gf" cx=".5" cy=".45" r=".6"><stop offset="0" stop-color="#fff"/><stop offset="1" stop-color="#fff" stop-opacity="0"/></radialGradient>`)
		fmt.Fprintf(&b, `<mask id="gm"><rect width="%d" height="%d" fill="url(#gf)"/></mask>`, HeroArtW, HeroArtH)
	}
	b.WriteString(`</defs>`)

	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="url(#b)"/>`, HeroArtW, HeroArtH)
	corners := [][2]float64{{0.15, 0.2}, {0.85, 0.2}, {0.82, 0.85}, {0.18, 0.82}}
	order := r.Perm(len(corners))
	for i, f := range fields {
		at := corners[order[i]]
		cx, cy := jit(at[0], 0.06)*HeroArtW, jit(at[1], 0.08)*HeroArtH
		rx := jit(f.r, 0.05) * HeroArtW
		fmt.Fprintf(&b, `<ellipse cx="%.0f" cy="%.0f" rx="%.0f" ry="%.0f" fill="url(#m%d)" transform="rotate(%.0f %.0f %.0f)"/>`,
			cx, cy, rx, rx*jit(0.7, 0.1), i, jit(0, 25), cx, cy)
	}
	if grid {
		fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="url(#g)" mask="url(#gm)"/>`, HeroArtW, HeroArtH)
	}

	// soft shapes, on the right where the hero's text is not: two discs that
	// overlap, two rings around them and a small moon on the inner ring
	ox, oy, or := jit(0.72, 0.05)*HeroArtW, jit(0.47, 0.06)*HeroArtH, jit(0.27, 0.03)*HeroArtH
	for _, k := range []float64{1.45, 1.95} {
		fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%.0f" fill="none" stroke="%s" stroke-opacity="%.2f" stroke-width="2"/>`, ox, oy, or*k, fg, inkOp*1.6/k)
	}
	fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%.0f" fill="url(#d0)"/>`, ox, oy, or)
	a := jit(0.8, 0.5) // the accent's disc: down and to the right of the first
	fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%.0f" fill="url(#d1)"/>`, ox+math.Cos(a)*or*0.7, oy+math.Sin(a)*or*0.7, or*0.72)
	a = jit(math.Pi, 0.5) // the moon: on the left of the inner ring
	fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%.0f" fill="%s"/>`, ox+math.Cos(a)*or*1.45, oy+math.Sin(a)*or*1.45, or*jit(0.12, 0.03), accent)
	b.WriteString(`</svg>`)
	return []byte(b.String())
}

// luminance is the relative luminance of a colour (0 black, 1 white).
func luminance(hex string) float64 {
	r, g, b, ok := rgb(hex)
	if !ok {
		return 0
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// mixHex is a + t·(b − a) in sRGB, as #rrggbb.
func mixHex(a, b string, t float64) string {
	r1, g1, b1, _ := rgb(a)
	r2, g2, b2, _ := rgb(b)
	ch := func(x, y float64) int { return int(math.Round((x + (y-x)*t) * 255)) }
	return fmt.Sprintf("#%02x%02x%02x", ch(r1, r2), ch(g1, g2), ch(b1, b2))
}
